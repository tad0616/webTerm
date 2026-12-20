package api

// Integration tests against a real sshd; skipped unless WEBTERM_IT_SSH is set.
//   WEBTERM_IT_SSH=127.0.0.1:2222 WEBTERM_IT_USER=root WEBTERM_IT_PASS=... go test ./internal/api -run Integration -v
// The action test expects a disposable fake /etc/init.d/memcached on the test host.

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"webterm/internal/crypto"
	"webterm/internal/store"
)

func itHost(t *testing.T, srv *Server, u *store.User) *store.Host {
	addr := os.Getenv("WEBTERM_IT_SSH")
	if addr == "" {
		t.Skip("WEBTERM_IT_SSH not set")
	}
	h, p, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(p)
	enc, err := crypto.EncryptString(srv.cfg.MasterKey, os.Getenv("WEBTERM_IT_PASS"))
	if err != nil {
		t.Fatal(err)
	}
	host, err := srv.store.CreateHost(&store.Host{UserID: u.ID, Name: "it", GroupName: "tn/it", Hostname: h, Port: port,
		Username: os.Getenv("WEBTERM_IT_USER"), AuthType: "password", PasswordEnc: enc})
	if err != nil {
		t.Fatal(err)
	}
	return host
}

func TestIntegrationRemoteRunTimeoutAndCancelKillRemoteProcess(t *testing.T) {
	srv, _, u, _, _ := setupTestServer(t)
	host := itHost(t, srv, u)

	// Normal run.
	out, errb := newLiveBuffer(1<<16), newLiveBuffer(1<<16)
	rr := srv.runRemote(context.Background(), u.ID, host, remoteRunSpec{Command: FormatPOSIXArgv([]string{"uname", "-s"}), Timeout: 10 * time.Second, Stdout: out, Stderr: errb})
	if rr.ExitCode != 0 || strings.TrimSpace(out.String()) != "Linux" || rr.RemoteProcess != RemoteExited || strings.Contains(errb.String(), "WTPID") || rr.RemotePID <= 1 {
		t.Fatalf("normal run: %+v out=%q err=%q", rr, out.String(), errb.String())
	}

	// Timeout: a sleeping process (with a child) must be gone afterwards.
	marker := "wt-it-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	out, errb = newLiveBuffer(1<<16), newLiveBuffer(1<<16)
	start := time.Now()
	rr = srv.runRemote(context.Background(), u.ID, host, remoteRunSpec{
		Command: "sh -c " + FormatPOSIXArgv([]string{"sleep 300 & sleep 301; echo " + marker}), Timeout: 2 * time.Second, Stdout: out, Stderr: errb})
	if !rr.TimedOut || rr.RemoteProcess != RemoteTerminated {
		t.Fatalf("timeout run: %+v", rr)
	}
	if time.Since(start) > 8*time.Second {
		t.Fatalf("timeout took too long: %v", time.Since(start))
	}
	time.Sleep(300 * time.Millisecond)
	check := newLiveBuffer(1 << 16)
	srv.runRemote(context.Background(), u.ID, host, remoteRunSpec{Command: FormatPOSIXArgv([]string{"ps", "-eo", "args"}), Timeout: 10 * time.Second, Stdout: check, Stderr: newLiveBuffer(1024)})
	if strings.Contains(check.String(), "sleep 300") || strings.Contains(check.String(), "sleep 301") {
		t.Fatalf("remote processes survived the timeout:\n%s", check.String())
	}

	// Cancel.
	cancel := make(chan struct{})
	go func() { time.Sleep(time.Second); close(cancel) }()
	rr = srv.runRemote(context.Background(), u.ID, host, remoteRunSpec{Command: FormatPOSIXArgv([]string{"sleep", "302"}), Timeout: time.Minute,
		Stdout: newLiveBuffer(1024), Stderr: newLiveBuffer(1024), Cancel: cancel})
	if !rr.Canceled || rr.RemoteProcess != RemoteTerminated {
		t.Fatalf("cancel run: %+v", rr)
	}
}

