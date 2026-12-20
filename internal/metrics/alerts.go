package metrics

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"webterm/internal/store"
)

// Rule identifiers (`rule` field of an alert).
const (
	RuleLoadWarn        = "load_per_core_warning"
	RuleLoadCrit        = "load_per_core_critical"
	RuleIowaitWarn      = "iowait_warning"
	RuleIowaitCrit      = "iowait_critical"
	RulePSIIOWarn       = "psi_io_warning"
	RuleDiskWarn        = "disk_warning"
	RuleDiskCrit        = "disk_critical"
	RuleFailedUnits     = "failed_units"
	RuleSwapRising      = "swap_rising"
	RuleServiceFailed   = "critical_service_failed"
	RuleHostUnreachable = "host_unreachable"
)

type ruleState struct {
	streak      int
	streakStart time.Time
	clearStreak int
	alert       *store.MetricAlert
}

type swapPoint struct {
	at   time.Time
	used int64
}

// alertTracker holds per-endpoint rule state. Only the goroutine collecting
// that endpoint (or refresh, while the endpoint is not in flight) touches it.
type alertTracker struct {
	rules map[string]*ruleState
	swap  []swapPoint
}

func newAlertTracker() *alertTracker {
	return &alertTracker{rules: make(map[string]*ruleState)}
}

func (a *alertTracker) state(rule string) *ruleState {
	rs := a.rules[rule]
	if rs == nil {
		rs = &ruleState{}
		a.rules[rule] = rs
	}
	return rs
}

func samplesFor(sec int, interval time.Duration) int {
	if sec <= 0 || interval <= 0 {
		return 1
	}
	n := int(math.Ceil(float64(sec) / interval.Seconds()))
	if n < 1 {
		n = 1
	}
	return n
}

// evalInput is everything the alert engine needs from one collection round.
type evalInput struct {
	userID              int64
	endpointKey         string
	hostPublicID        string
	name                string
	at                  time.Time
	ok                  bool
	errCode             string
	metrics             *Metrics
	consecutiveFailures int
	failingSince        time.Time // first failed attempt of the current failure streak
	interval            time.Duration
}

type alertSink interface {
	InsertMetricAlert(a *store.MetricAlert) error
	UpdateMetricAlertValue(id int64, value, peak float64, detail string) error
	UpdateMetricAlertThreshold(id int64, threshold float64) error
	ResolveMetricAlert(id int64, at time.Time, value float64) error
}

type thresholdCheck struct {
	rule, severity string
	value          *float64
	threshold      float64
	inclusive      bool // >= instead of >
	needSamples    int
	resolveBelow   float64
	detail         string
}

