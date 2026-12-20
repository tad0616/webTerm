package metrics

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"webterm/internal/store"
)

// target is one monitored endpoint (address:port), possibly backed by several
// WebTerm host items. Credentials of the canonical item are used.
type target struct {
	key         string
	userID      int64
	endpointKey string
	address     string
	port        int
	host        store.Host // canonical item (holds encrypted creds; never serialized)
	hostIDs     []string
	groups      []string
	name        string
	fast        bool
	interval    time.Duration

	nextDue  time.Time
	inFlight bool

	lastAttempt         *time.Time
	lastOK              bool
	lastErrCode         string
	lastErr             string
	lastDurationMs      int64
	consecutiveFailures int
	failingSince        *time.Time
	lastSuccess         *time.Time
	lastMetrics         *Metrics
	lastMetricsJSON     json.RawMessage
	collectorVersion    string
	snap                *procSnapshot

	alertMu sync.Mutex
	alerts  *alertTracker
}

// HostStatus is a read-only copy of a target's state for the API layer.
type HostStatus struct {
	UserID              int64
	EndpointKey         string
	Address             string
	Port                int
	Name                string
	HostPublicID        string
	HostIDs             []string
	Groups              []string
	Fast                bool
	Interval            time.Duration
	CollectedAt         *time.Time // last attempt
	MetricsCollectedAt  *time.Time // last success
	OK                  bool
	ErrorCode           string
	Error               string
	DurationMs          int64
	ConsecutiveFailures int
	NextAttemptAt       time.Time
	InBackoff           bool
	InFlight            bool
	CollectorVersion    string
	Metrics             json.RawMessage
	Maintenance         string // non-empty while alerts are suppressed
}

type Health struct {
	Enabled            bool       `json:"enabled"`
	Running            bool       `json:"running"`
	StartedAt          *time.Time `json:"started_at"`
	LastTickAt         *time.Time `json:"last_tick_at"`
	LastSuccessAt      *time.Time `json:"last_success_at"`
	LastRefreshAt      *time.Time `json:"last_refresh_at"`
	LastMaintenanceAt  *time.Time `json:"last_maintenance_at"`
	LastMaintenanceErr string     `json:"last_maintenance_error"`
	Targets            int        `json:"targets"`
	InFlight           int        `json:"in_flight"`
	QueueBacklog       int        `json:"queue_backlog"`
	MaxQueueBacklog    int        `json:"max_queue_backlog_1h"`
	Concurrency        int        `json:"concurrency"`
	OpenSSHConnections int        `json:"open_ssh_connections"`
	RoundsTotal        int64      `json:"rounds_total"`
	RoundsFailed       int64      `json:"rounds_failed"`
	CollectorVersion   string     `json:"collector_version"`
}

type Collector struct {
	st     *store.Store
	runner Runner
	now    func() time.Time

	mu              sync.Mutex
	settings        Settings
	targets         map[string]*target
	running         bool
	startedAt       *time.Time
	lastTick        *time.Time
	lastSuccess     *time.Time
	lastRefresh     *time.Time
	lastMaint       *time.Time
	lastMaintErr    string
	backlog         int
	maxBacklog      int
	maxBacklogReset time.Time
	inFlight        int
	roundsTotal     int64
	roundsFailed    int64
	restored        map[string]store.MetricLatest
	restoredAlerts  map[string][]store.MetricAlert

	cancel context.CancelFunc
	wg     sync.WaitGroup
	reload chan struct{}

	maintenanceFn func(userID int64, endpointKey string) string
}

// SetMaintenanceFunc registers a lookup returning a non-empty reason while an
// endpoint is under maintenance (e.g. a running reboot job). Alerts are not
// evaluated for such endpoints, so expected downtime does not page anyone.
func (c *Collector) SetMaintenanceFunc(fn func(userID int64, endpointKey string) string) {
	c.mu.Lock()
	c.maintenanceFn = fn
	c.mu.Unlock()
}