// TestIntegrationRemediationOnRealHost exercises remediation.sh end-to-end over
// real SSH. It needs a disposable root test host prepared with a FAKE
// /usr/local/sbin/apt-get, a fake /etc/init.d/cron, and the move-file fixtures
// (see AUTOMATION-API.md §第三期 驗證). Never point it at a real server.
func TestIntegrationRemediationOnRealHost(t *testing.T) {
	if os.Getenv("WEBTERM_IT_REMEDIATION") != "1" {
		t.Skip("WEBTERM_IT_REMEDIATION=1 not set")
	}
	srv, mux, u, _, _ := setupTestServer(t)
	host := itHost(t, srv, u)
	srv.remediation.timing.PollInterval = 300 * time.Millisecond
	if _, err := srv.saveRemediationSettings(RemediationSettings{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	tok, _ := issueTestToken(t, srv.store, u.ID, "it", []string{"exec:remediate"}, []string{"tn"}, nil)
	e := &remEnv{srv: srv, mux: mux, u: u, tok: tok}
	post := func(action string, params map[string]any, key string) actionJobView {
		rec := e.post(host.PublicID, tok, act(action, params, key), "?wait_sec=60")
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", action, rec.Code, rec.Body.String())
		}
		return decodeJob(t, rec)
	}
	_ = os.WriteFile("/tmp/fake-apt-mode", []byte("ok"), 0o644)

	// apt-upgrade (detached, survives SSH session end).
	j := post("apt-upgrade", nil, "it-apt-1")
	var res map[string]any
	_ = json.Unmarshal(j.Result, &res)
	t.Logf("apt-upgrade: status=%s result=%s truncated=%v", j.Status, j.Result, j.OutputTruncated)
	if j.Status != ActSucceeded || res["upgraded"].(float64) != 3 || res["removed"].(float64) != 0 || res["not_upgraded"].(float64) != 2 || !j.OutputTruncated ||
		!strings.Contains(j.OutputTail, "--force-confold") || strings.Contains(j.OutputTail, "autoremove") {
		t.Fatalf("apt-upgrade: %+v", j)
	}
	if _, err := os.Stat("/var/lib/webterm-actions/" + j.JobID + ".log"); err != nil {
		t.Fatalf("job log on host: %v", err)
	}
	if again := post("apt-upgrade", nil, "it-apt-1"); !again.Replayed || again.JobID != j.JobID {
		t.Fatal("idempotent replay")
	}
	j = post("apt-update", nil, "it-apt-2")
	if j.Status != ActSucceeded || !strings.Contains(string(j.Result), `"warnings":1`) {
		t.Fatalf("apt-update: %+v %s", j, j.Result)
	}

	// service-restart via /etc/init.d fallback.
	j = post("service-restart", map[string]any{"unit": "cron"}, "it-svc-1")
	if j.Status != ActSucceeded || !strings.Contains(string(j.Result), `"active_after":true`) || !strings.Contains(string(j.Result), `"manager":"initd"`) {
		t.Fatalf("service-restart: %+v %s", j, j.Result)
	}

	// move-file: success and host-side rejections; files untouched on rejection.
	j = post("move-file", map[string]any{"src": "/www/server/panel/vhost/old.conf", "dst": "/root/old.conf"}, "it-mv-1")
	if j.Status != ActSucceeded || !fileExists("/root/old.conf") || fileExists("/www/server/panel/vhost/old.conf") {
		t.Fatalf("move-file ok: %+v", j)
	}
	j = post("move-file", map[string]any{"src": "/etc/nginx/conf.d/old.conf", "dst": "/root/taken.conf"}, "it-mv-2")
	if j.Status != ActFailed || *j.ErrorCode != "dst_exists" || !fileExists("/etc/nginx/conf.d/old.conf") {
		t.Fatalf("dst exists: %+v", j)
	}
	j = post("move-file", map[string]any{"src": "/www/server/shm/x.conf", "dst": "/root/x.conf"}, "it-mv-3")
	if j.Status != ActFailed || *j.ErrorCode != "cross_filesystem" || !fileExists("/dev/shm/wt/x.conf") || fileExists("/root/x.conf") {
		t.Fatalf("cross filesystem: %+v", j)
	}
	j = post("move-file", map[string]any{"src": "/etc/nginx/conf.d/missing.conf", "dst": "/root/missing.conf"}, "it-mv-4")
	if j.Status != ActFailed || *j.ErrorCode != "src_not_found" {
		t.Fatalf("src missing: %+v", j)
	}
	j = post("move-file", map[string]any{"src": "/etc/logrotate.d/nginx.bak-20261220", "dst": "/root/nginx.bak-20261220"}, "it-mv-5")
	if j.Status != ActSucceeded {
		t.Fatalf("logrotate bak move: %+v", j)
	}

	// apt timeout: never killed, dpkg --audit attached.
	_ = os.WriteFile("/tmp/fake-apt-mode", []byte("hang"), 0o644)
	for i := range actionSpecs {
		if actionSpecs[i].Name == "apt-upgrade" {
			old := actionSpecs[i].TimeoutSec
			actionSpecs[i].TimeoutSec = 3
			defer func() { actionSpecs[i].TimeoutSec = old }()
		}
	}
	j = post("apt-upgrade", nil, "it-apt-3")
	t.Logf("timeout job: %s %s", j.Status, j.Result)
	if j.Status != ActTimedOut || !strings.Contains(string(j.Result), `"remote_process":"still_running"`) || !strings.Contains(string(j.Result), "dpkg_audit") {
		t.Fatalf("apt timeout: %+v", j)
	}
	// The fake apt is still running on the host (not killed); wait for it to finish by itself.
	time.Sleep(500 * time.Millisecond)
	out, _ := exec.Command("pgrep", "-f", "sleep 30").Output()
	if len(strings.TrimSpace(string(out))) == 0 {
		t.Fatal("apt process should NOT have been killed on timeout")
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// Real host: the dry-run preflight is read-only (move-file source stays in place).
func TestIntegrationActionPreflightReadOnly(t *testing.T) {
	srv, _, u, _, _ := setupTestServer(t)
	host := itHost(t, srv, u)
	dir := t.TempDir()
	src := dir + "/pf-src.txt"
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ro := srv.runPreflight(host, "move-file", src, dir+"/pf-dst.txt")
	p := parseProtocol(ro.Stdout)
	if p.one("would_move") != "true" || len(p.Errors) != 0 {
		t.Fatalf("move preflight: %q", ro.Stdout)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatal("preflight moved the file")
	}
	if _, err := os.Stat(dir + "/pf-dst.txt"); err == nil {
		t.Fatal("preflight created the destination")
	}
	ro = srv.runPreflight(host, "move-file", src, src)
	if p := parseProtocol(ro.Stdout); len(p.Errors) == 0 || p.Errors[0] != "dst_exists" {
		t.Fatalf("dst_exists expected: %q", ro.Stdout)
	}
	ro = srv.runPreflight(host, "apt-upgrade")
	p = parseProtocol(ro.Stdout)
	t.Logf("apt-upgrade preflight: summary=%q upgrades=%d errors=%v", p.one("simulate_summary"), len(p.Extra["would_upgrade"]), p.Errors)
	if p.Exit == nil || *p.Exit != 0 {
		t.Fatalf("apt preflight exit: %q", ro.Stdout)
	}
	ro = srv.runPreflight(host, "reboot")
	p = parseProtocol(ro.Stdout)
	if p.one("boot_id") == "" || p.one("logged_in_users") == "" {
		t.Fatalf("reboot preflight: %q", ro.Stdout)
	}
	ro = srv.runPreflight(host, "service-restart", "nginx")
	t.Logf("service preflight: %q", ro.Stdout)
}
