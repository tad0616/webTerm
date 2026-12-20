package metrics

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"webterm/internal/store"
)

// AlertThresholds are the §7 defaults; durations are wall-clock and converted
// to a sample count per host (ceil(duration / interval)).
type AlertThresholds struct {
	LoadPerCoreWarn      float64  `json:"load_per_core_warning"`
	LoadPerCoreWarnSec   int      `json:"load_per_core_warning_sec"`
	LoadPerCoreCrit      float64  `json:"load_per_core_critical"`
	LoadPerCoreCritSec   int      `json:"load_per_core_critical_sec"`
	IowaitWarn           float64  `json:"iowait_pct_warning"`
	IowaitWarnSec        int      `json:"iowait_pct_warning_sec"`
	IowaitCrit           float64  `json:"iowait_pct_critical"`
	IowaitCritSec        int      `json:"iowait_pct_critical_sec"`
	PSIIOWarn            float64  `json:"psi_io_some_pct_warning"`
	PSIIOWarnSec         int      `json:"psi_io_some_pct_warning_sec"`
	DiskWarn             float64  `json:"disk_pct_warning"`
	DiskCrit             float64  `json:"disk_pct_critical"`
	SwapWarnPct          float64  `json:"swap_pct_warning"`
	SwapRisingWindowSec  int      `json:"swap_rising_window_sec"`
	UnreachableFailures  int      `json:"unreachable_consecutive_failures"`
	CriticalServices     []string `json:"critical_services"`
	ResolveRatio         float64  `json:"resolve_ratio"` // hysteresis: resolve below threshold × ratio
	DiskResolveMarginPct float64  `json:"disk_resolve_margin_pct"`
	ResolveSamples       int      `json:"resolve_samples"` // consecutive clear samples needed to resolve
}

// SettingsVersion 2: disk defaults moved from 80/90 to 90/95.
const SettingsVersion = 2

type Settings struct {
	Version              int             `json:"settings_version"`
	Enabled              bool            `json:"enabled"`
	MonitoredGroups      []string        `json:"monitored_groups"`
	FastGroups           []string        `json:"fast_groups"`
	FastIntervalSec      int             `json:"fast_interval_sec"`
	NormalIntervalSec    int             `json:"normal_interval_sec"`
	ExcludedAddresses    []string        `json:"excluded_addresses"`
	Concurrency          int             `json:"concurrency"`
	TimeoutSec           int             `json:"timeout_sec"`
	BackoffAfterFailures int             `json:"backoff_after_failures"`
	BackoffIntervalSec   int             `json:"backoff_interval_sec"`
	RawRetentionDays     int             `json:"raw_retention_days"`
	RollupRetentionDays  int             `json:"rollup_retention_days"`
	Alerts               AlertThresholds `json:"alerts"`
}

// defaultExcluded is the exclusion list used until settings are saved in the
// UI. Real addresses are not kept in source: set WEBTERM_METRICS_EXCLUDE
// (comma/space separated IP or IP:port) or edit the list in the UI.
// The list is shared by metrics collection and remediation actions.
func defaultExcluded() []string {
	return cleanList(strings.FieldsFunc(os.Getenv("WEBTERM_METRICS_EXCLUDE"), func(r rune) bool {
		return r == ',' || r == ' ' || r == ';' || r == '\n' || r == '\t'
	}))
}

// DefaultSettings reflects the spec as decided on 2026-12-20.
func DefaultSettings() Settings {
	return Settings{
		Version:              SettingsVersion,
		Enabled:              true,
		MonitoredGroups:      []string{"tn"},
		FastGroups:           []string{"tn/集中式"},
		FastIntervalSec:      30,
		NormalIntervalSec:    60,
		ExcludedAddresses:    defaultExcluded(),
		Concurrency:          3,
		TimeoutSec:           10,
		BackoffAfterFailures: 3,
		BackoffIntervalSec:   300,
		RawRetentionDays:     7,
		RollupRetentionDays:  30,
		Alerts: AlertThresholds{
			LoadPerCoreWarn: 1.5, LoadPerCoreWarnSec: 180,
			LoadPerCoreCrit: 2.5, LoadPerCoreCritSec: 120,
			IowaitWarn: 20, IowaitWarnSec: 180,
			IowaitCrit: 40, IowaitCritSec: 120,
			PSIIOWarn: 30, PSIIOWarnSec: 180,
			DiskWarn: 90, DiskCrit: 95, // 待修改清單第 1 項（2026-12-20）：90 / 95
			SwapWarnPct: 50, SwapRisingWindowSec: 600,
			UnreachableFailures:  3,
			CriticalServices:     []string{"nginx", "mysql"},
			ResolveRatio:         0.8,
			DiskResolveMarginPct: 2,
			ResolveSamples:       2,
		},
	}
}

// LoadSettings reads settings from the store, filling unset fields with defaults.
func LoadSettings(st *store.Store) (Settings, error) {
	raw, err := st.GetMetricsSettingsJSON()
	if err != nil {
		return DefaultSettings(), err
	}
	return ParseSettings(raw)
}

// ParseSettings overlays raw JSON on top of DefaultSettings and validates.
func ParseSettings(raw string) (Settings, error) {
	s := DefaultSettings()
	if strings.TrimSpace(raw) != "" {
		s.Version = 0 // absent in JSON = saved before versioning
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			return DefaultSettings(), fmt.Errorf("監測設定 JSON 格式錯誤: %w", err)
		}
		s = migrateSettings(s)
	}
	return s.normalized()
}

