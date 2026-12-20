package api

// 第三期：具名寫入動作 — job lifecycle and HTTP handlers.
//
// Execution model on the host:
//   - sync actions (service-*, move-file, logrotate-debug, reboot issue, probe)
//     run the embedded remediation.sh through `sh -s -- direct …` (as root or `sudo -n`).
//   - apt-update / apt-upgrade are launched detached (systemd-run, or setsid+nohup)
//     from /var/lib/webterm-actions/<job>.sh, writing <job>.log/.pid/.rc there,
//     so an SSH drop, a WebTerm restart or a WebTerm-side timeout never kills
//     dpkg half-way. WebTerm polls the files over SSH.

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"webterm/internal/auth"
	"webterm/internal/metrics"
	"webterm/internal/store"
)

//go:embed remediation.sh
var remediationScript string

const outputTailBytes = 8192

// Timing knobs (overridden in tests).
type remediationTiming struct {
	PollInterval         time.Duration // detached job polling
	RebootInitialWait    time.Duration // after reboot issued+delay, before first probe
	RebootProbeInterval  time.Duration
	LateRecoveryInterval time.Duration
	LateRecoveryMax      time.Duration
	MaintenanceGrace     time.Duration // alert suppression after a reboot job ends
	RecoveryOverride     time.Duration // tests only: replaces settings.RebootRecoverySec when > 0
}

func defaultRemediationTiming() remediationTiming {
	return remediationTiming{
		PollInterval:         5 * time.Second,
		RebootInitialWait:    20 * time.Second,
		RebootProbeInterval:  15 * time.Second,
		LateRecoveryInterval: time.Minute,
		LateRecoveryMax:      6 * time.Hour,
		MaintenanceGrace:     5 * time.Minute,
	}
}

type remediationManager struct {
	mu          sync.Mutex
	cond        *sync.Cond
	runningW    int               // running write jobs (global concurrency)
	limit       int               // global concurrency
	busy        map[string]string // endpoint key → job id (queued/running write job)
	done        map[string]chan struct{}
	maintenance map[string]time.Time // endpoint key → suppress alerts until
	maintReason map[string]string
	createRL    *tokenRateLimiter
	timing      remediationTiming
}

func newRemediationManager() *remediationManager {
	m := &remediationManager{
		limit: 2, busy: map[string]string{}, done: map[string]chan struct{}{},
		maintenance: map[string]time.Time{}, maintReason: map[string]string{},
		createRL: newTokenRateLimiter(10, 1000), timing: defaultRemediationTiming(),
	}
	m.cond = sync.NewCond(&m.mu)
	return m
}

func (m *remediationManager) setLimits(r RemediationSettings) {
	m.mu.Lock()
	m.limit = r.GlobalConcurrency
	if m.createRL.perMin != r.JobsPerTokenPerMin {
		m.createRL = newTokenRateLimiter(r.JobsPerTokenPerMin, 1000)
	}
	m.cond.Broadcast()
	m.mu.Unlock()
}

func (m *remediationManager) acquireSlot() {
	m.mu.Lock()
	for m.runningW >= m.limit {
		m.cond.Wait()
	}
	m.runningW++
	m.mu.Unlock()
}

func (m *remediationManager) releaseSlot() {
	m.mu.Lock()
	m.runningW--
	m.cond.Broadcast()
	m.mu.Unlock()
}

func (m *remediationManager) setMaintenance(ep string, until time.Time, reason string) {
	m.mu.Lock()
	m.maintenance[ep] = until
	m.maintReason[ep] = reason
	m.mu.Unlock()
}

// MaintenanceReason is used by the metrics collector to suppress alerts for
// hosts being rebooted (§7).
func (m *remediationManager) MaintenanceReason(_ int64, endpointKey string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	until, ok := m.maintenance[endpointKey]
	if !ok {
		return ""
	}
	if time.Now().After(until) {
		delete(m.maintenance, endpointKey)
		delete(m.maintReason, endpointKey)
		return ""
	}
	return m.maintReason[endpointKey]
}

func endpointKeyOf(h *store.Host) string { return metrics.EndpointKey(h) }

// ---------- remote primitives ----------

const privWrap = `if [ "$(id -u)" = 0 ]; then exec sh -s -- "$@"; ` +
	`elif command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then exec sudo -n sh -s -- "$@"; ` +
	`else echo "@@error permission_denied"; echo "@@exit 1"; fi`

const launchScript = `J="$1"; A="$2"; D=/var/lib/webterm-actions
if [ "$(id -u)" = 0 ]; then S=""; elif command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then S="sudo -n"; else echo "@@error permission_denied"; exit 0; fi
$S mkdir -p "$D" && $S chmod 700 "$D" || { echo "@@error launch_failed"; exit 0; }
$S sh -c 'umask 077; cat > "$1"' sh "$D/$J.sh" || { echo "@@error launch_failed"; exit 0; }
if command -v systemd-run >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
  $S systemd-run --quiet --collect --unit="webterm-$J" sh "$D/$J.sh" run "$J" "$A" >/dev/null 2>&1 || { echo "@@error launch_failed"; exit 0; }
else
  $S setsid nohup sh "$D/$J.sh" run "$J" "$A" >/dev/null 2>&1 </dev/null &
fi
i=0; while [ $i -lt 20 ] && ! $S test -f "$D/$J.pid"; do sleep 0.2; i=$((i+1)); done
if $S test -f "$D/$J.pid"; then echo "@@launched"; else echo "@@error launch_failed"; fi`

