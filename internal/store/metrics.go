package store

// Metrics storage (WebTerm Metrics API 第二期).
//
// Tables:
//   metrics_settings  – single row JSON settings (排除清單、監測分組、門檻…)
//   metrics_samples   – raw time series, one row per collection attempt (7 天)
//   metrics_rollup_5m – 5 分鐘平均彙總 (30 天)
//   metrics_latest    – 每個 endpoint 最後一次嘗試 + 最後一次成功的完整 JSON
//   metrics_alerts    – 告警事件 (firing / resolved)
//
// All timestamps in these tables are unix milliseconds (INTEGER) so range
// queries and bucket math stay cheap and timezone-free.

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// MetricCols are the numeric Tier 1 fields persisted per sample, in a fixed
// order. Column names equal the API field names.
var MetricCols = []string{
	"load1", "load5", "load15", "load_per_core",
	"cpu_pct", "iowait_pct",
	"psi_cpu_some_pct", "psi_io_some_pct", "psi_memory_some_pct",
	"mem_total_bytes", "mem_used_bytes", "mem_available_bytes",
	"swap_total_bytes", "swap_used_bytes",
	"disk_max_pct",
	"net_rx_bytes_total", "net_tx_bytes_total",
	"tcp_established",
}

// MetricColIndex maps a column name to its index in MetricCols.
var MetricColIndex = func() map[string]int {
	m := make(map[string]int, len(MetricCols))
	for i, c := range MetricCols {
		m[c] = i
	}
	return m
}()

// metricAggMax lists columns aggregated with MAX instead of AVG (monotonic counters).
var metricAggMax = map[string]bool{
	"net_rx_bytes_total": true,
	"net_tx_bytes_total": true,
}

type MetricSample struct {
	UserID       int64
	EndpointKey  string
	HostPublicID string
	CollectedAt  time.Time
	OK           bool
	ErrorCode    string
	DurationMs   int64
	Values       []*float64 // len == len(MetricCols); nil entry = unknown
}

type MetricLatest struct {
	UserID           int64
	EndpointKey      string
	HostPublicID     string
	AttemptAt        time.Time
	OK               bool
	ErrorCode        string
	ErrorMessage     string
	SuccessAt        *time.Time
	MetricsJSON      string // last successful metrics object
	CollectorVersion string
	ConsecutiveFails int
	ProcSnapshotJSON string // internal: previous /proc/stat + per-pid ticks for delta calc
}

type MetricHistoryPoint struct {
	BucketStart    time.Time
	Samples        int
	OKSamples      int
	Values         []*float64 // aggregated (AVG or MAX) per MetricCols
	LoadPerCoreMax *float64
	IowaitPctMax   *float64
}

