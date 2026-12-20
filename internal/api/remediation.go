package api

// 第三期：具名寫入動作 — catalog, parameter validation, risk levels,
// maintenance windows and settings (kill switch).

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Asia/Taipei must resolve on Windows hosts without a tz database

	"webterm/internal/metrics"
	"webterm/internal/store"
)

// maintenanceTZ: windows are defined in Asia/Taipei (規格異動 2026-12-20).
var maintenanceTZ = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Taipei"); err == nil {
		return loc
	}
	return time.FixedZone("Asia/Taipei", 8*3600)
}()

// ActionsVersion identifies the action catalog + host script behaviour.
const ActionsVersion = "2026.12.20-r3.1" // r3.1: dry-run preflight

// Error codes specific to remediation actions (§7).
const (
	ErrCodeActionNotAllowed          = "action_not_allowed"
	ErrCodeInvalidParams             = "invalid_params"
	ErrCodeHostBusy                  = "host_busy"
	ErrCodeHostExcluded              = "host_excluded"
	ErrCodeOutsideMaintenanceWindow  = "outside_maintenance_window"
	ErrCodeActionsDisabled           = "actions_disabled"
	ErrCodeHostNotRecovered          = "host_not_recovered"
	ErrCodeIdempotencyConflict       = "idempotency_key_reused"
	ErrCodeServerRestarted           = "server_restarted"
	ErrCodePermissionDenied          = "permission_denied"
	ErrCodeLaunchFailed              = "launch_failed"
	ErrCodeProcessLost               = "process_lost"
	ErrCodeActionFailed              = "action_failed"
	ErrCodeHostUnreachableAction     = "host_unreachable"
	ErrCodeActionTimedOut            = "timeout"
	ErrCodePackagesRemovedUnexpected = "packages_removed"
)

// Risk levels (§6).
const (
	RiskL1 = "L1"
	RiskL2 = "L2"
	RiskL3 = "L3"
)

// Job statuses (§3).
const (
	ActQueued    = "queued"
	ActRunning   = "running"
	ActSucceeded = "succeeded"
	ActFailed    = "failed"
	ActTimedOut  = "timed_out"
	ActRejected  = "rejected" // reserved for UI approval (§6-c, not in this version)
)

var serviceEnum = []string{"nginx", "php-fpm-83", "php-fpm-85", "php-fpm-86", "mysql", "redis", "docker", "systemd-journald", "cron", "ssh"}
var highRiskServices = map[string]bool{"ssh": true, "mysql": true, "docker": true}

type paramSpec struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	Required    bool     `json:"required"`
	Enum        []string `json:"enum,omitempty"`
	Min         *int     `json:"min,omitempty"`
	Max         *int     `json:"max,omitempty"`
	Default     any      `json:"default,omitempty"`
	Description string   `json:"description"`
}

type actionSpec struct {
	Name        string      `json:"action"`
	Description string      `json:"description"`
	Params      []paramSpec `json:"params"`
	RiskLevel   string      `json:"risk_level"`
	RiskNote    string      `json:"risk_note,omitempty"`
	Kind        string      `json:"kind"` // sync | job
	TimeoutSec  int         `json:"timeout_sec"`
	Write       bool        `json:"write"` // counts toward host_busy / global concurrency
	ReadOnly    bool        `json:"read_only"`
}

func intp(v int) *int { return &v }

