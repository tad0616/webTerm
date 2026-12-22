package metrics

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// CollectorVersion is reported as `collector_version`. Bump on any change to
// collector.sh or to how its output is interpreted.
const CollectorVersion = "1.0.1" // 1.0.1: .snapshot mounts excluded

type Disk struct {
	Mount      string   `json:"mount"`
	FSType     string   `json:"fstype"`
	TotalBytes int64    `json:"total_bytes"`
	UsedBytes  int64    `json:"used_bytes"`
	Pct        *float64 `json:"pct"`
}

type Proc struct {
	PID      int     `json:"pid"`
	Comm     string  `json:"comm"`
	CPUPct   float64 `json:"cpu_pct"`
	RSSBytes int64   `json:"rss_bytes"`
}

type PHPFPMVersion struct {
	Version string `json:"version"`
	Unit    string `json:"unit,omitempty"`
	State   string `json:"state"`
}

// Metrics is the Tier 1 (+ reserved Tier 2) payload. Unknown values are null,
// never 0. Percentages are 0–100 with one decimal.
type Metrics struct {
	Hostname          *string           `json:"hostname"`
	UptimeSec         *int64            `json:"uptime_sec"`
	CPUCount          *int64            `json:"cpu_count"`
	Load1             *float64          `json:"load1"`
	Load5             *float64          `json:"load5"`
	Load15            *float64          `json:"load15"`
	LoadPerCore       *float64          `json:"load_per_core"`
	CPUPct            *float64          `json:"cpu_pct"`
	IowaitPct         *float64          `json:"iowait_pct"`
	PSICPUSomePct     *float64          `json:"psi_cpu_some_pct"`
	PSIIOSomePct      *float64          `json:"psi_io_some_pct"`
	PSIMemorySomePct  *float64          `json:"psi_memory_some_pct"`
	MemTotalBytes     *int64            `json:"mem_total_bytes"`
	MemUsedBytes      *int64            `json:"mem_used_bytes"`
	MemAvailableBytes *int64            `json:"mem_available_bytes"`
	SwapTotalBytes    *int64            `json:"swap_total_bytes"`
	SwapUsedBytes     *int64            `json:"swap_used_bytes"`
	Disks             []Disk            `json:"disks"`
	DiskMaxPct        *float64          `json:"disk_max_pct"`
	NetIface          *string           `json:"net_iface"`
	NetRxBytesTotal   *int64            `json:"net_rx_bytes_total"`
	NetTxBytesTotal   *int64            `json:"net_tx_bytes_total"`
	TCPEstablished    *int64            `json:"tcp_established"`
	FailedUnits       []string          `json:"failed_units"`
	Services          map[string]string `json:"services"`
	PHPFPMVersions    []PHPFPMVersion   `json:"php_fpm_versions"`
	RebootRequired    *bool             `json:"reboot_required"`
	TopProcesses      []Proc            `json:"top_processes"`

	// Tier 2 — reserved, always null in collector 1.x.
	NginxActiveConnections *int64 `json:"nginx_active_connections"`
	NginxRequestsTotal     *int64 `json:"nginx_requests_total"`
	PHPFPMActive           *int64 `json:"php_fpm_active"`
	PHPFPMIdle             *int64 `json:"php_fpm_idle"`
	PHPFPMQueue            *int64 `json:"php_fpm_queue"`
	MySQLThreadsConnected  *int64 `json:"mysql_threads_connected"`
	MySQLThreadsRunning    *int64 `json:"mysql_threads_running"`
	MySQLSlowQueriesTotal  *int64 `json:"mysql_slow_queries_total"`
	RedisUsedMemoryBytes   *int64 `json:"redis_used_memory_bytes"`
	RedisEvictedKeysTotal  *int64 `json:"redis_evicted_keys_total"`
	APTUpgradable          *int64 `json:"apt_upgradable"`
	APTSecurity            *int64 `json:"apt_security"`
	CertDaysLeftMin        *int64 `json:"cert_days_left_min"`
}

// procSnapshot is kept between rounds to compute CPU and per-process deltas
// without sleeping on the monitored host. The CPU part is persisted in
// metrics_latest so a WebTerm restart does not lose the first cpu/iowait delta;
// per-pid ticks stay in memory only (after a restart, top_processes uses
// lifetime averages for one round).
type procSnapshot struct {
	CPU    *cpuStat         `json:"cpu,omitempty"`
	Uptime float64          `json:"up"`
	Procs  map[int]procTick `json:"p,omitempty"`
}

