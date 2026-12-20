package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"webterm/internal/store"
)

// unquotePOSIX reverses FormatPOSIXArgv (test helper).
func unquotePOSIX(cmd string) []string {
	var out []string
	var cur strings.Builder
	in, started := false, false
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case c == '\'' && !in:
			in, started = true, true
		case c == '\'' && in:
			if strings.HasPrefix(cmd[i:], `'\''`) {
				cur.WriteByte('\'')
				i += 3
				continue
			}
			in = false
		case c == ' ' && !in:
			if started {
				out = append(out, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteByte(c)
		}
	}
	if started {
		out = append(out, cur.String())
	}
	return out
}

// fakeHost simulates remediation.sh behaviour on a host.
type fakeHost struct {
	mu         sync.Mutex
	bootID     string
	down       bool
	rebootAt   time.Time
	neverBack  bool
	comeBackAt time.Time
	polls      map[string]int // job id → polls so far
	pollsToEnd int
	aptRC      int
	aptSummary string
	aptHang    bool
	calls      []string
	boots      int
}

func newFakeHost() *fakeHost {
	return &fakeHost{bootID: "boot-1", polls: map[string]int{}, pollsToEnd: 2,
		aptSummary: "12 upgraded, 1 newly installed, 0 to remove and 3 not upgraded."}
}

func (f *fakeHost) run(ctx context.Context, _ int64, _ *store.Host, spec remoteRunSpec) remoteRunResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	if !f.rebootAt.IsZero() && now.After(f.rebootAt) {
		if !f.neverBack && (f.comeBackAt.IsZero() || now.After(f.comeBackAt)) {
			f.down = false
			f.boots++
			f.bootID = fmt.Sprintf("boot-%d", f.boots+1)
			f.rebootAt = time.Time{}
		} else {
			f.down = true
		}
	}
	if f.down {
		return remoteRunResult{ExitCode: -1, DialErr: "無法連線: connection refused", RemoteProcess: RemoteNotStarted}
	}
	argv := unquotePOSIX(spec.Command)
	write := func(s string) { _, _ = spec.Stdout.Write([]byte(s)) }
	ok := remoteRunResult{ExitCode: 0, RemoteProcess: RemoteExited}
	switch {
	case len(argv) > 5 && argv[4] == "direct":
		args := argv[5:]
		f.calls = append(f.calls, strings.Join(args, " "))
		switch args[0] {
		case "service-restart", "service-reload":
			write(fmt.Sprintf("ok\n@@result unit=%s.service\n@@result manager=systemd\n@@result active_after=true\n@@result sub_state=running\n@@exit 0\n", args[1]))
		case "move-file":
			if strings.Contains(args[2], "exists") {
				write("@@error dst_exists\n@@exit 3\n")
			} else {
				write(fmt.Sprintf("@@result src=%s\n@@result dst=%s\n@@result moved=true\n@@exit 0\n", args[1], args[2]))
			}
		case "logrotate-debug":
			write("@@logrotate_error error: /etc/logrotate.d/x:3 unknown option\nreading config file\n@@exit 1\n")
		case "reboot":
			write("@@result boot_id_before=" + f.bootID + "\n@@result kernel_before=6.8.0-49-generic\n@@issued\n@@exit 0\n")
			f.rebootAt = now.Add(50 * time.Millisecond)
		case "probe":
			write("@@result boot_id=" + f.bootID + "\n@@result kernel_running=6.8.0-51-generic\n@@exit 0\n")
		case "dpkg-audit":
			write("@@dpkg_audit The following packages are only half configured\n@@apt_process 1234 dpkg\n@@exit 0\n")
		}
		return ok
	case len(argv) > 5 && argv[4] == "preflight":
		args := argv[5:]
		f.calls = append(f.calls, "preflight "+strings.Join(args, " "))
		switch args[0] {
		case "service-restart", "service-reload":
			write(fmt.Sprintf("nginx: configuration file /etc/nginx/nginx.conf test is successful\n@@result unit=%s.service\n@@result manager=systemd\n@@result active_now=active\n@@result config_test=ok\n@@exit 0\n", args[1]))
		case "move-file":
			if strings.Contains(args[2], "exists") {
				write("@@error dst_exists\n@@exit 3\n")
			} else {
				write("@@result src=" + args[1] + "\n@@result dst=" + args[2] + "\n@@result src_bytes=1234\n@@result would_move=true\n@@exit 0\n")
			}
		case "apt-upgrade":
			write("@@result apt_processes=\n@@result dpkg_audit_clean=true\n@@result simulate_summary=" + f.aptSummary + "\n@@would_upgrade openssl\n@@would_upgrade nginx\n@@exit 0\n")
		default:
			write("@@result boot_id=" + f.bootID + "\n@@result logged_in_users=2\n@@exit 0\n")
		}
		return ok
	case len(argv) > 4 && strings.Contains(argv[2], "systemd-run"):
		f.calls = append(f.calls, "launch "+argv[5])
		write("@@launched\n")
		return ok
	case len(argv) > 4 && strings.Contains(argv[2], "@@alive"):
		job := argv[4]
		f.polls[job]++
		if f.aptHang || f.polls[job] < f.pollsToEnd {
			write("@@alive\n@@size 100\n@@log\nUnpacking foo ...\n")
			return ok
		}
		write(fmt.Sprintf("@@rc %d\n@@size 20000\n@@log\nSetting up foo ...\n@@result apt_summary=%s\n@@result apt_errors=0\n@@result apt_warnings=1\n@@result reboot_required=true\n@@result kernel_running=6.8.0-49-generic\n@@result kernel_installed=linux-image-6.8.0-49-generic\n@@result kernel_installed=linux-image-6.8.0-51-generic\n@@exit %d\n",
			f.aptRC, f.aptSummary, f.aptRC))
		return ok
	}
	return remoteRunResult{ExitCode: 1, RemoteProcess: RemoteExited, DialErr: "unexpected command"}
}