const pollScript = `J="$1"
if [ "$(id -u)" = 0 ]; then S=""; elif command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then S="sudo -n"; else echo "@@error permission_denied"; exit 0; fi
$S sh -c 'D=/var/lib/webterm-actions; J="$1"
[ -f "$D/$J.rc" ] && echo "@@rc $(cat "$D/$J.rc")"
P=""; [ -f "$D/$J.pid" ] && P="$(cat "$D/$J.pid")"
if [ -n "$P" ] && kill -0 "$P" 2>/dev/null; then echo "@@alive"; fi
[ -f "$D/$J.log" ] && echo "@@size $(wc -c < "$D/$J.log")"
echo "@@log"
tail -c 8192 "$D/$J.log" 2>/dev/null' sh "$J"`

type remoteOut struct {
	Stdout string
	RR     remoteRunResult
}

func (s *Server) remoteScript(host *store.Host, command, stdin string, timeout time.Duration) remoteOut {
	out, errb := newLiveBuffer(512*1024), newLiveBuffer(64*1024)
	rr := s.asyncRunner()(context.Background(), host.UserID, host, remoteRunSpec{
		Command: command, Stdin: stdin, Timeout: timeout, Stdout: out, Stderr: errb,
	})
	return remoteOut{Stdout: out.String(), RR: rr}
}

func (s *Server) runDirect(host *store.Host, timeout time.Duration, args ...string) remoteOut {
	cmd := FormatPOSIXArgv(append([]string{"sh", "-c", privWrap, "sh", "direct"}, args...))
	return s.remoteScript(host, cmd, strings.ReplaceAll(remediationScript, "\r", ""), timeout)
}

// parsedOutput collects the protocol lines of remediation.sh.
type parsedOutput struct {
	Results   map[string][]string
	Errors    []string
	Exit      *int
	RC        *int
	Alive     bool
	Size      int
	Issued    bool
	Launched  bool
	Lines     []string // non-protocol lines (human output)
	Extra     map[string][]string
	sawLogTag bool
}

func parseProtocol(out string) parsedOutput {
	p := parsedOutput{Results: map[string][]string{}, Extra: map[string][]string{}}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, "@@") {
			if line != "" || len(p.Lines) > 0 {
				p.Lines = append(p.Lines, line)
			}
			continue
		}
		key, val, _ := strings.Cut(line[2:], " ")
		switch key {
		case "result":
			k, v, _ := strings.Cut(val, "=")
			p.Results[k] = append(p.Results[k], v)
		case "error":
			p.Errors = append(p.Errors, strings.TrimSpace(val))
		case "exit":
			if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
				p.Exit = &n
			}
		case "rc":
			if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
				p.RC = &n
			}
		case "alive":
			p.Alive = true
		case "size":
			p.Size, _ = strconv.Atoi(strings.TrimSpace(val))
		case "issued":
			p.Issued = true
		case "launched":
			p.Launched = true
		case "log":
			p.sawLogTag = true
		default:
			p.Extra[key] = append(p.Extra[key], val)
		}
	}
	return p
}

func (p parsedOutput) one(k string) string {
	if v := p.Results[k]; len(v) > 0 {
		return v[len(v)-1]
	}
	return ""
}

func tail8k(lines []string) (string, bool) {
	s := strings.TrimRight(strings.Join(lines, "\n"), "\n")
	if len(s) > outputTailBytes {
		return s[len(s)-outputTailBytes:], true
	}
	return s, false
}

// ---------- job lifecycle ----------

type actionJobRun struct {
	job    *store.ActionJob
	spec   *actionSpec
	params validatedParams
	host   store.Host
}

func newActionJobID() string { return newRequestID("act_") }

func (s *Server) startActionJob(run *actionJobRun) {
	m := s.remediation
	m.mu.Lock()
	ch := make(chan struct{})
	m.done[run.job.ID] = ch
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			if run.spec.Write && m.busy[run.job.EndpointKey] == run.job.ID {
				delete(m.busy, run.job.EndpointKey)
			}
			close(ch)
			delete(m.done, run.job.ID)
			m.mu.Unlock()
		}()
		if run.spec.Write {
			m.acquireSlot()
			defer m.releaseSlot()
		}
		now := time.Now()
		run.job.Status = ActRunning
		run.job.StartedAt = &now
		_ = s.store.UpdateActionJobProgress(run.job)

		switch run.spec.Name {
		case "apt-update", "apt-upgrade":
			s.runDetachedJob(run)
		case "reboot":
			s.runRebootJob(run)
		default:
			s.runSyncJob(run)
		}
		fin := time.Now()
		run.job.FinishedAt = &fin
		if err := s.store.FinishActionJob(run.job); err != nil {
			log.Printf("[actions] 寫入 job 結果失敗 %s: %v", run.job.ID, err)
		}
		exit := run.job.ExitCode
		s.store.AddAPIAuditLog(store.APIAuditLog{
			UserID: run.job.UserID, TokenID: run.job.TokenID, TokenName: run.job.TokenName, IP: run.job.ClientIP,
			Method: "JOB", Endpoint: "/api/v1/jobs/" + run.job.ID, HostPublicID: run.job.HostPublicID, HostName: run.job.HostName,
			ActionSummary: truncateSummary(fmt.Sprintf("action %s finished status=%s params=%s reason=%q", run.job.Action, run.job.Status, run.job.ParamsJSON, run.job.Reason)),
			Decision:      "allowed", ErrorCode: run.job.ErrorCode, ExitCode: exit,
			DurationMs: fin.Sub(*run.job.StartedAt).Milliseconds(),
		})
	}()
}