func (p *procSnapshot) marshal() string {
	if p == nil {
		return ""
	}
	b, _ := json.Marshal(procSnapshot{CPU: p.CPU, Uptime: p.Uptime})
	return string(b)
}

func unmarshalProcSnapshot(s string) *procSnapshot {
	if s == "" {
		return nil
	}
	var p procSnapshot
	if json.Unmarshal([]byte(s), &p) != nil {
		return nil
	}
	return &p
}

// buildMetrics turns a parsed snapshot into Metrics, using prev for deltas.
// Returns the new snapshot to keep for the next round.
func buildMetrics(snap *rawSnapshot, prev *procSnapshot) (*Metrics, *procSnapshot) {
	m := &Metrics{}
	next := &procSnapshot{}

	if h := snap.first("hostname"); h != "" {
		m.Hostname = &h
	}
	var uptime float64
	if f := strings.Fields(snap.first("uptime")); len(f) > 0 {
		if v, err := strconv.ParseFloat(f[0], 64); err == nil {
			uptime = v
			m.UptimeSec = iptr(int64(v))
		}
	}
	next.Uptime = uptime
	if v, err := strconv.ParseInt(snap.first("nproc"), 10, 64); err == nil && v > 0 {
		m.CPUCount = &v
	}
	sysconf := parseKVInts(snap.nonEmpty("sysconf"))
	clk := float64(sysconf["clk_tck"])
	if clk <= 0 {
		clk = 100
	}
	pageSize := int64(sysconf["pagesize"])
	if pageSize <= 0 {
		pageSize = 4096
	}

	if f := strings.Fields(snap.first("loadavg")); len(f) >= 3 {
		l1, e1 := strconv.ParseFloat(f[0], 64)
		l5, e5 := strconv.ParseFloat(f[1], 64)
		l15, e15 := strconv.ParseFloat(f[2], 64)
		if e1 == nil && e5 == nil && e15 == nil {
			m.Load1, m.Load5, m.Load15 = fptr(l1), fptr(l5), fptr(l15)
			if m.CPUCount != nil {
				m.LoadPerCore = fptr(round2(l1 / float64(*m.CPUCount)))
			}
		}
	}

	if cs, ok := parseCPUStat(snap.first("stat")); ok {
		next.CPU = &cs
		if prev != nil && prev.CPU != nil {
			if busy, iow, ok := cpuDelta(*prev.CPU, cs); ok {
				m.CPUPct, m.IowaitPct = fptr(busy), fptr(iow)
			}
		}
	}

	m.PSICPUSomePct = parsePSISomeAvg10(snap.nonEmpty("psi_cpu"))
	m.PSIIOSomePct = parsePSISomeAvg10(snap.nonEmpty("psi_io"))
	m.PSIMemorySomePct = parsePSISomeAvg10(snap.nonEmpty("psi_memory"))

	mi := parseMeminfo(snap.nonEmpty("meminfo"))
	if total, ok := mi["MemTotal"]; ok {
		m.MemTotalBytes = iptr(total)
		avail, hasAvail := mi["MemAvailable"]
		if !hasAvail { // kernels < 3.14
			avail = mi["MemFree"] + mi["Buffers"] + mi["Cached"]
		}
		m.MemAvailableBytes = iptr(avail)
		m.MemUsedBytes = iptr(total - avail)
	}
	if st, ok := mi["SwapTotal"]; ok {
		m.SwapTotalBytes = iptr(st)
		if sf, ok := mi["SwapFree"]; ok {
			m.SwapUsedBytes = iptr(st - sf)
		}
	}

	if _, ok := snap.sections["df"]; ok {
		m.Disks = parseDF(snap.nonEmpty("df"))
		for _, d := range m.Disks {
			if d.Pct != nil && (m.DiskMaxPct == nil || *d.Pct > *m.DiskMaxPct) {
				m.DiskMaxPct = fptr(*d.Pct)
			}
		}
	}

	if iface, rx, tx := parseNet(snap.nonEmpty("route"), snap.nonEmpty("netdev")); iface != "" {
		m.NetIface = &iface
		m.NetRxBytesTotal, m.NetTxBytesTotal = rx, tx
	}
	if v, err := strconv.ParseInt(snap.first("tcp_established"), 10, 64); err == nil {
		m.TCPEstablished = &v
	}
	switch snap.first("reboot_required") {
	case "1":
		b := true
		m.RebootRequired = &b
	case "0":
		b := false
		m.RebootRequired = &b
	}

	_, haveSystemd := snap.sections["units"]
	if _, ok := snap.sections["failed_units"]; ok {
		m.FailedUnits = make([]string, 0)
		for _, l := range snap.nonEmpty("failed_units") {
			u := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "●"))
			if u != "" {
				m.FailedUnits = append(m.FailedUnits, u)
			}
		}
	}
	units := parseUnits(snap.sections["units"])
	procs := parseKVInts(snap.nonEmpty("procs"))
	bins := parseKVInts(snap.nonEmpty("bins"))
	m.Services = map[string]string{
		"nginx":  serviceStatus(units, []string{"nginx.service"}, procs["nginx"], bins["nginx"] > 0, haveSystemd),
		"mysql":  serviceStatus(units, []string{"mysql.service", "mysqld.service", "mariadb.service"}, procs["mysqld"]+procs["mariadbd"], bins["mysqld"]+bins["mariadbd"] > 0, haveSystemd),
		"redis":  serviceStatus(units, []string{"redis-server.service", "redis.service"}, procs["redis-server"], bins["redis-server"] > 0, haveSystemd),
		"docker": serviceStatus(units, []string{"docker.service"}, procs["dockerd"], bins["dockerd"] > 0, haveSystemd),
	}
	m.Services["php_fpm"], m.PHPFPMVersions = phpFPMStatus(snap, procs, bins, haveSystemd)

	// Top processes by current CPU (delta vs previous round; lifetime average for new pids).
	selfPID := 0
	if v, err := strconv.Atoi(snap.first("self")); err == nil {
		selfPID = v
	}
	if _, ok := snap.sections["procstat"]; ok {
		rows := parseProcStat(snap.nonEmpty("procstat"))
		next.Procs = make(map[int]procTick, len(rows))
		elapsed := 0.0
		if prev != nil && prev.Uptime > 0 && uptime > prev.Uptime {
			elapsed = uptime - prev.Uptime
		}
		list := make([]Proc, 0, len(rows))
		for _, r := range rows {
			next.Procs[r.pid] = procTick{Ticks: r.ticks, Start: r.start}
			if r.pid == selfPID || r.ppid == selfPID {
				continue // the collector itself
			}
			var pct float64
			if p, ok := prevTick(prev, r.pid); ok && p.Start == r.start && elapsed > 0 && r.ticks >= p.Ticks {
				pct = float64(r.ticks-p.Ticks) / clk / elapsed * 100
			} else if life := uptime - float64(r.start)/clk; life > 1 {
				pct = float64(r.ticks) / clk / life * 100
			}
			list = append(list, Proc{PID: r.pid, Comm: r.comm, CPUPct: round1(pct), RSSBytes: r.rss * pageSize})
		}
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].CPUPct != list[j].CPUPct {
				return list[i].CPUPct > list[j].CPUPct
			}
			return list[i].RSSBytes > list[j].RSSBytes
		})
		if len(list) > 5 {
			list = list[:5]
		}
		m.TopProcesses = list
	}
	return m, next
}

