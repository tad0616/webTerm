package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"webterm/internal/auth"
	"webterm/internal/metrics"
	"webterm/internal/store"
)

const (
	v1MetricsRateLimitPerMin = 60
	v1MetricsMaxConcurrent   = 10

	ErrCodeNotMonitored    = "not_monitored"
	ErrCodeGroupNotInScope = "group_not_in_scope"
	ErrCodeMetricsDisabled = "metrics_disabled"
	maxHistoryPoints       = 2000
)

// ValidTokenScopes lists every scope a token may carry.
var ValidTokenScopes = []string{"hosts:read", "exec:readonly", "exec:remediate", "metrics:read"}

func filterValidScopes(in []string) []string {
	valid := map[string]bool{}
	for _, s := range ValidTokenScopes {
		valid[s] = true
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, sc := range in {
		sc = strings.TrimSpace(sc)
		if valid[sc] && !seen[sc] {
			seen[sc] = true
			out = append(out, sc)
		}
	}
	return out
}

// Metrics returns the collector (used by main to start/stop it).
func (s *Server) Metrics() *metrics.Collector { return s.metrics }

func (s *Server) requireMetricsToken(next func(http.ResponseWriter, *http.Request, *store.User, *store.APIToken)) http.HandlerFunc {
	return s.requireV1TokenWithLimiter("metrics", "metrics:read", next)
}

func fmtTime(t time.Time) string { return t.In(time.Local).Format(time.RFC3339) }

func fmtTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	v := fmtTime(*t)
	return &v
}

func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ---------- DTOs ----------

type v1MetricsHostDTO struct {
	HostID              string          `json:"host_id"`
	HostIDs             []string        `json:"host_ids"`
	EndpointKey         string          `json:"endpoint_key"`
	Name                string          `json:"name"`
	DisplayName         string          `json:"display_name"`
	Address             string          `json:"address"`
	Groups              []string        `json:"groups"`
	IntervalSec         int             `json:"interval_sec"`
	CollectedAt         *string         `json:"collected_at"`
	MetricsCollectedAt  *string         `json:"metrics_collected_at"`
	AgeSec              *int64          `json:"age_sec"`
	Stale               bool            `json:"stale"`
	OK                  bool            `json:"ok"`
	ErrorCode           *string         `json:"error_code"`
	Error               *string         `json:"error"`
	DurationMs          int64           `json:"duration_ms"`
	ConsecutiveFailures int             `json:"consecutive_failures"`
	InBackoff           bool            `json:"in_backoff"`
	NextAttemptAt       string          `json:"next_attempt_at"`
	CollectorVersion    *string         `json:"collector_version"`
	Maintenance         bool            `json:"maintenance"`
	MaintenanceReason   *string         `json:"maintenance_reason"`
	Metrics             json.RawMessage `json:"metrics"`
}

func buildMetricsHostDTO(hs metrics.HostStatus, now time.Time) v1MetricsHostDTO {
	d := v1MetricsHostDTO{
		HostID: hs.HostPublicID, HostIDs: hs.HostIDs, EndpointKey: hs.EndpointKey, Name: hs.Name,
		DisplayName: metrics.ShortName(hs.Name), Address: hs.Address, Groups: hs.Groups,
		IntervalSec: int(hs.Interval / time.Second), CollectedAt: fmtTimePtr(hs.CollectedAt),
		MetricsCollectedAt: fmtTimePtr(hs.MetricsCollectedAt), OK: hs.OK,
		ErrorCode: strPtrOrNil(hs.ErrorCode), Error: strPtrOrNil(hs.Error), DurationMs: hs.DurationMs,
		ConsecutiveFailures: hs.ConsecutiveFailures, InBackoff: hs.InBackoff,
		NextAttemptAt: fmtTime(hs.NextAttemptAt), CollectorVersion: strPtrOrNil(hs.CollectorVersion),
		Metrics: hs.Metrics, Maintenance: hs.Maintenance != "", MaintenanceReason: strPtrOrNil(hs.Maintenance),
	}
	if d.Metrics == nil {
		d.Metrics = json.RawMessage("null")
	}
	if hs.CollectedAt == nil {
		// Never attempted yet (just started / newly added).
		d.Stale = true
		pending := "pending"
		d.ErrorCode = &pending
		return d
	}
	age := int64(now.Sub(*hs.CollectedAt) / time.Second)
	if age < 0 {
		age = 0
	}
	d.AgeSec = &age
	d.Stale = !hs.OK || time.Duration(age)*time.Second > 3*hs.Interval
	return d
}