func setResult(j *store.ActionJob, v any) {
	b, _ := json.Marshal(v)
	j.ResultJSON = string(b)
}

func boolStr(s string) bool { return s == "true" }

// applyCommonOutcome maps connection problems / protocol errors to job fields.
func applyConnError(j *store.ActionJob, rr remoteRunResult) bool {
	switch {
	case rr.DialErr != "" && rr.RemoteProcess == RemoteNotStarted:
		j.Status, j.ErrorCode, j.OutputTail = ActFailed, ErrCodeHostUnreachableAction, rr.DialErr
		return true
	case rr.TimedOut:
		j.Status, j.ErrorCode = ActTimedOut, ErrCodeActionTimedOut
		return true
	}
	return false
}

func (s *Server) runSyncJob(run *actionJobRun) {
	j, vp := run.job, run.params
	timeout := time.Duration(run.spec.TimeoutSec) * time.Second
	var args []string
	switch run.spec.Name {
	case "service-restart", "service-reload":
		args = []string{run.spec.Name, vp.Unit}
	case "move-file":
		args = []string{"move-file", vp.Src, vp.Dst}
	case "logrotate-debug":
		args = []string{"logrotate-debug"}
	}
	ro := s.runDirect(&run.host, timeout, args...)
	p := parseProtocol(ro.Stdout)
	j.OutputTail, j.OutputTruncated = tail8k(p.Lines)
	if applyConnError(j, ro.RR) {
		if ro.RR.TimedOut {
			j.Warnings = "remote_process=" + ro.RR.RemoteProcess
		}
		return
	}
	j.ExitCode = p.Exit
	switch run.spec.Name {
	case "service-restart", "service-reload":
		if p.one("unit") != "" {
			setResult(j, map[string]any{
				"unit": p.one("unit"), "manager": p.one("manager"),
				"active_after": boolStr(p.one("active_after")), "sub_state": p.one("sub_state"),
			})
		}
	case "move-file":
		moved := boolStr(p.one("moved"))
		setResult(j, map[string]any{"src": vp.Src, "dst": vp.Dst, "moved": moved})
	case "logrotate-debug":
		errs := p.Extra["logrotate_error"]
		if errs == nil {
			errs = []string{}
		}
		setResult(j, map[string]any{"error_count": len(errs), "errors": errs})
		// logrotate --debug exits non-zero when it finds config errors; that is a finding, not a job failure.
		if len(p.Errors) == 0 && p.Exit != nil {
			j.Status = ActSucceeded
			return
		}
	}
	switch {
	case len(p.Errors) > 0:
		j.Status, j.ErrorCode = ActFailed, p.Errors[0]
	case p.Exit == nil:
		j.Status, j.ErrorCode = ActFailed, ErrCodeActionFailed
	case *p.Exit != 0:
		j.Status, j.ErrorCode = ActFailed, ErrCodeActionFailed
	case run.spec.Name == "service-restart" || run.spec.Name == "service-reload":
		if boolStr(p.one("active_after")) {
			j.Status = ActSucceeded
		} else {
			j.Status, j.ErrorCode = ActFailed, "not_active_after"
		}
	case run.spec.Name == "move-file" && !boolStr(p.one("moved")):
		j.Status, j.ErrorCode = ActFailed, ErrCodeActionFailed
	default:
		j.Status = ActSucceeded
	}
}

var aptSummaryRe = regexp.MustCompile(`(\d+) upgraded, (\d+) newly installed, (\d+) to remove and (\d+) not upgraded`)