func (c *Collector) maintenanceReason(userID int64, ep string) string {
	c.mu.Lock()
	fn := c.maintenanceFn
	c.mu.Unlock()
	if fn == nil {
		return ""
	}
	return fn(userID, ep)
}

// New creates a collector. runner may be nil to use real SSH with params.
func New(st *store.Store, runner Runner) *Collector {
	return &Collector{
		st:      st,
		runner:  runner,
		now:     time.Now,
		targets: make(map[string]*target),
		reload:  make(chan struct{}, 1),
	}
}

// SetClock overrides the time source (tests).
func (c *Collector) SetClock(now func() time.Time) { c.now = now }

func targetKey(userID int64, endpointKey string) string {
	return fmt.Sprintf("%d|%s", userID, endpointKey)
}

// EndpointKey matches the v1 hosts API `endpoint_key`.
func EndpointKey(h *store.Host) string {
	return fmt.Sprintf("%s:%d", strings.ToLower(strings.TrimSpace(h.Hostname)), h.Port)
}

func groupDepth(g string) int {
	g = strings.ReplaceAll(strings.ReplaceAll(g, "\\", "/"), " / ", "/")
	g = strings.Trim(g, "/ ")
	if g == "" {
		return 0
	}
	return strings.Count(g, "/") + 1
}

// Init loads settings, the last stored state and firing alerts. Call before Start
// (or before driving the collector manually in tests).
func (c *Collector) Init() error {
	s, err := LoadSettings(c.st)
	if err != nil {
		log.Printf("[metrics] 讀取監測設定失敗，使用預設值: %v", err)
	}
	latest, err := c.st.ListMetricLatest()
	if err != nil {
		return fmt.Errorf("load metrics_latest: %w", err)
	}
	firing, err := c.st.ListFiringMetricAlerts()
	if err != nil {
		return fmt.Errorf("load firing alerts: %w", err)
	}
	c.mu.Lock()
	c.settings = s
	c.restored = make(map[string]store.MetricLatest, len(latest))
	for _, l := range latest {
		c.restored[targetKey(l.UserID, l.EndpointKey)] = l
	}
	c.restoredAlerts = make(map[string][]store.MetricAlert)
	for _, a := range firing {
		k := targetKey(a.UserID, a.EndpointKey)
		c.restoredAlerts[k] = append(c.restoredAlerts[k], a)
	}
	c.mu.Unlock()
	if raw, _ := c.st.GetMetricsSettingsJSON(); NeedsMigration(raw) {
		if err := c.st.SaveMetricsSettingsJSON(s.JSON()); err != nil {
			log.Printf("[metrics] 儲存升級後的監測設定失敗: %v", err)
		} else {
			log.Printf("[metrics] 監測設定已升級到第 %d 版（磁碟門檻 %g / %g%%）", SettingsVersion, s.Alerts.DiskWarn, s.Alerts.DiskCrit)
		}
	}
	if err := c.Refresh(); err != nil {
		return err
	}
	c.reconcileThresholds(s)
	return nil
}

