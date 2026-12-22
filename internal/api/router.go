package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"webterm/internal/auth"
	"webterm/internal/config"
	"webterm/internal/crypto"
	"webterm/internal/metrics"
	"webterm/internal/sftp"
	"webterm/internal/ssh"
	"webterm/internal/store"
)

type Server struct {
	cfg          *config.Config
	store        *store.Store
	auth         *auth.Manager
	sftp         *sftp.Manager
	upgrader     websocket.Upgrader
	tokenLimiter *tokenRateLimiter
	v1Exec       v1ExecRunner
	jobs         *jobManager
	remoteRun    func(context.Context, int64, *store.Host, remoteRunSpec) remoteRunResult // test hook
	remediation  *remediationManager

	updates *updateChecker

	// Metrics (第二期：即時監測)
	metrics        *metrics.Collector
	metricsLimiter *tokenRateLimiter
}

func NewServer(cfg *config.Config, st *store.Store, authMgr *auth.Manager, sftpMgr *sftp.Manager) *Server {
	s := &Server{
		updates:        newUpdateChecker(cfg.UpdateCheck, cfg.UpdateRepo, cfg.UpdateBranch).withAPIBase(cfg.UpdateAPIBase),
		cfg:            cfg,
		store:          st,
		auth:           authMgr,
		sftp:           sftpMgr,
		tokenLimiter:   newTokenRateLimiter(v1RateLimitPerMin, v1MaxConcurrent),
		metricsLimiter: newTokenRateLimiter(v1MetricsRateLimitPerMin, v1MetricsMaxConcurrent),
		jobs:           newJobManager(),
		remediation:    newRemediationManager(),
	}
	s.metrics = metrics.New(st, metrics.NewSSHRunner(s.buildHostConnectParams))
	s.initRemediation()
	s.upgrader = websocket.Upgrader{
		ReadBufferSize:  8192,
		WriteBufferSize: 8192,
		CheckOrigin:     s.checkWSOrigin,
	}
	return s
}

