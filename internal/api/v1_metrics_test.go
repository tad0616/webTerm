package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"webterm/internal/metrics"
	"webterm/internal/store"
)

// stubRunner returns a minimal but valid collector output.
type stubRunner struct{ load float64 }

func (r *stubRunner) Run(ctx context.Context, t metrics.RunTarget) (string, error) {
	return fmt.Sprintf(`@@format 1
@@self
1
@@hostname
%s
@@uptime
1000.0 10.0
@@nproc
4
@@loadavg
%.2f 1.00 1.00 1/100 1
@@stat
cpu  100 0 100 1000 10 0 0 0 0 0
@@meminfo
MemTotal: 1000 kB
MemAvailable: 400 kB
SwapTotal: 0 kB
SwapFree: 0 kB
@@procstat
@@end
`, strings.ReplaceAll(t.Host.Name, " ", "-"), r.load), nil
}
func (r *stubRunner) Forget(string)        {}
func (r *stubRunner) Close()               {}
func (r *stubRunner) OpenConnections() int { return 0 }

func setupMetricsServer(t *testing.T) (*Server, *http.ServeMux, *store.User, *store.Host, *store.Host) {
	t.Helper()
	srv, mux, u, tnHost, clientHost := setupTestServer(t)
	// Monitor both groups so cross-group scoping is meaningful.
	srv.metrics = metrics.New(srv.store, &stubRunner{load: 2})
	if err := srv.metrics.Init(); err != nil {
		t.Fatal(err)
	}
	s := srv.metrics.Settings()
	s.MonitoredGroups = []string{"tn", "客戶"}
	if _, err := srv.metrics.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	for _, h := range []*store.Host{tnHost, clientHost} {
		if !srv.metrics.CollectNow(context.Background(), metrics.EndpointKey(h), u.ID) {
			t.Fatalf("collect %s failed", h.Name)
		}
	}
	return srv, mux, u, tnHost, clientHost
}