// visibleStatuses returns the collector states the token may see, optionally
// narrowed by a group filter.
func (s *Server) visibleStatuses(u *store.User, tok *store.APIToken, groupFilter string) []metrics.HostStatus {
	all := s.metrics.Statuses()
	out := make([]metrics.HostStatus, 0, len(all))
	for _, hs := range all {
		if hs.UserID != u.ID {
			continue
		}
		visible := false
		for _, g := range hs.Groups {
			if tok.AllowsGroup(g) && (groupFilter == "" || store.MatchGroupFilter(g, []string{groupFilter})) {
				visible = true
				break
			}
		}
		if visible {
			out = append(out, hs)
		}
	}
	return out
}

// groupFilterAllowed reports whether a ?group= filter lies inside the token's scope.
func groupFilterAllowed(tok *store.APIToken, group string) bool {
	if group == "" || len(tok.AllowedGroups) == 0 {
		return true
	}
	return tok.AllowsGroup(group)
}

func (s *Server) auditMetrics(r *http.Request, u *store.User, tok *store.APIToken, decision, errCode, hostID, hostName, summary string, start time.Time) {
	if tok == dashboardToken { // session dashboard polling is not an API-token call
		return
	}
	s.store.AddAPIAuditLog(store.APIAuditLog{
		UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: auth.ClientIP(r),
		Method: r.Method, Endpoint: r.URL.Path, HostPublicID: hostID, HostName: hostName,
		ActionSummary: summary, Decision: decision, ErrorCode: errCode,
		DurationMs: time.Since(start).Milliseconds(),
	})
}

// ---------- GET /api/v1/metrics ----------

func (s *Server) handleV1MetricsList(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	start := time.Now()
	group := strings.TrimSpace(r.URL.Query().Get("group"))
	if !groupFilterAllowed(tok, group) {
		s.auditMetrics(r, u, tok, "denied", ErrCodeGroupNotInScope, "", "", fmt.Sprintf("metrics list group=%q", group), start)
		writeV1Error(w, http.StatusForbidden, ErrCodeGroupNotInScope, "查詢的分組不在此 API 金鑰的授權範圍內")
		return
	}
	now := time.Now()
	list := s.visibleStatuses(u, tok, group)
	hosts := make([]v1MetricsHostDTO, 0, len(list))
	staleCount, failCount := 0, 0
	for _, hs := range list {
		d := buildMetricsHostDTO(hs, now)
		if d.Stale {
			staleCount++
		}
		if !d.OK {
			failCount++
		}
		hosts = append(hosts, d)
	}
	s.auditMetrics(r, u, tok, "allowed", "", "", "", fmt.Sprintf("metrics list group=%q returned=%d", group, len(hosts)), start)
	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at":      fmtTime(now),
		"group":             group,
		"collector_enabled": s.metrics.Settings().Enabled,
		"collector_version": metrics.CollectorVersion,
		"count":             len(hosts),
		"stale_count":       staleCount,
		"failed_count":      failCount,
		"hosts":             hosts,
	})
}

// resolveMetricsHost maps a hosts-API UUID to the monitored endpoint, enforcing scope.
func (s *Server) resolveMetricsHost(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken, start time.Time) (*store.Host, metrics.HostStatus, bool) {
	publicID := strings.TrimSpace(r.PathValue("id"))
	host, err := s.store.GetHostByPublicID(u.ID, publicID)
	if err != nil || host == nil || !tok.AllowsGroup(host.GroupName) {
		s.auditMetrics(r, u, tok, "denied", ErrCodeHostNotInScope, publicID, "", "metrics host lookup", start)
		writeV1Error(w, http.StatusForbidden, ErrCodeHostNotInScope, "無權限存取此主機或不在金鑰授權範圍內")
		return nil, metrics.HostStatus{}, false
	}
	hs, ok := s.metrics.StatusFor(u.ID, metrics.EndpointKey(host))
	if !ok {
		s.auditMetrics(r, u, tok, "denied", ErrCodeNotMonitored, host.PublicID, host.Name, "metrics host not monitored", start)
		writeV1Error(w, http.StatusNotFound, ErrCodeNotMonitored, "此主機不在監測範圍內（未列入監測分組或在排除清單中）")
		return nil, metrics.HostStatus{}, false
	}
	return host, hs, true
}

// ---------- GET /api/v1/hosts/{id}/metrics ----------

