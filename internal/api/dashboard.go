package api

// Optional mobile dashboard (/dashboard). Off by default; enabled with
// WEBTERM_DASHBOARD=true. When disabled none of these routes exist.
//
// Read-only: it only reads collector state and alerts through the browser
// session — no API token, no write actions. Thresholds, the groups shown,
// hidden hosts and known-issue notes are settings (nothing site-specific in
// source).

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"webterm/internal/auth"
	"webterm/internal/metrics"
	"webterm/internal/store"
)

// dashboardToken lets the dashboard reuse the v1 metrics handlers with the
// session user's full host list. It is never stored; audit rows are skipped
// for it (the page polls every 30 s).
var dashboardToken = &store.APIToken{ID: 0, Name: "dashboard (session)"}

type DashboardKnownIssue struct {
	Match string `json:"match"` // case-insensitive substring of host name or address
	Note  string `json:"note"`
}

type DashboardSettings struct {
	Groups        []string              `json:"groups"`       // empty = every monitored group
	HiddenHosts   []string              `json:"hidden_hosts"` // exact name, address or address:port
	KnownIssues   []DashboardKnownIssue `json:"known_issues"`
	DiskWarnPct   float64               `json:"disk_warn_pct"`
	DiskCritPct   float64               `json:"disk_crit_pct"`
	LoadWarn      float64               `json:"load_per_core_warn"`
	LoadCrit      float64               `json:"load_per_core_crit"`
	IowaitWarnPct float64               `json:"iowait_warn_pct"`
	CPUBusyPct    float64               `json:"cpu_busy_pct"`
	MemWarnPct    float64               `json:"mem_warn_pct"`
	RefreshSec    int                   `json:"refresh_sec"`
}

func DefaultDashboardSettings() DashboardSettings {
	return DashboardSettings{
		Groups: []string{}, HiddenHosts: []string{}, KnownIssues: []DashboardKnownIssue{},
		DiskWarnPct: 90, DiskCritPct: 95, LoadWarn: 1.5, LoadCrit: 2.5,
		IowaitWarnPct: 20, CPUBusyPct: 80, MemWarnPct: 90, RefreshSec: 30,
	}
}

func cleanStrings(in []string, maxItems, maxLen int) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || len([]rune(v)) > maxLen || seen[strings.ToLower(v)] {
			continue
		}
		seen[strings.ToLower(v)] = true
		out = append(out, v)
		if len(out) >= maxItems {
			break
		}
	}
	return out
}

func (d DashboardSettings) normalized() (DashboardSettings, error) {
	def := DefaultDashboardSettings()
	d.Groups = cleanStrings(d.Groups, 50, 100)
	d.HiddenHosts = cleanStrings(d.HiddenHosts, 200, 120)
	ki := []DashboardKnownIssue{}
	for _, k := range d.KnownIssues {
		k.Match, k.Note = strings.TrimSpace(k.Match), strings.TrimSpace(k.Note)
		if k.Match == "" || k.Note == "" {
			continue
		}
		if len([]rune(k.Match)) > 120 || len([]rune(k.Note)) > 300 {
			return d, fmt.Errorf("已知事項：主機關鍵字最多 120 字、說明最多 300 字")
		}
		ki = append(ki, k)
	}
	if len(ki) > 100 {
		return d, fmt.Errorf("已知事項最多 100 筆")
	}
	d.KnownIssues = ki
	def0 := func(p *float64, v float64) {
		if *p == 0 {
			*p = v
		}
	}
	def0(&d.DiskWarnPct, def.DiskWarnPct)
	def0(&d.DiskCritPct, def.DiskCritPct)
	def0(&d.LoadWarn, def.LoadWarn)
	def0(&d.LoadCrit, def.LoadCrit)
	def0(&d.IowaitWarnPct, def.IowaitWarnPct)
	def0(&d.CPUBusyPct, def.CPUBusyPct)
	def0(&d.MemWarnPct, def.MemWarnPct)
	if d.RefreshSec == 0 {
		d.RefreshSec = def.RefreshSec
	}
	switch {
	case d.DiskWarnPct < 1 || d.DiskCritPct > 100 || d.DiskWarnPct >= d.DiskCritPct:
		return d, fmt.Errorf("磁碟門檻需在 1–100%% 之間，且黃燈（%g）低於紅燈（%g）", d.DiskWarnPct, d.DiskCritPct)
	case d.LoadWarn <= 0 || d.LoadCrit > 100 || d.LoadWarn >= d.LoadCrit:
		return d, fmt.Errorf("load/核門檻需大於 0，且黃燈（%g）低於紅燈（%g）", d.LoadWarn, d.LoadCrit)
	case d.IowaitWarnPct <= 0 || d.IowaitWarnPct > 100 || d.CPUBusyPct <= 0 || d.CPUBusyPct > 100 || d.MemWarnPct <= 0 || d.MemWarnPct > 100:
		return d, fmt.Errorf("iowait、CPU 忙碌、記憶體門檻需在 1–100%% 之間")
	case d.RefreshSec < 15 || d.RefreshSec > 300:
		return d, fmt.Errorf("更新間隔需在 15–300 秒之間")
	}
	return d, nil
}

