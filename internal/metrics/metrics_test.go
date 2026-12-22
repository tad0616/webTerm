package metrics

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"webterm/internal/store"
)

// fakeHost describes what the fake runner should report for one endpoint.
type fakeHost struct {
	load1     float64
	cpus      int
	cpuTicks  [5]uint64 // user nice system idle iowait (cumulative)
	diskPct   int
	failed    []string
	nginx     string // "active" | "failed"
	err       error
	swapUsedK int64
}

type fakeRunner struct {
	mu    sync.Mutex
	hosts map[string]*fakeHost // by address
	runs  map[string]int
}

func newFakeRunner() *fakeRunner {
	return &fakeRunner{hosts: map[string]*fakeHost{}, runs: map[string]int{}}
}

func (f *fakeRunner) get(addr string) *fakeHost {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := f.hosts[addr]
	if h == nil {
		h = &fakeHost{load1: 0.4, cpus: 8, cpuTicks: [5]uint64{1000, 0, 500, 10000, 100}, diskPct: 40, nginx: "active"}
		f.hosts[addr] = h
	}
	return h
}

func (f *fakeRunner) Run(ctx context.Context, t RunTarget) (string, error) {
	h := f.get(t.Host.Hostname)
	f.mu.Lock()
	f.runs[t.Host.Hostname]++
	f.mu.Unlock()
	if h.err != nil {
		return "", h.err
	}
	// advance CPU counters: 8 cores × 100 ticks/s × 30 s = 24000 ticks per round
	busyShare := h.load1 / float64(h.cpus)
	if busyShare > 0.95 {
		busyShare = 0.95
	}
	total := uint64(24000)
	busy := uint64(float64(total) * busyShare)
	iow := uint64(float64(total) * 0.05)
	h.cpuTicks[0] += busy
	h.cpuTicks[4] += iow
	h.cpuTicks[3] += total - busy - iow
	return renderOutput(t.Host.Hostname, h), nil
}

func (f *fakeRunner) Forget(string)        {}
func (f *fakeRunner) Close()               {}
func (f *fakeRunner) OpenConnections() int { return 0 }

func renderOutput(addr string, h *fakeHost) string {
	var b strings.Builder
	w := func(s string, a ...any) { fmt.Fprintf(&b, s+"\n", a...) }
	w("@@format 1")
	w("@@self")
	w("999")
	w("@@hostname")
	w("host-%s", strings.ReplaceAll(addr, ".", "-"))
	w("@@uptime")
	w("86400.50 100000.00")
	w("@@nproc")
	w("%d", h.cpus)
	w("@@sysconf")
	w("clk_tck 100")
	w("pagesize 4096")
	w("@@loadavg")
	w("%.2f %.2f %.2f 3/400 12345", h.load1, h.load1*0.8, h.load1*0.5)
	w("@@stat")
	w("cpu  %d %d %d %d %d 0 50 0 0 0", h.cpuTicks[0], h.cpuTicks[1], h.cpuTicks[2], h.cpuTicks[3], h.cpuTicks[4])
	w("@@meminfo")
	w("MemTotal:       16000000 kB")
	w("MemFree:         2000000 kB")
	w("MemAvailable:    8000000 kB")
	w("Buffers:          100000 kB")
	w("Cached:          4000000 kB")
	w("SwapTotal:       2000000 kB")
	w("SwapFree:        %d kB", 2000000-h.swapUsedK)
	w("@@psi_cpu")
	w("some avg10=1.50 avg60=1.00 avg300=0.50 total=1")
	w("@@psi_io")
	w("some avg10=3.25 avg60=1.00 avg300=0.50 total=1")
	w("full avg10=1.00 avg60=1.00 avg300=0.50 total=1")
	w("@@psi_memory")
	w("some avg10=0.00 avg60=0.00 avg300=0.00 total=0")
	w("@@df")
	w("Filesystem     Type  1024-blocks     Used Available Capacity Mounted on")
	used := int64(h.diskPct) * 1000
	w("/dev/sda1      ext4       100000 %d %d %d%% /", used, 100000-used, h.diskPct)
	w("tmpfs          tmpfs        1000        0      1000       0%% /run")
	w("overlay        overlay    100000    50000     50000      50%% /var/lib/docker/overlay2/x/merged")
	w("10.0.0.5:/export nfs4     200000   100000    100000      50%% /mnt/shared data")
	w("@@route")
	w("Iface\tDestination\tGateway \tFlags")
	w("ens18\t00000000\t0102000A\t0003")
	w("@@netdev")
	w("Inter-|   Receive")
	w(" face |bytes    packets")
	w("    lo: 100 1 0 0 0 0 0 0 100 1 0 0 0 0 0 0")
	w(" ens18: 123456789 1000 0 0 0 0 0 0 987654321 900 0 0 0 0 0 0")
	w("@@tcp_established")
	w("57")
	w("@@reboot_required")
	w("0")
	w("@@failed_units")
	for _, u := range h.failed {
		w("%s", u)
	}
	w("@@units")
	w("Id=nginx.service")
	w("LoadState=loaded")
	w("ActiveState=%s", h.nginx)
	w("")
	w("Id=mysql.service")
	w("LoadState=not-found")
	w("ActiveState=inactive")
	w("")
	w("Id=redis-server.service")
	w("LoadState=not-found")
	w("ActiveState=inactive")
	w("")
	w("Id=docker.service")
	w("LoadState=loaded")
	w("ActiveState=inactive")
	w("@@php_units")
	w("php8.2-fpm.service loaded active")
	w("php7.4-fpm.service loaded inactive")
	w("@@procs")
	nginxProcs := 4
	if h.nginx != "active" {
		nginxProcs = 0
	}
	w("nginx %d", nginxProcs)
	w("mysqld 1")
	w("mariadbd 0")
	w("redis-server 0")
	w("dockerd 0")
	w("php-fpm 12")
	w("@@php_masters")
	w("/www/server/php/81/etc/php-fpm.conf")
	w("@@bins")
	w("nginx 1")
	w("mysqld 0")
	w("@@procstat")
	w("1 (systemd) S 0 1 1 0 -1 4194560 1 1 1 1 500 300 0 0 20 0 1 0 1 100000 3000 18446744073709551615")
	w("2000 (mysqld) S 1 2000 2000 0 -1 4194560 1 1 1 1 %d 1000 0 0 20 0 30 0 5000 1000000 250000 18446744073709551615", 100000+int(h.cpuTicks[0]/10))
	w("3000 (php-fpm8.2) S 1 3000 3000 0 -1 4194560 1 1 1 1 20000 1000 0 0 20 0 1 0 6000 1000000 30000 18446744073709551615")
	w("3001 (my weird (proc)) S 3000 3000 3000 0 -1 4194560 1 1 1 1 10 10 0 0 20 0 1 0 7000 1000000 1000 18446744073709551615")
	w("999 (sh) S 1 999 999 0 -1 4194560 1 1 1 1 9000000 1 0 0 20 0 1 0 8639000 1000 100 18446744073709551615")
	w("1000 (cat) R 999 999 999 0 -1 4194560 1 1 1 1 9000000 1 0 0 20 0 1 0 8639000 1000 100 18446744073709551615")
	w("@@end")
	return b.String()
}