// reconcileThresholds resolves firing disk events that no longer meet the
// current thresholds (marked resolved, never deleted) and re-targets the rest.
// Targets currently being collected are left to their own evaluation.
func (c *Collector) reconcileThresholds(s Settings) {
	now := c.now()
	c.mu.Lock()
	targets := make([]*target, 0, len(c.targets))
	skip := map[string]bool{}
	for _, t := range c.targets {
		skip[t.key] = true
		if !t.inFlight {
			targets = append(targets, t)
		}
	}
	// Alerts restored from the DB but not yet attached to a target.
	for k, list := range c.restoredAlerts {
		kept := list[:0]
		for _, a := range list {
			thr, isDisk := map[string]float64{RuleDiskWarn: s.Alerts.DiskWarn, RuleDiskCrit: s.Alerts.DiskCrit}[a.Rule]
			if isDisk && a.Threshold != thr && a.Value < thr {
				continue // resolved by the DB sweep below
			}
			if isDisk {
				a.Threshold = thr
			}
			kept = append(kept, a)
		}
		c.restoredAlerts[k] = kept
	}
	c.mu.Unlock()

	resolved, retargeted := 0, 0
	for _, t := range targets {
		t.alertMu.Lock()
		r, rt := t.alerts.reconcileDisk(c.st, s.Alerts, now)
		t.alertMu.Unlock()
		resolved += r
		retargeted += rt
	}
	for rule, thr := range map[string]float64{RuleDiskWarn: s.Alerts.DiskWarn, RuleDiskCrit: s.Alerts.DiskCrit} {
		n, err := c.st.ResolveOutdatedMetricAlerts(rule, thr, now, skip)
		if err != nil {
			log.Printf("[metrics] 解除過時磁碟告警失敗: %v", err)
		}
		resolved += n
		if err == nil {
			_ = c.st.RetargetFiringMetricAlerts(rule, thr, skip)
		}
	}
	if resolved+retargeted > 0 {
		log.Printf("[metrics] 磁碟門檻 %g / %g%%：解除 %d 筆不再符合的告警、更新 %d 筆仍符合的告警門檻",
			s.Alerts.DiskWarn, s.Alerts.DiskCrit, resolved, retargeted)
	}
}

// Settings returns the active settings.
func (c *Collector) Settings() Settings {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.settings
}

// InvalidSettingsError marks a validation failure (HTTP 400), as opposed to a storage error.
type InvalidSettingsError struct{ Err error }

func (e *InvalidSettingsError) Error() string { return e.Err.Error() }
func (e *InvalidSettingsError) Unwrap() error { return e.Err }

// ApplySettings persists new settings and re-evaluates the target list.
func (c *Collector) ApplySettings(s Settings) (Settings, error) {
	s, err := s.normalized()
	if err != nil {
		return s, &InvalidSettingsError{err}
	}
	if err := c.st.SaveMetricsSettingsJSON(s.JSON()); err != nil {
		return s, err
	}
	c.mu.Lock()
	c.settings = s
	c.mu.Unlock()
	if err := c.Refresh(); err != nil {
		return s, err
	}
	c.reconcileThresholds(s)
	select {
	case c.reload <- struct{}{}:
	default:
	}
	return s, nil
}