type MetricAlert struct {
	ID           int64      `json:"id"`
	UserID       int64      `json:"-"`
	EndpointKey  string     `json:"endpoint_key"`
	HostPublicID string     `json:"host_id"`
	Name         string     `json:"name"`
	Rule         string     `json:"rule"`
	Severity     string     `json:"severity"`
	Value        float64    `json:"value"`
	PeakValue    float64    `json:"peak_value"`
	Threshold    float64    `json:"threshold"`
	Detail       string     `json:"detail"`
	ContextJSON  string     `json:"-"`
	StartedAt    time.Time  `json:"started_at"`
	ResolvedAt   *time.Time `json:"resolved_at"`
	State        string     `json:"state"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

func msToTime(ms int64) time.Time { return time.UnixMilli(ms) }

func (s *Store) migrateMetrics() error {
	schema := `
CREATE TABLE IF NOT EXISTS metrics_settings (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	settings_json TEXT NOT NULL DEFAULT '{}',
	updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS metrics_samples (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL,
	endpoint_key TEXT NOT NULL,
	host_public_id TEXT NOT NULL DEFAULT '',
	collected_at INTEGER NOT NULL,
	ok INTEGER NOT NULL DEFAULT 0,
	error_code TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0` + metricColumnDDL() + `
);
CREATE INDEX IF NOT EXISTS idx_metrics_samples_ep_time ON metrics_samples(user_id, endpoint_key, collected_at);
CREATE INDEX IF NOT EXISTS idx_metrics_samples_time ON metrics_samples(collected_at);

CREATE TABLE IF NOT EXISTS metrics_rollup_5m (
	user_id INTEGER NOT NULL,
	endpoint_key TEXT NOT NULL,
	bucket_start INTEGER NOT NULL,
	samples INTEGER NOT NULL DEFAULT 0,
	ok_samples INTEGER NOT NULL DEFAULT 0,
	load_per_core_max REAL,
	iowait_pct_max REAL` + metricColumnDDL() + `,
	PRIMARY KEY (user_id, endpoint_key, bucket_start)
);
CREATE INDEX IF NOT EXISTS idx_metrics_rollup_time ON metrics_rollup_5m(bucket_start);

CREATE TABLE IF NOT EXISTS metrics_latest (
	user_id INTEGER NOT NULL,
	endpoint_key TEXT NOT NULL,
	host_public_id TEXT NOT NULL DEFAULT '',
	attempt_at INTEGER NOT NULL DEFAULT 0,
	ok INTEGER NOT NULL DEFAULT 0,
	error_code TEXT NOT NULL DEFAULT '',
	error_message TEXT NOT NULL DEFAULT '',
	success_at INTEGER,
	metrics_json TEXT NOT NULL DEFAULT '',
	collector_version TEXT NOT NULL DEFAULT '',
	consecutive_failures INTEGER NOT NULL DEFAULT 0,
	proc_snapshot_json TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (user_id, endpoint_key)
);

CREATE TABLE IF NOT EXISTS metrics_alerts (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL,
	endpoint_key TEXT NOT NULL,
	host_public_id TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL DEFAULT '',
	rule TEXT NOT NULL,
	severity TEXT NOT NULL,
	value REAL NOT NULL DEFAULT 0,
	peak_value REAL NOT NULL DEFAULT 0,
	threshold REAL NOT NULL DEFAULT 0,
	detail TEXT NOT NULL DEFAULT '',
	context_json TEXT NOT NULL DEFAULT '',
	started_at INTEGER NOT NULL,
	resolved_at INTEGER,
	state TEXT NOT NULL DEFAULT 'firing',
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_metrics_alerts_user_updated ON metrics_alerts(user_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_metrics_alerts_state ON metrics_alerts(state, user_id, endpoint_key, rule);
`
	_, err := s.db.Exec(schema)
	return err
}

func metricColumnDDL() string {
	var b strings.Builder
	for _, c := range MetricCols {
		b.WriteString(",\n\t")
		b.WriteString(c)
		b.WriteString(" REAL")
	}
	return b.String()
}

// ---------- settings ----------

// GetMetricsSettingsJSON returns the stored settings JSON ("" when never saved).
func (s *Store) GetMetricsSettingsJSON() (string, error) {
	var raw string
	err := s.db.QueryRow(`SELECT settings_json FROM metrics_settings WHERE id = 1`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return raw, err
}

func (s *Store) SaveMetricsSettingsJSON(raw string) error {
	_, err := s.db.Exec(
		`INSERT INTO metrics_settings (id, settings_json, updated_at) VALUES (1, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET settings_json = excluded.settings_json, updated_at = excluded.updated_at`,
		raw, time.Now().UnixMilli(),
	)
	return err
}

// ---------- samples ----------

func (s *Store) InsertMetricSample(m MetricSample) error {
	cols := []string{"user_id", "endpoint_key", "host_public_id", "collected_at", "ok", "error_code", "duration_ms"}
	args := []any{m.UserID, m.EndpointKey, m.HostPublicID, m.CollectedAt.UnixMilli(), boolToInt(m.OK), m.ErrorCode, m.DurationMs}
	for i, c := range MetricCols {
		cols = append(cols, c)
		if i < len(m.Values) && m.Values[i] != nil {
			args = append(args, *m.Values[i])
		} else {
			args = append(args, nil)
		}
	}
	q := fmt.Sprintf(`INSERT INTO metrics_samples (%s) VALUES (%s)`,
		strings.Join(cols, ", "), strings.TrimSuffix(strings.Repeat("?, ", len(cols)), ", "))
	_, err := s.db.Exec(q, args...)
	return err
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// QueryMetricHistory aggregates raw samples (or 5-minute rollups when useRollup)
// into buckets of step for one endpoint, from `since` (inclusive) to now.
func (s *Store) QueryMetricHistory(userID int64, endpointKey string, since time.Time, step time.Duration, useRollup bool) ([]MetricHistoryPoint, error) {
	stepMs := step.Milliseconds()
	if stepMs <= 0 {
		return nil, errors.New("invalid step")
	}
	table, timeCol, samplesExpr, okExpr := "metrics_samples", "collected_at", "COUNT(*)", "SUM(ok)"
	lpcMax, iowMax := "MAX(load_per_core)", "MAX(iowait_pct)"
	if useRollup {
		table, timeCol, samplesExpr, okExpr = "metrics_rollup_5m", "bucket_start", "SUM(samples)", "SUM(ok_samples)"
		lpcMax, iowMax = "MAX(load_per_core_max)", "MAX(iowait_pct_max)"
	}
	sel := []string{
		fmt.Sprintf("(%s / %d) * %d AS b", timeCol, stepMs, stepMs),
		samplesExpr, okExpr, lpcMax, iowMax,
	}
	for _, c := range MetricCols {
		if metricAggMax[c] {
			sel = append(sel, "MAX("+c+")")
		} else {
			sel = append(sel, "AVG("+c+")")
		}
	}
	q := fmt.Sprintf(`SELECT %s FROM %s WHERE user_id = ? AND endpoint_key = ? AND %s >= ? GROUP BY b ORDER BY b`,
		strings.Join(sel, ", "), table, timeCol)
	rows, err := s.db.Query(q, userID, endpointKey, since.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]MetricHistoryPoint, 0, 128)
	for rows.Next() {
		var b int64
		var samples, okSamples sql.NullInt64
		var lpc, iow sql.NullFloat64
		vals := make([]sql.NullFloat64, len(MetricCols))
		dest := []any{&b, &samples, &okSamples, &lpc, &iow}
		for i := range vals {
			dest = append(dest, &vals[i])
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		p := MetricHistoryPoint{
			BucketStart:    msToTime(b),
			Samples:        int(samples.Int64),
			OKSamples:      int(okSamples.Int64),
			Values:         make([]*float64, len(MetricCols)),
			LoadPerCoreMax: nullFloatPtr(lpc),
			IowaitPctMax:   nullFloatPtr(iow),
		}
		for i, v := range vals {
			p.Values[i] = nullFloatPtr(v)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func nullFloatPtr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}

// RollupAndPruneMetrics folds raw samples older than rawRetention into 5-minute
// rollups, deletes those raw rows, prunes rollups older than rollupRetention and
// resolved alerts older than rollupRetention. Only WebTerm's own metrics rows
// are deleted; nothing on monitored hosts is touched.
func (s *Store) RollupAndPruneMetrics(now time.Time, rawRetention, rollupRetention time.Duration) (rolled int64, deleted int64, err error) {
	const bucketMs = int64(5 * 60 * 1000)
	cutoff := now.Add(-rawRetention).UnixMilli()
	cutoff = (cutoff / bucketMs) * bucketMs // align so a bucket is never split across runs

	sel := []string{
		"user_id", "endpoint_key",
		fmt.Sprintf("(collected_at / %d) * %d AS b", bucketMs, bucketMs),
		"COUNT(*)", "SUM(ok)", "MAX(load_per_core)", "MAX(iowait_pct)",
	}
	for _, c := range MetricCols {
		if metricAggMax[c] {
			sel = append(sel, "MAX("+c+")")
		} else {
			sel = append(sel, "AVG("+c+")")
		}
	}
	insCols := append([]string{"user_id", "endpoint_key", "bucket_start", "samples", "ok_samples", "load_per_core_max", "iowait_pct_max"}, MetricCols...)
	q := fmt.Sprintf(`INSERT OR REPLACE INTO metrics_rollup_5m (%s)
		SELECT %s FROM metrics_samples WHERE collected_at < ? GROUP BY user_id, endpoint_key, b`,
		strings.Join(insCols, ", "), strings.Join(sel, ", "))

	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	res, err := tx.Exec(q, cutoff)
	if err != nil {
		return 0, 0, err
	}
	rolled, _ = res.RowsAffected()
	res, err = tx.Exec(`DELETE FROM metrics_samples WHERE collected_at < ?`, cutoff)
	if err != nil {
		return 0, 0, err
	}
	deleted, _ = res.RowsAffected()
	rollCutoff := now.Add(-rollupRetention).UnixMilli()
	if _, err = tx.Exec(`DELETE FROM metrics_rollup_5m WHERE bucket_start < ?`, rollCutoff); err != nil {
		return 0, 0, err
	}
	if _, err = tx.Exec(`DELETE FROM metrics_alerts WHERE state = 'resolved' AND resolved_at < ?`, rollCutoff); err != nil {
		return 0, 0, err
	}
	err = tx.Commit()
	return rolled, deleted, err
}

// MetricsStorageStats returns row counts used by the health endpoint.
func (s *Store) MetricsStorageStats() (samples, rollups, alerts int64, err error) {
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM metrics_samples`).Scan(&samples); err != nil {
		return
	}
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM metrics_rollup_5m`).Scan(&rollups); err != nil {
		return
	}
	err = s.db.QueryRow(`SELECT COUNT(*) FROM metrics_alerts`).Scan(&alerts)
	return
}

// ---------- latest ----------

func (s *Store) UpsertMetricLatest(l MetricLatest) error {
	var successAt any
	if l.SuccessAt != nil {
		successAt = l.SuccessAt.UnixMilli()
	}
	_, err := s.db.Exec(
		`INSERT INTO metrics_latest (user_id, endpoint_key, host_public_id, attempt_at, ok, error_code, error_message,
		                             success_at, metrics_json, collector_version, consecutive_failures, proc_snapshot_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(user_id, endpoint_key) DO UPDATE SET
		   host_public_id = excluded.host_public_id,
		   attempt_at = excluded.attempt_at,
		   ok = excluded.ok,
		   error_code = excluded.error_code,
		   error_message = excluded.error_message,
		   success_at = excluded.success_at,
		   metrics_json = excluded.metrics_json,
		   collector_version = excluded.collector_version,
		   consecutive_failures = excluded.consecutive_failures,
		   proc_snapshot_json = excluded.proc_snapshot_json`,
		l.UserID, l.EndpointKey, l.HostPublicID, l.AttemptAt.UnixMilli(), boolToInt(l.OK), l.ErrorCode, l.ErrorMessage,
		successAt, l.MetricsJSON, l.CollectorVersion, l.ConsecutiveFails, l.ProcSnapshotJSON,
	)
	return err
}

func (s *Store) ListMetricLatest() ([]MetricLatest, error) {
	rows, err := s.db.Query(
		`SELECT user_id, endpoint_key, host_public_id, attempt_at, ok, error_code, error_message, success_at,
		        metrics_json, collector_version, consecutive_failures, proc_snapshot_json
		 FROM metrics_latest`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MetricLatest, 0)
	for rows.Next() {
		var l MetricLatest
		var attempt int64
		var ok int
		var success sql.NullInt64
		if err := rows.Scan(&l.UserID, &l.EndpointKey, &l.HostPublicID, &attempt, &ok, &l.ErrorCode, &l.ErrorMessage,
			&success, &l.MetricsJSON, &l.CollectorVersion, &l.ConsecutiveFails, &l.ProcSnapshotJSON); err != nil {
			return nil, err
		}
		l.AttemptAt = msToTime(attempt)
		l.OK = ok != 0
		if success.Valid {
			t := msToTime(success.Int64)
			l.SuccessAt = &t
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ---------- alerts ----------

func (s *Store) InsertMetricAlert(a *MetricAlert) error {
	res, err := s.db.Exec(
		`INSERT INTO metrics_alerts (user_id, endpoint_key, host_public_id, name, rule, severity, value, peak_value,
		                             threshold, detail, context_json, started_at, resolved_at, state, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, 'firing', ?)`,
		a.UserID, a.EndpointKey, a.HostPublicID, a.Name, a.Rule, a.Severity, a.Value, a.PeakValue,
		a.Threshold, a.Detail, a.ContextJSON, a.StartedAt.UnixMilli(), a.UpdatedAt.UnixMilli(),
	)
	if err != nil {
		return err
	}
	a.ID, err = res.LastInsertId()
	a.State = "firing"
	return err
}

// UpdateMetricAlertValue refreshes the current/peak value of a firing alert
// without touching updated_at (so polling clients are not spammed).
func (s *Store) UpdateMetricAlertValue(id int64, value, peak float64, detail string) error {
	_, err := s.db.Exec(`UPDATE metrics_alerts SET value = ?, peak_value = ?, detail = ? WHERE id = ? AND state = 'firing'`,
		value, peak, detail, id)
	return err
}

// UpdateMetricAlertThreshold re-targets a firing alert after the user changed
// the threshold (the alert's message shows the stored threshold).
func (s *Store) UpdateMetricAlertThreshold(id int64, threshold float64) error {
	_, err := s.db.Exec(`UPDATE metrics_alerts SET threshold = ? WHERE id = ? AND state = 'firing'`, threshold, id)
	return err
}

// ResolveOutdatedMetricAlerts resolves firing alerts of rule whose stored
// threshold differs from the new one and whose last value no longer meets it
// (inclusive). Never deletes; history stays. Endpoints in skip are left to the
// collector. Returns the number resolved.
func (s *Store) ResolveOutdatedMetricAlerts(rule string, threshold float64, at time.Time, skip map[string]bool) (int, error) {
	rows, err := s.db.Query(`SELECT id, user_id, endpoint_key FROM metrics_alerts
		WHERE state = 'firing' AND rule = ? AND threshold <> ? AND value < ?`, rule, threshold, threshold)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id, uid int64
		var ep string
		if err := rows.Scan(&id, &uid, &ep); err != nil {
			rows.Close()
			return 0, err
		}
		if !skip[fmt.Sprintf("%d|%s", uid, ep)] {
			ids = append(ids, id)
		}
	}
	rows.Close()
	n := 0
	for _, id := range ids {
		res, err := s.db.Exec(`UPDATE metrics_alerts SET state = 'resolved', resolved_at = ?, updated_at = ? WHERE id = ? AND state = 'firing'`,
			at.UnixMilli(), at.UnixMilli(), id)
		if err != nil {
			return n, err
		}
		if k, _ := res.RowsAffected(); k > 0 {
			n++
		}
	}
	return n, nil
}

// RetargetFiringMetricAlerts updates the stored threshold of firing alerts of
// rule (outside skip) that still meet the new threshold.
func (s *Store) RetargetFiringMetricAlerts(rule string, threshold float64, skip map[string]bool) error {
	rows, err := s.db.Query(`SELECT id, user_id, endpoint_key FROM metrics_alerts
		WHERE state = 'firing' AND rule = ? AND threshold <> ? AND value >= ?`, rule, threshold, threshold)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id, uid int64
		var ep string
		if err := rows.Scan(&id, &uid, &ep); err != nil {
			rows.Close()
			return err
		}
		if !skip[fmt.Sprintf("%d|%s", uid, ep)] {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err := s.UpdateMetricAlertThreshold(id, threshold); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ResolveMetricAlert(id int64, at time.Time, value float64) error {
	_, err := s.db.Exec(
		`UPDATE metrics_alerts SET state = 'resolved', resolved_at = ?, updated_at = ?, value = ? WHERE id = ? AND state = 'firing'`,
		at.UnixMilli(), at.UnixMilli(), value, id)
	return err
}

func scanMetricAlert(sc interface{ Scan(...any) error }) (*MetricAlert, error) {
	var a MetricAlert
	var started, updated int64
	var resolved sql.NullInt64
	if err := sc.Scan(&a.ID, &a.UserID, &a.EndpointKey, &a.HostPublicID, &a.Name, &a.Rule, &a.Severity, &a.Value,
		&a.PeakValue, &a.Threshold, &a.Detail, &a.ContextJSON, &started, &resolved, &a.State, &updated); err != nil {
		return nil, err
	}
	a.StartedAt = msToTime(started)
	a.UpdatedAt = msToTime(updated)
	if resolved.Valid {
		t := msToTime(resolved.Int64)
		a.ResolvedAt = &t
	}
	return &a, nil
}

const metricAlertCols = `id, user_id, endpoint_key, host_public_id, name, rule, severity, value, peak_value, threshold,
	detail, context_json, started_at, resolved_at, state, updated_at`

func (s *Store) ListFiringMetricAlerts() ([]MetricAlert, error) {
	rows, err := s.db.Query(`SELECT ` + metricAlertCols + ` FROM metrics_alerts WHERE state = 'firing'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MetricAlert, 0)
	for rows.Next() {
		a, err := scanMetricAlert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// ListMetricAlerts returns alerts for a user whose last state change (updated_at)
// is strictly after `since` (zero = no lower bound), newest first.
func (s *Store) ListMetricAlerts(userID int64, since time.Time, state string, limit int) ([]MetricAlert, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT ` + metricAlertCols + ` FROM metrics_alerts WHERE user_id = ?`
	args := []any{userID}
	if !since.IsZero() {
		q += ` AND updated_at > ?`
		args = append(args, since.UnixMilli())
	}
	if state != "" {
		q += ` AND state = ?`
		args = append(args, state)
	}
	q += ` ORDER BY updated_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MetricAlert, 0)
	for rows.Next() {
		a, err := scanMetricAlert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// ---------- API token scope edit ----------

// UpdateAPITokenScopes replaces scopes and allowed groups of an existing token
// without changing its secret (so a running integration keeps working).
func (s *Store) UpdateAPITokenScopes(userID, tokenID int64, scopes, allowedGroups []string) (*APIToken, error) {
	legacyScope := "readonly"
	for _, sc := range scopes {
		if sc == "exec:readonly" || sc == "exec:remediate" {
			legacyScope = "exec"
			break
		}
	}
	res, err := s.db.Exec(
		`UPDATE api_tokens SET scopes = ?, allowed_groups = ?, scope = ? WHERE id = ? AND user_id = ?`,
		joinCSV(scopes), joinCSV(allowedGroups), legacyScope, tokenID, userID,
	)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrNotFound
	}
	return s.GetAPIToken(userID, tokenID)
}

// ListAllHosts returns every host of every user (collector use only; callers
// must never serialize credential fields).
func (s *Store) ListAllHosts() ([]Host, error) {
	rows, err := s.db.Query(`
		SELECT id, public_id, user_id, name, group_name, hostname, port, username, auth_type,
		       password_enc, private_key_enc, passphrase_enc, local_dir, remote_dir, jump_host_id, notes, tags, metadata_json, key_mode, created_at, updated_at
		FROM hosts
		ORDER BY user_id, id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hosts := make([]Host, 0)
	for rows.Next() {
		var h Host
		if err := rows.Scan(
			&h.ID, &h.PublicID, &h.UserID, &h.Name, &h.GroupName, &h.Hostname, &h.Port, &h.Username, &h.AuthType,
			&h.PasswordEnc, &h.PrivateKeyEnc, &h.PassphraseEnc, &h.LocalDir, &h.RemoteDir, &h.JumpHostID, &h.Notes, &h.tagsRaw, &h.metaRaw, &h.KeyMode, &h.CreatedAt, &h.UpdatedAt,
		); err != nil {
			return nil, err
		}
		h.HasPassword = h.PasswordEnc != ""
		h.HasPrivateKey = h.PrivateKeyEnc != ""
		h.HasPassphrase = h.PassphraseEnc != ""
		h.decodeMeta()
		hosts = append(hosts, h)
	}
	return hosts, rows.Err()
}
