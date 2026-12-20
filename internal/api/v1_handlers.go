package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"webterm/internal/auth"
	"webterm/internal/store"
)

const (
	v1RateLimitPerMin    = 60
	v1MaxConcurrent      = 2
	v1MaxOutputBytes     = 64 * 1024
	v1AsyncMaxTimeoutSec = 600
)

type v1ExecResult struct {
	RequestID        string   `json:"request_id"`
	HostID           string   `json:"host_id"`
	Argv             []string `json:"argv"`
	ExitCode         int      `json:"exit_code"`
	Stdout           string   `json:"stdout"`
	Stderr           string   `json:"stderr"`
	DurationMs       int64    `json:"duration_ms"`
	TimeoutSec       int      `json:"timeout_sec"`
	Truncated        bool     `json:"truncated"`
	RemoteProcess    string   `json:"remote_process"`
	AllowlistVersion string   `json:"allowlist_version"`
	TimedOut         bool     `json:"-"`
	DialErr          string   `json:"-"`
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

// rateDecision describes the outcome of a limiter check (used for 429 bodies and
// X-RateLimit-* headers).
type rateDecision struct {
	Allowed    bool
	LimitType  string // "rate" (per-minute quota) or "concurrency"
	Limit      int    // per-minute quota
	Remaining  int    // requests left in the current 60 s window
	ResetAt    time.Time
	RetryAfter int // seconds
	MaxConc    int
	InFlight   int
}

// Acquire returns (allowed, retryAfterSeconds, releaseFn). Kept for existing callers.
func (l *tokenRateLimiter) Acquire(tokenID int64) (bool, int, func()) {
	d, release := l.AcquireDetailed(tokenID)
	return d.Allowed, d.RetryAfter, release
}

// Peek reports what AcquireDetailed would decide, without consuming quota.
func (l *tokenRateLimiter) Peek(tokenID int64) rateDecision {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	d := rateDecision{Limit: l.perMin, MaxConc: l.maxConc, ResetAt: now.Add(time.Minute), Allowed: true}
	b := l.buckets[tokenID]
	if b == nil {
		d.Remaining = l.perMin
		return d
	}
	n := 0
	var oldest time.Time
	for _, ts := range b.timestamps {
		if ts.After(now.Add(-time.Minute)) {
			if n == 0 {
				oldest = ts
			}
			n++
		}
	}
	d.InFlight = b.inFlight
	d.Remaining = l.perMin - n
	if n > 0 {
		d.ResetAt = oldest.Add(time.Minute)
	}
	switch {
	case n >= l.perMin:
		d.Allowed, d.LimitType, d.Remaining = false, "rate", 0
		d.RetryAfter = max(1, int(oldest.Add(time.Minute).Sub(now).Seconds())+1)
	case b.inFlight >= l.maxConc:
		d.Allowed, d.LimitType, d.RetryAfter = false, "concurrency", 2
	}
	return d
}

// AcquireDetailed checks the sliding one-minute quota and the concurrency cap.
func (l *tokenRateLimiter) AcquireDetailed(tokenID int64) (rateDecision, func()) {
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

	d := rateDecision{Limit: l.perMin, MaxConc: l.maxConc, InFlight: b.inFlight}
	d.ResetAt = now.Add(time.Minute)
	if len(b.timestamps) > 0 {
		d.ResetAt = b.timestamps[0].Add(time.Minute)
	}

	if len(b.timestamps) >= l.perMin {
		retryAfter := int(b.timestamps[0].Add(1*time.Minute).Sub(now).Seconds()) + 1
		if retryAfter < 1 {
			retryAfter = 1
		}
		d.LimitType = "rate"
		d.RetryAfter = retryAfter
		d.Remaining = 0
		return d, nil
	}
	if b.inFlight >= l.maxConc {
		d.LimitType = "concurrency"
		d.RetryAfter = 2
		d.Remaining = l.perMin - len(b.timestamps)
		return d, nil
	}

	b.timestamps = append(b.timestamps, now)
	b.inFlight++
	d.Allowed = true
	d.Remaining = l.perMin - len(b.timestamps)
	d.InFlight = b.inFlight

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
	return d, release
}

func setRateLimitHeaders(w http.ResponseWriter, d rateDecision) {
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(d.Limit))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(max(0, d.Remaining)))
	w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(d.ResetAt.Unix(), 10))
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
	return s.requireV1TokenWithLimiter("exec", requiredScope, next)
}