func (s *Server) checkWSOrigin(r *http.Request) bool {
	if s.cfg.DevMode {
		return true
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/health", s.handleHealth)

	// Auth & Security
	mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)

	// Update check (notify only; WEBTERM_UPDATE_CHECK=false turns it off)
	mux.HandleFunc("GET /api/system/update", s.auth.RequireAuth(s.handleUpdateStatus))
	mux.HandleFunc("POST /api/system/update/check", s.auth.RequireAuth(s.handleUpdateCheckNow))
	mux.HandleFunc("POST /api/auth/setup", s.handleSetup)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	mux.HandleFunc("POST /api/auth/change-password", s.auth.RequireAuth(s.handleChangePassword))
	mux.HandleFunc("POST /api/auth/totp/setup", s.auth.RequireAuth(s.handleTOTPSetup))
	mux.HandleFunc("POST /api/auth/totp/enable", s.auth.RequireAuth(s.handleTOTPEnable))
	mux.HandleFunc("POST /api/auth/totp/disable", s.auth.RequireAuth(s.handleTOTPDisable))
	mux.HandleFunc("GET /api/auth/logs", s.auth.RequireAuth(s.handleListLoginLogs))
	mux.HandleFunc("GET /api/auth/tokens", s.auth.RequireAuth(s.handleListAPITokens))
	mux.HandleFunc("POST /api/auth/tokens", s.auth.RequireAuth(s.handleCreateAPIToken))
	mux.HandleFunc("POST /api/auth/tokens/{id}/rotate", s.auth.RequireAuth(s.handleRotateAPIToken))
	mux.HandleFunc("DELETE /api/auth/tokens/{id}", s.auth.RequireAuth(s.handleDeleteAPIToken))
	mux.HandleFunc("GET /api/auth/audit-logs", s.auth.RequireAuth(s.handleListAPIAuditLogs))
	// WebTerm-managed SSH login keys (session only; private key never exported)
	mux.HandleFunc("GET /api/ssh-keys", s.auth.RequireAuth(s.handleListSSHKeys))
	mux.HandleFunc("POST /api/ssh-keys", s.auth.RequireAuth(s.handleCreateSSHKey))
	mux.HandleFunc("POST /api/ssh-keys/{id}/promote", s.auth.RequireAuth(s.handlePromoteSSHKey))
	mux.HandleFunc("POST /api/ssh-keys/{id}/retire", s.auth.RequireAuth(s.handleRetireSSHKey))
	mux.HandleFunc("POST /api/hosts/{id}/ssh-key/install", s.auth.RequireAuth(s.handleInstallSSHKey))
	mux.HandleFunc("POST /api/hosts/{id}/ssh-key/test", s.auth.RequireAuth(s.handleTestSSHKey))
	mux.HandleFunc("PUT /api/hosts/{id}/ssh-key/mode", s.auth.RequireAuth(s.handleSetSSHKeyMode))
	mux.HandleFunc("POST /api/hosts/{id}/ssh-key/remove-old", s.auth.RequireAuth(s.handleRemoveOldSSHKeys))
	mux.HandleFunc("GET /api/preferences", s.auth.RequireAuth(s.handleGetPreferences))

	// Automation API v1 (Scoped Bearer Token + Allowlist + Audit + Rate Limit)
	mux.HandleFunc("GET /api/v1/openapi.json", s.handleV1OpenAPI)
	mux.HandleFunc("GET /api/v1/ping", s.requireV1Token("", s.handleV1Ping))
	mux.HandleFunc("GET /api/v1/hosts", s.requireV1Token("hosts:read", s.handleV1ListHosts))
	mux.HandleFunc("POST /api/v1/hosts/{id}/exec", s.requireV1Token("exec:readonly", s.handleV1ExecHost))
	mux.HandleFunc("GET /api/v1/exec/allowlist", s.requireV1Token("exec:readonly", s.handleV1ExecAllowlist))
	mux.HandleFunc("GET /api/v1/jobs", s.requireV1Token("exec:readonly", s.handleV1ListJobs))
	mux.HandleFunc("GET /api/v1/jobs/{id}", s.requireV1Token("exec:readonly|exec:remediate", s.handleV1GetAnyJob))
	mux.HandleFunc("GET /api/v1/jobs/{id}/output", s.requireV1Token("exec:readonly", s.handleV1JobOutput))
	mux.HandleFunc("POST /api/v1/jobs/{id}/cancel", s.requireV1Token("exec:readonly", s.handleV1CancelJob))
	mux.HandleFunc("GET /api/v1/actions", s.requireV1Token("exec:remediate", s.handleV1ListActions))
	mux.HandleFunc("POST /api/v1/hosts/{id}/actions", s.requireV1Token("exec:remediate", s.handleV1HostAction))
	mux.HandleFunc("GET /api/v1/hosts/{id}/jobs", s.requireV1Token("exec:remediate|exec:readonly", s.handleV1HostJobs))

	// Remediation admin (browser session only): kill switch, maintenance windows, audit view.
	mux.HandleFunc("GET /api/remediation/settings", s.auth.RequireAuth(s.handleGetRemediationSettings))
	mux.HandleFunc("PUT /api/remediation/settings", s.auth.RequireAuth(s.handleSaveRemediationSettings))
	mux.HandleFunc("GET /api/remediation/jobs", s.auth.RequireAuth(s.handleListRemediationJobs))

	// Metrics API (第二期：即時監測) — read-only, served from WebTerm's own DB/cache,
	// separate rate-limit quota from exec.
	mux.HandleFunc("GET /api/v1/metrics", s.requireMetricsToken(s.handleV1MetricsList))
	mux.HandleFunc("GET /api/v1/metrics/health", s.requireMetricsToken(s.handleV1MetricsHealth))
	mux.HandleFunc("GET /api/v1/hosts/{id}/metrics", s.requireMetricsToken(s.handleV1HostMetrics))
	mux.HandleFunc("GET /api/v1/hosts/{id}/metrics/history", s.requireMetricsToken(s.handleV1HostMetricsHistory))
	mux.HandleFunc("GET /api/v1/alerts", s.requireMetricsToken(s.handleV1Alerts))

	// Metrics admin (browser session only)
	mux.HandleFunc("GET /api/metrics/settings", s.auth.RequireAuth(s.handleGetMetricsSettings))
	mux.HandleFunc("PUT /api/metrics/settings", s.auth.RequireAuth(s.handleSaveMetricsSettings))
	mux.HandleFunc("GET /api/metrics/status", s.auth.RequireAuth(s.handleMetricsStatus))

	// Optional mobile dashboard (WEBTERM_DASHBOARD=true); routes absent otherwise.
	if s.cfg.DashboardEnabled {
		s.registerDashboardRoutes(mux)
	}
	mux.HandleFunc("PATCH /api/auth/tokens/{id}", s.auth.RequireAuth(s.handleUpdateAPITokenScopes))
	mux.HandleFunc("PUT /api/preferences", s.auth.RequireAuth(s.handleSavePreferences))

	// Hosts CRUD & Import / Export & Automated Exec
	mux.HandleFunc("GET /api/hosts", s.auth.RequireAuthOrToken("readonly", s.handleListHosts))
	mux.HandleFunc("POST /api/hosts", s.auth.RequireAuth(s.handleCreateHost))
	mux.HandleFunc("POST /api/hosts/test", s.auth.RequireAuth(s.handleTestHostSSH))
	// Legacy exec routes run arbitrary commands with no argv policy or group scope,
	// so they accept only a logged-in browser session. API tokens must use
	// /api/v1/hosts/{id}/exec, which enforces ValidateReadonlyArgv and AllowsGroup.
	mux.HandleFunc("POST /api/hosts/exec-batch", s.auth.RequireAuth(s.handleExecBatchCommand))
	mux.HandleFunc("POST /api/hosts/{id}/exec", s.auth.RequireAuth(s.handleExecHostCommand))
	mux.HandleFunc("POST /api/hosts/groups/rename", s.auth.RequireAuth(s.handleRenameHostGroup))
	mux.HandleFunc("POST /api/hosts/export", s.auth.RequireAuth(s.handleExportHosts))
	mux.HandleFunc("POST /api/hosts/import/webterm", s.auth.RequireAuth(s.handleImportWebTermBackup))
	mux.HandleFunc("POST /api/hosts/import/windterm", s.auth.RequireAuth(s.handleImportWindTerm))
	mux.HandleFunc("POST /api/hosts/import/filezilla", s.auth.RequireAuth(s.handleImportFileZilla))
	mux.HandleFunc("PUT /api/hosts/{id}", s.auth.RequireAuth(s.handleUpdateHost))
	mux.HandleFunc("PATCH /api/hosts/{id}/metadata", s.auth.RequireAuth(s.handleUpdateHostMetadata))
	mux.HandleFunc("DELETE /api/hosts/{id}", s.auth.RequireAuth(s.handleDeleteHost))

	// Snippets (Quick Command Library)
	mux.HandleFunc("GET /api/snippets", s.auth.RequireAuth(s.handleListSnippets))
	mux.HandleFunc("POST /api/snippets", s.auth.RequireAuth(s.handleCreateSnippet))
	mux.HandleFunc("PUT /api/snippets/{id}", s.auth.RequireAuth(s.handleUpdateSnippet))
	mux.HandleFunc("DELETE /api/snippets/{id}", s.auth.RequireAuth(s.handleDeleteSnippet))

	// Internal Web Proxy Bookmarks (e.g. aaPanel)
	mux.HandleFunc("GET /api/bookmarks", s.auth.RequireAuth(s.handleListBookmarks))
	mux.HandleFunc("POST /api/bookmarks", s.auth.RequireAuth(s.handleCreateBookmark))
	mux.HandleFunc("PUT /api/bookmarks/{id}", s.auth.RequireAuth(s.handleUpdateBookmark))
	mux.HandleFunc("DELETE /api/bookmarks/{id}", s.auth.RequireAuth(s.handleDeleteBookmark))
	mux.HandleFunc("GET /webproxy/launch/{id}", s.auth.RequireAuth(s.handleWebProxyLaunch))
	mux.HandleFunc("/webproxy/{id}/{rest...}", s.auth.RequireAuth(s.handleWebProxyPath))
	mux.HandleFunc("/webproxy/{id}", s.auth.RequireAuth(s.handleWebProxyPath))

	// SSH WebSocket
	mux.HandleFunc("GET /ws/ssh/quick", s.auth.RequireAuth(s.handleWSQuickSSH))
	mux.HandleFunc("GET /ws/ssh/{id}", s.auth.RequireAuth(s.handleWSHostSSH))

	// SFTP File Manager (V2)
	mux.HandleFunc("GET /api/sftp/{id}/list", s.auth.RequireAuth(s.handleSFTPList))
	mux.HandleFunc("GET /api/sftp/{id}/walk", s.auth.RequireAuth(s.handleSFTPWalk))
	mux.HandleFunc("GET /api/sftp/{id}/read", s.auth.RequireAuth(s.handleSFTPReadText))
	mux.HandleFunc("POST /api/sftp/{id}/write", s.auth.RequireAuth(s.handleSFTPWriteText))
	mux.HandleFunc("GET /api/sftp/{id}/download", s.auth.RequireAuth(s.handleSFTPDownload))
	mux.HandleFunc("POST /api/sftp/{id}/upload", s.auth.RequireAuth(s.handleSFTPUpload))
	mux.HandleFunc("POST /api/sftp/{id}/mkdir", s.auth.RequireAuth(s.handleSFTPMkdir))
	mux.HandleFunc("POST /api/sftp/{id}/rename", s.auth.RequireAuth(s.handleSFTPRename))
	mux.HandleFunc("POST /api/sftp/{id}/delete", s.auth.RequireAuth(s.handleSFTPDelete))
	mux.HandleFunc("POST /api/sftp/{id}/chmod", s.auth.RequireAuth(s.handleSFTPChmod))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20) // 1 MB limit
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	count, err := s.store.CountUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "無法檢查系統狀態")
		return
	}
	u := s.auth.AuthenticateRequest(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"initialized":   count > 0,
		"authenticated": u != nil,
		"user":          u,
		"features":      map[string]bool{"dashboard": s.cfg.DashboardEnabled},
	})
}

