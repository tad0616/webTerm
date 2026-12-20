package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"webterm/internal/auth"
	"webterm/internal/config"
	"webterm/internal/sftp"
	"webterm/internal/store"
)

func setupTestServer(t *testing.T) (*Server, *http.ServeMux, *store.User, *store.Host, *store.Host) {
	t.Helper()
	t.Setenv("WEBTERM_METRICS_EXCLUDE", "192.0.2.199,192.0.2.51,192.0.2.53")
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := &config.Config{
		Addr:      "127.0.0.1:0",
		DataDir:   dir,
		DBPath:    filepath.Join(dir, "test.db"),
		MasterKey: bytes.Repeat([]byte{0x42}, 32),
	}
	authMgr := auth.NewManager(cfg, st)
	sftpMgr := sftp.NewManager()
	t.Cleanup(sftpMgr.Close)

	srv := NewServer(cfg, st, authMgr, sftpMgr)
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	u, err := st.CreateUser("admin", "dummyhash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	tnHost, err := st.CreateHost(&store.Host{
		UserID:      u.ID,
		Name:        "tn-web-01",
		GroupName:   "tn/web",
		Hostname:    "192.0.2.71",
		Port:        22,
		Username:    "root",
		AuthType:    "password",
		PasswordEnc: "secret-enc-value",
		Notes:       "SUPER_SECRET_PASSWORD_IN_NOTES_12345",
	})
	if err != nil {
		t.Fatalf("create tn host: %v", err)
	}
	clientHost, err := st.CreateHost(&store.Host{
		UserID:      u.ID,
		Name:        "client-ext-01",
		GroupName:   "客戶/外部",
		Hostname:    "198.51.100.85",
		Port:        22,
		Username:    "root",
		AuthType:    "password",
		PasswordEnc: "secret-enc-value-2",
		Notes:       "CLIENT_SECRET_NOTES",
	})
	if err != nil {
		t.Fatalf("create client host: %v", err)
	}
	return srv, mux, u, tnHost, clientHost
}

func issueTestToken(t *testing.T, st *store.Store, userID int64, name string, scopes, groups []string, exp *time.Time) (string, *store.APIToken) {
	t.Helper()
	raw := "wt_live_" + strings.ReplaceAll(name, " ", "_") + "_1234567890abcdef"
	tok, err := st.CreateAPITokenV1(userID, name, raw[:16]+"...", auth.HashAPIToken(raw), scopes, groups, "", exp)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	return raw, tok
}