// Refresh rebuilds the target list from WebTerm's host table.
func (c *Collector) Refresh() error {
	hosts, err := c.st.ListAllHosts()
	if err != nil {
		return err
	}
	now := c.now()

	c.mu.Lock()
	s := c.settings
	type group struct {
		items []store.Host
		fast  bool
	}
	groups := map[string]*group{}
	order := []string{}
	if s.Enabled {
		for _, h := range hosts {
			if len(s.MonitoredGroups) == 0 || !store.MatchGroupFilter(h.GroupName, s.MonitoredGroups) {
				continue
			}
			if strings.TrimSpace(h.Hostname) == "" || s.IsExcluded(h.Hostname, h.Port) {
				continue
			}
			k := targetKey(h.UserID, EndpointKey(&h))
			g := groups[k]
			if g == nil {
				g = &group{}
				groups[k] = g
				order = append(order, k)
			}
			g.items = append(g.items, h)
			if len(s.FastGroups) > 0 && store.MatchGroupFilter(h.GroupName, s.FastGroups) {
				g.fast = true
			}
		}
	}

	var removed []*target
	for k, t := range c.targets {
		if _, ok := groups[k]; !ok && !t.inFlight {
			removed = append(removed, t)
			delete(c.targets, k)
		}
	}

	// Stagger new targets evenly across their first interval.
	newCount := map[bool]int{}
	for _, k := range order {
		if _, ok := c.targets[k]; !ok {
			newCount[groups[k].fast]++
		}
	}
	newIdx := map[bool]int{}

	for _, k := range order {
		g := groups[k]
		sort.SliceStable(g.items, func(i, j int) bool {
			di, dj := groupDepth(g.items[i].GroupName), groupDepth(g.items[j].GroupName)
			if di != dj {
				return di < dj
			}
			return g.items[i].ID < g.items[j].ID
		})
		canon := g.items[0]
		ids := make([]string, 0, len(g.items))
		grpSet := map[string]bool{}
		grps := []string{}
		for _, it := range g.items {
			ids = append(ids, it.PublicID)
			if !grpSet[it.GroupName] {
				grpSet[it.GroupName] = true
				grps = append(grps, it.GroupName)
			}
		}
		interval := s.intervalFor(g.fast)
		t := c.targets[k]
		if t == nil {
			t = &target{
				key: k, userID: canon.UserID, endpointKey: EndpointKey(&canon),
				alerts: newAlertTracker(),
			}
			n := newCount[g.fast]
			i := newIdx[g.fast]
			newIdx[g.fast]++
			offset := time.Duration(0)
			if n > 0 {
				offset = interval * time.Duration(i) / time.Duration(n)
			}
			t.nextDue = now.Add(2*time.Second + offset)
			c.restoreTarget(t, s, now)
			c.targets[k] = t
		} else if interval < t.interval && t.nextDue.After(now.Add(interval)) && t.consecutiveFailures < s.BackoffAfterFailures {
			t.nextDue = now.Add(interval)
		}
		t.address = strings.TrimSpace(canon.Hostname)
		t.port = canon.Port
		t.host = canon
		t.hostIDs = ids
		t.groups = grps
		t.name = canon.Name
		t.fast = g.fast
		t.interval = interval
	}
	c.lastRefresh = &now
	c.mu.Unlock()

	for _, t := range removed {
		t.alertMu.Lock()
		t.alerts.resolveAll(c.st, now)
		t.alertMu.Unlock()
		if c.runner != nil {
			c.runner.Forget(t.key)
		}
	}
	return nil
}

// restoreTarget seeds a new target from metrics_latest + firing alerts (c.mu held).
func (c *Collector) restoreTarget(t *target, s Settings, now time.Time) {
	if l, ok := c.restored[t.key]; ok {
		delete(c.restored, t.key)
		at := l.AttemptAt
		t.lastAttempt = &at
		t.lastOK = l.OK
		t.lastErrCode = l.ErrorCode
		t.lastErr = l.ErrorMessage
		t.consecutiveFailures = l.ConsecutiveFails
		t.collectorVersion = l.CollectorVersion
		if l.SuccessAt != nil {
			sa := *l.SuccessAt
			t.lastSuccess = &sa
		}
		if l.MetricsJSON != "" {
			t.lastMetricsJSON = json.RawMessage(l.MetricsJSON)
			var m Metrics
			if json.Unmarshal([]byte(l.MetricsJSON), &m) == nil {
				t.lastMetrics = &m
			}
		}
		t.snap = unmarshalProcSnapshot(l.ProcSnapshotJSON)
		if t.consecutiveFailures >= s.BackoffAfterFailures {
			next := at.Add(time.Duration(s.BackoffIntervalSec) * time.Second)
			if next.After(t.nextDue) {
				t.nextDue = next
			}
		}
	}
	if list, ok := c.restoredAlerts[t.key]; ok {
		delete(c.restoredAlerts, t.key)
		for i := range list {
			a := list[i]
			rs := t.alerts.state(a.Rule)
			rs.alert = &a
		}
	}
}

// Start launches the scheduler goroutine.
func (c *Collector) Start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		cancel()
		return
	}
	now := c.now()
	c.running = true
	c.startedAt = &now
	c.cancel = cancel
	c.mu.Unlock()

	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		c.loop(ctx)
	}()
}

