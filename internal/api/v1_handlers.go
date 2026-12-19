package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"
	"webterm/internal/auth"
	"webterm/internal/ssh"
	"webterm/internal/store"
)

const (
	v1RateLimitPerMin = 60
	v1MaxConcurrent   = 2
	v1MaxOutputBytes  = 64 * 1024
)

type v1ExecResult struct {
	HostID     string   `json:"host_id"`
	Argv       []string `json:"argv"`
	ExitCode   int      `json:"exit_code"`
	Stdout     string   `json:"stdout"`
	Stderr     string   `json:"stderr"`
	DurationMs int64    `json:"duration_ms"`
	Truncated  bool     `json:"truncated"`
	TimedOut   bool     `json:"-"`
	DialErr    string   `json:"-"`
}

type v1ExecRunner func(ctx context.Context, userID int64, host *store.Host, argv []string, timeout time.Duration) v1ExecResult

type tokenRateBucket struct {
	timestamps []time.Time
	inFlight   int
}

type tokenRateLimiter struct {
	mu      sync.Mutex
	perMin  int
	maxConc int
	buckets map[int64]*tokenRateBucket
}

func newTokenRateLimiter(perMin, maxConc int) *tokenRateLimiter {
	return &tokenRateLimiter{
		perMin:  perMin,
		maxConc: maxConc,
		buckets: make(map[int64]*tokenRateBucket),
	}
}

// Acquire returns (allowed, retryAfterSeconds, releaseFn).
func (l *tokenRateLimiter) Acquire(tokenID int64) (bool, int, func()) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	cutoff := now.Add(-1 * time.Minute)
	b := l.buckets[tokenID]
	if b == nil {
		b = &tokenRateBucket{}
		l.buckets[tokenID] = b
	}

	// Prune timestamps older than 1 minute.
	kept := b.timestamps[:0]
	for _, ts := range b.timestamps {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	b.timestamps = kept

	if len(b.timestamps) >= l.perMin {
		retryAfter := int(b.timestamps[0].Add(1*time.Minute).Sub(now).Seconds()) + 1
		if retryAfter < 1 {
			retryAfter = 1
		}
		return false, retryAfter, nil
	}
	if b.inFlight >= l.maxConc {
		return false, 2, nil
	}

	b.timestamps = append(b.timestamps, now)
	b.inFlight++

	released := false
	release := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if released {
			return
		}
		released = true
		if b.inFlight > 0 {
			b.inFlight--
		}
	}
	return true, 0, release
}

func writeV1Error(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}

func (s *Server) requireV1Token(requiredScope string, next func(http.ResponseWriter, *http.Request, *store.User, *store.APIToken)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		clientIP := auth.ClientIP(r)
		authz := strings.TrimSpace(r.Header.Get("Authorization"))
		if !strings.HasPrefix(strings.ToLower(authz), "bearer ") {
			writeV1Error(w, http.StatusUnauthorized, ErrCodeUnauthorized, "缺少 Authorization: Bearer 金鑰")
			return
		}
		rawToken := strings.TrimSpace(authz[7:])
		if rawToken == "" {
			writeV1Error(w, http.StatusUnauthorized, ErrCodeUnauthorized, "API 金鑰不可為空")
			return
		}

		u, tok, err := s.store.LookupAPITokenByHash(auth.HashAPIToken(rawToken), clientIP)
		if err != nil || u == nil || tok == nil {
			writeV1Error(w, http.StatusUnauthorized, ErrCodeUnauthorized, "無效或已撤銷的 API 金鑰")
			return
		}
		if tok.RevokedAt != nil {
			s.store.AddAPIAuditLog(store.APIAuditLog{
				UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP,
				Method: r.Method, Endpoint: r.URL.Path, Decision: "denied", ErrorCode: ErrCodeUnauthorized,
				ActionSummary: "使用已撤銷金鑰",
			})
			writeV1Error(w, http.StatusUnauthorized, ErrCodeUnauthorized, "此 API 金鑰已撤銷")
			return
		}
		if tok.ExpiresAt != nil && !tok.ExpiresAt.After(time.Now().UTC()) {
			s.store.AddAPIAuditLog(store.APIAuditLog{
				UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP,
				Method: r.Method, Endpoint: r.URL.Path, Decision: "denied", ErrorCode: ErrCodeTokenExpired,
				ActionSummary: "使用已過期金鑰",
			})
			writeV1Error(w, http.StatusUnauthorized, ErrCodeTokenExpired, "此 API 金鑰已過期")
			return
		}

		if requiredScope != "" && !tok.HasScope(requiredScope) {
			s.store.AddAPIAuditLog(store.APIAuditLog{
				UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP,
				Method: r.Method, Endpoint: r.URL.Path, Decision: "denied", ErrorCode: ErrCodeForbiddenScope,
				ActionSummary: fmt.Sprintf("缺少必要權限 %s", requiredScope),
			})
			writeV1Error(w, http.StatusForbidden, ErrCodeForbiddenScope, fmt.Sprintf("此 API 金鑰缺少必要權限 %q", requiredScope))
			return
		}

		allowed, retryAfter, release := s.tokenLimiter.Acquire(tok.ID)
		if !allowed {
			s.store.AddAPIAuditLog(store.APIAuditLog{
				UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP,
				Method: r.Method, Endpoint: r.URL.Path, Decision: "denied", ErrorCode: ErrCodeRateLimited,
				ActionSummary: "觸發速率或並發上限",
			})
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			writeV1Error(w, http.StatusTooManyRequests, ErrCodeRateLimited, "超過每分鐘速率或同時並發上限，請稍後再試")
			return
		}
		defer release()

		next(w, r, u, tok)
	}
}