func doV1Req(mux *http.ServeMux, method, target, token string, body any) *httptest.ResponseRecorder {
	var rBody *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rBody = bytes.NewReader(b)
	} else {
		rBody = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, target, rBody)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestV1HostsExcludesNotesAndEnforcesGroupScope(t *testing.T) {
	srv, mux, u, tnHost, _ := setupTestServer(t)
	rawTok, _ := issueTestToken(t, srv.store, u.ID, "muse-tn", []string{"hosts:read"}, []string{"tn"}, nil)

	rec := doV1Req(mux, "GET", "/api/v1/hosts?group=tn", rawTok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	bodyStr := rec.Body.String()
	if strings.Contains(bodyStr, "SUPER_SECRET_PASSWORD_IN_NOTES_12345") ||
		strings.Contains(bodyStr, `"notes"`) ||
		strings.Contains(bodyStr, "secret-enc-value") {
		t.Fatalf("hosts response leaked notes or credentials: %s", bodyStr)
	}

	var resp struct {
		Hosts []v1HostDTO `json:"hosts"`
		Total int         `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Total != 1 || len(resp.Hosts) != 1 {
		t.Fatalf("expected 1 tn host, got %d", resp.Total)
	}
	if resp.Hosts[0].ID != tnHost.PublicID {
		t.Fatalf("expected UUID %s, got %s", tnHost.PublicID, resp.Hosts[0].ID)
	}
	if resp.Hosts[0].EndpointKey != "192.0.2.71:22" {
		t.Fatalf("unexpected endpoint_key: %s", resp.Hosts[0].EndpointKey)
	}
}

func TestV1OutOfScopeHostReturns403WithoutLeaking(t *testing.T) {
	srv, mux, u, _, clientHost := setupTestServer(t)
	rawTok, _ := issueTestToken(t, srv.store, u.ID, "muse-exec", []string{"hosts:read", "exec:readonly"}, []string{"tn"}, nil)

	rec := doV1Req(mux, "POST", "/api/v1/hosts/"+clientHost.PublicID+"/exec", rawTok, map[string]any{
		"argv": []string{"uptime"},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for out-of-scope host, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), ErrCodeHostNotInScope) {
		t.Fatalf("expected error code %s, got: %s", ErrCodeHostNotInScope, rec.Body.String())
	}
}

func TestV1DestructiveAndSensitiveCommandsBlockedAndAudited(t *testing.T) {
	srv, mux, u, tnHost, _ := setupTestServer(t)
	rawTok, _ := issueTestToken(t, srv.store, u.ID, "muse-exec", []string{"hosts:read", "exec:readonly"}, []string{"tn"}, nil)

	cases := []struct {
		name     string
		argv     []string
		wantCode string
	}{
		{"rm", []string{"rm", "-rf", "/tmp/foo"}, ErrCodeDestructiveCommandBlocked},
		{"docker rm", []string{"docker", "rm", "-f", "web"}, ErrCodeDestructiveCommandBlocked},
		{"apt purge", []string{"apt", "purge", "nginx"}, ErrCodeDestructiveCommandBlocked},
		{"reboot", []string{"reboot"}, ErrCodeDestructiveCommandBlocked},
		{"ufw", []string{"ufw", "disable"}, ErrCodeDestructiveCommandBlocked},
		{"shadow", []string{"cat", "/etc/shadow"}, ErrCodeSensitivePathBlocked},
		{"ssh key", []string{"cat", "/root/.ssh/id_ed25519"}, ErrCodeSensitivePathBlocked},
		{"dotenv", []string{"cat", "/var/www/.env"}, ErrCodeSensitivePathBlocked},
		{"webterm key", []string{"cat", "/opt/webterm/data/.master.key"}, ErrCodeSensitivePathBlocked},
		{"shell meta", []string{"uptime;id"}, ErrCodeCommandNotAllowed},
		{"pipe meta", []string{"ps", "aux", "|", "grep", "nginx"}, ErrCodeCommandNotAllowed},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doV1Req(mux, "POST", "/api/v1/hosts/"+tnHost.PublicID+"/exec", rawTok, map[string]any{
				"argv": tc.argv,
			})
			if rec.Code != http.StatusForbidden {
				t.Fatalf("case %s: expected 403, got %d: %s", tc.name, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.wantCode) {
				t.Fatalf("case %s: expected code %s, got: %s", tc.name, tc.wantCode, rec.Body.String())
			}
		})
	}

	logs, err := srv.store.ListAPIAuditLogs(u.ID, 50)
	if err != nil {
		t.Fatalf("list audit logs: %v", err)
	}
	if len(logs) < len(cases) {
		t.Fatalf("expected at least %d audit logs for denied calls, got %d", len(cases), len(logs))
	}
}

func TestV1TokenRevocationAndExpiration(t *testing.T) {
	srv, mux, u, _, _ := setupTestServer(t)

	// 1. Revoked (deleted) token fails immediately
	rawTok, tok := issueTestToken(t, srv.store, u.ID, "revokable", []string{"hosts:read"}, []string{"tn"}, nil)
	if rec := doV1Req(mux, "GET", "/api/v1/ping", rawTok, nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 before revoke, got %d", rec.Code)
	}
	if err := srv.store.DeleteAPIToken(u.ID, tok.ID); err != nil {
		t.Fatalf("delete token: %v", err)
	}
	if rec := doV1Req(mux, "GET", "/api/v1/ping", rawTok, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after revoke, got %d", rec.Code)
	}

	// 2. Expired token returns 401 token_expired
	past := time.Now().UTC().Add(-1 * time.Hour)
	expTok, _ := issueTestToken(t, srv.store, u.ID, "expired", []string{"hosts:read"}, []string{"tn"}, &past)
	rec := doV1Req(mux, "GET", "/api/v1/ping", expTok, nil)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), ErrCodeTokenExpired) {
		t.Fatalf("expected 401 token_expired, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestV1ExecSuccessAndTimeout(t *testing.T) {
	srv, mux, u, tnHost, _ := setupTestServer(t)
	rawTok, _ := issueTestToken(t, srv.store, u.ID, "muse-exec-ok", []string{"hosts:read", "exec:readonly"}, []string{"tn"}, nil)

	srv.v1Exec = func(ctx context.Context, userID int64, host *store.Host, argv []string, timeout time.Duration) v1ExecResult {
		if argv[0] == "df" {
			return v1ExecResult{
				HostID:     host.PublicID,
				Argv:       argv,
				ExitCode:   0,
				Stdout:     "Filesystem Size Used Avail Use% Mounted on\n/dev/sda1 50G 10G 40G 20% /\n",
				DurationMs: 15,
			}
		}
		return v1ExecResult{
			HostID:     host.PublicID,
			Argv:       argv,
			ExitCode:   -1,
			TimedOut:   true,
			DurationMs: int64(timeout.Milliseconds()),
		}
	}

	// Allowed readonly command
	rec := doV1Req(mux, "POST", "/api/v1/hosts/"+tnHost.PublicID+"/exec", rawTok, map[string]any{
		"argv":        []string{"df", "-h"},
		"timeout_sec": 15,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Timeout returns 504 with error.code == "timeout"
	rec2 := doV1Req(mux, "POST", "/api/v1/hosts/"+tnHost.PublicID+"/exec", rawTok, map[string]any{
		"argv":        []string{"uptime"},
		"timeout_sec": 1,
	})
	if rec2.Code != http.StatusGatewayTimeout || !strings.Contains(rec2.Body.String(), ErrCodeTimeout) {
		t.Fatalf("expected 504 timeout, got %d: %s", rec2.Code, rec2.Body.String())
	}
}

func TestV1RateLimitReturns429WithRetryAfter(t *testing.T) {
	srv, mux, u, _, _ := setupTestServer(t)
	srv.tokenLimiter = newTokenRateLimiter(3, 2)
	rawTok, _ := issueTestToken(t, srv.store, u.ID, "rate-test", []string{"hosts:read"}, []string{"tn"}, nil)

	for i := 0; i < 3; i++ {
		if rec := doV1Req(mux, "GET", "/api/v1/ping", rawTok, nil); rec.Code != http.StatusOK {
			t.Fatalf("call %d expected 200, got %d", i+1, rec.Code)
		}
	}
	rec := doV1Req(mux, "GET", "/api/v1/ping", rawTok, nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 429")
	}
	if !strings.Contains(rec.Body.String(), ErrCodeRateLimited) {
		t.Fatalf("expected error code rate_limited, got: %s", rec.Body.String())
	}
}

// 待修改清單第 4 項：並發上限回 concurrency_limited，與每分鐘 rate_limited 分開。
func TestV1ConcurrencyLimitHasOwnErrorCode(t *testing.T) {
	srv, mux, u, _, _ := setupTestServer(t)
	srv.tokenLimiter = newTokenRateLimiter(100, 1)
	rawTok, tok := issueTestToken(t, srv.store, u.ID, "conc-test", []string{"hosts:read"}, []string{"tn"}, nil)

	dec, release := srv.tokenLimiter.AcquireDetailed(tok.ID) // one request in flight
	if !dec.Allowed {
		t.Fatal("first acquire should pass")
	}
	rec := doV1Req(mux, "GET", "/api/v1/ping", rawTok, nil)
	release()
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"code":"concurrency_limited"`, `"limit_type":"concurrency"`, `"scope":"token"`, `"max_concurrent":1`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s in %s", want, body)
		}
	}
	if rec := doV1Req(mux, "GET", "/api/v1/ping", rawTok, nil); rec.Code != http.StatusOK {
		t.Fatalf("after release expected 200, got %d", rec.Code)
	}
	logs, _ := srv.store.ListAPIAuditLogs(u.ID, 20)
	found := false
	for _, l := range logs {
		found = found || l.ErrorCode == ErrCodeConcurrencyLimited
	}
	if !found {
		t.Fatal("audit log should record concurrency_limited")
	}

	// OpenAPI documents both codes and the per-token / per-host / global limits.
	rec = doV1Req(mux, "GET", "/api/v1/openapi.json", rawTok, nil)
	spec := rec.Body.String()
	for _, want := range []string{"concurrency_limited", "x-webterm-limits", `"scope":"host"`, `"scope":"global"`, "host_busy"} {
		if !strings.Contains(spec, want) {
			t.Fatalf("openapi missing %s", want)
		}
	}
}