func TestMetricsRequiresScopeAndHidesSecrets(t *testing.T) {
	srv, mux, u, tnHost, clientHost := setupMetricsServer(t)

	noScope, _ := issueTestToken(t, srv.store, u.ID, "no-metrics", []string{"hosts:read", "exec:readonly"}, []string{"tn"}, nil)
	for _, path := range []string{"/api/v1/metrics?group=tn", "/api/v1/hosts/" + tnHost.PublicID + "/metrics", "/api/v1/alerts", "/api/v1/metrics/health",
		"/api/v1/hosts/" + tnHost.PublicID + "/metrics/history?range=1h"} {
		rec := doV1Req(mux, "GET", path, noScope, nil)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), ErrCodeForbiddenScope) {
			t.Fatalf("%s without metrics:read: expected 403 forbidden_scope, got %d %s", path, rec.Code, rec.Body.String())
		}
	}

	tok, _ := issueTestToken(t, srv.store, u.ID, "muse", []string{"metrics:read"}, []string{"tn"}, nil)
	rec := doV1Req(mux, "GET", "/api/v1/metrics?group=tn", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, secret := range []string{"SUPER_SECRET_PASSWORD_IN_NOTES_12345", "secret-enc-value", "CLIENT_SECRET_NOTES", `"notes"`, "password"} {
		if strings.Contains(body, secret) {
			t.Fatalf("metrics response leaked %q: %s", secret, body)
		}
	}
	var resp struct {
		Hosts []struct {
			HostID      string          `json:"host_id"`
			EndpointKey string          `json:"endpoint_key"`
			OK          bool            `json:"ok"`
			Stale       bool            `json:"stale"`
			AgeSec      *int64          `json:"age_sec"`
			Metrics     json.RawMessage `json:"metrics"`
		} `json:"hosts"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.Hosts) != 1 || resp.Hosts[0].HostID != tnHost.PublicID || !resp.Hosts[0].OK || resp.Hosts[0].Stale || resp.Hosts[0].AgeSec == nil {
		t.Fatalf("tn-scoped token should see exactly the fresh tn host: %s", body)
	}
	var m map[string]any
	_ = json.Unmarshal(resp.Hosts[0].Metrics, &m)
	if m["load_per_core"].(float64) != 0.5 || m["cpu_pct"] != nil || m["mem_used_bytes"].(float64) != 600*1024 {
		t.Fatalf("metrics values: %v", m)
	}

	// Cross-group: explicit group outside scope → 403; client host by id → 403.
	rec = doV1Req(mux, "GET", "/api/v1/metrics?group="+"客戶", tok, nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), ErrCodeGroupNotInScope) {
		t.Fatalf("cross-group list: %d %s", rec.Code, rec.Body.String())
	}
	rec = doV1Req(mux, "GET", "/api/v1/hosts/"+clientHost.PublicID+"/metrics", tok, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-group host: %d %s", rec.Code, rec.Body.String())
	}
	// Single host + history OK.
	rec = doV1Req(mux, "GET", "/api/v1/hosts/"+tnHost.PublicID+"/metrics", tok, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"collector_version":"`+metrics.CollectorVersion+`"`) {
		t.Fatalf("single host: %d %s", rec.Code, rec.Body.String())
	}
	for _, rg := range []string{"1h", "24h", "7d", "30d"} {
		rec = doV1Req(mux, "GET", "/api/v1/hosts/"+tnHost.PublicID+"/metrics/history?range="+rg, tok, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("history %s: %d %s", rg, rec.Code, rec.Body.String())
		}
	}
	rec = doV1Req(mux, "GET", "/api/v1/hosts/"+tnHost.PublicID+"/metrics/history?range=1h", tok, nil)
	if !strings.Contains(rec.Body.String(), `"load_per_core_max":0.5`) {
		t.Fatalf("history 1h should contain a point: %s", rec.Body.String())
	}
	rec = doV1Req(mux, "GET", "/api/v1/hosts/"+tnHost.PublicID+"/metrics/history?range=2y", tok, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad range should be 400, got %d", rec.Code)
	}
	// Health.
	rec = doV1Req(mux, "GET", "/api/v1/metrics/health", tok, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"hosts_total":1`) {
		t.Fatalf("health: %d %s", rec.Code, rec.Body.String())
	}
	// Audit log written for metrics access.
	logs, _ := srv.store.ListAPIAuditLogs(u.ID, 200)
	found := false
	for _, l := range logs {
		if l.Endpoint == "/api/v1/metrics" && l.TokenName == "muse" && l.Decision == "allowed" {
			found = true
		}
	}
	if !found {
		t.Fatal("metrics access not audited")
	}
}

func TestMetricsAlertsEndpointAndCursor(t *testing.T) {
	srv, mux, u, tnHost, _ := setupMetricsServer(t)
	tok, _ := issueTestToken(t, srv.store, u.ID, "muse", []string{"metrics:read"}, []string{"tn"}, nil)

	srv.metrics = metrics.New(srv.store, &stubRunner{load: 20}) // 5/core → warning + critical
	if err := srv.metrics.Init(); err != nil {
		t.Fatal(err)
	}
	s := srv.metrics.Settings()
	s.Alerts.LoadPerCoreWarnSec, s.Alerts.LoadPerCoreCritSec = 1, 1 // fire on first sample for the test
	if _, err := srv.metrics.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	srv.metrics.CollectNow(context.Background(), metrics.EndpointKey(tnHost), u.ID)

	rec := doV1Req(mux, "GET", "/api/v1/alerts?limit=100", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("alerts: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Alerts []struct {
			Severity, Rule, Message, State, Hint string
			ResolvedAt                           *string `json:"resolved_at"`
		} `json:"alerts"`
		NextSince string `json:"next_since"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.Alerts) != 2 {
		t.Fatalf("expected warning+critical, got %s", rec.Body.String())
	}
	for _, a := range resp.Alerts {
		if a.State != "firing" || a.ResolvedAt != nil || !strings.Contains(a.Message, "load/核心 5.0") || a.Hint == "" {
			t.Fatalf("alert content: %+v", a)
		}
	}
	// Cursor: nothing new since next_since.
	time.Sleep(5 * time.Millisecond)
	rec = doV1Req(mux, "GET", "/api/v1/alerts?since="+urlQueryEscape(resp.NextSince), tok, nil)
	if !strings.Contains(rec.Body.String(), `"count":0`) {
		t.Fatalf("cursor should return nothing new: %s", rec.Body.String())
	}
	rec = doV1Req(mux, "GET", "/api/v1/alerts?since=yesterday", tok, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad since → 400, got %d", rec.Code)
	}
}