func (s *Server) runDetachedJob(run *actionJobRun) {
	j := run.job
	m := s.remediation
	timeout := time.Duration(run.spec.TimeoutSec) * time.Second
	launchCmd := FormatPOSIXArgv([]string{"sh", "-c", launchScript, "sh", j.ID, run.spec.Name})
	ro := s.remoteScript(&run.host, launchCmd, strings.ReplaceAll(remediationScript, "\r", ""), 60*time.Second)
	lp := parseProtocol(ro.Stdout)
	if applyConnError(j, ro.RR) {
		return
	}
	if !lp.Launched {
		j.Status, j.ErrorCode = ActFailed, ErrCodeLaunchFailed
		if len(lp.Errors) > 0 {
			j.ErrorCode = lp.Errors[0]
		}
		return
	}
	deadline := j.StartedAt.Add(timeout)
	pollCmd := FormatPOSIXArgv([]string{"sh", "-c", pollScript, "sh", j.ID})
	var last parsedOutput
	reached := false
	for {
		time.Sleep(m.timing.PollInterval)
		po := s.remoteScript(&run.host, pollCmd, "", 30*time.Second)
		if po.RR.DialErr == "" && !po.RR.TimedOut {
			p := parseProtocol(po.Stdout)
			last, reached = p, true
			j.OutputTail, j.OutputTruncated = tail8k(p.Lines)
			if p.Size > outputTailBytes {
				j.OutputTruncated = true
			}
			_ = s.store.UpdateActionJobProgress(j)
			if p.RC != nil {
				break
			}
			if !p.Alive && p.RC == nil {
				// Process gone without writing rc: re-check once (rc may be written right after exit).
				time.Sleep(time.Second)
				po2 := s.remoteScript(&run.host, pollCmd, "", 30*time.Second)
				p2 := parseProtocol(po2.Stdout)
				if p2.RC != nil {
					last = p2
					j.OutputTail, j.OutputTruncated = tail8k(p2.Lines)
					break
				}
				if !p2.Alive {
					j.Status, j.ErrorCode = ActFailed, ErrCodeProcessLost
					return
				}
			}
		}
		if time.Now().After(deadline) {
			// Never kill apt/dpkg half-way: leave it running, record the fact and a dpkg --audit check.
			j.Status, j.ErrorCode = ActTimedOut, ErrCodeActionTimedOut
			au := s.runDirect(&run.host, 60*time.Second, "dpkg-audit")
			ap := parseProtocol(au.Stdout)
			audit := []string{}
			for _, l := range ap.Extra["dpkg_audit"] {
				if strings.TrimSpace(l) != "" {
					audit = append(audit, l)
				}
			}
			procs := ap.Extra["apt_process"]
			if procs == nil {
				procs = []string{}
			}
			setResult(j, map[string]any{
				"remote_process": map[bool]string{true: RemoteStillRunning, false: RemoteUnknown}[last.Alive],
				"dpkg_audit":     audit, "dpkg_audit_clean": len(audit) == 0 && au.RR.DialErr == "",
				"apt_processes": procs,
				"note":          "WebTerm 未中止 apt/dpkg；請待其結束後再查 dpkg --audit 與 /var/lib/webterm-actions/" + j.ID + ".log",
			})
			if !reached {
				j.Warnings = "逾時期間無法連線主機"
			}
			return
		}
	}
	rc := *last.RC
	j.ExitCode = &rc
	if rc == 0 {
		j.Status = ActSucceeded
	} else {
		j.Status, j.ErrorCode = ActFailed, ErrCodeActionFailed
		if strings.Contains(j.OutputTail, "Could not get lock") {
			j.ErrorCode = "apt_locked"
		}
	}
	kernels := last.Results["kernel_installed"]
	if kernels == nil {
		kernels = []string{}
	}
	res := map[string]any{
		"reboot_required":   boolStr(last.one("reboot_required")),
		"kernel_running":    last.one("kernel_running"),
		"kernels_installed": kernels,
	}
	if run.spec.Name == "apt-upgrade" {
		summary := last.one("apt_summary")
		if mm := aptSummaryRe.FindStringSubmatch(summary); mm != nil {
			n := func(i int) int { v, _ := strconv.Atoi(mm[i]); return v }
			res["upgraded"], res["newly_installed"], res["removed"], res["not_upgraded"] = n(1), n(2), n(3), n(4)
			if n(3) != 0 {
				j.Warnings = fmt.Sprintf("apt 報告移除 %d 個套件（apt-get upgrade 不應移除套件，請人工檢查）", n(3))
				res["warning"] = j.Warnings
				if j.ErrorCode == "" {
					j.ErrorCode = ErrCodePackagesRemovedUnexpected
				}
			}
		} else {
			res["upgraded"], res["newly_installed"], res["removed"], res["not_upgraded"] = nil, nil, nil, nil
			res["summary_line"] = summary
		}
	} else {
		ne, _ := strconv.Atoi(last.one("apt_errors"))
		nw, _ := strconv.Atoi(last.one("apt_warnings"))
		res["errors"], res["warnings"] = ne, nw
	}
	setResult(j, res)
}

func (s *Server) probeHost(host *store.Host) (bootID, kernel string, ok bool) {
	ro := s.runDirect(host, 20*time.Second, "probe")
	if ro.RR.DialErr != "" || ro.RR.TimedOut {
		return "", "", false
	}
	p := parseProtocol(ro.Stdout)
	b := p.one("boot_id")
	return b, p.one("kernel_running"), b != ""
}

func (s *Server) runRebootJob(run *actionJobRun) {
	j, m := run.job, s.remediation
	settings := s.loadRemediationSettings()
	delay := 0
	if run.params.DelaySec != nil {
		delay = *run.params.DelaySec
	}
	m.setMaintenance(j.EndpointKey, time.Now().Add(24*time.Hour), "reboot job "+j.ID)
	defer func() { // evaluated at return time, not at defer time
		m.setMaintenance(j.EndpointKey, time.Now().Add(m.timing.MaintenanceGrace), "reboot job "+j.ID+" 結束後緩衝")
	}()

	ro := s.runDirect(&run.host, 30*time.Second, "reboot", strconv.Itoa(delay))
	p := parseProtocol(ro.Stdout)
	j.OutputTail, j.OutputTruncated = tail8k(p.Lines)
	if applyConnError(j, ro.RR) {
		return
	}
	if !p.Issued {
		j.Status, j.ErrorCode = ActFailed, ErrCodeActionFailed
		if len(p.Errors) > 0 {
			j.ErrorCode = p.Errors[0]
		}
		return
	}
	bootBefore := p.one("boot_id_before")
	issuedAt := time.Now().Add(time.Duration(delay+2) * time.Second)
	res := map[string]any{"reboot_issued_at": issuedAt.Format(time.RFC3339), "delay_sec": delay,
		"kernel_before": p.one("kernel_before"), "host_recovered_at": nil, "downtime_sec": nil, "kernel_running": nil}
	setResult(j, res)
	_ = s.store.UpdateActionJobProgress(j)

	deadline := issuedAt.Add(time.Duration(settings.RebootRecoverySec) * time.Second)
	if m.timing.RecoveryOverride > 0 {
		deadline = issuedAt.Add(m.timing.RecoveryOverride)
	}
	time.Sleep(time.Until(issuedAt) + m.timing.RebootInitialWait)
	var firstDown, recovered *time.Time
	for time.Now().Before(deadline) {
		boot, kernel, ok := s.probeHost(&run.host)
		now := time.Now()
		if !ok && firstDown == nil {
			firstDown = &now
		}
		if ok && boot != "" && boot != bootBefore {
			recovered = &now
			res["kernel_running"] = kernel
			break
		}
		time.Sleep(m.timing.RebootProbeInterval)
	}
	if recovered == nil {
		j.Status, j.ErrorCode = ActFailed, ErrCodeHostNotRecovered
		setResult(j, res)
		go s.watchLateRecovery(j.ID, run.host, bootBefore, issuedAt)
		return
	}
	j.HostRecoveredAt = recovered
	res["host_recovered_at"] = recovered.Format(time.RFC3339)
	res["downtime_sec"] = int(recovered.Sub(issuedAt).Seconds())
	setResult(j, res)
	j.Status = ActSucceeded
	j.ExitCode = intp(0)
}