func (s *Server) handleV1Ping(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	start := time.Now()
	s.store.AddAPIAuditLog(store.APIAuditLog{
		UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: auth.ClientIP(r),
		Method: r.Method, Endpoint: r.URL.Path, Decision: "allowed",
		ActionSummary: "ping", DurationMs: time.Since(start).Milliseconds(),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"token_id":       tok.ID,
		"token_name":     tok.Name,
		"scopes":         tok.Scopes,
		"allowed_groups": tok.AllowedGroups,
		"expires_at":     tok.ExpiresAt,
		"server_time":    time.Now().UTC().Format(time.RFC3339),
	})
}

type v1HostDTO struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	GroupPath   string   `json:"group_path"`
	Address     string   `json:"address"`
	Port        int      `json:"port"`
	Username    string   `json:"username"`
	Tags        []string `json:"tags"`
	EndpointKey string   `json:"endpoint_key"`
	UpdatedAt   string   `json:"updated_at"`
}

func (s *Server) handleV1ListHosts(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	start := time.Now()
	q := r.URL.Query()
	groupFilter := strings.TrimSpace(q.Get("group"))
	updatedSinceRaw := strings.TrimSpace(q.Get("updated_since"))

	var updatedSince time.Time
	if updatedSinceRaw != "" {
		parsed, err := time.Parse(time.RFC3339, updatedSinceRaw)
		if err != nil {
			writeV1Error(w, http.StatusBadRequest, ErrCodeInvalidRequest, "updated_since 必須為 RFC3339 時間格式（例如 2026-12-19T00:00:00Z）")
			return
		}
		updatedSince = parsed.UTC()
	}

	limit := 100
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		v, err := strconv.Atoi(rawLimit)
		if err != nil || v <= 0 {
			writeV1Error(w, http.StatusBadRequest, ErrCodeInvalidRequest, "limit 必須為正整數")
			return
		}
		if v > 500 {
			v = 500
		}
		limit = v
	}

	offset := 0
	if rawOffset := strings.TrimSpace(q.Get("offset")); rawOffset != "" {
		v, err := strconv.Atoi(rawOffset)
		if err != nil || v < 0 {
			writeV1Error(w, http.StatusBadRequest, ErrCodeInvalidRequest, "offset 不可為負數")
			return
		}
		offset = v
	}

	allHosts, err := s.store.ListHosts(u.ID)
	if err != nil {
		writeV1Error(w, http.StatusInternalServerError, ErrCodeInternalError, "讀取主機清單失敗")
		return
	}

	filtered := make([]v1HostDTO, 0, len(allHosts))
	for _, h := range allHosts {
		if !tok.AllowsGroup(h.GroupName) {
			continue
		}
		if groupFilter != "" && !store.MatchGroupFilter(h.GroupName, []string{groupFilter}) {
			continue
		}
		if !updatedSince.IsZero() && !h.UpdatedAt.UTC().After(updatedSince) {
			continue
		}
		addr := strings.TrimSpace(h.Hostname)
		filtered = append(filtered, v1HostDTO{
			ID:          h.PublicID,
			Name:        h.Name,
			GroupPath:   h.GroupName,
			Address:     addr,
			Port:        h.Port,
			Username:    h.Username,
			Tags:        []string{},
			EndpointKey: fmt.Sprintf("%s:%d", strings.ToLower(addr), h.Port),
			UpdatedAt:   h.UpdatedAt.UTC().Format(time.RFC3339),
		})
	}

	total := len(filtered)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := filtered[offset:end]

	s.store.AddAPIAuditLog(store.APIAuditLog{
		UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: auth.ClientIP(r),
		Method: r.Method, Endpoint: r.URL.Path, Decision: "allowed",
		ActionSummary: fmt.Sprintf("list hosts (group=%q, returned=%d)", groupFilter, len(page)),
		DurationMs:    time.Since(start).Milliseconds(),
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"hosts":    page,
		"total":    total,
		"limit":    limit,
		"offset":   offset,
		"has_more": end < total,
	})
}