func (s *Server) handleV1HostMetrics(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	start := time.Now()
	host, hs, ok := s.resolveMetricsHost(w, r, u, tok, start)
	if !ok {
		return
	}
	d := buildMetricsHostDTO(hs, time.Now())
	s.auditMetrics(r, u, tok, "allowed", "", host.PublicID, host.Name, "metrics host latest", start)
	writeJSON(w, http.StatusOK, d)
}

// ---------- GET /api/v1/hosts/{id}/metrics/history ----------

var historyRanges = map[string]struct {
	span     time.Duration
	autoStep time.Duration
	rollup   bool
}{
	"1h":  {time.Hour, 30 * time.Second, false},
	"6h":  {6 * time.Hour, 2 * time.Minute, false},
	"24h": {24 * time.Hour, 5 * time.Minute, false},
	"7d":  {7 * 24 * time.Hour, time.Hour, false},
	"30d": {30 * 24 * time.Hour, 6 * time.Hour, true},
}

func parseStep(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "auto" {
		return 0, nil
	}
	if n, err := strconv.Atoi(raw); err == nil { // plain seconds
		return time.Duration(n) * time.Second, nil
	}
	if strings.HasSuffix(raw, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(raw, "d"))
		if err != nil {
			return 0, err
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	return time.ParseDuration(raw)
}

type historyPointDTO map[string]any

func roundTo(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

func (s *Server) handleV1HostMetricsHistory(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	start := time.Now()
	q := r.URL.Query()
	rangeKey := strings.TrimSpace(q.Get("range"))
	if rangeKey == "" {
		rangeKey = "1h"
	}
	rg, ok := historyRanges[rangeKey]
	if !ok {
		writeV1Error(w, http.StatusBadRequest, ErrCodeInvalidRequest, "range 只接受 1h、6h、24h、7d、30d")
		return
	}
	step, err := parseStep(q.Get("step"))
	if err != nil || step < 0 {
		writeV1Error(w, http.StatusBadRequest, ErrCodeInvalidRequest, "step 格式錯誤（例如 auto、30s、5m、1h）")
		return
	}
	if step == 0 {
		step = rg.autoStep
	}
	minStep := 30 * time.Second
	if rg.rollup {
		minStep = 5 * time.Minute
	}
	if step < minStep {
		step = minStep
	}
	if int(rg.span/step) > maxHistoryPoints {
		writeV1Error(w, http.StatusBadRequest, ErrCodeInvalidRequest, fmt.Sprintf("step 太小，單次最多 %d 個資料點", maxHistoryPoints))
		return
	}

	host, hs, ok := s.resolveMetricsHost(w, r, u, tok, start)
	if !ok {
		return
	}
	now := time.Now()
	since := now.Add(-rg.span)
	points, err := s.store.QueryMetricHistory(u.ID, hs.EndpointKey, since, step, rg.rollup)
	if err != nil {
		writeV1Error(w, http.StatusInternalServerError, ErrCodeInternalError, "讀取歷史資料失敗")
		return
	}

	intCols := map[string]bool{
		"mem_total_bytes": true, "mem_used_bytes": true, "mem_available_bytes": true,
		"swap_total_bytes": true, "swap_used_bytes": true,
		"net_rx_bytes_total": true, "net_tx_bytes_total": true, "tcp_established": true,
	}
	rxIdx := store.MetricColIndex["net_rx_bytes_total"]
	txIdx := store.MetricColIndex["net_tx_bytes_total"]
	memT, memU := store.MetricColIndex["mem_total_bytes"], store.MetricColIndex["mem_used_bytes"]
	swT, swU := store.MetricColIndex["swap_total_bytes"], store.MetricColIndex["swap_used_bytes"]

	out := make([]historyPointDTO, 0, len(points))
	for i, p := range points {
		pt := historyPointDTO{
			"t":          fmtTime(p.BucketStart),
			"samples":    p.Samples,
			"ok_samples": p.OKSamples,
		}
		for ci, c := range store.MetricCols {
			v := p.Values[ci]
			switch {
			case v == nil:
				pt[c] = nil
			case intCols[c]:
				pt[c] = int64(math.Round(*v))
			default:
				pt[c] = roundTo(*v, 2)
			}
		}
		pt["load_per_core_max"] = nil
		if p.LoadPerCoreMax != nil {
			pt["load_per_core_max"] = roundTo(*p.LoadPerCoreMax, 2)
		}
		pt["iowait_pct_max"] = nil
		if p.IowaitPctMax != nil {
			pt["iowait_pct_max"] = roundTo(*p.IowaitPctMax, 1)
		}
		pt["mem_used_pct"] = nil
		if p.Values[memT] != nil && p.Values[memU] != nil && *p.Values[memT] > 0 {
			pt["mem_used_pct"] = roundTo(100**p.Values[memU] / *p.Values[memT], 1)
		}
		pt["swap_used_pct"] = nil
		if p.Values[swT] != nil && p.Values[swU] != nil && *p.Values[swT] > 0 {
			pt["swap_used_pct"] = roundTo(100**p.Values[swU] / *p.Values[swT], 1)
		}
		// Network rate between consecutive buckets (bytes/s); null across counter resets / gaps.
		pt["net_rx_bytes_per_sec"] = nil
		pt["net_tx_bytes_per_sec"] = nil
		if i > 0 {
			prev := points[i-1]
			dt := p.BucketStart.Sub(prev.BucketStart).Seconds()
			if dt > 0 && dt <= 3*step.Seconds() {
				if a, b := prev.Values[rxIdx], p.Values[rxIdx]; a != nil && b != nil && *b >= *a {
					pt["net_rx_bytes_per_sec"] = int64((*b - *a) / dt)
				}
				if a, b := prev.Values[txIdx], p.Values[txIdx]; a != nil && b != nil && *b >= *a {
					pt["net_tx_bytes_per_sec"] = int64((*b - *a) / dt)
				}
			}
		}
		out = append(out, pt)
	}

	s.auditMetrics(r, u, tok, "allowed", "", host.PublicID, host.Name,
		fmt.Sprintf("metrics history range=%s step=%s points=%d", rangeKey, step, len(out)), start)
	writeJSON(w, http.StatusOK, map[string]any{
		"host_id":      host.PublicID,
		"endpoint_key": hs.EndpointKey,
		"name":         hs.Name,
		"range":        rangeKey,
		"step_sec":     int(step / time.Second),
		"source":       map[bool]string{true: "rollup_5m", false: "raw"}[rg.rollup],
		"aggregation":  "avg per bucket; *_max = bucket maximum; net_*_bytes_total = bucket maximum (counter)",
		"from":         fmtTime(since),
		"to":           fmtTime(now),
		"points":       out,
	})
}

// ---------- GET /api/v1/alerts ----------

type v1AlertDTO struct {
	ID          int64           `json:"id"`
	HostID      string          `json:"host_id"`
	EndpointKey string          `json:"endpoint_key"`
	Name        string          `json:"name"`
	Severity    string          `json:"severity"`
	Rule        string          `json:"rule"`
	Message     string          `json:"message"`
	Hint        string          `json:"hint"`
	Value       float64         `json:"value"`
	PeakValue   float64         `json:"peak_value"`
	Threshold   float64         `json:"threshold"`
	Detail      string          `json:"detail"`
	StartedAt   string          `json:"started_at"`
	ResolvedAt  *string         `json:"resolved_at"`
	DurationSec int64           `json:"duration_sec"`
	State       string          `json:"state"`
	UpdatedAt   string          `json:"updated_at"`
	Context     json.RawMessage `json:"context"`
}

func (s *Server) handleV1Alerts(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	start := time.Now()
	q := r.URL.Query()
	var since time.Time
	if raw := strings.TrimSpace(q.Get("since")); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeV1Error(w, http.StatusBadRequest, ErrCodeInvalidRequest, "since 必須為 ISO8601/RFC3339 時間（例如 2026-12-20T10:00:00+08:00）")
			return
		}
		since = t
	}
	limit := 100
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			writeV1Error(w, http.StatusBadRequest, ErrCodeInvalidRequest, "limit 必須為正整數")
			return
		}
		if v > 500 {
			v = 500
		}
		limit = v
	}
	state := strings.TrimSpace(q.Get("state"))
	if state != "" && state != "firing" && state != "resolved" {
		writeV1Error(w, http.StatusBadRequest, ErrCodeInvalidRequest, "state 只接受 firing 或 resolved")
		return
	}

	// Fetch a little more than limit so scope filtering rarely shortens the page.
	raw, err := s.store.ListMetricAlerts(u.ID, since, state, min(500, limit*2))
	if err != nil {
		writeV1Error(w, http.StatusInternalServerError, ErrCodeInternalError, "讀取告警失敗")
		return
	}
	now := time.Now()
	allowedCache := map[string]bool{}
	allowed := func(a store.MetricAlert) bool {
		if v, ok := allowedCache[a.HostPublicID]; ok {
			return v
		}
		h, err := s.store.GetHostByPublicID(u.ID, a.HostPublicID)
		v := err == nil && h != nil && tok.AllowsGroup(h.GroupName)
		allowedCache[a.HostPublicID] = v
		return v
	}
	out := make([]v1AlertDTO, 0, len(raw))
	nextSince := since
	for _, a := range raw {
		if !allowed(a) {
			continue
		}
		if len(out) >= limit {
			break
		}
		end := now
		if a.ResolvedAt != nil {
			end = *a.ResolvedAt
		}
		ctx := json.RawMessage("null")
		if a.ContextJSON != "" {
			ctx = json.RawMessage(a.ContextJSON)
		}
		out = append(out, v1AlertDTO{
			ID: a.ID, HostID: a.HostPublicID, EndpointKey: a.EndpointKey, Name: a.Name,
			Severity: a.Severity, Rule: a.Rule, Message: metrics.FormatAlertMessage(a, now),
			Hint: metrics.AlertHint(a.Rule), Value: a.Value, PeakValue: a.PeakValue, Threshold: a.Threshold,
			Detail: a.Detail, StartedAt: fmtTime(a.StartedAt), ResolvedAt: fmtTimePtr(a.ResolvedAt),
			DurationSec: int64(end.Sub(a.StartedAt) / time.Second), State: a.State,
			UpdatedAt: fmtTime(a.UpdatedAt), Context: ctx,
		})
		if a.UpdatedAt.After(nextSince) {
			nextSince = a.UpdatedAt
		}
	}
	firing := 0
	for _, a := range out {
		if a.State == "firing" {
			firing++
		}
	}
	s.auditMetrics(r, u, tok, "allowed", "", "", "", fmt.Sprintf("alerts since=%q returned=%d", q.Get("since"), len(out)), start)
	resp := map[string]any{
		"generated_at": fmtTime(now),
		"alerts":       out,
		"count":        len(out),
		"firing_count": firing,
		"has_more":     len(out) >= limit,
		"next_since":   nil,
	}
	if !nextSince.IsZero() {
		resp["next_since"] = nextSince.In(time.Local).Format(time.RFC3339Nano)
	}
	writeJSON(w, http.StatusOK, resp)
}