type authPayload struct {
	Username string `json:"username"`
	Password string `json:"password"`
	TOTPCode string `json:"totp_code,omitempty"`
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	count, err := s.store.CountUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "系統檢查失敗")
		return
	}
	if count > 0 {
		writeError(w, http.StatusForbidden, "管理員帳號已建立，請直接登入")
		return
	}

	var p authPayload
	if err := decodeJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	p.Username = strings.TrimSpace(p.Username)
	if len(p.Username) < 3 || len(p.Username) > 40 {
		writeError(w, http.StatusBadRequest, "帳號長度需為 3 至 40 字元")
		return
	}
	if len(p.Password) < 8 {
		writeError(w, http.StatusBadRequest, "密碼長度至少需要 8 個字元")
		return
	}

	hash, err := crypto.HashPassword(p.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "密碼處理失敗")
		return
	}
	user, err := s.store.CreateUser(p.Username, hash)
	if err != nil {
		writeError(w, http.StatusConflict, "建立帳號失敗")
		return
	}
	if err := s.auth.IssueSession(w, r, user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "建立登入狀態失敗")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": user})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	ua := r.UserAgent()
	if limited, retryAfter := s.auth.IsRateLimited(r); limited {
		s.store.AddLoginLog("", ip, ua, false, "登入失敗過多暫時鎖定")
		writeError(w, http.StatusTooManyRequests, fmt.Sprintf("登入失敗次數過多，請在 %d 秒後再試", int(retryAfter.Seconds())+1))
		return
	}

	var p authPayload
	if err := decodeJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	p.Username = strings.TrimSpace(p.Username)
	user, err := s.store.GetUserByUsername(p.Username)
	if err != nil || !crypto.CheckPassword(user.PasswordHash, p.Password) {
		s.auth.RecordLoginFailure(r)
		s.store.AddLoginLog(p.Username, ip, ua, false, "帳號或密碼錯誤")
		writeError(w, http.StatusUnauthorized, "帳號或密碼錯誤")
		return
	}

	if user.TOTPEnabled {
		if strings.TrimSpace(p.TOTPCode) == "" {
			writeJSON(w, http.StatusOK, map[string]any{"require_totp": true})
			return
		}
		secret, decErr := crypto.DecryptString(s.cfg.MasterKey, user.TOTPSecretEnc)
		if decErr != nil || !crypto.VerifyTOTP(secret, p.TOTPCode, time.Now()) {
			s.auth.RecordLoginFailure(r)
			s.store.AddLoginLog(p.Username, ip, ua, false, "2FA 驗證碼錯誤")
			writeError(w, http.StatusUnauthorized, "2FA 驗證碼不正確或已過期")
			return
		}
	}

	s.auth.RecordLoginSuccess(r)
	if err := s.auth.IssueSession(w, r, user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "建立登入狀態失敗")
		return
	}
	s.store.AddLoginLog(user.Username, ip, ua, true, "登入成功")
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.auth.ClearSession(w, r)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type hostPayload struct {
	Name            string `json:"name"`
	GroupName       string `json:"group_name"`
	Hostname        string `json:"hostname"`
	Port            int    `json:"port"`
	Username        string `json:"username"`
	AuthType        string `json:"auth_type"` // "password" or "key"
	Password        string `json:"password"`
	PrivateKey      string `json:"private_key"`
	Passphrase      string `json:"passphrase"`
	ClearPassword   bool   `json:"clear_password"`
	ClearPrivateKey bool   `json:"clear_private_key"`
	ClearPassphrase bool   `json:"clear_passphrase"`
	LocalDir        string `json:"local_dir"`
	RemoteDir       string `json:"remote_dir"`
	JumpHostID      int64  `json:"jump_host_id"`
	Notes           string `json:"notes"`
	// Optional; nil = keep existing (update) / empty (create).
	Tags     *[]string           `json:"tags,omitempty"`
	Metadata *store.HostMetadata `json:"metadata,omitempty"`
}