// ---------- parser ----------

func TestParseAndBuildMetrics(t *testing.T) {
	h := &fakeHost{load1: 4.2, cpus: 8, cpuTicks: [5]uint64{1000, 0, 500, 10000, 100}, diskPct: 83, nginx: "active", failed: []string{"foo.service"}}
	snap, err := parseSections(renderOutput("10.0.0.1", h))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	m, next := buildMetrics(snap, nil)
	if m.CPUPct != nil || m.IowaitPct != nil {
		t.Fatalf("first round must have null cpu/iowait (no delta), got %v %v", m.CPUPct, m.IowaitPct)
	}
	if *m.Load1 != 4.2 || *m.CPUCount != 8 || *m.LoadPerCore != 0.53 {
		t.Fatalf("load fields wrong: %v %v %v", *m.Load1, *m.CPUCount, *m.LoadPerCore)
	}
	if *m.MemTotalBytes != 16000000*1024 || *m.MemUsedBytes != 8000000*1024 {
		t.Fatalf("mem wrong: %d %d", *m.MemTotalBytes, *m.MemUsedBytes)
	}
	if *m.PSIIOSomePct != 3.3 && *m.PSIIOSomePct != 3.2 {
		t.Fatalf("psi io wrong: %v", *m.PSIIOSomePct)
	}
	if len(m.Disks) != 2 {
		t.Fatalf("expected / and NFS mount (tmpfs/overlay excluded), got %+v", m.Disks)
	}
	if m.Disks[1].Mount != "/mnt/shared data" || m.Disks[1].FSType != "nfs4" {
		t.Fatalf("NFS mount with space parsed wrong: %+v", m.Disks[1])
	}
	if *m.DiskMaxPct != 83 {
		t.Fatalf("disk max pct: %v", *m.DiskMaxPct)
	}
	if *m.NetIface != "ens18" || *m.NetRxBytesTotal != 123456789 || *m.NetTxBytesTotal != 987654321 {
		t.Fatalf("net wrong")
	}
	if *m.TCPEstablished != 57 || *m.RebootRequired {
		t.Fatalf("tcp/reboot wrong")
	}
	if len(m.FailedUnits) != 1 || m.FailedUnits[0] != "foo.service" {
		t.Fatalf("failed units: %v", m.FailedUnits)
	}
	want := map[string]string{"nginx": "active", "mysql": "active", "redis": "not_installed", "docker": "inactive", "php_fpm": "active"}
	for k, v := range want {
		if m.Services[k] != v {
			t.Fatalf("service %s = %s, want %s (all: %v)", k, m.Services[k], v, m.Services)
		}
	}
	if len(m.PHPFPMVersions) != 3 {
		t.Fatalf("php versions: %+v", m.PHPFPMVersions)
	}
	for _, p := range m.TopProcesses {
		if p.PID == 999 || p.PID == 1000 {
			t.Fatalf("collector's own processes must be excluded: %+v", m.TopProcesses)
		}
		if strings.Contains(p.Comm, "/") {
			t.Fatalf("comm must be program name only: %q", p.Comm)
		}
	}
	if m.TopProcesses[0].Comm != "mysqld" {
		t.Fatalf("expected mysqld on top, got %+v", m.TopProcesses)
	}
	// Tier 2 reserved fields are present and null.
	b, _ := json.Marshal(m)
	for _, f := range []string{`"nginx_active_connections":null`, `"mysql_threads_connected":null`, `"cpu_pct":null`, `"apt_security":null`} {
		if !strings.Contains(string(b), f) {
			t.Fatalf("missing %s in %s", f, b)
		}
	}

	// Second round: CPU deltas appear.
	h.cpuTicks[0] += 12000
	h.cpuTicks[4] += 2400
	h.cpuTicks[3] += 9600
	snap2, _ := parseSections(renderOutput("10.0.0.1", h))
	m2, _ := buildMetrics(snap2, next)
	if m2.CPUPct == nil || *m2.CPUPct != 50 || *m2.IowaitPct != 10 {
		t.Fatalf("cpu delta wrong: cpu=%v iowait=%v", m2.CPUPct, m2.IowaitPct)
	}
}