// watchLateRecovery fills host_recovered_at if a not-recovered host comes back
// later; the job status stays failed (§4).
func (s *Server) watchLateRecovery(jobID string, host store.Host, bootBefore string, issuedAt time.Time) {
	m := s.remediation
	end := time.Now().Add(m.timing.LateRecoveryMax)
	for time.Now().Before(end) {
		time.Sleep(m.timing.LateRecoveryInterval)
		if boot, _, ok := s.probeHost(&host); ok && boot != bootBefore {
			now := time.Now()
			_ = s.store.SetActionJobRecovered(jobID, now)
			log.Printf("[actions] %s：主機於 %s 恢復（job 維持 failed/host_not_recovered）", jobID, now.Format(time.RFC3339))
			return
		}
	}
}

// ---------- views ----------

type actionJobView struct {
	JobID           string          `json:"job_id"`
	Kind            string          `json:"kind"`
	Action          string          `json:"action"`
	Params          json.RawMessage `json:"params"`
	Reason          string          `json:"reason"`
	HostID          string          `json:"host_id"`
	HostName        string          `json:"host_name"`
	EndpointKey     string          `json:"endpoint_key"`
	RiskLevel       string          `json:"risk_level"`
	Status          string          `json:"status"`
	Done            bool            `json:"done"`
	ErrorCode       *string         `json:"error_code"`
	ExitCode        *int            `json:"exit_code"`
	CreatedAt       string          `json:"created_at"`
	StartedAt       *string         `json:"started_at"`
	FinishedAt      *string         `json:"finished_at"`
	OutputTail      string          `json:"output_tail"`
	OutputTruncated bool            `json:"output_truncated"`
	Result          json.RawMessage `json:"result"`
	HostRecoveredAt *string         `json:"host_recovered_at"`
	Warnings        []string        `json:"warnings"`
	IdempotencyKey  string          `json:"idempotency_key"`
	TokenName       string          `json:"token_name"`
	ClientIP        string          `json:"client_ip"`
	Replayed        bool            `json:"replayed"`
	ActionsVersion  string          `json:"actions_version"`
}

func viewActionJob(j *store.ActionJob, replayed bool) actionJobView {
	v := actionJobView{
		JobID: j.ID, Kind: "action", Action: j.Action, Params: json.RawMessage(j.ParamsJSON), Reason: j.Reason,
		HostID: j.HostPublicID, HostName: j.HostName, EndpointKey: j.EndpointKey, RiskLevel: j.RiskLevel,
		Status: j.Status, Done: j.FinishedAt != nil, ExitCode: j.ExitCode, CreatedAt: fmtTime(j.CreatedAt),
		StartedAt: fmtTimePtr(j.StartedAt), FinishedAt: fmtTimePtr(j.FinishedAt), OutputTail: j.OutputTail,
		OutputTruncated: j.OutputTruncated, Result: json.RawMessage("null"), HostRecoveredAt: fmtTimePtr(j.HostRecoveredAt),
		Warnings: []string{}, IdempotencyKey: j.IdempotencyKey, TokenName: j.TokenName, ClientIP: j.ClientIP,
		Replayed: replayed, ActionsVersion: ActionsVersion,
	}
	if j.ParamsJSON == "" {
		v.Params = json.RawMessage("{}")
	}
	if j.ErrorCode != "" {
		e := j.ErrorCode
		v.ErrorCode = &e
	}
	if j.ResultJSON != "" {
		v.Result = json.RawMessage(j.ResultJSON)
	}
	if j.Warnings != "" {
		v.Warnings = strings.Split(j.Warnings, "\n")
	}
	return v
}

// ---------- HTTP: POST /api/v1/hosts/{id}/actions ----------