// applyHostMetaPayload validates tags/metadata from a payload (if present).
func applyHostMetaPayload(p *hostPayload, existing *store.Host) (bool, []string, store.HostMetadata, error) {
	if p.Tags == nil && p.Metadata == nil {
		return false, nil, store.HostMetadata{}, nil
	}
	tags := []string{}
	meta := store.HostMetadata{}
	if existing != nil {
		tags, meta = existing.Tags, existing.Metadata
	}
	if p.Tags != nil {
		tags = *p.Tags
	}
	if p.Metadata != nil {
		meta = *p.Metadata
	}
	t, m, err := store.NormalizeHostMeta(tags, meta)
	return true, t, m, err
}

func validateHostPayload(p *hostPayload) error {
	p.Name = strings.TrimSpace(p.Name)
	p.GroupName = strings.TrimSpace(p.GroupName)
	p.Hostname = strings.TrimSpace(p.Hostname)
	p.Username = strings.TrimSpace(p.Username)
	if p.Name == "" {
		return errors.New("請輸入主機名稱")
	}
	if p.Hostname == "" {
		return errors.New("請輸入主機位址 (IP 或網域)")
	}
	if p.Username == "" {
		return errors.New("請輸入 SSH 使用者帳號")
	}
	if p.GroupName == "" {
		p.GroupName = "預設分組"
	}
	if p.Port <= 0 || p.Port > 65535 {
		p.Port = 22
	}
	if p.AuthType != "key" {
		p.AuthType = "password"
	}
	return nil
}