func TestParseRejectsTruncatedOutput(t *testing.T) {
	if _, err := parseSections("@@format 1\n@@loadavg\n1 1 1 1/1 1\n"); err == nil {
		t.Fatal("expected parse_error for truncated output")
	}
	if _, err := parseSections("garbage"); err == nil {
		t.Fatal("expected parse_error")
	}
}

func TestCollectorScriptIsReadOnly(t *testing.T) {
	// Guard against accidental writes / dangerous commands in the embedded script.
	for _, bad := range []string{" > /", ">>", " rm ", "tee ", "mkdir", "touch ", "kill ", "systemctl restart", "systemctl start", "systemctl stop", "sleep "} {
		if strings.Contains(collectorScript, bad) {
			t.Fatalf("collector.sh contains forbidden token %q", bad)
		}
	}
}

// ---------- collector with realistic host layout ----------

type testEnv struct {
	st  *store.Store
	c   *Collector
	fr  *fakeRunner
	now time.Time
	uid int64
	mu  sync.Mutex
}

func (e *testEnv) clock() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.now }
func (e *testEnv) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	u, err := st.CreateUser("admin", "x")
	if err != nil {
		t.Fatal(err)
	}
	add := func(name, group, addr string) {
		if _, err := st.CreateHost(&store.Host{UserID: u.ID, Name: name, GroupName: group, Hostname: addr, Port: 22, Username: "root", AuthType: "password", PasswordEnc: "x", Notes: "NOTE_SECRET"}); err != nil {
			t.Fatal(err)
		}
	}
	// Mirrors the production layout (2026-12-20).
	add("192.0.2.199 Ubuntu", "tn", "192.0.2.199")
	add("192.0.2.51 備用", "tn", "192.0.2.51")
	add("198.51.100.32 OMV", "tn", "198.51.100.32")
	for _, n := range []string{"69", "70", "71", "72", "73", "74", "75"} {
		add(n+"寶塔", "tn / bt", "192.0.2."+n)
		add("192.0.2."+n+" site A", "tn / bt / "+n, "192.0.2."+n)
		add("192.0.2."+n+" site B", "tn / bt / "+n, "192.0.2."+n)
	}
	add("83寶塔", "tn / bt", "203.0.113.83")
	add("203.0.113.83 VOIP", "tn / bt / 83", "203.0.113.83")
	add("備用寶塔", "tn / bt", "192.0.2.53")
	for i, n := range []string{"schooldb1", "schooldb2", "schooldb3", "schooldb4", "schooldb5"} {
		add(fmt.Sprintf("192.0.2.%d-%s", 79+i, n), "tn / 集中式", fmt.Sprintf("192.0.2.%d", 79+i))
	}
	add("192.0.2.84-schoolweb3", "tn / 集中式", "192.0.2.84")
	add("192.0.2.85-schoolweb4", "tn / 集中式", "192.0.2.85")
	add("192.0.2.88-matrix", "tn / 集中式", "192.0.2.88")
	add("192.0.2.88-schoolweb", "tn / 集中式", "192.0.2.88")
	add("192.0.2.89-schoolweb2", "tn / 集中式", "192.0.2.89")
	add("客戶 schoolweb", "客戶 / 甲", "192.168.0.12")

	t.Setenv("WEBTERM_METRICS_EXCLUDE", "192.0.2.199, 192.0.2.51 192.0.2.53")
	e := &testEnv{st: st, fr: newFakeRunner(), now: time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local), uid: u.ID}
	e.c = New(st, e.fr)
	e.c.SetClock(e.clock)
	if err := e.c.Init(); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *testEnv) collect(t *testing.T, addr string) HostStatus {
	t.Helper()
	ep := addr + ":22"
	if !e.c.CollectNow(context.Background(), ep, e.uid) {
		t.Fatalf("CollectNow(%s) refused", ep)
	}
	hs, ok := e.c.StatusFor(e.uid, ep)
	if !ok {
		t.Fatalf("no status for %s", ep)
	}
	return hs
}