// Stop cancels the scheduler, waits for in-flight rounds and closes SSH connections.
func (c *Collector) Stop() {
	c.mu.Lock()
	cancel := c.cancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.wg.Wait()
	if c.runner != nil {
		c.runner.Close()
	}
	c.mu.Lock()
	c.running = false
	c.mu.Unlock()
}

func (c *Collector) loop(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	nextRefresh := c.now().Add(time.Minute)
	nextMaint := c.now().Add(2 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.reload:
		case <-tick.C:
		}
		now := c.now()
		if !now.Before(nextRefresh) {
			if err := c.Refresh(); err != nil {
				log.Printf("[metrics] 更新主機清單失敗: %v", err)
			}
			nextRefresh = now.Add(time.Minute)
		}
		if !now.Before(nextMaint) {
			c.wg.Add(1)
			go func() {
				defer c.wg.Done()
				c.Maintain()
			}()
			nextMaint = now.Add(time.Hour)
		}
		c.dispatch(ctx, now)
	}
}

// dispatch starts due rounds up to the concurrency limit.
func (c *Collector) dispatch(ctx context.Context, now time.Time) {
	c.mu.Lock()
	c.lastTick = &now
	due := make([]*target, 0)
	for _, t := range c.targets {
		if !t.inFlight && !now.Before(t.nextDue) {
			due = append(due, t)
		}
	}
	sort.Slice(due, func(i, j int) bool { return due[i].nextDue.Before(due[j].nextDue) })
	started := 0
	limit := c.settings.Concurrency
	for _, t := range due {
		if c.inFlight >= limit {
			break
		}
		t.inFlight = true
		c.inFlight++
		started++
		rt := RunTarget{Key: t.key, UserID: t.userID, Host: t.host}
		c.wg.Add(1)
		go func(t *target, rt RunTarget) {
			defer c.wg.Done()
			c.collect(ctx, t, rt)
		}(t, rt)
	}
	c.backlog = len(due) - started
	if now.After(c.maxBacklogReset) {
		c.maxBacklog = 0
		c.maxBacklogReset = now.Add(time.Hour)
	}
	if c.backlog > c.maxBacklog {
		c.maxBacklog = c.backlog
	}
	c.mu.Unlock()
}

// CollectNow runs one round for a target synchronously (tests / manual trigger).
func (c *Collector) CollectNow(ctx context.Context, endpointKey string, userID int64) bool {
	c.mu.Lock()
	t := c.targets[targetKey(userID, endpointKey)]
	if t == nil || t.inFlight {
		c.mu.Unlock()
		return false
	}
	t.inFlight = true
	c.inFlight++
	rt := RunTarget{Key: t.key, UserID: t.userID, Host: t.host}
	c.mu.Unlock()
	c.collect(ctx, t, rt)
	return true
}