func (a *alertTracker) evaluate(sink alertSink, in evalInput, s Settings) {
	th := s.Alerts

	// Host reachability is evaluated on every attempt.
	{
		rs := a.state(RuleHostUnreachable)
		v := float64(in.consecutiveFailures)
		if !in.ok && in.consecutiveFailures >= th.UnreachableFailures {
			if rs.alert == nil {
				started := in.failingSince
				if started.IsZero() {
					started = in.at
				}
				a.fire(sink, rs, in, RuleHostUnreachable, "critical", v, float64(th.UnreachableFailures), in.errCode, started)
			} else {
				a.update(sink, rs, v, in.errCode)
			}
		} else if in.ok && rs.alert != nil {
			a.resolve(sink, rs, in.at, 0)
		}
	}
	if !in.ok || in.metrics == nil {
		return // keep streaks as they are; a failed round is "no data", not "clear"
	}
	m := in.metrics

	loadDetail := ""
	if m.Load1 != nil && m.CPUCount != nil {
		loadDetail = fmt.Sprintf("load %.1f / %d 核", *m.Load1, *m.CPUCount)
	}
	checks := []thresholdCheck{
		{RuleLoadWarn, "warning", m.LoadPerCore, th.LoadPerCoreWarn, false, samplesFor(th.LoadPerCoreWarnSec, in.interval), th.LoadPerCoreWarn * th.ResolveRatio, loadDetail},
		{RuleLoadCrit, "critical", m.LoadPerCore, th.LoadPerCoreCrit, false, samplesFor(th.LoadPerCoreCritSec, in.interval), th.LoadPerCoreCrit * th.ResolveRatio, loadDetail},
		{RuleIowaitWarn, "warning", m.IowaitPct, th.IowaitWarn, false, samplesFor(th.IowaitWarnSec, in.interval), th.IowaitWarn * th.ResolveRatio, ""},
		{RuleIowaitCrit, "critical", m.IowaitPct, th.IowaitCrit, false, samplesFor(th.IowaitCritSec, in.interval), th.IowaitCrit * th.ResolveRatio, ""},
		{RulePSIIOWarn, "warning", m.PSIIOSomePct, th.PSIIOWarn, false, samplesFor(th.PSIIOWarnSec, in.interval), th.PSIIOWarn * th.ResolveRatio, ""},
	}
	// Disk: worst mount.
	var diskVal *float64
	diskMount := ""
	for _, d := range m.Disks {
		if d.Pct != nil && (diskVal == nil || *d.Pct > *diskVal) {
			diskVal = fptr(*d.Pct)
			diskMount = d.Mount
		}
	}
	checks = append(checks,
		thresholdCheck{RuleDiskWarn, "warning", diskVal, th.DiskWarn, true, 1, th.DiskWarn - th.DiskResolveMarginPct, diskMount},
		thresholdCheck{RuleDiskCrit, "critical", diskVal, th.DiskCrit, true, 1, th.DiskCrit - th.DiskResolveMarginPct, diskMount},
	)
	// failed_units non-empty.
	if m.FailedUnits != nil {
		n := float64(len(m.FailedUnits))
		checks = append(checks, thresholdCheck{RuleFailedUnits, "warning", &n, 0, false, 1, 0.5, joinLimited(m.FailedUnits, 5)})
	}
	// Critical services failed.
	if m.Services != nil {
		failed := []string{}
		for _, svc := range th.CriticalServices {
			if m.Services[svc] == "failed" {
				failed = append(failed, svc)
			}
		}
		n := float64(len(failed))
		checks = append(checks, thresholdCheck{RuleServiceFailed, "critical", &n, 0, false, 1, 0.5, strings.Join(failed, ", ")})
	}

	for _, c := range checks {
		a.evalThreshold(sink, in, th, c)
	}
	a.evalSwap(sink, in, th)
}

func joinLimited(items []string, n int) string {
	if len(items) <= n {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:n], ", ") + fmt.Sprintf(" 等 %d 個", len(items))
}

func (a *alertTracker) evalThreshold(sink alertSink, in evalInput, th AlertThresholds, c thresholdCheck) {
	rs := a.state(c.rule)
	if c.value == nil {
		// Unknown value: neither confirms nor clears.
		return
	}
	v := *c.value
	cond := v > c.threshold
	if c.inclusive {
		cond = v >= c.threshold
	}
	if rs.alert != nil && rs.alert.Threshold != c.threshold {
		// The threshold was changed while this alert was firing (e.g. disk 80 → 90).
		// An event that no longer meets the new threshold is resolved now
		// (no hysteresis wait); one that still meets it is re-targeted.
		if !cond {
			a.resolve(sink, rs, in.at, v)
			return
		}
		a.retarget(sink, rs, c.threshold)
	}
	if cond {
		if rs.streak == 0 {
			rs.streakStart = in.at
		}
		rs.streak++
		rs.clearStreak = 0
		if rs.alert != nil {
			a.update(sink, rs, v, c.detail)
		} else if rs.streak >= c.needSamples {
			// started_at = first sample of the streak minus one interval
			// (the condition already held during the interval it summarizes).
			started := rs.streakStart.Add(-in.interval)
			if c.needSamples <= 1 {
				started = in.at
			}
			a.fire(sink, rs, in, c.rule, c.severity, v, c.threshold, c.detail, started)
		}
		return
	}
	rs.streak = 0
	if rs.alert == nil {
		return
	}
	if v < c.resolveBelow {
		rs.clearStreak++
		if rs.clearStreak >= th.ResolveSamples {
			a.resolve(sink, rs, in.at, v)
		}
	} else {
		// Between the resolve level and the trigger level: hysteresis band, stay firing.
		rs.clearStreak = 0
		a.update(sink, rs, v, c.detail)
	}
}