func TestTargetsMatchSpecScope(t *testing.T) {
	e := newTestEnv(t)
	st := e.c.Statuses()
	if len(st) != 18 {
		names := []string{}
		for _, s := range st {
			names = append(names, s.EndpointKey)
		}
		t.Fatalf("expected 18 endpoints, got %d: %v", len(st), names)
	}
	fast := 0
	for _, s := range st {
		for _, ex := range []string{"192.0.2.199", "192.0.2.51", "192.0.2.53", "192.168.0.12"} {
			if s.Address == ex {
				t.Fatalf("%s must not be monitored", ex)
			}
		}
		if s.Fast {
			fast++
			if s.Interval != 30*time.Second {
				t.Fatalf("集中式 interval should be 30s, got %v", s.Interval)
			}
		} else if s.Interval != 60*time.Second {
			t.Fatalf("other interval should be 60s, got %v", s.Interval)
		}
		if s.Address == "192.0.2.74" {
			if s.Name != "74寶塔" || len(s.HostIDs) != 3 {
				t.Fatalf("canonical item for .74 should be the shallowest group item: %s %v", s.Name, s.HostIDs)
			}
		}
		if s.Address == "192.0.2.88" && s.Name != "192.0.2.88-matrix" {
			t.Fatalf(".88 canonical should be the lowest id (matrix), got %s", s.Name)
		}
	}
	if fast != 9 {
		t.Fatalf("expected 9 fast (集中式) endpoints, got %d", fast)
	}

	// Exclusion list is configurable.
	s := e.c.Settings()
	s.ExcludedAddresses = append(s.ExcludedAddresses, "198.51.100.32")
	if _, err := e.c.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	if n := len(e.c.Statuses()); n != 17 {
		t.Fatalf("after excluding OMV expected 17, got %d", n)
	}
	reloaded, _ := LoadSettings(e.st)
	if len(reloaded.ExcludedAddresses) != 4 {
		t.Fatalf("settings not persisted: %v", reloaded.ExcludedAddresses)
	}
}

func TestFailureBackoffIsolatedPerHost(t *testing.T) {
	e := newTestEnv(t)
	e.fr.get("192.0.2.84").err = &CollectError{ErrSSHUnreachable, "connection refused"}

	for i := 1; i <= 3; i++ {
		hs := e.collect(t, "192.0.2.84")
		if hs.OK || hs.ErrorCode != ErrSSHUnreachable || hs.ConsecutiveFailures != i {
			t.Fatalf("round %d: ok=%v code=%s fails=%d", i, hs.OK, hs.ErrorCode, hs.ConsecutiveFailures)
		}
		ok := e.collect(t, "192.0.2.85")
		if !ok.OK || ok.ConsecutiveFailures != 0 {
			t.Fatalf("other host must be unaffected: %+v", ok)
		}
		e.advance(30 * time.Second)
	}
	hs, _ := e.c.StatusFor(e.uid, "192.0.2.84:22")
	if !hs.InBackoff {
		t.Fatal("expected backoff after 3 failures")
	}
	if d := hs.NextAttemptAt.Sub(*hs.CollectedAt); d < 299*time.Second || d > 301*time.Second {
		t.Fatalf("backoff next attempt should be +5m, got %v", d)
	}
	// host_unreachable critical alert fired once.
	alerts, _ := e.st.ListMetricAlerts(e.uid, time.Time{}, "firing", 50)
	if len(alerts) != 1 || alerts[0].Rule != RuleHostUnreachable || alerts[0].Severity != "critical" {
		t.Fatalf("expected one host_unreachable alert, got %+v", alerts)
	}
	// Recovery resets everything.
	e.fr.get("192.0.2.84").err = nil
	hs = e.collect(t, "192.0.2.84")
	if !hs.OK || hs.ConsecutiveFailures != 0 || hs.InBackoff {
		t.Fatalf("recovery failed: %+v", hs)
	}
	alerts, _ = e.st.ListMetricAlerts(e.uid, time.Time{}, "", 50)
	if alerts[0].State != "resolved" || alerts[0].ResolvedAt == nil {
		t.Fatalf("unreachable alert should resolve on success: %+v", alerts[0])
	}
}