// requireV1TokenWithLimiter authenticates a Bearer token, checks the scope and
// applies the given per-token limiter (metrics endpoints use a separate quota
// from exec so dashboards cannot starve inspections and vice versa).
func (s *Server) requireV1TokenWithLimiter(quotaName, requiredScope string, next func(http.ResponseWriter, *http.Request, *store.User, *store.APIToken)) http.HandlerFunc {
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

		limiter := s.tokenLimiter // resolved per request so tests can swap limiters
		if quotaName == "metrics" {
			limiter = s.metricsLimiter
		}
		dec, release := limiter.AcquireDetailed(tok.ID)
		setRateLimitHeaders(w, dec)
		if !dec.Allowed {
			summary := fmt.Sprintf("觸發 %s 配額每分鐘上限 %d 次", quotaName, dec.Limit)
			msg := fmt.Sprintf("超過每分鐘 %d 次的速率上限（%s 配額），請於 %d 秒後再試", dec.Limit, quotaName, dec.RetryAfter)
			code := ErrCodeRateLimited
			if dec.LimitType == "concurrency" {
				code = ErrCodeConcurrencyLimited
				summary = fmt.Sprintf("觸發 %s 配額同時並發上限 %d", quotaName, dec.MaxConc)
				msg = fmt.Sprintf("同時進行中的請求已達上限 %d（%s 配額），請於 %d 秒後再試", dec.MaxConc, quotaName, dec.RetryAfter)
			}
			s.store.AddAPIAuditLog(store.APIAuditLog{
				UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP,
				Method: r.Method, Endpoint: r.URL.Path, Decision: "denied", ErrorCode: code,
				ActionSummary: summary,
			})
			w.Header().Set("Retry-After", strconv.Itoa(dec.RetryAfter))
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"error": map[string]any{
					"code":    code,
					"message": msg,
					"details": map[string]any{
						"quota":           quotaName,
						"scope":           "token",
						"limit_type":      dec.LimitType,
						"limit_per_min":   dec.Limit,
						"remaining":       max(0, dec.Remaining),
						"max_concurrent":  dec.MaxConc,
						"retry_after_sec": dec.RetryAfter,
						"reset_at":        dec.ResetAt.UTC().Format(time.RFC3339),
					},
				},
			})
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
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	GroupPath   string             `json:"group_path"`
	Address     string             `json:"address"`
	Port        int                `json:"port"`
	Username    string             `json:"username"`
	Tags        []string           `json:"tags"`
	Metadata    store.HostMetadata `json:"metadata"`
	EndpointKey string             `json:"endpoint_key"`
	UpdatedAt   string             `json:"updated_at"`
}

