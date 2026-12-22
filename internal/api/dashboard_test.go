package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"webterm/internal/metrics"
	"webterm/internal/store"
)

// dashRunner: tn host has a 100% .snapshot mount (must be ignored) and a 96% /data
// disk (red), the client host is healthy.
type dashRunner struct{}

func (dashRunner) Run(ctx context.Context, t metrics.RunTarget) (string, error) {
	df := "Filesystem Type 1024-blocks Used Available Capacity Mounted on\n" +
		"/dev/sda1 ext4 1000 500 500 50% /\n"
	if strings.HasPrefix(t.Host.Name, "tn") {
		df += "nas:/vol ext4 1000 960 40 96% /data\n" +
			"nas:/vol/.snapshot nfs4 1000 1000 0 100% /data/.snapshot\n"
	}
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
0.40 0.30 0.20 1/100 1
@@stat
cpu  100 0 100 1000 10 0 0 0 0 0
@@meminfo
MemTotal: 1000 kB
MemAvailable: 600 kB
SwapTotal: 0 kB
SwapFree: 0 kB
@@df
%s@@procstat
@@end
`, strings.ReplaceAll(t.Host.Name, " ", "-"), df), nil
}
func (dashRunner) Forget(string)        {}
func (dashRunner) Close()               {}
func (dashRunner) OpenConnections() int { return 0 }

func sessionCookie(t *testing.T, srv *Server, uid int64) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	if err := srv.auth.IssueSession(w, httptest.NewRequest("POST", "/api/auth/login", nil), uid); err != nil {
		t.Fatal(err)
	}
	for _, c := range w.Result().Cookies() {
		return c
	}
	t.Fatal("no session cookie")
	return nil
}

func dashGet(mux *http.ServeMux, path string, c *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestDashboardDisabledByDefault(t *testing.T) {
	srv, mux, u, _, _ := setupTestServer(t)
	c := sessionCookie(t, srv, u.ID)
	for _, p := range []string{"/api/dashboard/data", "/api/dashboard/settings"} {
		if rec := dashGet(mux, p, c); rec.Code != http.StatusNotFound {
			t.Fatalf("%s should not exist when disabled, got %d", p, rec.Code)
		}
	}
	rec := dashGet(mux, "/api/auth/status", c)
	if !strings.Contains(rec.Body.String(), `"dashboard":false`) {
		t.Fatalf("auth status should report dashboard off: %s", rec.Body.String())
	}
}

func TestDashboardData(t *testing.T) {
	srv, _, u, tnHost, clientHost := setupTestServer(t)
	srv.cfg.DashboardEnabled = true
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)
	srv.metrics = metrics.New(srv.store, dashRunner{})
	if err := srv.metrics.Init(); err != nil {
		t.Fatal(err)
	}
	ms := srv.metrics.Settings()
	ms.MonitoredGroups = []string{"tn", "客戶"}
	if _, err := srv.metrics.ApplySettings(ms); err != nil {
		t.Fatal(err)
	}
	for _, h := range []*store.Host{tnHost, clientHost} {
		if !srv.metrics.CollectNow(context.Background(), metrics.EndpointKey(h), u.ID) {
			t.Fatalf("collect %s", h.Name)
		}
	}

	// Not signed in → 401, no data.
	if rec := dashGet(mux, "/api/dashboard/data", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", rec.Code)
	}
	c := sessionCookie(t, srv, u.ID)
	if rec := dashGet(mux, "/api/auth/status", c); !strings.Contains(rec.Body.String(), `"dashboard":true`) {
		t.Fatalf("auth status: %s", rec.Body.String())
	}

	type resp struct {
		Metrics struct {
			Available bool   `json:"available"`
			Reason    string `json:"reason"`
		} `json:"metrics"`
		Summary map[string]int `json:"summary"`
		Total   int            `json:"total"`
		Alerts  []v1AlertDTO   `json:"alerts"`
		Groups  []struct {
			Name  string     `json:"name"`
			Worst string     `json:"worst"`
			Hosts []dashHost `json:"hosts"`
		} `json:"groups"`
	}
	get := func() (resp, string) {
		rec := dashGet(mux, "/api/dashboard/data", c)
		if rec.Code != 200 {
			t.Fatalf("data: %d %s", rec.Code, rec.Body.String())
		}
		var r resp
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		return r, rec.Body.String()
	}

	r, body := get()
	if r.Metrics.Available || r.Metrics.Reason != "collector_not_running" {
		t.Fatalf("collector not started yet: %+v", r.Metrics)
	}
	if strings.Contains(body, ".snapshot") {
		t.Fatalf(".snapshot mount must not appear: %s", body)
	}
	if strings.Contains(body, "SUPER_SECRET") || strings.Contains(body, "secret-enc") {
		t.Fatal("host notes / credentials leaked")
	}
	if r.Total != 2 || len(r.Groups) != 2 {
		t.Fatalf("groups: %+v", r.Groups)
	}
	// Red group (96% /data) first, its host red with a disk reason and diagnosis.
	first := r.Groups[0].Hosts[0]
	if r.Groups[0].Worst != "crit" || first.Level != "crit" || first.DiskMax == nil || first.DiskMax.Mount != "/data" {
		t.Fatalf("tn host should be red on /data: %+v", first)
	}
	if len(first.Reasons) == 0 || !strings.Contains(first.Reasons[0].Text, "/data") || len(first.Diagnosis) == 0 {
		t.Fatalf("reasons/diagnosis: %+v %+v", first.Reasons, first.Diagnosis)
	}
	if r.Groups[1].Hosts[0].Level != "ok" || r.Summary["crit"] != 1 || r.Summary["ok"] != 1 {
		t.Fatalf("summary: %+v %+v", r.Summary, r.Groups[1].Hosts[0])
	}

	// Settings: thresholds change the light; validation; hidden hosts; groups; known issues.
	put := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("PUT", "/api/dashboard/settings", strings.NewReader(body))
		req.AddCookie(c)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	if w := put(`{"disk_warn_pct":96,"disk_crit_pct":95}`); w.Code != 400 {
		t.Fatalf("invalid thresholds accepted: %d", w.Code)
	}
	if w := put(`{"disk_warn_pct":97,"disk_crit_pct":99,"known_issues":[{"match":"tn-web","note":"夜間備份"}]}`); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	r, _ = get()
	tn := r.Groups[0].Hosts[0]
	for _, g := range r.Groups {
		for _, h := range g.Hosts {
			if h.Name == "tn-web-01" {
				tn = h
			}
		}
	}
	// The collector's own alerts stay authoritative (red), known issue is attached.
	if tn.Level != "crit" || len(tn.KnownIssues) != 1 || tn.KnownIssues[0] != "夜間備份" || !strings.Contains(tn.Reasons[0].Text, "告警") {
		t.Fatalf("tn host: %+v", tn)
	}
	// Dashboard thresholds drive the light for hosts without alerts.
	if w := put(`{"disk_warn_pct":40,"disk_crit_pct":45}`); w.Code != 200 {
		t.Fatal("save low thresholds")
	}
	r, _ = get()
	for _, g := range r.Groups {
		for _, h := range g.Hosts {
			if h.Name == "client-ext-01" && h.Level != "crit" {
				t.Fatalf("50%% disk under 40/45 should be red: %+v", h)
			}
		}
	}
	if w := put(`{"groups":["tn"],"hidden_hosts":[]}`); w.Code != 200 {
		t.Fatal("save groups")
	}
	if r, _ = get(); r.Total != 1 || r.Groups[0].Hosts[0].Name != "tn-web-01" {
		t.Fatalf("group filter: %+v", r.Groups)
	}
	if w := put(`{"groups":[],"hidden_hosts":["192.0.2.71"]}`); w.Code != 200 {
		t.Fatal("save hidden")
	}
	if r, _ = get(); r.Total != 1 || r.Groups[0].Hosts[0].Name != "client-ext-01" {
		t.Fatalf("hidden host: %+v", r.Groups)
	}
	// History of a hidden host is not served; a visible one is, without API audit rows.
	if rec := dashGet(mux, "/api/dashboard/hosts/"+tnHost.PublicID+"/history?range=1h", c); rec.Code != 404 {
		t.Fatalf("hidden host history: %d", rec.Code)
	}
	if rec := dashGet(mux, "/api/dashboard/hosts/"+clientHost.PublicID+"/history?range=1h", c); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"points"`) {
		t.Fatalf("history: %d %s", rec.Code, rec.Body.String())
	}
	logs, _ := srv.store.ListAPIAuditLogs(u.ID, 50)
	for _, l := range logs {
		if strings.HasPrefix(l.ActionSummary, "metrics ") {
			t.Fatalf("dashboard polling must not write API audit rows: %+v", l)
		}
	}

	// Collector running → available.
	ctx, cancel := context.WithCancel(context.Background())
	srv.metrics.Start(ctx)
	defer func() { cancel(); srv.metrics.Stop() }()
	if r, _ = get(); !r.Metrics.Available {
		t.Fatalf("running collector should be available: %+v", r.Metrics)
	}
	// Settings endpoint lists group levels.
	rec := dashGet(mux, "/api/dashboard/settings", c)
	if !strings.Contains(rec.Body.String(), `"tn"`) || !strings.Contains(rec.Body.String(), `"tn / web"`) {
		t.Fatalf("monitored_groups should include parents: %s", rec.Body.String())
	}
}

func TestSnapshotMountsExcludedFromCollector(t *testing.T) {
	for _, m := range []string{"/data/.snapshot", "/.snapshots", "/tank/.zfs/snapshot/daily", "/mnt/nfs/.snapshot/hourly.0"} {
		if !metrics.IsSnapshotMount(m) {
			t.Fatalf("%s should be a snapshot mount", m)
		}
	}
	for _, m := range []string{"/", "/data", "/snapshot", "/var/lib/snapshots-db"} {
		if metrics.IsSnapshotMount(m) {
			t.Fatalf("%s is not a snapshot mount", m)
		}
	}
}