func TestLoadAlertLifecycleWithHysteresis(t *testing.T) {
	e := newTestEnv(t)
	addr := "192.0.2.84" // 30 s interval → 3 min = 6 samples
	fh := e.fr.get(addr)
	fh.load1 = 0.5
	e.collect(t, addr)
	e.advance(30 * time.Second)

	fh.load1 = 16 // 2.0 / core: above warning 1.5, below critical 2.5
	var fired *store.MetricAlert
	for i := 1; i <= 8; i++ {
		e.collect(t, addr)
		firing, _ := e.st.ListMetricAlerts(e.uid, time.Time{}, "firing", 50)
		if i < 6 && len(firing) > 0 {
			t.Fatalf("fired too early at sample %d", i)
		}
		if i >= 6 {
			if len(firing) != 1 {
				t.Fatalf("sample %d: expected exactly 1 firing alert (no duplicates), got %d", i, len(firing))
			}
			fired = &firing[0]
		}
		e.advance(30 * time.Second)
	}
	if fired.Rule != RuleLoadWarn || fired.Severity != "warning" {
		t.Fatalf("unexpected alert %+v", fired)
	}
	msg := FormatAlertMessage(*fired, e.clock())
	if !strings.Contains(msg, "load/核心 2.0") || !strings.Contains(msg, "load 16.0 / 8 核") || !strings.Contains(msg, "已持續") {
		t.Fatalf("message format: %s", msg)
	}
	var ctx map[string]any
	if err := json.Unmarshal([]byte(fired.ContextJSON), &ctx); err != nil || ctx["top_processes"] == nil {
		t.Fatalf("context snapshot missing: %s", fired.ContextJSON)
	}

	// Hysteresis: 1.3/core is below trigger (1.5) but above resolve level (1.2) → stays firing.
	fh.load1 = 10.4
	for i := 0; i < 3; i++ {
		e.collect(t, addr)
		e.advance(30 * time.Second)
	}
	if firing, _ := e.st.ListMetricAlerts(e.uid, time.Time{}, "firing", 50); len(firing) != 1 {
		t.Fatalf("should stay firing inside hysteresis band, got %d", len(firing))
	}
	// Drop well below → resolved after 2 clear samples.
	fh.load1 = 2
	e.collect(t, addr)
	e.advance(30 * time.Second)
	e.collect(t, addr)
	all, _ := e.st.ListMetricAlerts(e.uid, time.Time{}, "", 50)
	if len(all) != 1 || all[0].State != "resolved" {
		t.Fatalf("expected the single alert resolved, got %+v", all)
	}
	if all[0].PeakValue < 2.0 {
		t.Fatalf("peak not tracked: %v", all[0].PeakValue)
	}
	// A new spike creates a new event (not reopening the old one).
	fh.load1 = 30 // 3.75/core → both warning and critical
	for i := 0; i < 6; i++ {
		e.advance(30 * time.Second)
		e.collect(t, addr)
	}
	firing, _ := e.st.ListMetricAlerts(e.uid, time.Time{}, "firing", 50)
	rules := map[string]bool{}
	for _, a := range firing {
		rules[a.Rule] = true
	}
	if !rules[RuleLoadWarn] || !rules[RuleLoadCrit] || len(firing) != 2 {
		t.Fatalf("expected new warning+critical events, got %+v", firing)
	}
}

func TestDiskFailedUnitsAndServiceAlerts(t *testing.T) {
	e := newTestEnv(t)
	addr := "192.0.2.69"
	fh := e.fr.get(addr)
	fh.diskPct = 96 // defaults 90 / 95
	fh.failed = []string{"php7.4-fpm.service"}
	fh.nginx = "failed"
	e.collect(t, addr)
	firing, _ := e.st.ListMetricAlerts(e.uid, time.Time{}, "firing", 50)
	rules := map[string]string{}
	for _, a := range firing {
		rules[a.Rule] = a.Severity
	}
	for rule, sev := range map[string]string{RuleDiskWarn: "warning", RuleDiskCrit: "critical", RuleFailedUnits: "warning", RuleServiceFailed: "critical"} {
		if rules[rule] != sev {
			t.Fatalf("expected %s/%s, got %v", rule, sev, rules)
		}
	}
	for _, a := range firing {
		if a.Rule == RuleDiskCrit {
			if m := FormatAlertMessage(a, e.clock()); !strings.Contains(m, "磁碟 / 使用率 96.0%（門檻 95%）") {
				t.Fatalf("disk message: %s", m)
			}
		}
	}
	// Recover.
	fh.diskPct, fh.failed, fh.nginx = 50, nil, "active"
	for i := 0; i < 2; i++ {
		e.advance(time.Minute)
		e.collect(t, addr)
	}
	if firing, _ := e.st.ListMetricAlerts(e.uid, time.Time{}, "firing", 50); len(firing) != 0 {
		t.Fatalf("all should resolve, still firing: %+v", firing)
	}
}