func (s *Server) handleListHosts(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	hosts, err := s.store.ListHosts(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取主機清單失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"hosts": hosts})
}

func (s *Server) handleCreateHost(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var p hostPayload
	if err := decodeJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	if err := validateHostPayload(&p); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	pwdEnc, err := crypto.EncryptString(s.cfg.MasterKey, p.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "密碼加密失敗")
		return
	}
	keyEnc, err := crypto.EncryptString(s.cfg.MasterKey, p.PrivateKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "私鑰加密失敗")
		return
	}
	passEnc, err := crypto.EncryptString(s.cfg.MasterKey, p.Passphrase)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "私鑰密碼加密失敗")
		return
	}

	hasMeta, metaTags, metaVal, metaErr := applyHostMetaPayload(&p, nil)
	if metaErr != nil {
		writeError(w, http.StatusBadRequest, metaErr.Error())
		return
	}

	created, err := s.store.CreateHost(&store.Host{
		UserID:        u.ID,
		Name:          p.Name,
		GroupName:     p.GroupName,
		Hostname:      p.Hostname,
		Port:          p.Port,
		Username:      p.Username,
		AuthType:      p.AuthType,
		PasswordEnc:   pwdEnc,
		PrivateKeyEnc: keyEnc,
		PassphraseEnc: passEnc,
		LocalDir:      strings.TrimSpace(p.LocalDir),
		RemoteDir:     strings.TrimSpace(p.RemoteDir),
		JumpHostID:    p.JumpHostID,
		Notes:         p.Notes,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "新增主機失敗")
		return
	}
	if hasMeta {
		if withMeta, err := s.store.UpdateHostMetadata(u.ID, created.ID, metaTags, metaVal); err == nil {
			created = withMeta
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"host": created})
}