func (s *Server) handleV1HostAction(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	start := time.Now()
	clientIP := auth.ClientIP(r)
	publicID := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Action         string         `json:"action"`
		Params         map[string]any `json:"params"`
		IdempotencyKey string         `json:"idempotency_key"`
		Reason         string         `json:"reason"`
		DryRun         bool           `json:"dry_run"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	if err := dec.Decode(&body); err != nil {
		writeV1Error(w, http.StatusBadRequest, ErrCodeInvalidParams, "請求 JSON 格式錯誤")
		return
	}
	if body.Params == nil {
		body.Params = map[string]any{}
	}
	body.Action = strings.TrimSpace(body.Action)
	body.Reason = strings.TrimSpace(body.Reason)
	body.IdempotencyKey = strings.TrimSpace(body.IdempotencyKey)
	if hk := strings.TrimSpace(r.Header.Get("Idempotency-Key")); body.IdempotencyKey == "" && hk != "" {
		body.IdempotencyKey = hk
	}
	rawParams, _ := json.Marshal(body.Params)
	deny := func(status int, code, msg, hostID, hostName string) {
		s.store.AddAPIAuditLog(store.APIAuditLog{
			UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP, Method: r.Method, Endpoint: r.URL.Path,
			HostPublicID: hostID, HostName: hostName, Decision: "denied", ErrorCode: code,
			ActionSummary: truncateSummary(fmt.Sprintf("action %s params=%s reason=%q", body.Action, rawParams, body.Reason)),
			DurationMs:    time.Since(start).Milliseconds(),
		})
		writeV1Error(w, status, code, msg)
	}

	settings := s.loadRemediationSettings()
	// dry_run: validate + read-only host preflight, no job, no change. Allowed even
	// with the kill switch off (reported in blocked_by); no idempotency key needed.
	if !settings.Enabled && !body.DryRun {
		deny(http.StatusServiceUnavailable, ErrCodeActionsDisabled, "WebTerm 已停用所有 remediation actions（kill switch）；唯讀 exec 與 metrics 不受影響", publicID, "")
		return
	}
	if body.Reason == "" || len([]rune(body.Reason)) > 500 {
		deny(http.StatusBadRequest, ErrCodeInvalidParams, "reason 為必填（1–500 字），請填寫作業緣由", publicID, "")
		return
	}
	if (!body.DryRun && body.IdempotencyKey == "") || len(body.IdempotencyKey) > 128 {
		deny(http.StatusBadRequest, ErrCodeInvalidParams, "idempotency_key 為必填（1–128 字元，建議 UUID）", publicID, "")
		return
	}
	host, err := s.store.GetHostByPublicID(u.ID, publicID)
	if err != nil || host == nil || !tok.AllowsGroup(host.GroupName) {
		deny(http.StatusForbidden, ErrCodeHostNotInScope, "無權限存取此主機或不在金鑰授權範圍內", publicID, "")
		return
	}
	if s.hostExcluded(host) {
		deny(http.StatusForbidden, ErrCodeHostExcluded, "此主機在排除清單中，不允許任何 remediation action", host.PublicID, host.Name)
		return
	}
	spec := findActionSpec(body.Action)
	if spec == nil {
		deny(http.StatusForbidden, ErrCodeActionNotAllowed, fmt.Sprintf("不支援的動作 %q（清單見 GET /api/v1/actions）", body.Action), host.PublicID, host.Name)
		return
	}
	vp, risk, err := validateActionParams(spec, body.Params)
	if err != nil {
		deny(http.StatusBadRequest, ErrCodeInvalidParams, err.Error(), host.PublicID, host.Name)
		return
	}
	normParams, _ := json.Marshal(vp)
	ep := endpointKeyOf(host)
	if body.DryRun {
		s.actionDryRun(w, r, u, tok, host, spec, vp, risk, settings, normParams, body.Reason, clientIP, start)
		return
	}
	sum := sha256.Sum256([]byte(ep + "|" + spec.Name + "|" + string(normParams)))
	reqHash := hex.EncodeToString(sum[:])

	// Idempotent replay: same key → same job, never re-executed.
	if existing, err := s.store.GetActionJobByIdempotency(tok.ID, body.IdempotencyKey); err == nil {
		if existing.RequestHash != reqHash {
			deny(http.StatusUnprocessableEntity, ErrCodeIdempotencyConflict, "此 idempotency_key 已用於不同的主機／動作／參數，請換新的 key", host.PublicID, host.Name)
			return
		}
		w.Header().Set("X-Request-ID", existing.ID)
		w.Header().Set("Idempotent-Replayed", "true")
		writeJSON(w, http.StatusOK, viewActionJob(existing, true))
		return
	}

	if risk == RiskL3 && !settings.InWindow(time.Now()) {
		ns, ne := settings.NextWindow(time.Now())
		details := map[string]any{"risk_level": risk, "timezone": "Asia/Taipei", "next_window_start": nil, "next_window_end": nil,
			"maintenance_windows": settings.MaintenanceWindows}
		msg := "L3 高風險動作只能在維護窗口內執行；目前尚未設定任何維護窗口（WebTerm 安全設定 → 修復動作）"
		if ns != nil {
			details["next_window_start"] = ns.Format(time.RFC3339)
			msg = fmt.Sprintf("L3 高風險動作只能在維護窗口內執行；下一個窗口 %s（Asia/Taipei）", ns.Format("2006-01-02 15:04"))
			if ne != nil {
				details["next_window_end"] = ne.Format(time.RFC3339)
				msg += fmt.Sprintf("～%s", ne.Format("15:04"))
			}
		}
		s.store.AddAPIAuditLog(store.APIAuditLog{UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP, Method: r.Method,
			Endpoint: r.URL.Path, HostPublicID: host.PublicID, HostName: host.Name, Decision: "denied", ErrorCode: ErrCodeOutsideMaintenanceWindow,
			ActionSummary: truncateSummary(fmt.Sprintf("action %s params=%s reason=%q", spec.Name, normParams, body.Reason)), DurationMs: time.Since(start).Milliseconds()})
		writeJSON(w, http.StatusForbidden, map[string]any{"error": map[string]any{
			"code": ErrCodeOutsideMaintenanceWindow, "message": msg, "details": details}})
		return
	}

	m := s.remediation
	m.mu.Lock()
	rl := m.createRL
	m.mu.Unlock()
	dec2, release := rl.AcquireDetailed(tok.ID)
	if !dec2.Allowed {
		w.Header().Set("Retry-After", strconv.Itoa(dec2.RetryAfter))
		setRateLimitHeaders(w, dec2)
		s.store.AddAPIAuditLog(store.APIAuditLog{UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP, Method: r.Method,
			Endpoint: r.URL.Path, HostPublicID: host.PublicID, HostName: host.Name, Decision: "denied", ErrorCode: ErrCodeRateLimited,
			ActionSummary: fmt.Sprintf("action job 建立速率超過每分鐘 %d 次", dec2.Limit)})
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": map[string]any{
			"code": ErrCodeRateLimited, "message": fmt.Sprintf("每個金鑰每分鐘最多建立 %d 個 action job，請於 %d 秒後再試", dec2.Limit, dec2.RetryAfter),
			"details": map[string]any{"quota": "action_jobs", "scope": "token", "limit_type": "rate", "limit_per_min": dec2.Limit, "retry_after_sec": dec2.RetryAfter,
				"reset_at": dec2.ResetAt.UTC().Format(time.RFC3339)},
		}})
		return
	}
	release()

	job := &store.ActionJob{
		ID: newActionJobID(), UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, HostPublicID: host.PublicID,
		HostName: host.Name, EndpointKey: ep, Action: spec.Name, ParamsJSON: string(normParams), Reason: body.Reason,
		IdempotencyKey: body.IdempotencyKey, RequestHash: reqHash, ClientIP: clientIP, RiskLevel: risk,
		Status: ActQueued, CreatedAt: time.Now(),
	}
	m.mu.Lock()
	if spec.Write {
		if cur, busy := m.busy[ep]; busy {
			m.mu.Unlock()
			s.store.AddAPIAuditLog(store.APIAuditLog{UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP, Method: r.Method,
				Endpoint: r.URL.Path, HostPublicID: host.PublicID, HostName: host.Name, Decision: "denied", ErrorCode: ErrCodeHostBusy,
				ActionSummary: truncateSummary(fmt.Sprintf("action %s params=%s reason=%q（主機已有 job %s）", spec.Name, normParams, body.Reason, cur))})
			writeJSON(w, http.StatusConflict, map[string]any{"error": map[string]any{
				"code": ErrCodeHostBusy, "message": "此主機已有寫入 job 在排隊或執行中，請等它完成後再送",
				"details": map[string]any{"running_job_id": cur, "scope": "host", "limit_type": "concurrency", "max_concurrent": 1},
			}})
			return
		}
		m.busy[ep] = job.ID
	}
	m.mu.Unlock()
	if err := s.store.CreateActionJob(job); err != nil {
		m.mu.Lock()
		if m.busy[ep] == job.ID {
			delete(m.busy, ep)
		}
		m.mu.Unlock()
		if errors.Is(err, store.ErrIdempotencyExists) {
			if existing, e2 := s.store.GetActionJobByIdempotency(tok.ID, body.IdempotencyKey); e2 == nil && existing.RequestHash == reqHash {
				writeJSON(w, http.StatusOK, viewActionJob(existing, true))
				return
			}
			writeV1Error(w, http.StatusUnprocessableEntity, ErrCodeIdempotencyConflict, "此 idempotency_key 已被使用")
			return
		}
		writeV1Error(w, http.StatusInternalServerError, ErrCodeInternalError, "建立 job 失敗")
		return
	}
	s.store.AddAPIAuditLog(store.APIAuditLog{
		UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP, Method: r.Method, Endpoint: r.URL.Path,
		HostPublicID: host.PublicID, HostName: host.Name, Decision: "allowed",
		ActionSummary: truncateSummary(fmt.Sprintf("%s: action %s (%s) params=%s reason=%q idem=%s", job.ID, spec.Name, risk, normParams, body.Reason, body.IdempotencyKey)),
		DurationMs:    time.Since(start).Milliseconds(),
	})
	s.startActionJob(&actionJobRun{job: job, spec: spec, params: vp, host: *host})

	w.Header().Set("X-Request-ID", job.ID)
	waitSec, _ := strconv.Atoi(r.URL.Query().Get("wait_sec"))
	if waitSec > 60 {
		waitSec = 60
	}
	if waitSec > 0 {
		m.mu.Lock()
		done := m.done[job.ID]
		m.mu.Unlock()
		if done != nil {
			select {
			case <-done:
			case <-time.After(time.Duration(waitSec) * time.Second):
			case <-r.Context().Done():
			}
		}
	}
	cur, err := s.store.GetActionJob(u.ID, job.ID)
	if err != nil {
		cur = job
	}
	status := http.StatusAccepted
	if cur.FinishedAt != nil {
		status = http.StatusOK
	}
	writeJSON(w, status, viewActionJob(cur, false))
}

// ---------- HTTP: catalog / job queries ----------

func (s *Server) handleV1ListActions(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	st := s.loadRemediationSettings()
	writeJSON(w, http.StatusOK, map[string]any{
		"actions_version":           ActionsVersion,
		"enabled":                   st.Enabled,
		"l3_mode":                   st.L3Mode,
		"maintenance_windows":       st.MaintenanceWindows,
		"in_maintenance_window_now": st.InWindow(time.Now()),
		"next_maintenance_window":   fmtTimePtrTZ(st.NextWindowStart(time.Now())),
		"maintenance_timezone":      "Asia/Taipei",
		"service_units":             serviceEnum,
		"high_risk_units":           []string{"ssh", "mysql", "docker"},
		"actions":                   actionSpecs,
		"limits": map[string]any{
			"global_concurrent_write_jobs": st.GlobalConcurrency, "per_host_write_jobs": 1,
			"jobs_per_token_per_min": st.JobsPerTokenPerMin, "wait_sec_max": 60, "output_tail_bytes": outputTailBytes,
			"reboot_recovery_sec": st.RebootRecoverySec,
		},
		"request": map[string]any{
			"method": "POST /api/v1/hosts/{id}/actions",
			"body":   map[string]any{"action": "apt-upgrade", "params": map[string]any{}, "idempotency_key": "<uuid>", "reason": "作業緣由（必填）"},
			"query":  map[string]string{"wait_sec": "選填 0–60：等待 job 完成後直接回傳結果"},
		},
	})
}

// handleV1GetAnyJob serves both async exec jobs (job_…) and action jobs (act_…).
func (s *Server) handleV1GetAnyJob(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	id := strings.TrimSpace(r.PathValue("id"))
	if !strings.HasPrefix(id, "act_") {
		if !tok.HasScope("exec:readonly") {
			writeV1Error(w, http.StatusForbidden, ErrCodeForbiddenScope, "查詢 exec job 需要 exec:readonly")
			return
		}
		s.handleV1GetJob(w, r, u, tok)
		return
	}
	j, err := s.store.GetActionJob(u.ID, id)
	if err != nil || !s.actionJobVisible(u, tok, j) {
		writeV1Error(w, http.StatusNotFound, ErrCodeJobNotFound, "找不到此 job，或不在金鑰授權範圍內")
		return
	}
	w.Header().Set("X-Request-ID", j.ID)
	writeJSON(w, http.StatusOK, viewActionJob(j, false))
}

func (s *Server) actionJobVisible(u *store.User, tok *store.APIToken, j *store.ActionJob) bool {
	h, err := s.store.GetHostByPublicID(u.ID, j.HostPublicID)
	if err != nil || h == nil {
		return len(tok.AllowedGroups) == 0
	}
	return tok.AllowsGroup(h.GroupName)
}

func (s *Server) handleV1HostJobs(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	publicID := strings.TrimSpace(r.PathValue("id"))
	host, err := s.store.GetHostByPublicID(u.ID, publicID)
	if err != nil || host == nil || !tok.AllowsGroup(host.GroupName) {
		writeV1Error(w, http.StatusForbidden, ErrCodeHostNotInScope, "無權限存取此主機或不在金鑰授權範圍內")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	jobs, err := s.store.ListActionJobs(u.ID, endpointKeyOf(host), limit)
	if err != nil {
		writeV1Error(w, http.StatusInternalServerError, ErrCodeInternalError, "讀取 job 失敗")
		return
	}
	out := make([]actionJobView, 0, len(jobs))
	for i := range jobs {
		v := viewActionJob(&jobs[i], false)
		v.OutputTail = "" // list stays light; fetch /api/v1/jobs/{id} for output
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"host_id": host.PublicID, "endpoint_key": endpointKeyOf(host), "jobs": out, "count": len(out)})
}

// ---------- browser session (admin) ----------

func (s *Server) handleGetRemediationSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": s.loadRemediationSettings(), "defaults": defaultRemediationSettings(),
		"actions_version": ActionsVersion, "in_maintenance_window_now": s.loadRemediationSettings().InWindow(time.Now()),
		"next_maintenance_window": fmtTimePtrTZ(s.loadRemediationSettings().NextWindowStart(time.Now())),
		"maintenance_timezone":    "Asia/Taipei",
		"server_time":             time.Now().In(maintenanceTZ).Format(time.RFC3339),
	})
}

func (s *Server) handleSaveRemediationSettings(w http.ResponseWriter, r *http.Request) {
	cur := s.loadRemediationSettings()
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&cur); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	saved, err := s.saveRemediationSettings(cur)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	u := auth.UserFromContext(r.Context())
	s.store.AddAPIAuditLog(store.APIAuditLog{UserID: u.ID, IP: auth.ClientIP(r), Method: r.Method, Endpoint: r.URL.Path,
		Decision: "allowed", ActionSummary: fmt.Sprintf("remediation settings: enabled=%v l3_mode=%s windows=%d", saved.Enabled, saved.L3Mode, len(saved.MaintenanceWindows))})
	writeJSON(w, http.StatusOK, map[string]any{"settings": saved, "in_maintenance_window_now": saved.InWindow(time.Now()),
		"next_maintenance_window": fmtTimePtrTZ(saved.NextWindowStart(time.Now()))})
}

func (s *Server) handleListRemediationJobs(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	ep := ""
	if hid := strings.TrimSpace(r.URL.Query().Get("host_id")); hid != "" {
		if h, err := s.store.GetHostByPublicID(u.ID, hid); err == nil && h != nil {
			ep = endpointKeyOf(h)
		}
	}
	jobs, err := s.store.ListActionJobs(u.ID, ep, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取 job 失敗")
		return
	}
	out := make([]actionJobView, 0, len(jobs))
	for i := range jobs {
		out = append(out, viewActionJob(&jobs[i], false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": out})
}

// initRemediation runs once per WebTerm process.
func (s *Server) initRemediation() {
	if n, err := s.store.FailInterruptedActionJobs(time.Now()); err == nil && n > 0 {
		log.Printf("[actions] WebTerm 重啟：%d 個未完成的 action job 標記為 failed/server_restarted（不會自動重跑）", n)
	}
	s.remediation.setLimits(s.loadRemediationSettings())
	s.metrics.SetMaintenanceFunc(s.remediation.MaintenanceReason)
}

func fmtTimePtrTZ(t *time.Time) *string {
	if t == nil {
		return nil
	}
	v := t.In(maintenanceTZ).Format(time.RFC3339)
	return &v
}