// migrateSettings upgrades settings saved by older versions. Only values that
// still equal the old defaults are changed; anything Wu set by hand is kept.
func migrateSettings(s Settings) Settings {
	if s.Version < 2 {
		if s.Alerts.DiskWarn == 80 && s.Alerts.DiskCrit == 90 {
			s.Alerts.DiskWarn, s.Alerts.DiskCrit = 90, 95
		}
	}
	s.Version = SettingsVersion
	return s
}

// NeedsMigration reports whether raw settings JSON predates SettingsVersion.
func NeedsMigration(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	var v struct {
		Version int `json:"settings_version"`
	}
	_ = json.Unmarshal([]byte(raw), &v)
	return v.Version < SettingsVersion
}

func cleanList(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v != "" && !seen[strings.ToLower(v)] {
			seen[strings.ToLower(v)] = true
			out = append(out, v)
		}
	}
	return out
}

func clampInt(v, lo, hi, def int) int {
	if v == 0 {
		return def
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (s Settings) normalized() (Settings, error) {
	d := DefaultSettings()
	s.Version = SettingsVersion
	s.MonitoredGroups = cleanList(s.MonitoredGroups)
	s.FastGroups = cleanList(s.FastGroups)
	s.ExcludedAddresses = cleanList(s.ExcludedAddresses)
	s.FastIntervalSec = clampInt(s.FastIntervalSec, 10, 3600, d.FastIntervalSec)
	s.NormalIntervalSec = clampInt(s.NormalIntervalSec, 10, 3600, d.NormalIntervalSec)
	s.Concurrency = clampInt(s.Concurrency, 1, 10, d.Concurrency)
	s.TimeoutSec = clampInt(s.TimeoutSec, 3, 60, d.TimeoutSec)
	s.BackoffAfterFailures = clampInt(s.BackoffAfterFailures, 1, 100, d.BackoffAfterFailures)
	s.BackoffIntervalSec = clampInt(s.BackoffIntervalSec, 30, 3600, d.BackoffIntervalSec)
	s.RawRetentionDays = clampInt(s.RawRetentionDays, 1, 90, d.RawRetentionDays)
	s.RollupRetentionDays = clampInt(s.RollupRetentionDays, 1, 365, d.RollupRetentionDays)
	if s.RollupRetentionDays < s.RawRetentionDays {
		s.RollupRetentionDays = s.RawRetentionDays
	}
	a := &s.Alerts
	da := d.Alerts
	fdef := func(v *float64, def float64) {
		if *v <= 0 {
			*v = def
		}
	}
	fdef(&a.LoadPerCoreWarn, da.LoadPerCoreWarn)
	fdef(&a.LoadPerCoreCrit, da.LoadPerCoreCrit)
	fdef(&a.IowaitWarn, da.IowaitWarn)
	fdef(&a.IowaitCrit, da.IowaitCrit)
	fdef(&a.PSIIOWarn, da.PSIIOWarn)
	fdef(&a.DiskWarn, da.DiskWarn)
	fdef(&a.DiskCrit, da.DiskCrit)
	if a.DiskWarn > 100 || a.DiskCrit > 100 {
		return s, fmt.Errorf("磁碟門檻必須在 1–100%% 之間")
	}
	if a.DiskWarn >= a.DiskCrit {
		return s, fmt.Errorf("磁碟 warning 門檻（%g%%）必須低於 critical 門檻（%g%%）", a.DiskWarn, a.DiskCrit)
	}
	fdef(&a.SwapWarnPct, da.SwapWarnPct)
	fdef(&a.ResolveRatio, da.ResolveRatio)
	if a.ResolveRatio >= 1 {
		a.ResolveRatio = da.ResolveRatio
	}
	if a.DiskResolveMarginPct < 0 {
		a.DiskResolveMarginPct = da.DiskResolveMarginPct
	}
	a.LoadPerCoreWarnSec = clampInt(a.LoadPerCoreWarnSec, 0, 86400, da.LoadPerCoreWarnSec)
	a.LoadPerCoreCritSec = clampInt(a.LoadPerCoreCritSec, 0, 86400, da.LoadPerCoreCritSec)
	a.IowaitWarnSec = clampInt(a.IowaitWarnSec, 0, 86400, da.IowaitWarnSec)
	a.IowaitCritSec = clampInt(a.IowaitCritSec, 0, 86400, da.IowaitCritSec)
	a.PSIIOWarnSec = clampInt(a.PSIIOWarnSec, 0, 86400, da.PSIIOWarnSec)
	a.SwapRisingWindowSec = clampInt(a.SwapRisingWindowSec, 60, 86400, da.SwapRisingWindowSec)
	a.UnreachableFailures = clampInt(a.UnreachableFailures, 1, 100, da.UnreachableFailures)
	a.ResolveSamples = clampInt(a.ResolveSamples, 1, 20, da.ResolveSamples)
	if a.CriticalServices == nil {
		a.CriticalServices = da.CriticalServices
	}
	a.CriticalServices = cleanList(a.CriticalServices)
	return s, nil
}

func (s Settings) JSON() string {
	b, _ := json.Marshal(s)
	return string(b)
}

// IsExcluded reports whether an address or endpoint key is on the exclusion list.
// An entry "1.2.3.4" excludes every port; "1.2.3.4:2222" only that endpoint.
func (s Settings) IsExcluded(address string, port int) bool {
	addr := strings.ToLower(strings.TrimSpace(address))
	ep := fmt.Sprintf("%s:%d", addr, port)
	for _, e := range s.ExcludedAddresses {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == addr || e == ep {
			return true
		}
	}
	return false
}

func (s Settings) intervalFor(fast bool) time.Duration {
	if fast {
		return time.Duration(s.FastIntervalSec) * time.Second
	}
	return time.Duration(s.NormalIntervalSec) * time.Second
}