var actionSpecs = []actionSpec{
	{Name: "apt-update", Description: "apt-get update（更新套件清單）", Params: []paramSpec{}, RiskLevel: RiskL1, Kind: "job", TimeoutSec: 300, Write: true},
	{Name: "apt-upgrade", Description: "DEBIAN_FRONTEND=noninteractive apt-get -y -o Dpkg::Options::=--force-confold upgrade；不做 full-upgrade / autoremove，不移除任何套件",
		Params:    []paramSpec{{Name: "mode", Type: "string", Enum: []string{"upgrade"}, Default: "upgrade", Description: "目前只支援 upgrade"}},
		RiskLevel: RiskL2, Kind: "job", TimeoutSec: 1800, Write: true},
	{Name: "reboot", Description: "systemctl reboot（delay_sec 秒後）；job 監測主機重新可連線（boot_id 改變），最長 20 分鐘",
		Params:    []paramSpec{{Name: "delay_sec", Type: "integer", Min: intp(0), Max: intp(300), Default: 0, Description: "延遲秒數 0–300"}},
		RiskLevel: RiskL3, Kind: "job", TimeoutSec: 1200, Write: true},
	{Name: "service-restart", Description: "重新啟動白名單服務（systemd unit 或寶塔 /etc/init.d 腳本，依主機實況對映）；nginx 會先 nginx -t",
		Params:    []paramSpec{{Name: "unit", Type: "string", Required: true, Enum: serviceEnum, Description: "服務名稱（enum）"}},
		RiskLevel: RiskL2, RiskNote: "unit 為 ssh、mysql、docker 時為 L3", Kind: "sync", TimeoutSec: 120, Write: true},
	{Name: "service-reload", Description: "重新載入白名單服務設定；nginx 會先 nginx -t",
		Params:    []paramSpec{{Name: "unit", Type: "string", Required: true, Enum: serviceEnum, Description: "服務名稱（enum）"}},
		RiskLevel: RiskL1, Kind: "sync", TimeoutSec: 60, Write: true},
	{Name: "move-file", Description: "mv src dst（不覆寫、不跨檔案系統）。src 僅限 /etc/logrotate.d/*.bak-*、/etc/nginx/、/www/server/ 底下的一般檔案；dst 僅限 /root/ 底下",
		Params: []paramSpec{
			{Name: "src", Type: "string", Required: true, Description: "絕對路徑"},
			{Name: "dst", Type: "string", Required: true, Description: "絕對路徑（必須不存在、父目錄必須存在）"},
		},
		RiskLevel: RiskL1, Kind: "sync", TimeoutSec: 60, Write: true},
	{Name: "logrotate-debug", Description: "logrotate --debug /etc/logrotate.conf，回傳 error 行（唯讀，不輪替）", Params: []paramSpec{},
		RiskLevel: RiskL1, Kind: "sync", TimeoutSec: 60, ReadOnly: true},
}

func findActionSpec(name string) *actionSpec {
	for i := range actionSpecs {
		if actionSpecs[i].Name == name {
			return &actionSpecs[i]
		}
	}
	return nil
}

// validatedParams is the normalized parameter set passed to the host script.
type validatedParams struct {
	Mode     string `json:"mode,omitempty"`
	DelaySec *int   `json:"delay_sec,omitempty"`
	Unit     string `json:"unit,omitempty"`
	Src      string `json:"src,omitempty"`
	Dst      string `json:"dst,omitempty"`
}

var safePathRe = regexp.MustCompile(`^/[\p{L}\p{N}._+@=,/-]+$`)
var logrotateBakRe = regexp.MustCompile(`^/etc/logrotate\.d/[^/]*\.bak-[^/]+$`)

func validateMovePath(p, which string) error {
	if !path.IsAbs(p) {
		return fmt.Errorf("%s 必須是絕對路徑", which)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." {
			return fmt.Errorf("%s 不可包含 . 或 .. 路徑段", which)
		}
	}
	if path.Clean(p) != p || strings.HasSuffix(p, "/") {
		return fmt.Errorf("%s 不是正規化的檔案路徑", which)
	}
	if len(p) > 512 || !safePathRe.MatchString(p) {
		return fmt.Errorf("%s 含不允許的字元（不可有空白、引號、萬用字元等）", which)
	}
	if isSensitivePath(p, false) {
		return fmt.Errorf("%s 屬於敏感路徑", which)
	}
	return nil
}

func validateMoveParams(src, dst string) error {
	if err := validateMovePath(src, "src"); err != nil {
		return err
	}
	if err := validateMovePath(dst, "dst"); err != nil {
		return err
	}
	srcOK := logrotateBakRe.MatchString(src) ||
		(strings.HasPrefix(src, "/etc/nginx/") && len(src) > len("/etc/nginx/")) ||
		(strings.HasPrefix(src, "/www/server/") && len(src) > len("/www/server/"))
	if !srcOK {
		return fmt.Errorf("src 僅允許 /etc/logrotate.d/*.bak-*、/etc/nginx/ 或 /www/server/ 底下的檔案")
	}
	if !strings.HasPrefix(dst, "/root/") || len(dst) <= len("/root/") {
		return fmt.Errorf("dst 僅允許 /root/ 底下")
	}
	if strings.HasPrefix(dst, "/root/.") {
		return fmt.Errorf("dst 不可為 /root 下的隱藏檔或隱藏目錄")
	}
	if src == dst {
		return fmt.Errorf("src 與 dst 相同")
	}
	return nil
}