func (a *alertTracker) evalSwap(sink alertSink, in evalInput, th AlertThresholds) {
	m := in.metrics
	rs := a.state(RuleSwapRising)
	if m.SwapTotalBytes == nil || m.SwapUsedBytes == nil || *m.SwapTotalBytes <= 0 {
		return
	}
	used := *m.SwapUsedBytes
	pct := 100 * float64(used) / float64(*m.SwapTotalBytes)
	window := time.Duration(th.SwapRisingWindowSec) * time.Second

	a.swap = append(a.swap, swapPoint{in.at, used})
	// Keep slightly more than one window of history.
	cut := 0
	for cut < len(a.swap) && in.at.Sub(a.swap[cut].at) > window+2*in.interval {
		cut++
	}
	a.swap = a.swap[cut:]

	// Rising = current usage above the oldest point that is at least half a window old,
	// by more than 1% of swap size.
	rising, haveBase := false, false
	for _, p := range a.swap {
		if in.at.Sub(p.at) >= window/2 {
			haveBase = true
			rising = float64(used-p.used) > 0.01*float64(*m.SwapTotalBytes)
			break
		}
	}
	detail := fmt.Sprintf("swap %.1f%%", round1(pct))
	cond := pct > th.SwapWarnPct && rising
	if cond {
		rs.clearStreak = 0
		if rs.alert == nil {
			a.fire(sink, rs, in, RuleSwapRising, "warning", round1(pct), th.SwapWarnPct, detail, in.at)
		} else {
			a.update(sink, rs, round1(pct), detail)
		}
		return
	}
	if rs.alert == nil || !haveBase {
		return
	}
	if pct < th.SwapWarnPct*th.ResolveRatio || !rising {
		rs.clearStreak++
		if rs.clearStreak >= th.ResolveSamples {
			a.resolve(sink, rs, in.at, round1(pct))
		}
	}
}

func (a *alertTracker) fire(sink alertSink, rs *ruleState, in evalInput, rule, severity string, value, threshold float64, detail string, started time.Time) {
	ctxJSON := ""
	if in.metrics != nil {
		ctx := map[string]any{
			"load1": in.metrics.Load1, "load_per_core": in.metrics.LoadPerCore, "cpu_count": in.metrics.CPUCount,
			"cpu_pct": in.metrics.CPUPct, "iowait_pct": in.metrics.IowaitPct,
			"psi_cpu_some_pct": in.metrics.PSICPUSomePct, "psi_io_some_pct": in.metrics.PSIIOSomePct,
			"psi_memory_some_pct": in.metrics.PSIMemorySomePct,
			"mem_available_bytes": in.metrics.MemAvailableBytes, "swap_used_bytes": in.metrics.SwapUsedBytes,
			"tcp_established": in.metrics.TCPEstablished, "top_processes": in.metrics.TopProcesses,
			"services": in.metrics.Services,
		}
		if b, err := json.Marshal(ctx); err == nil {
			ctxJSON = string(b)
		}
	}
	al := &store.MetricAlert{
		UserID: in.userID, EndpointKey: in.endpointKey, HostPublicID: in.hostPublicID, Name: in.name,
		Rule: rule, Severity: severity, Value: value, PeakValue: value, Threshold: threshold, Detail: detail,
		ContextJSON: ctxJSON, StartedAt: started, UpdatedAt: in.at,
	}
	if err := sink.InsertMetricAlert(al); err != nil {
		log.Printf("[metrics] 寫入告警失敗 (%s %s): %v", in.endpointKey, rule, err)
		return
	}
	rs.alert = al
	rs.clearStreak = 0
}

func (a *alertTracker) update(sink alertSink, rs *ruleState, value float64, detail string) {
	al := rs.alert
	if al == nil {
		return
	}
	changed := al.Value != value || al.Detail != detail
	al.Value = value
	if value > al.PeakValue {
		al.PeakValue = value
	}
	al.Detail = detail
	if changed {
		_ = sink.UpdateMetricAlertValue(al.ID, al.Value, al.PeakValue, al.Detail)
	}
}

func (a *alertTracker) retarget(sink alertSink, rs *ruleState, threshold float64) {
	if rs.alert == nil || rs.alert.Threshold == threshold {
		return
	}
	if err := sink.UpdateMetricAlertThreshold(rs.alert.ID, threshold); err != nil {
		log.Printf("[metrics] 更新告警門檻失敗 (id=%d): %v", rs.alert.ID, err)
		return
	}
	rs.alert.Threshold = threshold
}

