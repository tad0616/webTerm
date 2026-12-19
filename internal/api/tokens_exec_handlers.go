package api

import (
	"bytes"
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
	"webterm/internal/crypto"
	"webterm/internal/ssh"
	"webterm/internal/store"
)

const (
	defaultExecTimeoutSec = 30
	maxExecTimeoutSec     = 120
	maxExecOutputBytes    = 512 * 1024
	maxBatchExecHosts     = 30
	batchExecConcurrency  = 5
)

// limitedBuffer caps captured stdout/stderr so runaway commands cannot exhaust RAM.
type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	remain := l.limit - l.buf.Len()
	if remain <= 0 {
		l.truncated = true
		return origLen, nil
	}
	if len(p) > remain {
		p = p[:remain]
		l.truncated = true
	}
	_, _ = l.buf.Write(p)
	return origLen, nil
}

func (l *limitedBuffer) String() string {
	s := l.buf.String()
	if l.truncated {
		s += "\n...[輸出超過 512 KB 上限已截斷]"
	}
	return s
}

func (s *Server) handleListAPITokens(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	tokens, err := s.store.ListAPITokens(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取 API 金鑰列表失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": tokens})
}

func (s *Server) handleCreateAPIToken(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var body struct {
		Name          string   `json:"name"`
		Scope         string   `json:"scope"`          // legacy fallback
		Scopes        []string `json:"scopes"`         // ["hosts:read","exec:readonly","exec:remediate"]
		AllowedGroups []string `json:"allowed_groups"` // e.g. ["tn"]
		IPAllowlist   string   `json:"ip_allowlist"`
		ExpiresInDays int      `json:"expires_in_days"` // 0 = never
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "請輸入金鑰名稱（例如：Muse AI 巡檢）")
		return
	}
	if len(name) > 80 {
		writeError(w, http.StatusBadRequest, "金鑰名稱不可超過 80 字元")
		return
	}

	validScopes := map[string]bool{
		"hosts:read":     true,
		"exec:readonly":  true,
		"exec:remediate": true,
	}
	scopes := make([]string, 0, len(body.Scopes))
	for _, sc := range body.Scopes {
		sc = strings.TrimSpace(sc)
		if validScopes[sc] {
			scopes = append(scopes, sc)
		}
	}
	if len(scopes) == 0 {
		if body.Scope == "readonly" {
			scopes = []string{"hosts:read"}
		} else {
			scopes = []string{"hosts:read", "exec:readonly"}
		}
	}

	var expiresAt *time.Time
	if body.ExpiresInDays > 0 {
		if body.ExpiresInDays > 3650 {
			body.ExpiresInDays = 3650
		}
		t := time.Now().UTC().Add(time.Duration(body.ExpiresInDays) * 24 * time.Hour)
		expiresAt = &t
	}

	randHex, err := crypto.RandomToken(24)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "產生隨機金鑰失敗")
		return
	}
	rawToken := "wt_live_" + randHex
	prefix := rawToken[:16] + "..."
	tokenHash := auth.HashAPIToken(rawToken)

	created, err := s.store.CreateAPITokenV1(u.ID, name, prefix, tokenHash, scopes, body.AllowedGroups, body.IPAllowlist, expiresAt)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "建立 API 金鑰失敗")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"token":     created,
		"raw_token": rawToken,
	})
}

func (s *Server) handleRotateAPIToken(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "無效的金鑰 ID")
		return
	}

	randHex, err := crypto.RandomToken(24)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "產生隨機金鑰失敗")
		return
	}
	rawToken := "wt_live_" + randHex
	prefix := rawToken[:16] + "..."
	tokenHash := auth.HashAPIToken(rawToken)

	rotated, err := s.store.RotateAPIToken(u.ID, id, prefix, tokenHash)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "找不到該 API 金鑰")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "輪替 API 金鑰失敗")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"token":     rotated,
		"raw_token": rawToken,
	})
}