func (s *Server) handleV1ListHosts(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	start := time.Now()
	q := r.URL.Query()
	groupFilter := strings.TrimSpace(q.Get("group"))
	tagFilter := strings.TrimSpace(q.Get("tag"))
	roleFilter := strings.TrimSpace(q.Get("role"))
	clusterFilter := strings.TrimSpace(q.Get("cluster"))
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
		if tagFilter != "" && !containsFold(h.Tags, tagFilter) {
			continue
		}
		if roleFilter != "" && !strings.EqualFold(h.Metadata.Role, roleFilter) {
			continue
		}
		if clusterFilter != "" && !strings.EqualFold(h.Metadata.Cluster, clusterFilter) {
			continue
		}
		tags := h.Tags
		if tags == nil {
			tags = []string{}
		}
		addr := strings.TrimSpace(h.Hostname)
		filtered = append(filtered, v1HostDTO{
			ID:          h.PublicID,
			Name:        h.Name,
			GroupPath:   h.GroupName,
			Address:     addr,
			Port:        h.Port,
			Username:    h.Username,
			Tags:        tags,
			Metadata:    h.Metadata,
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

	requestID := newRequestID("req_")
	w.Header().Set("X-Request-ID", requestID)
	var body struct {
		Argv       []string `json:"argv"`
		TimeoutSec int      `json:"timeout_sec"`
		Async      bool     `json:"async"`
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

	if body.Async {
		timeout := normalizeAsyncTimeout(body.TimeoutSec)
		job, existing, code := s.startAsyncExec(u, tok, host, body.Argv, timeout, clientIP)
		switch code {
		case ErrCodeJobAlreadyRunning:
			v := s.jobs.view(existing, false)
			writeJSON(w, http.StatusConflict, map[string]any{"error": map[string]any{
				"code": ErrCodeJobAlreadyRunning, "message": "同一主機已有相同指令的 job 正在執行，請查詢該 job 而非重複執行",
				"details": map[string]any{"job_id": existing.ID, "status_url": v.StatusURL},
			}})
			return
		case ErrCodeConcurrencyLimited:
			w.Header().Set("Retry-After", "10")
			writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": map[string]any{
				"code": ErrCodeConcurrencyLimited, "message": fmt.Sprintf("此金鑰同時執行中的 async job 已達上限 %d，請等現有 job 結束", maxAsyncJobsPerToken),
				"details": map[string]any{"quota": "async_jobs", "scope": "token", "limit_type": "concurrency", "max_concurrent": maxAsyncJobsPerToken, "retry_after_sec": 10},
			}})
			return
		}
		w.Header().Set("X-Request-ID", job.ID)
		s.store.AddAPIAuditLog(store.APIAuditLog{
			UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP,
			Method: r.Method, Endpoint: r.URL.Path, HostPublicID: host.PublicID, HostName: host.Name,
			ActionSummary: truncateSummary("async " + job.ID + ": " + actionSummary), Decision: "allowed",
			DurationMs: time.Since(start).Milliseconds(),
		})
		writeJSON(w, http.StatusAccepted, s.jobs.view(job, false))
		return
	}

	timeout := normalizeExecTimeout(body.TimeoutSec)
	runner := s.v1Exec
	if runner == nil {
		runner = s.defaultV1ExecRunner
	}
	res := runner(r.Context(), u.ID, host, body.Argv, timeout)
	res.RequestID = requestID
	res.AllowlistVersion = AllowlistVersion
	res.TimeoutSec = int(timeout / time.Second)
	if res.RemoteProcess == "" {
		res.RemoteProcess = RemoteExited
	}
	actionSummary = truncateSummary(requestID + ": " + actionSummary)

	exitCode := res.ExitCode
	if res.TimedOut {
		s.store.AddAPIAuditLog(store.APIAuditLog{
			UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP,
			Method: r.Method, Endpoint: r.URL.Path, HostPublicID: host.PublicID, HostName: host.Name,
			ActionSummary: actionSummary, Decision: "allowed", ErrorCode: ErrCodeTimeout,
			ExitCode: &exitCode, DurationMs: res.DurationMs,
		})
		msg := fmt.Sprintf("遠端指令執行超過 %d 秒上限，已終止遠端程序", int(timeout.Seconds()))
		if res.RemoteProcess == RemoteStillRunning {
			msg = fmt.Sprintf("遠端指令執行超過 %d 秒上限；已送出終止訊號但遠端程序仍在執行", int(timeout.Seconds()))
		} else if res.RemoteProcess == RemoteUnknown {
			msg = fmt.Sprintf("遠端指令執行超過 %d 秒上限；無法確認遠端程序是否已結束", int(timeout.Seconds()))
		}
		writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": map[string]any{
			"code": ErrCodeTimeout, "message": msg,
			"details": map[string]any{
				"request_id": requestID, "timeout_sec": int(timeout.Seconds()), "remote_process": res.RemoteProcess,
				"stdout_partial": res.Stdout, "stderr_partial": res.Stderr, "truncated": res.Truncated,
				"hint": "長時間指令請改用 {\"async\": true}，再以 GET /api/v1/jobs/{job_id} 查詢",
			},
		}})
		return
	}
	if res.DialErr != "" {
		s.store.AddAPIAuditLog(store.APIAuditLog{
			UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP,
			Method: r.Method, Endpoint: r.URL.Path, HostPublicID: host.PublicID, HostName: host.Name,
			ActionSummary: actionSummary, Decision: "allowed", ErrorCode: ErrCodeHostUnreachable,
			DurationMs: res.DurationMs,
		})
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": map[string]any{
			"code": ErrCodeHostUnreachable, "message": res.DialErr,
			"details": map[string]any{"request_id": requestID, "remote_process": res.RemoteProcess},
		}})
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
	stdout, stderr := newLiveBuffer(v1MaxOutputBytes), newLiveBuffer(v1MaxOutputBytes)
	rr := s.runRemote(ctx, userID, host, remoteRunSpec{
		Command: FormatPOSIXArgv(argv), Timeout: timeout, Stdout: stdout, Stderr: stderr,
	})
	return v1ExecResult{
		HostID: host.PublicID, Argv: argv, ExitCode: rr.ExitCode,
		Stdout: stdout.String(), Stderr: stderr.String(), DurationMs: rr.Duration.Milliseconds(),
		Truncated: stdout.Truncated() || stderr.Truncated(), RemoteProcess: rr.RemoteProcess,
		TimedOut: rr.TimedOut, DialErr: rr.DialErr,
	}
}

func normalizeAsyncTimeout(sec int) time.Duration {
	if sec <= 0 {
		sec = 300
	}
	if sec > v1AsyncMaxTimeoutSec {
		sec = v1AsyncMaxTimeoutSec
	}
	return time.Duration(sec) * time.Second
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
			"version":     "1.2.0",
			"description": openAPIDescription,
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
						"429": map[string]any{"$ref": "#/components/responses/RateLimited"},
						"504": map[string]string{"description": "Execution timed out"},
					},
				},
			},
		},
	}
	addMetricsOpenAPI(spec)
	addExecOpenAPI(spec)
	addHostsOpenAPI(spec)
	writeJSON(w, http.StatusOK, spec)
}

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}