func (s *Server) loadDashboardSettings() DashboardSettings {
	raw, _ := s.store.GetDashboardSettingsJSON()
	d := DefaultDashboardSettings()
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &d)
	}
	if n, err := d.normalized(); err == nil {
		return n
	}
	return DefaultDashboardSettings()
}

// ---------- evaluation ----------

type dashReason struct {
	Level string `json:"level"` // warn | crit
	Text  string `json:"text"`
}

type dashHost struct {
	v1MetricsHostDTO
	Group       string        `json:"group"`
	Level       string        `json:"level"` // crit | down | warn | stale | maint | ok
	Reasons     []dashReason  `json:"reasons"`
	Diagnosis   []dashReason  `json:"diagnosis"`
	KnownIssues []string      `json:"known_issues"`
	MemUsedPct  *float64      `json:"mem_used_pct"`
	SwapUsedPct *float64      `json:"swap_used_pct"`
	DiskMax     *metrics.Disk `json:"disk_max"`
	AlertCount  int           `json:"alert_count"`
}

// levelRank orders severities (lower = worse): unreachable, red, yellow, stale, maintenance, ok.
var levelRank = map[string]int{"down": 0, "crit": 1, "warn": 2, "stale": 3, "maint": 4, "ok": 5}

func pct(used, total *int64) *float64 {
	if used == nil || total == nil || *total <= 0 {
		return nil
	}
	v := math.Round(1000*float64(*used)/float64(*total)) / 10
	return &v
}

func worse(cur, next string) string {
	if levelRank[next] < levelRank[cur] {
		return next
	}
	return cur
}