// validateActionParams checks types/enums strictly; unknown keys are rejected.
func validateActionParams(spec *actionSpec, raw map[string]any) (validatedParams, string, error) {
	var vp validatedParams
	allowed := map[string]bool{}
	for _, p := range spec.Params {
		allowed[p.Name] = true
	}
	for k := range raw {
		if !allowed[k] {
			return vp, "", fmt.Errorf("不支援的參數 %q", k)
		}
	}
	getString := func(name string, required bool) (string, error) {
		v, ok := raw[name]
		if !ok || v == nil {
			if required {
				return "", fmt.Errorf("缺少必要參數 %q", name)
			}
			return "", nil
		}
		s, ok := v.(string)
		if !ok {
			return "", fmt.Errorf("參數 %q 必須是字串", name)
		}
		return s, nil
	}
	risk := spec.RiskLevel
	switch spec.Name {
	case "apt-upgrade":
		m, err := getString("mode", false)
		if err != nil {
			return vp, "", err
		}
		if m == "" {
			m = "upgrade"
		}
		if m != "upgrade" {
			return vp, "", fmt.Errorf("mode 只允許 upgrade（不提供 full-upgrade / dist-upgrade）")
		}
		vp.Mode = m
	case "reboot":
		d := 0
		if v, ok := raw["delay_sec"]; ok && v != nil {
			f, ok := v.(float64)
			if !ok || f != float64(int(f)) {
				return vp, "", fmt.Errorf("delay_sec 必須是整數")
			}
			d = int(f)
		}
		if d < 0 || d > 300 {
			return vp, "", fmt.Errorf("delay_sec 必須介於 0–300")
		}
		vp.DelaySec = &d
	case "service-restart", "service-reload":
		u, err := getString("unit", true)
		if err != nil {
			return vp, "", err
		}
		ok := false
		for _, e := range serviceEnum {
			if u == e {
				ok = true
			}
		}
		if !ok {
			return vp, "", fmt.Errorf("unit %q 不在白名單（%s）", u, strings.Join(serviceEnum, "、"))
		}
		vp.Unit = u
		if spec.Name == "service-restart" && highRiskServices[u] {
			risk = RiskL3
		}
	case "move-file":
		src, err := getString("src", true)
		if err != nil {
			return vp, "", err
		}
		dst, err := getString("dst", true)
		if err != nil {
			return vp, "", err
		}
		if err := validateMoveParams(src, dst); err != nil {
			return vp, "", err
		}
		vp.Src, vp.Dst = src, dst
	}
	return vp, risk, nil
}

// ---------- settings ----------

type MaintenanceWindow struct {
	Days  []int  `json:"days"`  // 0 = Sunday … 6 = Saturday (Asia/Taipei)
	Start string `json:"start"` // "HH:MM" Asia/Taipei
	End   string `json:"end"`   // "HH:MM"; End < Start means overnight
}

type RemediationSettings struct {
	// Enabled is the kill switch: false → every POST returns 503 actions_disabled.
	Enabled bool `json:"enabled"`
	// L3Mode is fixed to "maintenance_window" (Wu 2026-12-20). UI approval
	// (pending_approval) is a v2 item and not implemented.
	L3Mode             string              `json:"l3_mode"`
	MaintenanceWindows []MaintenanceWindow `json:"maintenance_windows"`
	GlobalConcurrency  int                 `json:"global_concurrency"`
	JobsPerTokenPerMin int                 `json:"jobs_per_token_per_min"`
	RebootRecoverySec  int                 `json:"reboot_recovery_sec"`
}

func defaultRemediationSettings() RemediationSettings {
	return RemediationSettings{
		Enabled:            false, // turned on by Wu in the UI after deployment
		L3Mode:             "maintenance_window",
		MaintenanceWindows: []MaintenanceWindow{},
		GlobalConcurrency:  2,
		JobsPerTokenPerMin: 10,
		RebootRecoverySec:  1200,
	}
}

var hhmmRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func (r RemediationSettings) normalized() (RemediationSettings, error) {
	d := defaultRemediationSettings()
	if r.L3Mode == "" {
		r.L3Mode = d.L3Mode
	}
	if r.L3Mode != "maintenance_window" {
		return r, fmt.Errorf("l3_mode 已定案為 maintenance_window（UI 二次批准於第二版評估）")
	}
	if r.MaintenanceWindows == nil {
		r.MaintenanceWindows = []MaintenanceWindow{}
	}
	if len(r.MaintenanceWindows) > 14 {
		return r, fmt.Errorf("維護窗口最多 14 個")
	}
	for i, w := range r.MaintenanceWindows {
		if !hhmmRe.MatchString(w.Start) || !hhmmRe.MatchString(w.End) || w.Start == w.End {
			return r, fmt.Errorf("維護窗口 #%d 時間格式錯誤（HH:MM，開始與結束不可相同）", i+1)
		}
		if len(w.Days) == 0 {
			return r, fmt.Errorf("維護窗口 #%d 至少選一天", i+1)
		}
		for _, day := range w.Days {
			if day < 0 || day > 6 {
				return r, fmt.Errorf("維護窗口 #%d 星期必須是 0（日）~6（六）", i+1)
			}
		}
	}
	if r.GlobalConcurrency <= 0 {
		r.GlobalConcurrency = d.GlobalConcurrency
	}
	if r.GlobalConcurrency > 10 {
		r.GlobalConcurrency = 10
	}
	if r.JobsPerTokenPerMin <= 0 {
		r.JobsPerTokenPerMin = d.JobsPerTokenPerMin
	}
	if r.JobsPerTokenPerMin > 120 {
		r.JobsPerTokenPerMin = 120
	}
	if r.RebootRecoverySec <= 0 {
		r.RebootRecoverySec = d.RebootRecoverySec
	}
	if r.RebootRecoverySec < 60 {
		r.RebootRecoverySec = 60
	}
	if r.RebootRecoverySec > 3600 {
		r.RebootRecoverySec = 3600
	}
	return r, nil
}