func (s *Server) handleUpdateHost(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "無效的主機 ID")
		return
	}

	existing, err := s.store.GetHost(u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "找不到該主機")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取主機失敗")
		return
	}

	var p hostPayload
	if err := decodeJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	if err := validateHostPayload(&p); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	pwdEnc := existing.PasswordEnc
	if p.ClearPassword {
		pwdEnc = ""
	} else if p.Password != "" {
		pwdEnc, err = crypto.EncryptString(s.cfg.MasterKey, p.Password)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "密碼加密失敗")
			return
		}
	}

	keyEnc := existing.PrivateKeyEnc
	if p.ClearPrivateKey {
		keyEnc = ""
	} else if p.PrivateKey != "" {
		keyEnc, err = crypto.EncryptString(s.cfg.MasterKey, p.PrivateKey)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "私鑰加密失敗")
			return
		}
	}

	passEnc := existing.PassphraseEnc
	if p.ClearPassphrase {
		passEnc = ""
	} else if p.Passphrase != "" {
		passEnc, err = crypto.EncryptString(s.cfg.MasterKey, p.Passphrase)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "私鑰密碼加密失敗")
			return
		}
	}

	if p.JumpHostID == id {
		writeError(w, http.StatusBadRequest, "主機不可將自己設為跳板機")
		return
	}
	hasMeta, metaTags, metaVal, metaErr := applyHostMetaPayload(&p, existing)
	if metaErr != nil {
		writeError(w, http.StatusBadRequest, metaErr.Error())
		return
	}

	updated, err := s.store.UpdateHost(&store.Host{
		ID:            id,
		UserID:        u.ID,
		Name:          p.Name,
		GroupName:     p.GroupName,
		Hostname:      p.Hostname,
		Port:          p.Port,
		Username:      p.Username,
		AuthType:      p.AuthType,
		PasswordEnc:   pwdEnc,
		PrivateKeyEnc: keyEnc,
		PassphraseEnc: passEnc,
		LocalDir:      strings.TrimSpace(p.LocalDir),
		RemoteDir:     strings.TrimSpace(p.RemoteDir),
		JumpHostID:    p.JumpHostID,
		Notes:         p.Notes,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "更新主機失敗")
		return
	}
	if !strings.EqualFold(existing.Hostname, updated.Hostname) || existing.Port != updated.Port || existing.Username != updated.Username {
		if err := s.store.ResetHostKeyState(u.ID, id); err == nil {
			if h, err := s.store.GetHost(u.ID, id); err == nil {
				updated = h
			}
		}
	}
	if hasMeta {
		if withMeta, err := s.store.UpdateHostMetadata(u.ID, id, metaTags, metaVal); err == nil {
			updated = withMeta
		}
	}
	s.sftp.Invalidate(u.ID, id)
	writeJSON(w, http.StatusOK, map[string]any{"host": updated})
}