func evaluateDashHost(d *dashHost, m *metrics.Metrics, alerts []v1AlertDTO, cfg DashboardSettings) {
	d.Level = "ok"
	covered := map[string]bool{} // topics already explained by a firing alert
	add := func(list *[]dashReason, lvl, text string) { *list = append(*list, dashReason{Level: lvl, Text: text}) }
	for _, a := range alerts {
		lvl := "warn"
		if a.Severity == "critical" {
			lvl = "crit"
		}
		d.Level = worse(d.Level, lvl)
		// Firing alerts come first; drop the leading host name from the message.
		msg := strings.TrimPrefix(a.Message, a.Name)
		msg = strings.TrimSpace(strings.TrimPrefix(msg, metrics.ShortName(a.Name)))
		add(&d.Reasons, lvl, "告警："+msg)
		covered[alertTopic(a.Rule)] = true
	}
	if !d.OK && !d.Maintenance && d.CollectedAt != nil {
		d.Level = worse(d.Level, "down")
		msg := "無法收集資料"
		if covered["unreachable"] {
			msg = "連線失敗"
		}
		if d.Error != nil {
			msg += "：" + *d.Error
		}
		add(&d.Reasons, "crit", msg)
		add(&d.Diagnosis, "crit", "連不上主機：先確認主機是否開機、SSH 服務與網路是否正常。")
	} else if d.Stale && !d.Maintenance {
		d.Level = worse(d.Level, "stale")
		if d.AgeSec != nil {
			add(&d.Reasons, "warn", fmt.Sprintf("資料已 %d 秒未更新", *d.AgeSec))
		} else {
			add(&d.Reasons, "warn", "尚未收到資料")
		}
	}
	if m != nil {
		d.MemUsedPct = pct(m.MemUsedBytes, m.MemTotalBytes)
		d.SwapUsedPct = pct(m.SwapUsedBytes, m.SwapTotalBytes)
		for i := range m.Disks {
			dk := m.Disks[i]
			if dk.Pct != nil && (d.DiskMax == nil || *dk.Pct > *d.DiskMax.Pct) {
				d.DiskMax = &m.Disks[i]
			}
		}
		if dm := d.DiskMax; dm != nil {
			switch {
			case *dm.Pct >= cfg.DiskCritPct:
				d.Level = worse(d.Level, "crit")
				if !covered["disk"] {
					add(&d.Reasons, "crit", fmt.Sprintf("磁碟 %s %.1f%%", dm.Mount, *dm.Pct))
				}
				if !covered["disk"] {
					add(&d.Diagnosis, "crit", fmt.Sprintf("磁碟 %s 已達 %.1f%%（紅燈 ≥ %g%%）：盡快清理日誌、暫存或舊備份，避免服務寫入失敗。", dm.Mount, *dm.Pct, cfg.DiskCritPct))
				}
			case *dm.Pct >= cfg.DiskWarnPct:
				d.Level = worse(d.Level, "warn")
				if !covered["disk"] {
					add(&d.Reasons, "warn", fmt.Sprintf("磁碟 %s %.1f%%", dm.Mount, *dm.Pct))
				}
				if !covered["disk"] {
					add(&d.Diagnosis, "warn", fmt.Sprintf("磁碟 %s 達 %.1f%%（黃燈 ≥ %g%%）：安排清理或擴充空間。", dm.Mount, *dm.Pct, cfg.DiskWarnPct))
				}
			}
		}
		if lp := m.LoadPerCore; lp != nil && *lp >= cfg.LoadWarn {
			lvl := "warn"
			if *lp >= cfg.LoadCrit {
				lvl = "crit"
			}
			d.Level = worse(d.Level, lvl)
			if !covered["load"] {
				add(&d.Reasons, lvl, fmt.Sprintf("load/核 %.2f", *lp))
			}
			top := ""
			if len(m.TopProcesses) > 0 {
				top = fmt.Sprintf("（最忙程序：%s %.0f%%）", m.TopProcesses[0].Comm, m.TopProcesses[0].CPUPct)
			}
			switch {
			case m.IowaitPct != nil && *m.IowaitPct >= cfg.IowaitWarnPct:
				add(&d.Diagnosis, lvl, fmt.Sprintf("load 高且 iowait %.1f%%：多半在等 I/O，先查 NFS 掛載是否卡住或磁碟延遲。", *m.IowaitPct))
			case m.CPUPct != nil && *m.CPUPct >= cfg.CPUBusyPct:
				add(&d.Diagnosis, lvl, fmt.Sprintf("load 高且 CPU %.1f%%：多半是流量或爬蟲，先看網站存取紀錄與前幾名程序%s。", *m.CPUPct, top))
			default:
				add(&d.Diagnosis, lvl, "load 高但 CPU 與 iowait 不高：可能是大量短命程序或卡在 D 狀態的程序"+top+"。")
			}
		}
		if d.MemUsedPct != nil && *d.MemUsedPct >= cfg.MemWarnPct {
			d.Level = worse(d.Level, "warn")
			add(&d.Reasons, "warn", fmt.Sprintf("記憶體 %.1f%%", *d.MemUsedPct))
			msg := fmt.Sprintf("記憶體使用 %.1f%%", *d.MemUsedPct)
			if d.SwapUsedPct != nil && *d.SwapUsedPct > 0 {
				msg += fmt.Sprintf("、swap %.1f%%", *d.SwapUsedPct)
			}
			add(&d.Diagnosis, "warn", msg+"：檢查是否有程序記憶體持續成長（PHP-FPM、MySQL 緩衝設定）。")
		}
		if n := len(m.FailedUnits); n > 0 {
			d.Level = worse(d.Level, "warn")
			if !covered["units"] {
				add(&d.Reasons, "warn", fmt.Sprintf("%d 個服務失敗", n))
			}
			add(&d.Diagnosis, "warn", "systemd 有失敗的服務："+strings.Join(m.FailedUnits, "、")+"。")
		}
		svc := make([]string, 0)
		for name, st := range m.Services {
			if st == "failed" { // inactive / not_installed / unknown are not treated as faults
				svc = append(svc, name)
			}
		}
		sort.Strings(svc)
		if len(svc) > 0 {
			d.Level = worse(d.Level, "warn")
			add(&d.Reasons, "warn", "服務失敗 "+strings.Join(svc, "、"))
		}
		if m.RebootRequired != nil && *m.RebootRequired {
			add(&d.Diagnosis, "warn", "主機提示需要重新開機（reboot-required），請在維護窗口處理。")
		}
	}
	for _, a := range alerts {
		lvl := "warn"
		if a.Severity == "critical" {
			lvl = "crit"
		}
		if a.Hint != "" {
			add(&d.Diagnosis, lvl, a.Hint)
		}
	}
	if d.Maintenance {
		d.Level = "maint"
	}
	d.Diagnosis = dedupReasons(d.Diagnosis)
}