func urlQueryEscape(s string) string {
	return strings.NewReplacer("+", "%2B", ":", "%3A").Replace(s)
}

func TestMetricsRateLimitSeparateQuotaWithRetryAfter(t *testing.T) {
	srv, mux, u, _, _ := setupMetricsServer(t)
	tok, _ := issueTestToken(t, srv.store, u.ID, "rl", []string{"metrics:read", "hosts:read"}, []string{"tn"}, nil)
	srv.metricsLimiter = newTokenRateLimiter(3, 10)

	for i := 0; i < 3; i++ {
		rec := doV1Req(mux, "GET", "/api/v1/metrics?group=tn", tok, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("req %d: %d", i, rec.Code)
		}
		if rec.Header().Get("X-RateLimit-Limit") != "3" {
			t.Fatalf("missing X-RateLimit-Limit header")
		}
	}
	rec := doV1Req(mux, "GET", "/api/v1/metrics?group=tn", tok, nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", rec.Code)
	}
	if ra := rec.Header().Get("Retry-After"); ra == "" || ra == "0" {
		t.Fatalf("missing Retry-After header")
	}
	if rec.Header().Get("X-RateLimit-Remaining") != "0" {
		t.Fatalf("remaining should be 0, got %q", rec.Header().Get("X-RateLimit-Remaining"))
	}
	body := rec.Body.String()
	for _, want := range []string{`"code":"rate_limited"`, `"quota":"metrics"`, `"limit_type":"rate"`, `"retry_after_sec"`, `"reset_at"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("429 body missing %s: %s", want, body)
		}
	}
	// exec quota is independent.
	rec = doV1Req(mux, "GET", "/api/v1/hosts?group=tn", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("exec/hosts quota must be independent of metrics quota, got %d", rec.Code)
	}
}

func TestExistingTokenCanBeGrantedMetricsScope(t *testing.T) {
	srv, mux, u, _, _ := setupMetricsServer(t)
	raw, tok := issueTestToken(t, srv.store, u.ID, "old-muse", []string{"hosts:read", "exec:readonly"}, []string{"tn"}, nil)

	if rec := doV1Req(mux, "GET", "/api/v1/metrics?group=tn", raw, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("before grant expected 403, got %d", rec.Code)
	}
	updated, err := srv.store.UpdateAPITokenScopes(u.ID, tok.ID, filterValidScopes([]string{"hosts:read", "exec:readonly", "metrics:read", "bogus"}), tok.AllowedGroups)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(updated.Scopes, ",") != "hosts:read,exec:readonly,metrics:read" || updated.TokenPrefix != tok.TokenPrefix {
		t.Fatalf("scope update wrong: %+v", updated)
	}
	if rec := doV1Req(mux, "GET", "/api/v1/metrics?group=tn", raw, nil); rec.Code != http.StatusOK {
		t.Fatalf("same secret should work after grant, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestOpenAPIDocumentsMetrics(t *testing.T) {
	_, mux, _, _, _ := setupTestServer(t)
	rec := doV1Req(mux, "GET", "/api/v1/openapi.json", "", nil)
	body := rec.Body.String()
	for _, want := range []string{"/api/v1/metrics", "/api/v1/hosts/{id}/metrics/history", "/api/v1/alerts", "/api/v1/metrics/health",
		"metrics:read", "Retry-After", "ssh_auth_failed", "load_per_core_max", "MetricsHost", "group_not_in_scope"} {
		if !strings.Contains(body, want) {
			t.Fatalf("openapi missing %q", want)
		}
	}
}