// ---------- GET /api/v1/metrics/health ----------

func (s *Server) handleV1MetricsHealth(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	start := time.Now()
	now := time.Now()
	h := s.metrics.Health()
	list := s.visibleStatuses(u, tok, "")
	type hostSummary struct {
		HostID              string  `json:"host_id"`
		EndpointKey         string  `json:"endpoint_key"`
		Name                string  `json:"name"`
		OK                  bool    `json:"ok"`
		Stale               bool    `json:"stale"`
		ErrorCode           *string `json:"error_code"`
		CollectedAt         *string `json:"collected_at"`
		MetricsCollectedAt  *string `json:"metrics_collected_at"`
		ConsecutiveFailures int     `json:"consecutive_failures"`
		InBackoff           bool    `json:"in_backoff"`
		InFlight            bool    `json:"in_flight"`
		NextAttemptAt       string  `json:"next_attempt_at"`
		IntervalSec         int     `json:"interval_sec"`
		DurationMs          int64   `json:"duration_ms"`
	}
	hosts := make([]hostSummary, 0, len(list))
	okCount, staleCount := 0, 0
	for _, hs := range list {
		d := buildMetricsHostDTO(hs, now)
		if d.OK {
			okCount++
		}
		if d.Stale && !d.Maintenance { // expected downtime (reboot job) is not a problem
			staleCount++
		}
		hosts = append(hosts, hostSummary{
			HostID: d.HostID, EndpointKey: d.EndpointKey, Name: d.Name, OK: d.OK, Stale: d.Stale,
			ErrorCode: d.ErrorCode, CollectedAt: d.CollectedAt, MetricsCollectedAt: d.MetricsCollectedAt,
			ConsecutiveFailures: d.ConsecutiveFailures, InBackoff: d.InBackoff, InFlight: hs.InFlight,
			NextAttemptAt: d.NextAttemptAt, IntervalSec: d.IntervalSec, DurationMs: d.DurationMs,
		})
	}
	sort.SliceStable(hosts, func(i, j int) bool { return !hosts[i].OK && hosts[j].OK })

	// Diagnosis: is "no data" a host problem or a collector problem?
	status, diagnosis := "ok", "collector 運作正常"
	tickAge := time.Duration(-1)
	if h.LastTickAt != nil {
		tickAge = now.Sub(*h.LastTickAt)
	}
	switch {
	case !h.Enabled:
		status, diagnosis = "disabled", "監測已在 WebTerm 設定中停用"
	case !h.Running || tickAge < 0 || tickAge > 15*time.Second:
		status, diagnosis = "down", "collector 排程未運行（WebTerm 可能剛啟動或排程卡住），沒資料是 collector 問題"
	case len(hosts) > 0 && okCount == 0:
		status, diagnosis = "degraded", "所有主機都收集失敗，較可能是 WebTerm 端網路或 collector 問題，而非主機本身"
	case staleCount > 0:
		status, diagnosis = "degraded", fmt.Sprintf("%d 台主機資料過期或收集失敗，其餘正常，屬個別主機問題", staleCount)
	case h.QueueBacklog > 0:
		status, diagnosis = "degraded", "收集佇列有積壓，可能並發數不足或主機回應變慢"
	}

	samples, rollups, alerts, _ := s.store.MetricsStorageStats()
	firing, _ := s.store.ListMetricAlerts(u.ID, time.Time{}, "firing", 500)
	firingVisible := 0
	for _, a := range firing {
		if h, err := s.store.GetHostByPublicID(u.ID, a.HostPublicID); err == nil && tok.AllowsGroup(h.GroupName) {
			firingVisible++
		}
	}
	s.auditMetrics(r, u, tok, "allowed", "", "", "", "metrics health", start)
	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at":  fmtTime(now),
		"status":        status,
		"diagnosis":     diagnosis,
		"collector":     h,
		"hosts_total":   len(hosts),
		"hosts_ok":      okCount,
		"hosts_stale":   staleCount,
		"firing_alerts": firingVisible,
		"storage": map[string]any{
			"samples_rows": samples, "rollup_rows": rollups, "alert_rows": alerts,
		},
		"hosts": hosts,
	})
}