func TestHistoryRollupAndRestore(t *testing.T) {
	e := newTestEnv(t)
	addr := "192.0.2.84"
	fh := e.fr.get(addr)
	// 2 hours of 30 s samples with a short spike.
	for i := 0; i < 240; i++ {
		fh.load1 = 2
		if i == 200 {
			fh.load1 = 40
		}
		e.collect(t, addr)
		e.advance(30 * time.Second)
	}
	pts, err := e.st.QueryMetricHistory(e.uid, addr+":22", e.clock().Add(-24*time.Hour), 5*time.Minute, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) < 24 || len(pts) > 26 {
		t.Fatalf("expected ~24 five-minute buckets, got %d", len(pts))
	}
	li := store.MetricColIndex["load_per_core"]
	foundSpike := false
	for _, p := range pts {
		if p.LoadPerCoreMax == nil || p.Values[li] == nil || *p.LoadPerCoreMax < *p.Values[li] {
			t.Fatalf("max must be >= avg")
		}
		if *p.LoadPerCoreMax == 5 && *p.Values[li] < 1 {
			foundSpike = true
		}
	}
	if !foundSpike {
		t.Fatal("spike must be visible in load_per_core_max while hidden in the average")
	}

	// Restart: a new collector restores latest state and firing alerts without duplicating.
	firingBefore, _ := e.st.ListMetricAlerts(e.uid, time.Time{}, "firing", 50)
	c2 := New(e.st, e.fr)
	c2.SetClock(e.clock)
	if err := c2.Init(); err != nil {
		t.Fatal(err)
	}
	hs, _ := c2.StatusFor(e.uid, addr+":22")
	if hs.CollectedAt == nil || hs.Metrics == nil || !hs.OK {
		t.Fatalf("latest state not restored: %+v", hs)
	}
	c2.CollectNow(context.Background(), addr+":22", e.uid)
	firingAfter, _ := e.st.ListMetricAlerts(e.uid, time.Time{}, "firing", 50)
	if len(firingAfter) != len(firingBefore) {
		t.Fatalf("restart duplicated alerts: before %d after %d", len(firingBefore), len(firingAfter))
	}
	hs, _ = c2.StatusFor(e.uid, addr+":22")
	var m Metrics
	_ = json.Unmarshal(hs.Metrics, &m)
	if m.CPUPct == nil {
		t.Fatal("cpu delta should survive restart (CPU snapshot persisted)")
	}

	// Rollup: pretend 8 days passed.
	rolled, deleted, err := e.st.RollupAndPruneMetrics(e.clock().Add(8*24*time.Hour), 7*24*time.Hour, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if deleted < 240 || rolled < 24 {
		t.Fatalf("rollup: rolled=%d deleted=%d", rolled, deleted)
	}
	rp, err := e.st.QueryMetricHistory(e.uid, addr+":22", e.clock().Add(-30*24*time.Hour), 6*time.Hour, true)
	if err != nil || len(rp) == 0 {
		t.Fatalf("rollup query: %v %d", err, len(rp))
	}
	if rp[0].LoadPerCoreMax == nil || *rp[0].LoadPerCoreMax != 5 {
		t.Fatalf("rollup must keep bucket max, got %v", rp[0].LoadPerCoreMax)
	}
}

func TestSchedulerStaggersAndRespectsConcurrency(t *testing.T) {
	e := newTestEnv(t)
	// Real clock for scheduling math, but no goroutine loop: call dispatch directly.
	block := make(chan struct{})
	var mu sync.Mutex
	maxPar, cur := 0, 0
	br := &blockingRunner{inner: e.fr, block: block, onEnter: func(d int) {
		mu.Lock()
		cur += d
		if cur > maxPar {
			maxPar = cur
		}
		mu.Unlock()
	}}
	e.c.runner = br
	// All targets due now.
	e.advance(2 * time.Minute)
	e.c.dispatch(context.Background(), e.clock())
	time.Sleep(50 * time.Millisecond)
	h := e.c.Health()
	if h.InFlight != 3 || h.QueueBacklog != 15 {
		t.Fatalf("expected 3 in flight and 15 queued, got %d / %d", h.InFlight, h.QueueBacklog)
	}
	close(block)
	e.c.wg.Wait()
	if maxPar > 3 {
		t.Fatalf("concurrency exceeded: %d", maxPar)
	}

	// Initial schedule is staggered (not all due in the same second).
	e2 := newTestEnv(t)
	seen := map[int64]int{}
	for _, s := range e2.c.Statuses() {
		seen[s.NextAttemptAt.Unix()]++
	}
	for sec, n := range seen {
		if n > 2 {
			t.Fatalf("%d targets scheduled at the same second %d", n, sec)
		}
	}
}

type blockingRunner struct {
	inner   Runner
	block   chan struct{}
	onEnter func(int)
}

func (b *blockingRunner) Run(ctx context.Context, t RunTarget) (string, error) {
	b.onEnter(1)
	defer b.onEnter(-1)
	<-b.block
	return b.inner.Run(ctx, t)
}
func (b *blockingRunner) Forget(string)        {}
func (b *blockingRunner) Close()               {}
func (b *blockingRunner) OpenConnections() int { return 0 }

func TestClassifyErrors(t *testing.T) {
	cases := map[string]string{
		"無法連線至 1.2.3.4:22: ssh: handshake failed: ssh: unable to authenticate, attempted methods [none password]": ErrSSHAuthFailed,
		"無法連線至 1.2.3.4:22: dial tcp 1.2.3.4:22: i/o timeout":                                                      ErrSSHTimeout,
		"無法連線至 1.2.3.4:22: dial tcp 1.2.3.4:22: connect: connection refused":                                      ErrSSHUnreachable,
		"無法連線至 1.2.3.4:22: dial tcp 1.2.3.4:22: connect: no route to host":                                        ErrSSHUnreachable,
		"解密密碼失敗": ErrCollector,
	}
	for msg, want := range cases {
		got := classify(fmt.Errorf("%s", msg)).(*CollectError).Code
		if got != want {
			t.Errorf("%q → %s, want %s", msg, got, want)
		}
	}
}

func TestShortNameAndDuration(t *testing.T) {
	if ShortName("192.0.2.84-schoolweb3") != "schoolweb3" || ShortName("74寶塔") != "74寶塔" {
		t.Fatal("ShortName")
	}
	if formatDuration(3*time.Minute+10*time.Second) != "3 分鐘" || formatDuration(65*time.Minute) != "1 小時 5 分鐘" {
		t.Fatal("formatDuration")
	}
}

func TestAlertsSuppressedDuringMaintenance(t *testing.T) {
	e := newTestEnv(t)
	addr := "192.0.2.84"
	maint := true
	e.c.SetMaintenanceFunc(func(_ int64, ep string) string {
		if maint && ep == addr+":22" {
			return "reboot job act_x"
		}
		return ""
	})
	// Host unreachable for 5 rounds during the reboot → no host_unreachable alert.
	e.fr.get(addr).err = &CollectError{ErrSSHUnreachable, "connection refused"}
	for i := 0; i < 5; i++ {
		e.collect(t, addr)
		e.advance(30 * time.Second)
	}
	if firing, _ := e.st.ListMetricAlerts(e.uid, time.Time{}, "firing", 50); len(firing) != 0 {
		t.Fatalf("alerts must be suppressed during maintenance: %+v", firing)
	}
	hs, _ := e.c.StatusFor(e.uid, addr+":22")
	if hs.Maintenance == "" {
		t.Fatal("status should expose maintenance reason")
	}
	// Maintenance over, still down → alert fires normally.
	maint = false
	e.collect(t, addr)
	if firing, _ := e.st.ListMetricAlerts(e.uid, time.Time{}, "firing", 50); len(firing) != 1 || firing[0].Rule != RuleHostUnreachable {
		t.Fatalf("after maintenance: %+v", firing)
	}
}

func firingByRule(t *testing.T, e *testEnv, ep string) map[string]store.MetricAlert {
	t.Helper()
	all, _ := e.st.ListMetricAlerts(e.uid, time.Time{}, "firing", 200)
	out := map[string]store.MetricAlert{}
	for _, a := range all {
		if a.EndpointKey == ep {
			out[a.Rule] = a
		}
	}
	return out
}

// 待修改清單第 1 項：預設 90/95；改門檻後，不再符合的舊事件標記 resolved（不刪除），仍符合的更新門檻與訊息數字。
func TestDiskThresholdChangeResolvesOutdatedEvents(t *testing.T) {
	e := newTestEnv(t)
	if s := e.c.Settings(); s.Alerts.DiskWarn != 90 || s.Alerts.DiskCrit != 95 {
		t.Fatalf("defaults should be 90/95, got %g/%g", s.Alerts.DiskWarn, s.Alerts.DiskCrit)
	}
	// Old thresholds 80/90 produce events.
	s := e.c.Settings()
	s.Alerts.DiskWarn, s.Alerts.DiskCrit = 80, 90
	if _, err := e.c.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	a, b := "192.0.2.69", "192.0.2.70"
	e.fr.get(a).diskPct = 85
	e.fr.get(b).diskPct = 92
	e.collect(t, a)
	e.collect(t, b)
	if f := firingByRule(t, e, a+":22"); len(f) != 1 || f[RuleDiskWarn].Threshold != 80 {
		t.Fatalf("A: %+v", f)
	}
	if f := firingByRule(t, e, b+":22"); f[RuleDiskWarn].ID == 0 || f[RuleDiskCrit].ID == 0 {
		t.Fatalf("B: %+v", f)
	}

	// Back to 90/95 with no new sample: outdated events resolve immediately.
	s.Alerts.DiskWarn, s.Alerts.DiskCrit = 90, 95
	if _, err := e.c.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	if f := firingByRule(t, e, a+":22"); len(f) != 0 {
		t.Fatalf("A (85%%) should be resolved under 90/95: %+v", f)
	}
	fb := firingByRule(t, e, b+":22")
	if _, ok := fb[RuleDiskCrit]; ok {
		t.Fatalf("B critical (92%% < 95) should be resolved: %+v", fb)
	}
	w, ok := fb[RuleDiskWarn]
	if !ok || w.Threshold != 90 {
		t.Fatalf("B warning (92%% >= 90) should stay firing with threshold 90: %+v", fb)
	}
	if m := FormatAlertMessage(w, e.clock()); !strings.Contains(m, "（門檻 90%）") {
		t.Fatalf("message should show the new threshold: %s", m)
	}
	// Resolved, not deleted.
	res, _ := e.st.ListMetricAlerts(e.uid, time.Time{}, "resolved", 50)
	if len(res) != 2 {
		t.Fatalf("expected 2 resolved events kept in history, got %d", len(res))
	}
	// Next sample does not re-fire or duplicate.
	e.advance(time.Minute)
	e.collect(t, a)
	e.collect(t, b)
	if f := firingByRule(t, e, a+":22"); len(f) != 0 {
		t.Fatalf("A re-fired: %+v", f)
	}
	if f := firingByRule(t, e, b+":22"); len(f) != 1 || f[RuleDiskWarn].ID != w.ID {
		t.Fatalf("B should keep the same warning: %+v", f)
	}
	// Invalid combination refused.
	s.Alerts.DiskWarn, s.Alerts.DiskCrit = 96, 95
	if _, err := e.c.ApplySettings(s); err == nil {
		t.Fatal("warning >= critical must be refused")
	}
}

// Settings saved by an older version with the old defaults are upgraded on start,
// and firing events from before the upgrade are reconciled on Init (even for
// hosts that are not collected before the reconcile).
func TestDiskSettingsMigrationOnInit(t *testing.T) {
	e := newTestEnv(t)
	old := DefaultSettings()
	old.Alerts.DiskWarn, old.Alerts.DiskCrit = 80, 90
	raw := strings.Replace(old.JSON(), `"settings_version":2,`, "", 1)
	if err := e.st.SaveMetricsSettingsJSON(raw); err != nil {
		t.Fatal(err)
	}
	ep := "192.0.2.71:22"
	stale := &store.MetricAlert{UserID: e.uid, EndpointKey: ep, HostPublicID: "x", Name: "71寶塔", Rule: RuleDiskWarn, Severity: "warning",
		Value: 86, PeakValue: 86, Threshold: 80, Detail: "/", StartedAt: e.clock().Add(-time.Hour), UpdatedAt: e.clock()}
	if err := e.st.InsertMetricAlert(stale); err != nil {
		t.Fatal(err)
	}
	// Hand-tuned values are kept.
	custom := DefaultSettings()
	custom.Alerts.DiskWarn, custom.Alerts.DiskCrit = 85, 97
	if got, _ := ParseSettings(strings.Replace(custom.JSON(), `"settings_version":2,`, "", 1)); got.Alerts.DiskWarn != 85 || got.Alerts.DiskCrit != 97 {
		t.Fatalf("custom thresholds must survive migration: %+v", got.Alerts)
	}

	c2 := New(e.st, e.fr)
	c2.SetClock(e.clock)
	if err := c2.Init(); err != nil {
		t.Fatal(err)
	}
	if s := c2.Settings(); s.Alerts.DiskWarn != 90 || s.Alerts.DiskCrit != 95 {
		t.Fatalf("migrated settings: %+v", s.Alerts)
	}
	saved, _ := e.st.GetMetricsSettingsJSON()
	if NeedsMigration(saved) {
		t.Fatalf("migrated settings not persisted: %s", saved)
	}
	if f := firingByRule(t, e, ep); len(f) != 0 {
		t.Fatalf("stale 80%%-threshold event should be resolved on start: %+v", f)
	}
}

// Read-only snapshot mounts are always 100% full: they are not collected (no false disk alerts).
func TestParseDFSkipsSnapshotMounts(t *testing.T) {
	disks := parseDF([]string{
		"Filesystem Type 1024-blocks Used Available Capacity Mounted on",
		"/dev/sda1 ext4 1000 500 500 50% /",
		"nas:/vol nfs4 1000 900 100 90% /data",
		"nas:/vol/.snapshot nfs4 1000 1000 0 100% /data/.snapshot",
		"/dev/sdb btrfs 1000 1000 0 100% /.snapshots",
	})
	if len(disks) != 2 || disks[0].Mount != "/" || disks[1].Mount != "/data" {
		t.Fatalf("snapshot mounts must be skipped: %+v", disks)
	}
}