func (c *Collector) collect(ctx context.Context, t *target, rt RunTarget) {
	c.mu.Lock()
	timeout := time.Duration(c.settings.TimeoutSec) * time.Second
	c.mu.Unlock()

	start := c.now()
	rctx, cancel := context.WithTimeout(ctx, timeout)
	out, runErr := c.runner.Run(rctx, rt)
	cancel()
	if ctx.Err() != nil {
		// Shutting down: don't record a spurious failure.
		c.mu.Lock()
		t.inFlight = false
		c.inFlight--
		c.mu.Unlock()
		return
	}
	end := c.now()
	durMs := end.Sub(start).Milliseconds()

	var (
		m       *Metrics
		errCode string
		errMsg  string
	)
	c.mu.Lock()
	prevSnap := t.snap
	c.mu.Unlock()
	var nextSnap *procSnapshot
	if runErr != nil {
		ce := classify(runErr).(*CollectError)
		errCode, errMsg = ce.Code, ce.Msg
	} else if snap, err := parseSections(out); err != nil {
		errCode, errMsg = ErrParse, "收集輸出格式不完整，無法解析"
	} else {
		m, nextSnap = buildMetrics(snap, prevSnap)
	}
	ok := m != nil
	var metricsJSON json.RawMessage
	if ok {
		b, err := json.Marshal(m)
		if err != nil {
			ok, m, errCode, errMsg = false, nil, ErrCollector, "metrics 序列化失敗"
		} else {
			metricsJSON = b
		}
	}

	c.mu.Lock()
	s := c.settings
	t.inFlight = false
	c.inFlight--
	c.roundsTotal++
	attempt := start
	t.lastAttempt = &attempt
	t.lastDurationMs = durMs
	t.lastOK = ok
	if ok {
		t.lastErrCode, t.lastErr = "", ""
		t.consecutiveFailures = 0
		t.failingSince = nil
		t.lastSuccess = &attempt
		t.lastMetrics = m
		t.lastMetricsJSON = metricsJSON
		t.snap = nextSnap
		t.collectorVersion = CollectorVersion
		c.lastSuccess = &end
		next := t.nextDue.Add(t.interval)
		if next.Before(end) {
			next = end.Add(t.interval)
		}
		t.nextDue = next
	} else {
		c.roundsFailed++
		t.lastErrCode, t.lastErr = errCode, errMsg
		t.consecutiveFailures++
		if t.failingSince == nil {
			fs := attempt
			t.failingSince = &fs
		}
		if t.consecutiveFailures >= s.BackoffAfterFailures {
			t.nextDue = end.Add(time.Duration(s.BackoffIntervalSec) * time.Second)
		} else {
			next := t.nextDue.Add(t.interval)
			if next.Before(end) {
				next = end.Add(t.interval)
			}
			t.nextDue = next
		}
	}
	userID, epKey, hostPID := t.userID, t.endpointKey, t.host.PublicID
	// Alerts are labelled with the WebTerm item name (unique and meaningful to the
	// operator, e.g. "schoolweb3", "74寶塔"); OS hostnames are often generic.
	name := t.name
	fails := t.consecutiveFailures
	interval := t.interval
	failingSince := attempt
	if t.failingSince != nil {
		failingSince = *t.failingSince
	}
	latest := store.MetricLatest{
		UserID: userID, EndpointKey: epKey, HostPublicID: hostPID,
		AttemptAt: attempt, OK: ok, ErrorCode: errCode, ErrorMessage: errMsg,
		SuccessAt: t.lastSuccess, MetricsJSON: string(t.lastMetricsJSON),
		CollectorVersion: t.collectorVersion, ConsecutiveFails: fails,
		ProcSnapshotJSON: t.snap.marshal(),
	}
	c.mu.Unlock()

	if err := c.st.InsertMetricSample(store.MetricSample{
		UserID: userID, EndpointKey: epKey, HostPublicID: hostPID, CollectedAt: attempt,
		OK: ok, ErrorCode: errCode, DurationMs: durMs, Values: sampleValues(m, store.MetricCols),
	}); err != nil {
		log.Printf("[metrics] 寫入樣本失敗 (%s): %v", epKey, err)
	}
	if err := c.st.UpsertMetricLatest(latest); err != nil {
		log.Printf("[metrics] 更新最新狀態失敗 (%s): %v", epKey, err)
	}

	if reason := c.maintenanceReason(userID, epKey); reason != "" {
		return // maintenance (e.g. reboot job): collect & store, but do not raise or resolve alerts
	}
	t.alertMu.Lock()
	t.alerts.evaluate(c.st, evalInput{
		userID: userID, endpointKey: epKey, hostPublicID: hostPID, name: name, at: attempt,
		ok: ok, errCode: errCode, metrics: m, consecutiveFailures: fails, interval: interval,
		failingSince: failingSince,
	}, s)
	t.alertMu.Unlock()
}