func minutesOf(hhmm string) int {
	h, _ := strconv.Atoi(hhmm[:2])
	m, _ := strconv.Atoi(hhmm[3:])
	return h*60 + m
}

// InWindow reports whether t falls inside any window (evaluated in Asia/Taipei).
func (r RemediationSettings) InWindow(t time.Time) bool {
	t = t.In(maintenanceTZ)
	now := t.Hour()*60 + t.Minute()
	today := int(t.Weekday())
	yesterday := (today + 6) % 7
	for _, w := range r.MaintenanceWindows {
		s, e := minutesOf(w.Start), minutesOf(w.End)
		for _, d := range w.Days {
			if s < e {
				if d == today && now >= s && now < e {
					return true
				}
			} else { // overnight: [start, 24:00) on day d, [00:00, end) on d+1
				if d == today && now >= s {
					return true
				}
				if d == yesterday && now < e {
					return true
				}
			}
		}
	}
	return false
}

func (s *Server) loadRemediationSettings() RemediationSettings {
	raw, err := s.store.GetRemediationSettingsJSON()
	r := defaultRemediationSettings()
	if err == nil && strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &r)
	}
	if n, err := r.normalized(); err == nil {
		return n
	}
	return defaultRemediationSettings()
}

func (s *Server) saveRemediationSettings(r RemediationSettings) (RemediationSettings, error) {
	n, err := r.normalized()
	if err != nil {
		return r, err
	}
	b, _ := json.Marshal(n)
	if err := s.store.SaveRemediationSettingsJSON(string(b)); err != nil {
		return n, err
	}
	s.remediation.setLimits(n)
	return n, nil
}

// hostExcluded applies the shared exclusion list (metrics settings) to actions.
// Read from the DB each time so it is correct even before the collector is initialised.
func (s *Server) hostExcluded(h *store.Host) bool {
	ms, err := metrics.LoadSettings(s.store)
	if err != nil {
		ms = metrics.DefaultSettings()
	}
	return ms.IsExcluded(h.Hostname, h.Port)
}

// NextWindowStart returns the start of the next maintenance window after t
// (nil when no windows are configured).
func (r RemediationSettings) NextWindowStart(t time.Time) *time.Time {
	t = t.In(maintenanceTZ)
	var best *time.Time
	for offset := 0; offset <= 7; offset++ {
		day := t.AddDate(0, 0, offset)
		y, mo, d := day.Date()
		for _, w := range r.MaintenanceWindows {
			for _, wd := range w.Days {
				if wd != int(day.Weekday()) {
					continue
				}
				m := minutesOf(w.Start)
				cand := time.Date(y, mo, d, m/60, m%60, 0, 0, maintenanceTZ)
				if cand.After(t) && (best == nil || cand.Before(*best)) {
					c := cand
					best = &c
				}
			}
		}
	}
	return best
}

// WindowEnd returns the end of the window starting at start for window w.
func windowEndFor(start time.Time, w MaintenanceWindow) time.Time {
	s, e := minutesOf(w.Start), minutesOf(w.End)
	dur := e - s
	if dur <= 0 {
		dur += 24 * 60
	}
	return start.Add(time.Duration(dur) * time.Minute)
}

// NextWindow returns next window start/end for error responses.
func (r RemediationSettings) NextWindow(t time.Time) (start, end *time.Time) {
	ns := r.NextWindowStart(t)
	if ns == nil {
		return nil, nil
	}
	for _, w := range r.MaintenanceWindows {
		m := minutesOf(w.Start)
		if ns.Hour()*60+ns.Minute() != m {
			continue
		}
		for _, wd := range w.Days {
			if wd == int(ns.Weekday()) {
				e := windowEndFor(*ns, w)
				return ns, &e
			}
		}
	}
	return ns, nil
}