func (s *Server) handleV1ExecHost(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	start := time.Now()
	clientIP := auth.ClientIP(r)
	publicID := strings.TrimSpace(r.PathValue("id"))
	if publicID == "" {
		writeV1Error(w, http.StatusBadRequest, ErrCodeInvalidRequest, "缺少主機 ID")
		return
	}

	var body struct {
		Argv       []string `json:"argv"`
		TimeoutSec int      `json:"timeout_sec"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeV1Error(w, http.StatusBadRequest, ErrCodeInvalidRequest, "請求 JSON 格式錯誤，請傳入 {\"argv\": [...]}")
		return
	}

	actionSummary := strings.Join(body.Argv, " ")
	if len(actionSummary) > 300 {
		actionSummary = actionSummary[:300] + "..."
	}

	// Lookup host & enforce token host scope BEFORE leaking existence.
	host, err := s.store.GetHostByPublicID(u.ID, publicID)
	if err != nil || host == nil || !tok.AllowsGroup(host.GroupName) {
		s.store.AddAPIAuditLog(store.APIAuditLog{
			UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP,
			Method: r.Method, Endpoint: r.URL.Path, HostPublicID: publicID,
			ActionSummary: actionSummary, Decision: "denied", ErrorCode: ErrCodeHostNotInScope,
			DurationMs: time.Since(start).Milliseconds(),
		})
		writeV1Error(w, http.StatusForbidden, ErrCodeHostNotInScope, "無權限存取此主機或不在金鑰授權範圍內")
		return
	}

	// Enforce strict readonly argv policy (destructive block, shell meta block, sensitive path block, allowlist).
	decision := ValidateReadonlyArgv(body.Argv)
	if !decision.Allowed {
		status := http.StatusForbidden
		if decision.ErrorCode == ErrCodeInvalidRequest {
			status = http.StatusBadRequest
		}
		s.store.AddAPIAuditLog(store.APIAuditLog{
			UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP,
			Method: r.Method, Endpoint: r.URL.Path, HostPublicID: host.PublicID, HostName: host.Name,
			ActionSummary: actionSummary, Decision: "denied", ErrorCode: decision.ErrorCode,
			DurationMs: time.Since(start).Milliseconds(),
		})
		writeV1Error(w, status, decision.ErrorCode, decision.Reason)
		return
	}

	timeout := normalizeExecTimeout(body.TimeoutSec)
	runner := s.v1Exec
	if runner == nil {
		runner = s.defaultV1ExecRunner
	}
	res := runner(r.Context(), u.ID, host, body.Argv, timeout)

	exitCode := res.ExitCode
	if res.TimedOut {
		s.store.AddAPIAuditLog(store.APIAuditLog{
			UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP,
			Method: r.Method, Endpoint: r.URL.Path, HostPublicID: host.PublicID, HostName: host.Name,
			ActionSummary: actionSummary, Decision: "allowed", ErrorCode: ErrCodeTimeout,
			ExitCode: &exitCode, DurationMs: res.DurationMs,
		})
		writeV1Error(w, http.StatusGatewayTimeout, ErrCodeTimeout, fmt.Sprintf("遠端指令執行超過 %d 秒上限已強制中止", int(timeout.Seconds())))
		return
	}
	if res.DialErr != "" {
		s.store.AddAPIAuditLog(store.APIAuditLog{
			UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP,
			Method: r.Method, Endpoint: r.URL.Path, HostPublicID: host.PublicID, HostName: host.Name,
			ActionSummary: actionSummary, Decision: "allowed", ErrorCode: ErrCodeHostUnreachable,
			DurationMs: res.DurationMs,
		})
		writeV1Error(w, http.StatusBadGateway, ErrCodeHostUnreachable, res.DialErr)
		return
	}

	s.store.AddAPIAuditLog(store.APIAuditLog{
		UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP,
		Method: r.Method, Endpoint: r.URL.Path, HostPublicID: host.PublicID, HostName: host.Name,
		ActionSummary: actionSummary, Decision: "allowed", ExitCode: &exitCode,
		DurationMs: res.DurationMs,
	})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) defaultV1ExecRunner(ctx context.Context, userID int64, host *store.Host, argv []string, timeout time.Duration) v1ExecResult {
	start := time.Now()
	res := v1ExecResult{
		HostID:   host.PublicID,
		Argv:     argv,
		ExitCode: -1,
	}

	params, err := s.buildHostConnectParams(userID, host)
	if err != nil {
		res.DialErr = err.Error()
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}

	bundle, err := ssh.Dial(params)
	if err != nil {
		res.DialErr = err.Error()
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}
	defer bundle.Close()

	session, err := bundle.Client.NewSession()
	if err != nil {
		res.DialErr = fmt.Sprintf("建立 SSH Session 失敗: %v", err)
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}
	defer session.Close()

	stdoutBuf := &limitedBuffer{limit: v1MaxOutputBytes}
	stderrBuf := &limitedBuffer{limit: v1MaxOutputBytes}
	session.Stdout = stdoutBuf
	session.Stderr = stderrBuf
	session.Stdin = io.NopCloser(strings.NewReader(""))

	cmdStr := FormatPOSIXArgv(argv)
	if err := session.Start(cmdStr); err != nil {
		res.DialErr = fmt.Sprintf("啟動遠端指令失敗: %v", err)
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}

	done := make(chan error, 1)
	go func() {
		done <- session.Wait()
	}()

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	select {
	case err := <-done:
		res.Stdout = stdoutBuf.buf.String()
		res.Stderr = stderrBuf.buf.String()
		res.Truncated = stdoutBuf.truncated || stderrBuf.truncated
		if err == nil {
			res.ExitCode = 0
		} else {
			var exitErr *gossh.ExitError
			if errors.As(err, &exitErr) {
				res.ExitCode = exitErr.ExitStatus()
			} else {
				res.DialErr = err.Error()
			}
		}
	case <-runCtx.Done():
		_ = session.Signal(gossh.SIGKILL)
		_ = session.Close()
		_ = bundle.Close()
		res.Stdout = stdoutBuf.buf.String()
		res.Stderr = stderrBuf.buf.String()
		res.Truncated = stdoutBuf.truncated || stderrBuf.truncated
		res.TimedOut = true
	}

	res.DurationMs = time.Since(start).Milliseconds()
	return res
}

func (s *Server) handleV1OpenAPI(w http.ResponseWriter, r *http.Request) {
	scheme := "https"
	if r.TLS == nil && !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "http"
	}
	serverURL := fmt.Sprintf("%s://%s", scheme, r.Host)
	spec := map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":       "WebTerm Automation API",
			"version":     "1.0.0",
			"description": "Scoped, audited, readonly-first SSH inspection API for WebTerm.",
		},
		"servers": []map[string]string{{"url": serverURL}},
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"bearerAuth": map[string]any{
					"type":         "http",
					"scheme":       "bearer",
					"bearerFormat": "wt_live_<hex>",
				},
			},
			"schemas": map[string]any{
				"ErrorResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"error": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"code":    map[string]string{"type": "string"},
								"message": map[string]string{"type": "string"},
							},
						},
					},
				},
			},
		},
		"security": []map[string]any{{"bearerAuth": []string{}}},
		"paths": map[string]any{
			"/api/v1/ping": map[string]any{
				"get": map[string]any{
					"summary":     "Verify token and inspect granted scopes and host groups",
					"operationId": "ping",
					"responses":   map[string]any{"200": map[string]string{"description": "Token valid"}},
				},
			},
			"/api/v1/hosts": map[string]any{
				"get": map[string]any{
					"summary":     "List authorized hosts (no notes or credentials returned)",
					"operationId": "listHosts",
					"parameters": []map[string]any{
						{"name": "group", "in": "query", "schema": map[string]string{"type": "string"}},
						{"name": "updated_since", "in": "query", "schema": map[string]string{"type": "string", "format": "date-time"}},
						{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "default": 100, "maximum": 500}},
						{"name": "offset", "in": "query", "schema": map[string]any{"type": "integer", "default": 0}},
					},
					"responses": map[string]any{"200": map[string]string{"description": "Host list with stable UUID id and endpoint_key"}},
				},
			},
			"/api/v1/hosts/{id}/exec": map[string]any{
				"post": map[string]any{
					"summary":     "Execute allowlisted readonly diagnostic argv on an authorized host",
					"operationId": "execReadonly",
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string", "format": "uuid"}},
					},
					"requestBody": map[string]any{
						"required": true,
						"content": map[string]any{
							"application/json": map[string]any{
								"schema": map[string]any{
									"type":     "object",
									"required": []string{"argv"},
									"properties": map[string]any{
										"argv":        map[string]any{"type": "array", "items": map[string]string{"type": "string"}},
										"timeout_sec": map[string]any{"type": "integer", "default": 30, "maximum": 120},
									},
								},
							},
						},
					},
					"responses": map[string]any{
						"200": map[string]string{"description": "Structured execution result"},
						"403": map[string]string{"description": "Forbidden scope, host out of scope, or blocked command/path"},
						"429": map[string]string{"description": "Rate limited"},
						"504": map[string]string{"description": "Execution timed out"},
					},
				},
			},
		},
	}
	writeJSON(w, http.StatusOK, spec)
}