func (s *Server) handleDeleteHost(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "無效的主機 ID")
		return
	}
	err = s.store.DeleteHost(u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "找不到該主機")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "刪除主機失敗")
		return
	}
	s.sftp.Invalidate(u.ID, id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRenameHostGroup(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var body struct {
		OldGroup string `json:"old_group"`
		NewGroup string `json:"new_group"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	oldG := strings.TrimSpace(body.OldGroup)
	newG := strings.TrimSpace(body.NewGroup)
	if oldG == "" || newG == "" {
		writeError(w, http.StatusBadRequest, "請輸入有效的分組名稱")
		return
	}
	updated, err := s.store.RenameHostGroup(u.ID, oldG, newG)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "重新命名分組失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "updated": updated})
}

func (s *Server) buildJumpChain(userID, firstJumpID, excludeHostID int64) ([]ssh.ConnectParams, error) {
	if firstJumpID <= 0 {
		return nil, nil
	}
	visited := map[int64]bool{}
	if excludeHostID > 0 {
		visited[excludeHostID] = true
	}

	// Collect from innermost jump to outermost, then reverse.
	rev := make([]ssh.ConnectParams, 0, 2)
	curID := firstJumpID
	for curID > 0 {
		if len(rev) >= 5 {
			return nil, errors.New("跳板機層數超過上限（最多 5 層）")
		}
		if visited[curID] {
			return nil, errors.New("偵測到跳板機循環設定，請檢查跳板機鏈結")
		}
		visited[curID] = true

		jh, err := s.store.GetHost(userID, curID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("找不到指定的跳板機 (ID=%d)", curID)
		}
		if err != nil {
			return nil, errors.New("讀取跳板機設定失敗")
		}
		pwd, err := crypto.DecryptString(s.cfg.MasterKey, jh.PasswordEnc)
		if err != nil {
			return nil, fmt.Errorf("解密跳板機「%s」密碼失敗", jh.Name)
		}
		key, err := crypto.DecryptString(s.cfg.MasterKey, jh.PrivateKeyEnc)
		if err != nil {
			return nil, fmt.Errorf("解密跳板機「%s」私鑰失敗", jh.Name)
		}
		pass, err := crypto.DecryptString(s.cfg.MasterKey, jh.PassphraseEnc)
		if err != nil {
			return nil, fmt.Errorf("解密跳板機「%s」私鑰密碼失敗", jh.Name)
		}

		jp := ssh.ConnectParams{
			Hostname:   jh.Hostname,
			Port:       jh.Port,
			Username:   jh.Username,
			AuthType:   jh.AuthType,
			Password:   pwd,
			PrivateKey: key,
			Passphrase: pass,
		}
		s.applyManagedKey(userID, jh, &jp)
		rev = append(rev, jp)
		curID = jh.JumpHostID
	}

	// Reverse so index 0 is outermost jump host.
	chain := make([]ssh.ConnectParams, len(rev))
	for i := range rev {
		chain[i] = rev[len(rev)-1-i]
	}
	return chain, nil
}

func (s *Server) buildHostConnectParams(userID int64, host *store.Host) (ssh.ConnectParams, error) {
	password, err := crypto.DecryptString(s.cfg.MasterKey, host.PasswordEnc)
	if err != nil {
		return ssh.ConnectParams{}, errors.New("解密密碼失敗")
	}
	privateKey, err := crypto.DecryptString(s.cfg.MasterKey, host.PrivateKeyEnc)
	if err != nil {
		return ssh.ConnectParams{}, errors.New("解密私鑰失敗")
	}
	passphrase, err := crypto.DecryptString(s.cfg.MasterKey, host.PassphraseEnc)
	if err != nil {
		return ssh.ConnectParams{}, errors.New("解密私鑰密碼失敗")
	}
	jumpChain, err := s.buildJumpChain(userID, host.JumpHostID, host.ID)
	if err != nil {
		return ssh.ConnectParams{}, err
	}
	params := ssh.ConnectParams{
		Hostname:   host.Hostname,
		Port:       host.Port,
		Username:   host.Username,
		AuthType:   host.AuthType,
		Password:   password,
		PrivateKey: privateKey,
		Passphrase: passphrase,
		JumpChain:  jumpChain,
	}
	// WebTerm-managed key login (key_preferred / key_only) + auth recording.
	// Applies to terminal, SFTP, metrics collector, readonly exec and actions.
	s.applyManagedKey(userID, host, &params)
	return params, nil
}

func (s *Server) handleTestHostSSH(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var body struct {
		HostID     int64  `json:"host_id"`
		JumpHostID int64  `json:"jump_host_id"`
		Hostname   string `json:"hostname"`
		Port       int    `json:"port"`
		Username   string `json:"username"`
		AuthType   string `json:"auth_type"`
		Password   string `json:"password"`
		PrivateKey string `json:"private_key"`
		Passphrase string `json:"passphrase"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}

	pwd := body.Password
	privKey := body.PrivateKey
	passphrase := body.Passphrase

	// If editing an existing host and credentials were left blank, use saved encrypted credentials.
	if body.HostID > 0 {
		existing, err := s.store.GetHost(u.ID, body.HostID)
		if err == nil {
			if pwd == "" {
				pwd, _ = crypto.DecryptString(s.cfg.MasterKey, existing.PasswordEnc)
			}
			if privKey == "" {
				privKey, _ = crypto.DecryptString(s.cfg.MasterKey, existing.PrivateKeyEnc)
			}
			if passphrase == "" {
				passphrase, _ = crypto.DecryptString(s.cfg.MasterKey, existing.PassphraseEnc)
			}
		}
	}

	jumpChain, err := s.buildJumpChain(u.ID, body.JumpHostID, body.HostID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      false,
			"message": err.Error(),
		})
		return
	}

	testParams := ssh.ConnectParams{
		Hostname:   body.Hostname,
		Port:       body.Port,
		Username:   body.Username,
		AuthType:   body.AuthType,
		Password:   pwd,
		PrivateKey: privKey,
		Passphrase: passphrase,
		Timeout:    8 * time.Second,
		JumpChain:  jumpChain,
	}
	authMethod := ""
	if body.HostID > 0 {
		if existing, err := s.store.GetHost(u.ID, body.HostID); err == nil {
			s.applyManagedKey(u.ID, existing, &testParams)
			rec := testParams.OnAuth
			testParams.OnAuth = func(o ssh.AuthOutcome) {
				if o.Err == nil {
					authMethod = describeAuth(o)
				}
				rec(o)
			}
		}
	}
	start := time.Now()
	bundle, err := ssh.Dial(testParams)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      false,
			"message": err.Error(),
		})
		return
	}
	_ = bundle.Close()
	msg := fmt.Sprintf("SSH 連線成功（%d ms）", time.Since(start).Milliseconds())
	if len(jumpChain) > 0 {
		msg = fmt.Sprintf("經由 %d 層跳板機 SSH 連線成功（%d ms）", len(jumpChain), time.Since(start).Milliseconds())
	}
	if authMethod != "" {
		msg += "，登入方式：" + authMethod
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_method": authMethod,
		"ok":          true,
		"latency_ms":  time.Since(start).Milliseconds(),
		"message":     msg,
	})
}