// Maintain runs rollup + retention pruning.
func (c *Collector) Maintain() {
	c.mu.Lock()
	s := c.settings
	c.mu.Unlock()
	now := c.now()
	rolled, deleted, err := c.st.RollupAndPruneMetrics(now,
		time.Duration(s.RawRetentionDays)*24*time.Hour,
		time.Duration(s.RollupRetentionDays)*24*time.Hour)
	c.mu.Lock()
	c.lastMaint = &now
	if err != nil {
		c.lastMaintErr = err.Error()
	} else {
		c.lastMaintErr = ""
	}
	c.mu.Unlock()
	if err != nil {
		log.Printf("[metrics] 資料彙總/清理失敗: %v", err)
	} else if deleted > 0 {
		log.Printf("[metrics] 已彙總 %d 個 5 分鐘區間、刪除 %d 筆超過保留期的原始資料", rolled, deleted)
	}
}

// Statuses returns a copy of every target's state.
func (c *Collector) Statuses() []HostStatus {
	c.mu.Lock()
	out := make([]HostStatus, 0, len(c.targets))
	for _, t := range c.targets {
		out = append(out, c.statusLocked(t))
	}
	c.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Fast != out[j].Fast {
			return out[i].Fast
		}
		return out[i].Name < out[j].Name
	})
	for i := range out {
		out[i].Maintenance = c.maintenanceReason(out[i].UserID, out[i].EndpointKey)
	}
	return out
}

// StatusFor returns the state of one endpoint.
func (c *Collector) StatusFor(userID int64, endpointKey string) (HostStatus, bool) {
	c.mu.Lock()
	t := c.targets[targetKey(userID, endpointKey)]
	if t == nil {
		c.mu.Unlock()
		return HostStatus{}, false
	}
	hs := c.statusLocked(t)
	c.mu.Unlock()
	hs.Maintenance = c.maintenanceReason(userID, endpointKey)
	return hs, true
}

func (c *Collector) statusLocked(t *target) HostStatus {
	hs := HostStatus{
		UserID: t.userID, EndpointKey: t.endpointKey, Address: t.address, Port: t.port,
		Name: t.name, HostPublicID: t.host.PublicID,
		HostIDs: append([]string(nil), t.hostIDs...), Groups: append([]string(nil), t.groups...),
		Fast: t.fast, Interval: t.interval,
		OK: t.lastOK, ErrorCode: t.lastErrCode, Error: t.lastErr, DurationMs: t.lastDurationMs,
		ConsecutiveFailures: t.consecutiveFailures, NextAttemptAt: t.nextDue,
		InBackoff: t.consecutiveFailures >= c.settings.BackoffAfterFailures,
		InFlight:  t.inFlight, CollectorVersion: t.collectorVersion,
		Metrics: t.lastMetricsJSON,
	}
	if t.lastAttempt != nil {
		a := *t.lastAttempt
		hs.CollectedAt = &a
	}
	if t.lastSuccess != nil {
		s := *t.lastSuccess
		hs.MetricsCollectedAt = &s
	}
	return hs
}

// Health summarizes the collector itself.
func (c *Collector) Health() Health {
	c.mu.Lock()
	h := Health{
		Enabled: c.settings.Enabled, Running: c.running,
		StartedAt: c.startedAt, LastTickAt: c.lastTick, LastSuccessAt: c.lastSuccess,
		LastRefreshAt: c.lastRefresh, LastMaintenanceAt: c.lastMaint, LastMaintenanceErr: c.lastMaintErr,
		Targets: len(c.targets), InFlight: c.inFlight, QueueBacklog: c.backlog, MaxQueueBacklog: c.maxBacklog,
		Concurrency: c.settings.Concurrency, RoundsTotal: c.roundsTotal, RoundsFailed: c.roundsFailed,
		CollectorVersion: CollectorVersion,
	}
	c.mu.Unlock()
	if c.runner != nil {
		h.OpenSSHConnections = c.runner.OpenConnections()
	}
	return h
}