// reconcileDisk applies changed disk thresholds to firing disk alerts using the
// last known value, so outdated events resolve without waiting for a sample.
func (a *alertTracker) reconcileDisk(sink alertSink, th AlertThresholds, at time.Time) (resolved, retargeted int) {
	for rule, thr := range map[string]float64{RuleDiskWarn: th.DiskWarn, RuleDiskCrit: th.DiskCrit} {
		rs, ok := a.rules[rule]
		if !ok || rs.alert == nil || rs.alert.Threshold == thr {
			continue
		}
		if rs.alert.Value < thr {
			a.resolve(sink, rs, at, rs.alert.Value)
			resolved++
		} else {
			a.retarget(sink, rs, thr)
			retargeted++
		}
	}
	return
}

func (a *alertTracker) resolve(sink alertSink, rs *ruleState, at time.Time, value float64) {
	if rs.alert == nil {
		return
	}
	if err := sink.ResolveMetricAlert(rs.alert.ID, at, value); err != nil {
		log.Printf("[metrics] 解除告警失敗 (id=%d): %v", rs.alert.ID, err)
		return
	}
	rs.alert = nil
	rs.clearStreak = 0
	rs.streak = 0
}

// resolveAll closes every firing alert (endpoint removed from monitoring).
func (a *alertTracker) resolveAll(sink alertSink, at time.Time) {
	for _, rs := range a.rules {
		if rs.alert != nil {
			a.resolve(sink, rs, at, rs.alert.Value)
		}
	}
}

// ---------- presentation ----------

func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	sec := int(d.Round(time.Second).Seconds())
	switch {
	case sec < 60:
		return fmt.Sprintf("%d 秒", sec)
	case sec < 3600:
		return fmt.Sprintf("%d 分鐘", sec/60)
	case sec < 86400:
		h, mnt := sec/3600, (sec%3600)/60
		if mnt == 0 {
			return fmt.Sprintf("%d 小時", h)
		}
		return fmt.Sprintf("%d 小時 %d 分鐘", h, mnt)
	default:
		dd, h := sec/86400, (sec%86400)/3600
		return fmt.Sprintf("%d 天 %d 小時", dd, h)
	}
}

// ShortName strips a leading "IP-" prefix from WebTerm host names
// ("192.0.2.84-schoolweb3" → "schoolweb3").
func ShortName(name string) string {
	if i := strings.IndexByte(name, '-'); i > 0 {
		prefix := name[:i]
		if strings.Count(prefix, ".") == 3 && strings.Trim(prefix, "0123456789.") == "" {
			return strings.TrimSpace(name[i+1:])
		}
	}
	return name
}