func (s *Server) handleListAPIAuditLogs(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 && v <= 500 {
			limit = v
		}
	}
	logs, err := s.store.ListAPIAuditLogs(u.ID, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取 API 稽核日誌失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

func (s *Server) handleDeleteAPIToken(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "無效的金鑰 ID")
		return
	}
	if err := s.store.DeleteAPIToken(u.ID, id); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "找不到該 API 金鑰")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "撤銷 API 金鑰失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type execResult struct {
	HostID     int64  `json:"host_id"`
	HostName   string `json:"host_name"`
	GroupName  string `json:"group_name"`
	Hostname   string `json:"hostname"`
	Command    string `json:"command"`
	OK         bool   `json:"ok"`
	ExitCode   int    `json:"exit_code"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Error      string `json:"error,omitempty"`
	TimedOut   bool   `json:"timed_out"`
	DurationMs int64  `json:"duration_ms"`
}

func (s *Server) runCommandOnHost(ctx context.Context, userID int64, host *store.Host, command string, timeout time.Duration) execResult {
	start := time.Now()
	res := execResult{
		HostID:    host.ID,
		HostName:  host.Name,
		GroupName: host.GroupName,
		Hostname:  host.Hostname,
		Command:   command,
		ExitCode:  -1,
	}

	params, err := s.buildHostConnectParams(userID, host)
	if err != nil {
		res.Error = err.Error()
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}

	bundle, err := ssh.Dial(params)
	if err != nil {
		res.Error = err.Error()
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}
	defer bundle.Close()

	session, err := bundle.Client.NewSession()
	if err != nil {
		res.Error = fmt.Sprintf("建立 SSH Session 失敗: %v", err)
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}
	defer session.Close()

	stdoutBuf := &limitedBuffer{limit: maxExecOutputBytes}
	stderrBuf := &limitedBuffer{limit: maxExecOutputBytes}
	session.Stdout = stdoutBuf
	session.Stderr = stderrBuf
	session.Stdin = io.NopCloser(strings.NewReader(""))

	if err := session.Start(command); err != nil {
		res.Error = fmt.Sprintf("啟動遠端指令失敗: %v", err)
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
		res.Stdout = stdoutBuf.String()
		res.Stderr = stderrBuf.String()
		if err == nil {
			res.OK = true
			res.ExitCode = 0
		} else {
			var exitErr *gossh.ExitError
			if errors.As(err, &exitErr) {
				res.ExitCode = exitErr.ExitStatus()
			} else {
				res.Error = err.Error()
			}
		}
	case <-runCtx.Done():
		_ = session.Signal(gossh.SIGKILL)
		_ = session.Close()
		_ = bundle.Close()
		res.Stdout = stdoutBuf.String()
		res.Stderr = stderrBuf.String()
		res.TimedOut = true
		res.Error = fmt.Sprintf("指令執行超過 %d 秒上限已中止", int(timeout.Seconds()))
	}

	res.DurationMs = time.Since(start).Milliseconds()
	return res
}

func normalizeExecTimeout(sec int) time.Duration {
	if sec <= 0 {
		sec = defaultExecTimeoutSec
	}
	if sec > maxExecTimeoutSec {
		sec = maxExecTimeoutSec
	}
	return time.Duration(sec) * time.Second
}

func (s *Server) handleExecHostCommand(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "無效的主機 ID")
		return
	}

	var body struct {
		Command        string `json:"command"`
		TimeoutSeconds int    `json:"timeout_seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	cmd := strings.TrimSpace(body.Command)
	if cmd == "" {
		writeError(w, http.StatusBadRequest, "請輸入要執行的指令 (command)")
		return
	}

	host, err := s.store.GetHost(u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "找不到該主機")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取主機失敗")
		return
	}

	res := s.runCommandOnHost(r.Context(), u.ID, host, cmd, normalizeExecTimeout(body.TimeoutSeconds))
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleExecBatchCommand(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var body struct {
		HostIDs        []int64 `json:"host_ids"`
		GroupName      string  `json:"group_name"`
		Command        string  `json:"command"`
		TimeoutSeconds int     `json:"timeout_seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	cmd := strings.TrimSpace(body.Command)
	if cmd == "" {
		writeError(w, http.StatusBadRequest, "請輸入要執行的指令 (command)")
		return
	}

	allHosts, err := s.store.ListHosts(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取主機清單失敗")
		return
	}

	var targets []*store.Host
	if len(body.HostIDs) > 0 {
		idSet := make(map[int64]bool, len(body.HostIDs))
		for _, id := range body.HostIDs {
			idSet[id] = true
		}
		for i := range allHosts {
			if idSet[allHosts[i].ID] {
				h := allHosts[i]
				targets = append(targets, &h)
			}
		}
	} else if g := strings.TrimSpace(body.GroupName); g != "" {
		for i := range allHosts {
			if allHosts[i].GroupName == g {
				h := allHosts[i]
				targets = append(targets, &h)
			}
		}
	} else {
		writeError(w, http.StatusBadRequest, "請指定 host_ids 或 group_name")
		return
	}

	if len(targets) == 0 {
		writeError(w, http.StatusNotFound, "找不到符合條件的主機")
		return
	}
	if len(targets) > maxBatchExecHosts {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("單次批次執行上限為 %d 台主機（本次符合 %d 台），請分批執行", maxBatchExecHosts, len(targets)))
		return
	}

	timeout := normalizeExecTimeout(body.TimeoutSeconds)
	results := make([]execResult, len(targets))
	sem := make(chan struct{}, batchExecConcurrency)
	var wg sync.WaitGroup

	for idx, target := range targets {
		wg.Add(1)
		go func(i int, h *store.Host) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = s.runCommandOnHost(r.Context(), u.ID, h, cmd, timeout)
		}(idx, target)
	}
	wg.Wait()

	succeeded := 0
	for _, res := range results {
		if res.OK {
			succeeded++
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"total":     len(results),
		"succeeded": succeeded,
		"failed":    len(results) - succeeded,
		"results":   results,
	})
}