func alertTopic(rule string) string {
	switch {
	case strings.HasPrefix(rule, "disk_"):
		return "disk"
	case strings.HasPrefix(rule, "load_"):
		return "load"
	case rule == metrics.RuleFailedUnits || rule == metrics.RuleServiceFailed:
		return "units"
	case rule == metrics.RuleHostUnreachable:
		return "unreachable"
	}
	return rule
}

func dedupReasons(in []dashReason) []dashReason {
	out := []dashReason{}
	seen := map[string]bool{}
	for _, r := range in {
		if !seen[r.Text] {
			seen[r.Text] = true
			out = append(out, r)
		}
	}
	return out
}

func hostHidden(hs metrics.HostStatus, hidden []string) bool {
	for _, h := range hidden {
		if strings.EqualFold(h, hs.Name) || strings.EqualFold(h, hs.Address) || strings.EqualFold(h, hs.EndpointKey) ||
			strings.EqualFold(h, metrics.ShortName(hs.Name)) {
			return true
		}
	}
	return false
}

func (s *Server) dashboardStatuses(u *store.User, cfg DashboardSettings) []metrics.HostStatus {
	all := s.visibleStatuses(u, dashboardToken, "")
	out := make([]metrics.HostStatus, 0, len(all))
	for _, hs := range all {
		if hostHidden(hs, cfg.HiddenHosts) {
			continue
		}
		if len(cfg.Groups) > 0 {
			in := false
			for _, g := range hs.Groups {
				if store.MatchGroupFilter(g, cfg.Groups) {
					in = true
					break
				}
			}
			if !in {
				continue
			}
		}
		out = append(out, hs)
	}
	return out
}

// ---------- handlers ----------