// FormatAlertMessage builds the one-sentence Traditional Chinese message (§7).
func FormatAlertMessage(a store.MetricAlert, now time.Time) string {
	end := now
	if a.ResolvedAt != nil {
		end = *a.ResolvedAt
	}
	dur := formatDuration(end.Sub(a.StartedAt))
	name := ShortName(a.Name)
	var body string
	switch a.Rule {
	case RuleLoadWarn, RuleLoadCrit:
		if a.Detail != "" {
			body = fmt.Sprintf("%s load/核心 %.1f（%s）", name, a.Value, a.Detail)
		} else {
			body = fmt.Sprintf("%s load/核心 %.1f", name, a.Value)
		}
	case RuleIowaitWarn, RuleIowaitCrit:
		body = fmt.Sprintf("%s iowait %.1f%%", name, a.Value)
	case RulePSIIOWarn:
		body = fmt.Sprintf("%s I/O 壓力（PSI some avg10）%.1f%%", name, a.Value)
	case RuleDiskWarn, RuleDiskCrit:
		body = fmt.Sprintf("%s 磁碟 %s 使用率 %.1f%%（門檻 %g%%）", name, a.Detail, a.Value, a.Threshold)
	case RuleFailedUnits:
		body = fmt.Sprintf("%s 有 %d 個 systemd 服務失敗：%s", name, int(a.Value), a.Detail)
	case RuleServiceFailed:
		body = fmt.Sprintf("%s 關鍵服務 %s 狀態為 failed", name, a.Detail)
	case RuleSwapRising:
		body = fmt.Sprintf("%s swap 使用率 %.1f%% 且持續上升", name, a.Value)
	case RuleHostUnreachable:
		body = fmt.Sprintf("%s 連續 %d 次收集失敗（%s）", name, int(a.Value), a.Detail)
	default:
		body = fmt.Sprintf("%s %s %.1f", name, a.Rule, a.Value)
	}
	if a.State == "resolved" {
		switch a.Rule {
		case RuleHostUnreachable:
			return fmt.Sprintf("[已解除] %s 已恢復連線，共中斷 %s", name, dur)
		case RuleLoadWarn, RuleLoadCrit:
			return fmt.Sprintf("[已解除] %s load/核心 已降至 %.1f（峰值 %.1f），共持續 %s", name, a.Value, a.PeakValue, dur)
		case RuleIowaitWarn, RuleIowaitCrit:
			return fmt.Sprintf("[已解除] %s iowait 已降至 %.1f%%（峰值 %.1f%%），共持續 %s", name, a.Value, a.PeakValue, dur)
		case RulePSIIOWarn:
			return fmt.Sprintf("[已解除] %s I/O 壓力已降至 %.1f%%（峰值 %.1f%%），共持續 %s", name, a.Value, a.PeakValue, dur)
		case RuleDiskWarn, RuleDiskCrit:
			return fmt.Sprintf("[已解除] %s 磁碟 %s 使用率已降至 %.1f%%（峰值 %.1f%%），共持續 %s", name, a.Detail, a.Value, a.PeakValue, dur)
		case RuleFailedUnits:
			return fmt.Sprintf("[已解除] %s 已無失敗的 systemd 服務，共持續 %s", name, dur)
		case RuleServiceFailed:
			return fmt.Sprintf("[已解除] %s 關鍵服務已恢復，共持續 %s", name, dur)
		case RuleSwapRising:
			return fmt.Sprintf("[已解除] %s swap 已停止上升（目前 %.1f%%），共持續 %s", name, a.Value, dur)
		default:
			return fmt.Sprintf("[已解除] %s，峰值 %.1f，共持續 %s", body, a.PeakValue, dur)
		}
	}
	return fmt.Sprintf("%s，已持續 %s", body, dur)
}

// AlertHint gives a short first-step suggestion for the dashboard.
func AlertHint(rule string) string {
	switch rule {
	case RuleLoadWarn, RuleLoadCrit:
		return "先看 context.top_processes 是哪個程式吃 CPU；php-fpm 偏高多半是流量或爬蟲，mysqld 偏高多半是慢查詢；iowait 同時偏高則是磁碟/NFS 瓶頸而非 CPU。"
	case RuleIowaitWarn, RuleIowaitCrit, RulePSIIOWarn:
		return "磁碟 I/O 等待偏高：檢查是否有備份、大量寫入或 NFS 掛載卡住（共用 NFS 的主機會一起變慢），必要時用 iotop 找出 I/O 來源。"
	case RuleDiskWarn, RuleDiskCrit:
		return "磁碟空間不足：先找大型 log、備份檔或暫存檔（du -xh --max-depth=1）；清理屬變更操作，需走既有授權流程。"
	case RuleFailedUnits:
		return "以 systemctl status <unit> 與 journalctl -u <unit> 查看失敗原因；確認不影響服務後可 reset-failed（需授權）。"
	case RuleServiceFailed:
		return "關鍵服務停止，網站可能已無法服務：優先查看該服務 journal 與錯誤 log，重啟需走授權流程。"
	case RuleSwapRising:
		return "記憶體不足正在換頁：查看 top_processes 的 rss 與 php-fpm/mysql 記憶體設定，持續上升可能是記憶體洩漏。"
	case RuleHostUnreachable:
		return "主機連不上：先確認是否整台當機或網路中斷（ping、主控台），也可能是 sshd 過載或防火牆變更。若 /api/v1/metrics/health 顯示多台同時失敗，可能是 WebTerm 本身網路問題。"
	}
	return ""
}

// sortAlertsForDisplay orders firing critical first (used by health summary).
func sortAlertsForDisplay(list []store.MetricAlert) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Severity != list[j].Severity {
			return list[i].Severity == "critical"
		}
		return list[i].StartedAt.Before(list[j].StartedAt)
	})
}