// ---------- admin (session) ----------

func (s *Server) handleGetMetricsSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": s.metrics.Settings(),
		"defaults": metrics.DefaultSettings(),
	})
}

func (s *Server) handleSaveMetricsSettings(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var body json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	// Overlay onto current settings so partial updates are possible.
	cur := s.metrics.Settings()
	if err := json.Unmarshal(body, &cur); err != nil {
		writeError(w, http.StatusBadRequest, "監測設定格式錯誤")
		return
	}
	saved, err := s.metrics.ApplySettings(cur)
	var invalid *metrics.InvalidSettingsError
	if errors.As(err, &invalid) {
		writeError(w, http.StatusBadRequest, invalid.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "儲存監測設定失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": saved})
}

func (s *Server) handleMetricsStatus(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	now := time.Now()
	list := make([]v1MetricsHostDTO, 0)
	for _, hs := range s.metrics.Statuses() {
		if hs.UserID == u.ID {
			list = append(list, buildMetricsHostDTO(hs, now))
		}
	}
	firing, _ := s.store.ListMetricAlerts(u.ID, time.Time{}, "firing", 200)
	type alertLite struct {
		Severity string `json:"severity"`
		Message  string `json:"message"`
	}
	alerts := make([]alertLite, 0, len(firing))
	for _, a := range firing {
		alerts = append(alerts, alertLite{a.Severity, metrics.FormatAlertMessage(a, now)})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"health": s.metrics.Health(),
		"hosts":  list,
		"alerts": alerts,
	})
}

func (s *Server) handleUpdateAPITokenScopes(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "無效的金鑰 ID")
		return
	}
	var body struct {
		Scopes        []string  `json:"scopes"`
		AllowedGroups *[]string `json:"allowed_groups"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	cur, err := s.store.GetAPIToken(u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "找不到此 API 金鑰")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取 API 金鑰失敗")
		return
	}
	scopes := filterValidScopes(body.Scopes)
	if len(scopes) == 0 {
		writeError(w, http.StatusBadRequest, "至少需保留一個有效權限")
		return
	}
	groups := cur.AllowedGroups
	if body.AllowedGroups != nil {
		groups = *body.AllowedGroups
	}
	updated, err := s.store.UpdateAPITokenScopes(u.ID, id, scopes, groups)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "更新 API 金鑰權限失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": updated})
}