func (s *Server) handleDashboardData(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	cfg := s.loadDashboardSettings()
	now := time.Now()
	health := s.metrics.Health()
	avail, reason := true, ""
	switch {
	case !health.Enabled:
		avail, reason = false, "collector_disabled"
	case !health.Running:
		avail, reason = false, "collector_not_running"
	}

	list := s.dashboardStatuses(u, cfg)
	byEP := map[string]bool{}
	for _, hs := range list {
		byEP[hs.EndpointKey] = true
	}
	rawAlerts, _ := s.store.ListMetricAlerts(u.ID, time.Time{}, "firing", 500)
	alertsByEP := map[string][]v1AlertDTO{}
	alerts := []v1AlertDTO{}
	for _, a := range rawAlerts {
		if !byEP[a.EndpointKey] {
			continue
		}
		if strings.HasPrefix(a.Rule, "disk_") && metrics.IsSnapshotMount(a.Detail) {
			continue
		}
		dto := v1AlertDTO{
			ID: a.ID, HostID: a.HostPublicID, EndpointKey: a.EndpointKey, Name: a.Name, Severity: a.Severity,
			Rule: a.Rule, Message: metrics.FormatAlertMessage(a, now), Hint: metrics.AlertHint(a.Rule),
			Value: a.Value, PeakValue: a.PeakValue, Threshold: a.Threshold, Detail: a.Detail,
			StartedAt: fmtTime(a.StartedAt), DurationSec: int64(now.Sub(a.StartedAt) / time.Second),
			State: a.State, UpdatedAt: fmtTime(a.UpdatedAt), Context: json.RawMessage("null"),
		}
		alerts = append(alerts, dto)
		alertsByEP[a.EndpointKey] = append(alertsByEP[a.EndpointKey], dto)
	}
	sort.SliceStable(alerts, func(i, j int) bool {
		if alerts[i].Severity != alerts[j].Severity {
			return alerts[i].Severity == "critical"
		}
		return alerts[i].DurationSec > alerts[j].DurationSec
	})

	hosts := make([]dashHost, 0, len(list))
	for _, hs := range list {
		d := dashHost{v1MetricsHostDTO: buildMetricsHostDTO(hs, now), Reasons: []dashReason{}, Diagnosis: []dashReason{}, KnownIssues: []string{}}
		if len(hs.Groups) > 0 {
			d.Group = hs.Groups[0]
		}
		var m *metrics.Metrics
		if len(hs.Metrics) > 0 && string(hs.Metrics) != "null" {
			var mm metrics.Metrics
			if json.Unmarshal(hs.Metrics, &mm) == nil {
				// Snapshot mounts are never shown (older samples may still contain them).
				kept := mm.Disks[:0]
				var maxPct *float64
				for _, dk := range mm.Disks {
					if metrics.IsSnapshotMount(dk.Mount) {
						continue
					}
					kept = append(kept, dk)
					if dk.Pct != nil && (maxPct == nil || *dk.Pct > *maxPct) {
						v := *dk.Pct
						maxPct = &v
					}
				}
				mm.Disks, mm.DiskMaxPct = kept, maxPct
				m = &mm
				if b, err := json.Marshal(mm); err == nil {
					d.Metrics = b
				}
			}
		}
		for _, k := range cfg.KnownIssues {
			mk := strings.ToLower(k.Match)
			if strings.Contains(strings.ToLower(hs.Name), mk) || strings.Contains(strings.ToLower(hs.Address), mk) {
				d.KnownIssues = append(d.KnownIssues, k.Note)
			}
		}
		d.AlertCount = len(alertsByEP[hs.EndpointKey])
		evaluateDashHost(&d, m, alertsByEP[hs.EndpointKey], cfg)
		hosts = append(hosts, d)
	}
	sort.SliceStable(hosts, func(i, j int) bool {
		if levelRank[hosts[i].Level] != levelRank[hosts[j].Level] {
			return levelRank[hosts[i].Level] < levelRank[hosts[j].Level]
		}
		return hosts[i].DisplayName < hosts[j].DisplayName
	})

	type group struct {
		Name  string     `json:"name"`
		Worst string     `json:"worst"`
		Hosts []dashHost `json:"hosts"`
	}
	gIdx := map[string]int{}
	groups := []group{}
	counts := map[string]int{"crit": 0, "warn": 0, "ok": 0, "maint": 0}
	for _, h := range hosts {
		switch h.Level {
		case "crit", "down":
			counts["crit"]++
		case "warn", "stale":
			counts["warn"]++
		default:
			counts[h.Level]++
		}
		i, ok := gIdx[h.Group]
		if !ok {
			i = len(groups)
			gIdx[h.Group] = i
			groups = append(groups, group{Name: h.Group, Worst: h.Level})
		}
		groups[i].Hosts = append(groups[i].Hosts, h)
		groups[i].Worst = worse(groups[i].Worst, h.Level)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if levelRank[groups[i].Worst] != levelRank[groups[j].Worst] {
			return levelRank[groups[i].Worst] < levelRank[groups[j].Worst]
		}
		return groups[i].Name < groups[j].Name
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at": fmtTime(now),
		"settings":     cfg,
		"metrics": map[string]any{
			"available":       avail,
			"reason":          reason,
			"enabled":         health.Enabled,
			"running":         health.Running,
			"last_success_at": fmtTimePtr(health.LastSuccessAt),
			"last_tick_at":    fmtTimePtr(health.LastTickAt),
			"targets":         health.Targets,
			"collector":       metrics.CollectorVersion,
		},
		"summary": counts,
		"total":   len(hosts),
		"alerts":  alerts,
		"groups":  groups,
	})
}