type remEnv struct {
	srv        *Server
	mux        *http.ServeMux
	u          *store.User
	tn, client *store.Host
	excluded   *store.Host
	tok, ro    string
	fh         *fakeHost
}

func newRemEnv(t *testing.T) *remEnv {
	t.Helper()
	srv, mux, u, tn, client := setupTestServer(t)
	srv.tokenLimiter = newTokenRateLimiter(1000, 50)
	fh := newFakeHost()
	srv.remoteRun = fh.run
	srv.remediation.timing = remediationTiming{PollInterval: 10 * time.Millisecond, RebootInitialWait: 10 * time.Millisecond,
		RebootProbeInterval: 20 * time.Millisecond, LateRecoveryInterval: 20 * time.Millisecond, LateRecoveryMax: 2 * time.Second, MaintenanceGrace: 300 * time.Millisecond}
	ex, err := srv.store.CreateHost(&store.Host{UserID: u.ID, Name: "192.0.2.51 備用", GroupName: "tn", Hostname: "192.0.2.51", Port: 22, Username: "root", AuthType: "password", PasswordEnc: "x"})
	if err != nil {
		t.Fatal(err)
	}
	tok, _ := issueTestToken(t, srv.store, u.ID, "主機王巡檢用", []string{"hosts:read", "exec:readonly", "exec:remediate"}, []string{"tn"}, nil)
	ro, _ := issueTestToken(t, srv.store, u.ID, "readonly", []string{"hosts:read", "exec:readonly"}, []string{"tn"}, nil)
	if _, err := srv.saveRemediationSettings(RemediationSettings{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	return &remEnv{srv: srv, mux: mux, u: u, tn: tn, client: client, excluded: ex, tok: tok, ro: ro, fh: fh}
}

func (e *remEnv) post(hostID, tok string, body map[string]any, query string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/api/v1/hosts/"+hostID+"/actions"+query, strings.NewReader(string(b)))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	req.RemoteAddr = "127.0.0.1:5555"
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func act(action string, params map[string]any, key string) map[string]any {
	if params == nil {
		params = map[string]any{}
	}
	return map[string]any{"action": action, "params": params, "idempotency_key": key, "reason": "2026-12-20 寶塔批次升級，Wu 批准"}
}

func decodeJob(t *testing.T, rec *httptest.ResponseRecorder) actionJobView {
	t.Helper()
	var v actionJobView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return v
}

func (e *remEnv) waitJob(t *testing.T, id string) actionJobView {
	t.Helper()
	for i := 0; i < 300; i++ {
		rec := doV1Req(e.mux, "GET", "/api/v1/jobs/"+id, e.tok, nil)
		v := decodeJob(t, rec)
		if v.Done {
			return v
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish", id)
	return actionJobView{}
}

func countJobs(t *testing.T, st *store.Store, uid int64) int {
	jobs, err := st.ListActionJobs(uid, "", 500)
	if err != nil {
		t.Fatal(err)
	}
	return len(jobs)
}

// §8-1, §8-2
func TestActionsCatalogScopeAndExclusion(t *testing.T) {
	e := newRemEnv(t)
	rec := doV1Req(e.mux, "GET", "/api/v1/actions", e.tok, nil)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"actions_version":"`+ActionsVersion) || !strings.Contains(body, `"php-fpm-83"`) || !strings.Contains(body, `"apt-upgrade"`) {
		t.Fatalf("catalog: %d %s", rec.Code, body)
	}
	if rec := e.post(e.tn.PublicID, e.ro, act("apt-update", nil, "k0"), ""); rec.Code != 403 || !strings.Contains(rec.Body.String(), ErrCodeForbiddenScope) {
		t.Fatalf("no exec:remediate → 403, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := doV1Req(e.mux, "GET", "/api/v1/actions", e.ro, nil); rec.Code != 403 {
		t.Fatalf("catalog without scope: %d", rec.Code)
	}
	if rec := e.post(e.excluded.PublicID, e.tok, act("apt-update", nil, "k1"), ""); rec.Code != 403 || !strings.Contains(rec.Body.String(), ErrCodeHostExcluded) {
		t.Fatalf("excluded host: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.post(e.client.PublicID, e.tok, act("apt-update", nil, "k2"), ""); rec.Code != 403 || !strings.Contains(rec.Body.String(), ErrCodeHostNotInScope) {
		t.Fatalf("out of group: %d", rec.Code)
	}
	if n := countJobs(t, e.srv.store, e.u.ID); n != 0 {
		t.Fatalf("rejected requests must not create jobs, got %d", n)
	}
}

func TestActionsParamValidation(t *testing.T) {
	e := newRemEnv(t)
	cases := []map[string]any{
		{"action": "apt-upgrade", "params": map[string]any{"mode": "dist-upgrade"}, "idempotency_key": "a", "reason": "r"},
		{"action": "apt-upgrade", "params": map[string]any{"autoremove": true}, "idempotency_key": "a", "reason": "r"},
		{"action": "service-restart", "params": map[string]any{"unit": "bt"}, "idempotency_key": "a", "reason": "r"},
		{"action": "service-restart", "params": map[string]any{"unit": "nginx; reboot"}, "idempotency_key": "a", "reason": "r"},
		{"action": "reboot", "params": map[string]any{"delay_sec": 301}, "idempotency_key": "a", "reason": "r"},
		{"action": "reboot", "params": map[string]any{"delay_sec": "10"}, "idempotency_key": "a", "reason": "r"},
		{"action": "move-file", "params": map[string]any{"src": "/etc/nginx/../shadow", "dst": "/root/x"}, "idempotency_key": "a", "reason": "r"},
		{"action": "move-file", "params": map[string]any{"src": "/etc/shadow", "dst": "/root/x"}, "idempotency_key": "a", "reason": "r"},
		{"action": "move-file", "params": map[string]any{"src": "/etc/nginx/ssl/site.key", "dst": "/root/site.key"}, "idempotency_key": "a", "reason": "r"},
		{"action": "move-file", "params": map[string]any{"src": "/var/log/syslog", "dst": "/root/syslog"}, "idempotency_key": "a", "reason": "r"},
		{"action": "move-file", "params": map[string]any{"src": "/etc/nginx/nginx.conf", "dst": "/tmp/nginx.conf"}, "idempotency_key": "a", "reason": "r"},
		{"action": "move-file", "params": map[string]any{"src": "/etc/nginx/a b", "dst": "/root/a"}, "idempotency_key": "a", "reason": "r"},
		{"action": "move-file", "params": map[string]any{"src": "etc/nginx/x", "dst": "/root/x"}, "idempotency_key": "a", "reason": "r"},
		{"action": "move-file", "params": map[string]any{"src": "/etc/nginx/x", "dst": "/root/.ssh/x"}, "idempotency_key": "a", "reason": "r"},
		{"action": "apt-update", "params": map[string]any{}, "idempotency_key": "a"}, // no reason
		{"action": "apt-update", "params": map[string]any{}, "reason": "r"},          // no idempotency key
	}
	for _, c := range cases {
		if rec := e.post(e.tn.PublicID, e.tok, c, ""); rec.Code != 400 || !strings.Contains(rec.Body.String(), ErrCodeInvalidParams) {
			t.Errorf("%v → %d %s", c, rec.Code, rec.Body.String())
		}
	}
	if rec := e.post(e.tn.PublicID, e.tok, act("apt-remove", nil, "z"), ""); rec.Code != 403 || !strings.Contains(rec.Body.String(), ErrCodeActionNotAllowed) {
		t.Fatalf("unknown action: %d %s", rec.Code, rec.Body.String())
	}
	if n := countJobs(t, e.srv.store, e.u.ID); n != 0 {
		t.Fatalf("invalid requests created %d jobs", n)
	}
}

// §8-3, §8-4, §8-9
func TestAptUpgradeJobIdempotencyBusyAndAudit(t *testing.T) {
	e := newRemEnv(t)
	e.fh.pollsToEnd = 5
	rec := e.post(e.tn.PublicID, e.tok, act("apt-upgrade", nil, "batch-71"), "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("apt-upgrade: %d %s", rec.Code, rec.Body.String())
	}
	j := decodeJob(t, rec)
	if !strings.HasPrefix(j.JobID, "act_") || (j.Status != ActQueued && j.Status != ActRunning) || j.RiskLevel != RiskL2 {
		t.Fatalf("created job: %+v", j)
	}
	// §8-4: second write job on the same host while running → 409 host_busy.
	if rec := e.post(e.tn.PublicID, e.tok, act("service-reload", map[string]any{"unit": "nginx"}, "other"), ""); rec.Code != 409 || !strings.Contains(rec.Body.String(), ErrCodeHostBusy) || !strings.Contains(rec.Body.String(), j.JobID) {
		t.Fatalf("host busy: %d %s", rec.Code, rec.Body.String())
	}
	// Read-only action is not blocked by host_busy.
	if rec := e.post(e.tn.PublicID, e.tok, act("logrotate-debug", nil, "lr"), "?wait_sec=5"); rec.Code != 200 {
		t.Fatalf("logrotate-debug during apt: %d %s", rec.Code, rec.Body.String())
	}
	done := e.waitJob(t, j.JobID)
	var res map[string]any
	_ = json.Unmarshal(done.Result, &res)
	if done.Status != ActSucceeded || res["upgraded"].(float64) != 12 || res["newly_installed"].(float64) != 1 || res["removed"].(float64) != 0 ||
		res["not_upgraded"].(float64) != 3 || res["reboot_required"] != true || len(res["kernels_installed"].([]any)) != 2 || !done.OutputTruncated {
		t.Fatalf("apt result: %+v %v", done, res)
	}
	// Same key → same job, no re-run.
	launchesBefore := countCalls(e.fh, "launch")
	rec = e.post(e.tn.PublicID, e.tok, act("apt-upgrade", nil, "batch-71"), "")
	again := decodeJob(t, rec)
	if rec.Code != 200 || again.JobID != j.JobID || !again.Replayed || rec.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay: %d %s", rec.Code, rec.Body.String())
	}
	if countCalls(e.fh, "launch") != launchesBefore {
		t.Fatal("idempotent replay re-executed")
	}
	// Same key, different action → 422.
	if rec := e.post(e.tn.PublicID, e.tok, act("apt-update", nil, "batch-71"), ""); rec.Code != 422 {
		t.Fatalf("key reuse: %d", rec.Code)
	}
	// Host job list + audit with reason and source IP.
	rec = doV1Req(e.mux, "GET", "/api/v1/hosts/"+e.tn.PublicID+"/jobs?limit=20", e.tok, nil)
	if !strings.Contains(rec.Body.String(), j.JobID) || !strings.Contains(rec.Body.String(), "Wu 批准") {
		t.Fatalf("host jobs: %s", rec.Body.String())
	}
	stored, _ := e.srv.store.GetActionJob(e.u.ID, j.JobID)
	if stored.ClientIP == "" || stored.Reason == "" || stored.TokenName != "主機王巡檢用" || stored.IdempotencyKey != "batch-71" {
		t.Fatalf("job audit record: %+v", stored)
	}
	logs, _ := e.srv.store.ListAPIAuditLogs(e.u.ID, 200)
	var created, finished, busy bool
	for _, l := range logs {
		if strings.Contains(l.ActionSummary, j.JobID+": action apt-upgrade") && strings.Contains(l.ActionSummary, "Wu 批准") && l.IP != "" {
			created = true
		}
		if l.Endpoint == "/api/v1/jobs/"+j.JobID && strings.Contains(l.ActionSummary, "status=succeeded") {
			finished = true
		}
		if l.ErrorCode == ErrCodeHostBusy {
			busy = true
		}
	}
	if !created || !finished || !busy {
		t.Fatalf("audit entries created=%v finished=%v busy=%v", created, finished, busy)
	}
}

func countCalls(f *fakeHost, prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func TestAptRemovedPackagesWarningAndTimeoutNoKill(t *testing.T) {
	e := newRemEnv(t)
	e.fh.aptSummary = "3 upgraded, 0 newly installed, 2 to remove and 0 not upgraded."
	rec := e.post(e.tn.PublicID, e.tok, act("apt-upgrade", nil, "rm-1"), "?wait_sec=10")
	j := decodeJob(t, rec)
	if j.ErrorCode == nil || *j.ErrorCode != ErrCodePackagesRemovedUnexpected || len(j.Warnings) == 0 || !strings.Contains(string(j.Result), `"removed":2`) {
		t.Fatalf("removed warning: %s", rec.Body.String())
	}
	// Timeout: apt still running → timed_out, dpkg --audit attached, never killed.
	for i := range actionSpecs {
		if actionSpecs[i].Name == "apt-update" {
			old := actionSpecs[i].TimeoutSec
			actionSpecs[i].TimeoutSec = 1
			defer func() { actionSpecs[i].TimeoutSec = old }()
		}
	}
	e.fh.aptHang = true
	rec = e.post(e.tn.PublicID, e.tok, act("apt-update", nil, "to-1"), "?wait_sec=10")
	j = decodeJob(t, rec)
	if j.Status != ActTimedOut || !strings.Contains(string(j.Result), "half configured") || !strings.Contains(string(j.Result), `"remote_process":"still_running"`) {
		t.Fatalf("timeout: %s", rec.Body.String())
	}
	if countCalls(e.fh, "dpkg-audit") != 1 {
		t.Fatal("dpkg --audit not run on timeout")
	}
}

// §8-7 and sync results
func TestServiceMoveLogrotateSync(t *testing.T) {
	e := newRemEnv(t)
	rec := e.post(e.tn.PublicID, e.tok, act("service-restart", map[string]any{"unit": "nginx"}, "s1"), "?wait_sec=5")
	j := decodeJob(t, rec)
	if rec.Code != 200 || j.Status != ActSucceeded || !strings.Contains(string(j.Result), `"active_after":true`) || !strings.Contains(string(j.Result), `"unit":"nginx.service"`) {
		t.Fatalf("service-restart: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.post(e.tn.PublicID, e.tok, act("move-file", map[string]any{"src": "/etc/logrotate.d/nginx.bak-20261220", "dst": "/root/nginx.bak-20261220"}, "m1"), "?wait_sec=5")
	j = decodeJob(t, rec)
	if j.Status != ActSucceeded || !strings.Contains(string(j.Result), `"moved":true`) {
		t.Fatalf("move ok: %s", rec.Body.String())
	}
	rec = e.post(e.tn.PublicID, e.tok, act("move-file", map[string]any{"src": "/www/server/a.conf", "dst": "/root/exists.conf"}, "m2"), "?wait_sec=5")
	j = decodeJob(t, rec)
	if j.Status != ActFailed || j.ErrorCode == nil || *j.ErrorCode != "dst_exists" || !strings.Contains(string(j.Result), `"moved":false`) {
		t.Fatalf("move dst exists: %s", rec.Body.String())
	}
	rec = e.post(e.tn.PublicID, e.tok, act("logrotate-debug", nil, "l1"), "?wait_sec=5")
	j = decodeJob(t, rec)
	if j.Status != ActSucceeded || !strings.Contains(string(j.Result), `"error_count":1`) {
		t.Fatalf("logrotate: %s", rec.Body.String())
	}
}

// §8-8
func TestKillSwitch(t *testing.T) {
	e := newRemEnv(t)
	if _, err := e.srv.saveRemediationSettings(RemediationSettings{Enabled: false}); err != nil {
		t.Fatal(err)
	}
	rec := e.post(e.tn.PublicID, e.tok, act("apt-update", nil, "ks"), "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), ErrCodeActionsDisabled) {
		t.Fatalf("kill switch: %d %s", rec.Code, rec.Body.String())
	}
	// Readonly exec still works.
	e.srv.v1Exec = func(ctx context.Context, userID int64, host *store.Host, argv []string, timeout time.Duration) v1ExecResult {
		return v1ExecResult{HostID: host.PublicID, Argv: argv, Stdout: "up"}
	}
	if rec := doV1Req(e.mux, "POST", "/api/v1/hosts/"+e.tn.PublicID+"/exec", e.tok, map[string]any{"argv": []string{"uptime"}}); rec.Code != 200 {
		t.Fatalf("readonly exec must be unaffected: %d", rec.Code)
	}
	if n := countJobs(t, e.srv.store, e.u.ID); n != 0 {
		t.Fatal("kill switch must not create jobs")
	}
}

// §8-10 + 規格異動: next window in the 403
func TestMaintenanceWindowForL3(t *testing.T) {
	e := newRemEnv(t)
	now := time.Now().In(maintenanceTZ)
	// Window that is NOT now: starts in 2 hours, lasts 1 hour, every day.
	start := now.Add(2 * time.Hour)
	end := start.Add(time.Hour)
	all := []int{0, 1, 2, 3, 4, 5, 6}
	if _, err := e.srv.saveRemediationSettings(RemediationSettings{Enabled: true, MaintenanceWindows: []MaintenanceWindow{
		{Days: all, Start: start.Format("15:04"), End: end.Format("15:04")}}}); err != nil {
		t.Fatal(err)
	}
	for _, body := range []map[string]any{
		act("reboot", map[string]any{"delay_sec": 0}, "r1"),
		act("service-restart", map[string]any{"unit": "ssh"}, "r2"),
		act("service-restart", map[string]any{"unit": "mysql"}, "r3"),
	} {
		rec := e.post(e.tn.PublicID, e.tok, body, "")
		if rec.Code != 403 || !strings.Contains(rec.Body.String(), ErrCodeOutsideMaintenanceWindow) ||
			!strings.Contains(rec.Body.String(), `"next_window_start":"`+start.Format("2006-01-02T15:04")) || !strings.Contains(rec.Body.String(), "Asia/Taipei") {
			t.Fatalf("outside window %v: %d %s", body["action"], rec.Code, rec.Body.String())
		}
	}
	// L2 restart of nginx is not L3.
	if rec := e.post(e.tn.PublicID, e.tok, act("service-restart", map[string]any{"unit": "nginx"}, "r4"), "?wait_sec=5"); rec.Code != 200 {
		t.Fatalf("nginx restart should not need window: %d %s", rec.Code, rec.Body.String())
	}
	// No windows configured → 403 with null next window.
	_, _ = e.srv.saveRemediationSettings(RemediationSettings{Enabled: true})
	rec := e.post(e.tn.PublicID, e.tok, act("reboot", nil, "r5"), "")
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), `"next_window_start":null`) {
		t.Fatalf("no windows: %s", rec.Body.String())
	}
	// "direct" mode no longer accepted (規格異動 2026-12-20).
	if _, err := e.srv.saveRemediationSettings(RemediationSettings{Enabled: true, L3Mode: "direct"}); err == nil {
		t.Fatal("l3_mode=direct must be rejected")
	}
}

func TestWindowMath(t *testing.T) {
	tp := maintenanceTZ
	r := RemediationSettings{MaintenanceWindows: []MaintenanceWindow{
		{Days: []int{6}, Start: "23:00", End: "02:00"},    // Sat overnight
		{Days: []int{1, 3}, Start: "05:30", End: "07:30"}, // Mon, Wed
	}}
	at := func(s string) time.Time { t, _ := time.ParseInLocation("2006-01-02 15:04", s, tp); return t }
	// 2026-12-19 is a Saturday.
	cases := map[string]bool{"2026-12-19 23:30": true, "2026-12-20 01:59": true, "2026-12-20 02:00": false,
		"2026-12-21 05:30": true, "2026-12-21 07:30": false, "2026-12-22 06:00": false, "2026-12-23 06:00": true}
	for s, want := range cases {
		if got := r.InWindow(at(s)); got != want {
			t.Errorf("%s: InWindow=%v want %v", s, got, want)
		}
	}
	ns, ne := r.NextWindow(at("2026-12-20 07:26"))
	if ns == nil || ns.Format("2006-01-02 15:04") != "2026-12-21 05:30" || ne.Format("15:04") != "07:30" {
		t.Fatalf("next window: %v %v", ns, ne)
	}
	// UTC input is evaluated in Asia/Taipei.
	if !r.InWindow(time.Date(2026, 12, 20, 21, 45, 0, 0, time.UTC)) { // = Mon 05:45 Taipei
		t.Fatal("timezone conversion")
	}
}

// §8-5 and §7 maintenance
func TestRebootRecoveryAndAlertSuppression(t *testing.T) {
	e := newRemEnv(t)
	all := []int{0, 1, 2, 3, 4, 5, 6}
	_, _ = e.srv.saveRemediationSettings(RemediationSettings{Enabled: true, RebootRecoverySec: 60,
		MaintenanceWindows: []MaintenanceWindow{{Days: all, Start: "00:00", End: "23:59"}, {Days: all, Start: "23:59", End: "00:00"}}})
	e.fh.comeBackAt = time.Now().Add(300 * time.Millisecond)
	rec := e.post(e.tn.PublicID, e.tok, act("reboot", map[string]any{"delay_sec": 0}, "rb1"), "")
	j := decodeJob(t, rec)
	if rec.Code != 202 || j.RiskLevel != RiskL3 {
		t.Fatalf("reboot create: %d %s", rec.Code, rec.Body.String())
	}
	time.Sleep(100 * time.Millisecond)
	if r := e.srv.remediation.MaintenanceReason(e.u.ID, endpointKeyOf(e.tn)); !strings.Contains(r, j.JobID) {
		t.Fatalf("host should be in maintenance during reboot, got %q", r)
	}
	done := e.waitJob(t, j.JobID)
	var res map[string]any
	_ = json.Unmarshal(done.Result, &res)
	if done.Status != ActSucceeded || done.HostRecoveredAt == nil || res["reboot_issued_at"] == nil || res["downtime_sec"] == nil || res["kernel_running"] != "6.8.0-51-generic" {
		t.Fatalf("reboot done: %+v %v", done, res)
	}
	// Grace period still suppresses alerts, then expires.
	if e.srv.remediation.MaintenanceReason(e.u.ID, endpointKeyOf(e.tn)) == "" {
		t.Fatal("grace period expected")
	}
	time.Sleep(400 * time.Millisecond)
	if e.srv.remediation.MaintenanceReason(e.u.ID, endpointKeyOf(e.tn)) != "" {
		t.Fatal("maintenance should expire")
	}

	// Not recovered within the (shortened) window → failed host_not_recovered, later recovery recorded.
	_, _ = e.srv.saveRemediationSettings(RemediationSettings{Enabled: true, RebootRecoverySec: 60,
		MaintenanceWindows: []MaintenanceWindow{{Days: all, Start: "00:00", End: "23:59"}, {Days: all, Start: "23:59", End: "00:00"}}})
	e.srv.remediation.timing.RebootProbeInterval = 10 * time.Millisecond
	e.fh.mu.Lock()
	e.fh.neverBack = true
	e.fh.mu.Unlock()
	// Simulate a 60 s recovery window in fast-forward by shrinking via a custom settings save is not possible (min 60 s),
	// so drive runRebootJob directly with a short deadline.
	host, _ := e.srv.store.GetHost(e.u.ID, e.tn.ID)
	job := &store.ActionJob{ID: "act_test_notrecovered", UserID: e.u.ID, TokenID: 1, HostPublicID: host.PublicID, EndpointKey: endpointKeyOf(host),
		Action: "reboot", ParamsJSON: `{"delay_sec":0}`, Reason: "t", IdempotencyKey: "x", Status: ActQueued, CreatedAt: time.Now(), RiskLevel: RiskL3}
	if err := e.srv.store.CreateActionJob(job); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	job.StartedAt = &now
	e.srv.remediation.timing.RecoveryOverride = 300 * time.Millisecond
	zero := 0
	e.srv.runRebootJob(&actionJobRun{job: job, spec: findActionSpec("reboot"), params: validatedParams{DelaySec: &zero}, host: *host})
	if job.Status != ActFailed || job.ErrorCode != ErrCodeHostNotRecovered {
		t.Fatalf("not recovered: %+v", job)
	}
	fin := time.Now()
	job.FinishedAt = &fin
	_ = e.srv.store.FinishActionJob(job)
	e.fh.mu.Lock()
	e.fh.neverBack = false
	e.fh.comeBackAt = time.Time{}
	e.fh.mu.Unlock()
	for i := 0; i < 100; i++ {
		j2, _ := e.srv.store.GetActionJob(e.u.ID, job.ID)
		if j2.HostRecoveredAt != nil {
			if j2.Status != ActFailed || j2.ErrorCode != ErrCodeHostNotRecovered {
				t.Fatalf("late recovery must not change status: %+v", j2)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("late recovery not recorded")
}

func TestServerRestartMarksJobsFailed(t *testing.T) {
	e := newRemEnv(t)
	j := &store.ActionJob{ID: "act_running_before_restart", UserID: e.u.ID, TokenID: 1, HostPublicID: e.tn.PublicID, EndpointKey: "x:22",
		Action: "apt-upgrade", ParamsJSON: "{}", Reason: "r", IdempotencyKey: "k", Status: ActRunning, CreatedAt: time.Now()}
	if err := e.srv.store.CreateActionJob(j); err != nil {
		t.Fatal(err)
	}
	e.srv.initRemediation() // what a new WebTerm process does at start
	got, _ := e.srv.store.GetActionJob(e.u.ID, j.ID)
	if got.Status != ActFailed || got.ErrorCode != ErrCodeServerRestarted || got.FinishedAt == nil {
		t.Fatalf("restart handling: %+v", got)
	}
}

func TestActionJobRateLimitAndGlobalConcurrency(t *testing.T) {
	e := newRemEnv(t)
	_, _ = e.srv.saveRemediationSettings(RemediationSettings{Enabled: true, JobsPerTokenPerMin: 3})
	for i := 0; i < 3; i++ {
		if rec := e.post(e.tn.PublicID, e.tok, act("logrotate-debug", nil, fmt.Sprintf("rl%d", i)), "?wait_sec=5"); rec.Code != 200 {
			t.Fatalf("job %d: %d", i, rec.Code)
		}
	}
	rec := e.post(e.tn.PublicID, e.tok, act("logrotate-debug", nil, "rl9"), "")
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), `"quota":"action_jobs"`) {
		t.Fatalf("job rate limit: %d %s", rec.Code, rec.Body.String())
	}

	// Global concurrency 2: three hosts, apt jobs that hang → only 2 running, third queued.
	e2 := newRemEnv(t)
	e2.fh.aptHang = true
	hosts := []*store.Host{e2.tn}
	for _, ip := range []string{"192.0.2.72", "192.0.2.73"} {
		h, _ := e2.srv.store.CreateHost(&store.Host{UserID: e2.u.ID, Name: ip, GroupName: "tn / bt", Hostname: ip, Port: 22, Username: "root", AuthType: "password", PasswordEnc: "x"})
		hosts = append(hosts, h)
	}
	ids := []string{}
	for i, h := range hosts {
		rec := e2.post(h.PublicID, e2.tok, act("apt-update", nil, fmt.Sprintf("g%d", i)), "")
		ids = append(ids, decodeJob(t, rec).JobID)
	}
	time.Sleep(100 * time.Millisecond)
	statuses := map[string]int{}
	for _, id := range ids {
		j, _ := e2.srv.store.GetActionJob(e2.u.ID, id)
		statuses[j.Status]++
	}
	if statuses[ActRunning] != 2 || statuses[ActQueued] != 1 {
		t.Fatalf("global concurrency: %v", statuses)
	}
}

// 待修改清單第 3 項：dry-run 不建立 job、不改主機、不需 idempotency_key、kill switch 關閉時仍可預檢，並留稽核。
func TestActionDryRun(t *testing.T) {
	e := newRemEnv(t)
	dry := func(action string, params map[string]any) map[string]any {
		if params == nil {
			params = map[string]any{}
		}
		return map[string]any{"action": action, "params": params, "reason": "預檢：確認可行", "dry_run": true}
	}
	decode := func(rec *httptest.ResponseRecorder) map[string]any {
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s", rec.Body.String())
		}
		return out
	}

	// apt-upgrade: would execute; simulation listed.
	rec := e.post(e.tn.PublicID, e.tok, dry("apt-upgrade", nil), "")
	out := decode(rec)
	if rec.Code != 200 || out["dry_run"] != true || out["job_created"] != false || out["would_execute"] != true {
		t.Fatalf("apt dry-run: %d %s", rec.Code, rec.Body.String())
	}
	pf := out["preflight"].(map[string]any)
	if pf["ok"] != true || len(pf["would_upgrade"].([]any)) != 2 || !strings.Contains(pf["results"].(map[string]any)["simulate_summary"].(string), "12 upgraded") {
		t.Fatalf("preflight: %v", pf)
	}
	// move-file with existing destination: blocked by host precheck.
	out = decode(e.post(e.tn.PublicID, e.tok, dry("move-file", map[string]any{"src": "/etc/logrotate.d/nginx.bak-1", "dst": "/root/exists"}), ""))
	if out["would_execute"] != false || !strings.Contains(fmt.Sprint(out["blocked_by"]), "dst_exists") {
		t.Fatalf("move dry-run: %v", out)
	}
	// Reason still required; invalid params still 400; exclusion still 403.
	if rec := e.post(e.tn.PublicID, e.tok, map[string]any{"action": "apt-update", "dry_run": true}, ""); rec.Code != 400 {
		t.Fatalf("missing reason: %d", rec.Code)
	}
	if rec := e.post(e.tn.PublicID, e.tok, dry("service-restart", map[string]any{"unit": "sshd; rm"}), ""); rec.Code != 400 {
		t.Fatalf("bad unit: %d", rec.Code)
	}
	if rec := e.post(e.excluded.PublicID, e.tok, dry("apt-update", nil), ""); rec.Code != 403 {
		t.Fatalf("excluded host: %d", rec.Code)
	}

	// L3 outside window + kill switch off: both reported, still 200, preflight still runs.
	if _, err := e.srv.saveRemediationSettings(RemediationSettings{Enabled: false}); err != nil {
		t.Fatal(err)
	}
	rec = e.post(e.tn.PublicID, e.tok, dry("reboot", map[string]any{"delay_sec": 0}), "")
	out = decode(rec)
	bb := fmt.Sprint(out["blocked_by"])
	if rec.Code != 200 || out["would_execute"] != false || !strings.Contains(bb, ErrCodeActionsDisabled) || !strings.Contains(bb, ErrCodeOutsideMaintenanceWindow) {
		t.Fatalf("reboot dry-run: %d %s", rec.Code, rec.Body.String())
	}
	if out["preflight"].(map[string]any)["results"].(map[string]any)["logged_in_users"].(float64) != 2 {
		t.Fatalf("reboot preflight: %v", out["preflight"])
	}

	// Nothing was executed and no job exists.
	if n := countJobs(t, e.srv.store, e.u.ID); n != 0 {
		t.Fatalf("dry-run created %d jobs", n)
	}
	if n := countCalls(e.fh, "service-restart") + countCalls(e.fh, "reboot") + countCalls(e.fh, "move-file") + countCalls(e.fh, "launch"); n != 0 {
		t.Fatalf("dry-run executed real actions: %v", e.fh.calls)
	}
	// Audited.
	logs, _ := e.srv.store.ListAPIAuditLogs(e.u.ID, 50)
	n := 0
	for _, l := range logs {
		if strings.HasPrefix(l.ActionSummary, "dry-run action ") {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("expected 3 dry-run audit rows, got %d", n)
	}

	// host_busy is reported (not enforced) while a write job holds the host.
	_, _ = e.srv.saveRemediationSettings(RemediationSettings{Enabled: true})
	e.srv.remediation.mu.Lock()
	e.srv.remediation.busy[endpointKeyOf(e.tn)] = "act_test"
	e.srv.remediation.mu.Unlock()
	out = decode(e.post(e.tn.PublicID, e.tok, dry("service-restart", map[string]any{"unit": "nginx"}), ""))
	if out["would_execute"] != false || !strings.Contains(fmt.Sprint(out["blocked_by"]), ErrCodeHostBusy) {
		t.Fatalf("busy dry-run: %v", out)
	}
}