func parseDims(r *http.Request) (int, int) {
	cols, _ := strconv.Atoi(r.URL.Query().Get("cols"))
	rows, _ := strconv.Atoi(r.URL.Query().Get("rows"))
	if cols <= 0 || cols > 500 {
		cols = 100
	}
	if rows <= 0 || rows > 200 {
		rows = 30
	}
	return cols, rows
}

func (s *Server) handleWSHostSSH(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "無效的主機 ID")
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

	params, err := s.buildHostConnectParams(u.ID, host)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	wsConn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	cols, rows := parseDims(r)
	ssh.ServeTerminal(wsConn, params, cols, rows)
}

type quickConnectMsg struct {
	Type       string `json:"type"`
	Hostname   string `json:"hostname"`
	Port       int    `json:"port"`
	Username   string `json:"username"`
	AuthType   string `json:"auth_type"`
	Password   string `json:"password"`
	PrivateKey string `json:"private_key"`
	Passphrase string `json:"passphrase"`
	Cols       int    `json:"cols"`
	Rows       int    `json:"rows"`
}

func (s *Server) handleWSQuickSSH(w http.ResponseWriter, r *http.Request) {
	wsConn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	// Wait for the initial connect payload over WSS so credentials never appear in URLs.
	_ = wsConn.SetReadDeadline(time.Now().Add(15 * time.Second))
	_, payload, err := wsConn.ReadMessage()
	if err != nil {
		_ = wsConn.Close()
		return
	}
	_ = wsConn.SetReadDeadline(time.Time{})

	var msg quickConnectMsg
	if err := json.Unmarshal(payload, &msg); err != nil || msg.Type != "connect" {
		_ = wsConn.WriteJSON(map[string]string{"type": "error", "message": "缺少快速連線參數"})
		_ = wsConn.Close()
		return
	}

	ssh.ServeTerminal(wsConn, ssh.ConnectParams{
		Hostname:   msg.Hostname,
		Port:       msg.Port,
		Username:   msg.Username,
		AuthType:   msg.AuthType,
		Password:   msg.Password,
		PrivateKey: msg.PrivateKey,
		Passphrase: msg.Passphrase,
	}, msg.Cols, msg.Rows)
}

// handleUpdateHostMetadata updates only tags / metadata (browser session).
func (s *Server) handleUpdateHostMetadata(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "無效的主機 ID")
		return
	}
	existing, err := s.store.GetHost(u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "找不到該主機")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取主機失敗")
		return
	}
	var p hostPayload
	if err := decodeJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤，請傳入 {\"tags\": [...], \"metadata\": {...}}")
		return
	}
	_, tags, meta, err := applyHostMetaPayload(&p, existing)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.store.UpdateHostMetadata(u.ID, id, tags, meta)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "更新主機中繼資料失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"host": updated})
}