func (s *Server) handleDashboardHistory(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	cfg := s.loadDashboardSettings()
	id := strings.TrimSpace(r.PathValue("id"))
	visible := false
	for _, hs := range s.dashboardStatuses(u, cfg) {
		if hs.HostPublicID == id {
			visible = true
			break
		}
		for _, hid := range hs.HostIDs {
			if hid == id {
				visible = true
			}
		}
	}
	if !visible {
		writeError(w, http.StatusNotFound, "此主機不在儀表板範圍內")
		return
	}
	q := r.URL.Query()
	if rg := q.Get("range"); rg != "" && rg != "1h" && rg != "6h" && rg != "24h" {
		writeError(w, http.StatusBadRequest, "range 只接受 1h、6h、24h")
		return
	}
	s.handleV1HostMetricsHistory(w, r, u, dashboardToken)
}

func (s *Server) handleGetDashboardSettings(w http.ResponseWriter, r *http.Request) {
	groups := []string{}
	if u := auth.UserFromContext(r.Context()); u != nil {
		seen := map[string]bool{}
		for _, hs := range s.visibleStatuses(u, dashboardToken, "") {
			for _, g := range hs.Groups {
				// Offer every level ("tn", "tn / bt", "tn / bt / 69"); a parent includes its children.
				parts := strings.Split(strings.ReplaceAll(g, "\\", "/"), "/")
				for i := range parts {
					p := strings.TrimSpace(parts[0])
					for _, x := range parts[1 : i+1] {
						p += " / " + strings.TrimSpace(x)
					}
					if p != "" && !seen[p] {
						seen[p] = true
						groups = append(groups, p)
					}
				}
			}
		}
		sort.Strings(groups)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":         s.loadDashboardSettings(),
		"defaults":         DefaultDashboardSettings(),
		"monitored_groups": groups,
	})
}

func (s *Server) handleSaveDashboardSettings(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	d := DefaultDashboardSettings()
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&d); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	n, err := d.normalized()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	b, _ := json.Marshal(n)
	if err := s.store.SaveDashboardSettingsJSON(string(b)); err != nil {
		writeError(w, http.StatusInternalServerError, "儲存儀表板設定失敗")
		return
	}
	s.auditSession(r, u, fmt.Sprintf("dashboard settings saved groups=%d hidden=%d known=%d disk=%g/%g load=%g/%g",
		len(n.Groups), len(n.HiddenHosts), len(n.KnownIssues), n.DiskWarnPct, n.DiskCritPct, n.LoadWarn, n.LoadCrit))
	writeJSON(w, http.StatusOK, map[string]any{"settings": n})
}

// registerDashboardRoutes is called only when the dashboard is enabled.
func (s *Server) registerDashboardRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/dashboard/data", s.auth.RequireAuth(s.handleDashboardData))
	mux.HandleFunc("GET /api/dashboard/hosts/{id}/history", s.auth.RequireAuth(s.handleDashboardHistory))
	mux.HandleFunc("GET /api/dashboard/settings", s.auth.RequireAuth(s.handleGetDashboardSettings))
	mux.HandleFunc("PUT /api/dashboard/settings", s.auth.RequireAuth(s.handleSaveDashboardSettings))
}

// DashboardEnabled reports whether the optional dashboard is on.
func (s *Server) DashboardEnabled() bool { return s.cfg.DashboardEnabled }