func prevTick(prev *procSnapshot, pid int) (procTick, bool) {
	if prev == nil || prev.Procs == nil {
		return procTick{}, false
	}
	t, ok := prev.Procs[pid]
	return t, ok
}

// sampleValues maps Metrics to the persisted numeric columns (store.MetricCols order).
func sampleValues(m *Metrics, cols []string) []*float64 {
	out := make([]*float64, len(cols))
	if m == nil {
		return out
	}
	i2f := func(v *int64) *float64 {
		if v == nil {
			return nil
		}
		f := float64(*v)
		return &f
	}
	byName := map[string]*float64{
		"load1": m.Load1, "load5": m.Load5, "load15": m.Load15, "load_per_core": m.LoadPerCore,
		"cpu_pct": m.CPUPct, "iowait_pct": m.IowaitPct,
		"psi_cpu_some_pct": m.PSICPUSomePct, "psi_io_some_pct": m.PSIIOSomePct, "psi_memory_some_pct": m.PSIMemorySomePct,
		"mem_total_bytes": i2f(m.MemTotalBytes), "mem_used_bytes": i2f(m.MemUsedBytes), "mem_available_bytes": i2f(m.MemAvailableBytes),
		"swap_total_bytes": i2f(m.SwapTotalBytes), "swap_used_bytes": i2f(m.SwapUsedBytes),
		"disk_max_pct":       m.DiskMaxPct,
		"net_rx_bytes_total": i2f(m.NetRxBytesTotal), "net_tx_bytes_total": i2f(m.NetTxBytesTotal),
		"tcp_established": i2f(m.TCPEstablished),
	}
	for i, c := range cols {
		out[i] = byName[c]
	}
	return out
}
