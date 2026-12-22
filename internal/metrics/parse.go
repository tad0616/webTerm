package metrics

import (
	"errors"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// rawSnapshot is what one collector run produced, before delta computation.
type rawSnapshot struct {
	sections map[string][]string
}

var errParse = errors.New("parse_error")

func parseSections(out string) (*rawSnapshot, error) {
	snap := &rawSnapshot{sections: make(map[string][]string)}
	cur := ""
	sawFormat, sawEnd := false, false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "@@") {
			name := strings.TrimSpace(line[2:])
			if strings.HasPrefix(name, "format ") {
				sawFormat = true
				cur = ""
				continue
			}
			if name == "end" {
				sawEnd = true
				cur = ""
				continue
			}
			cur = name
			if _, ok := snap.sections[cur]; !ok {
				snap.sections[cur] = nil
			}
			continue
		}
		if cur == "" {
			continue
		}
		snap.sections[cur] = append(snap.sections[cur], line)
	}
	if !sawFormat || !sawEnd {
		return nil, errParse
	}
	// Essential sections: without them the sample is useless.
	if len(snap.nonEmpty("loadavg")) == 0 || len(snap.nonEmpty("stat")) == 0 || len(snap.nonEmpty("meminfo")) == 0 {
		return nil, errParse
	}
	return snap, nil
}

func (r *rawSnapshot) nonEmpty(name string) []string {
	out := make([]string, 0, len(r.sections[name]))
	for _, l := range r.sections[name] {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

func (r *rawSnapshot) first(name string) string {
	ls := r.nonEmpty(name)
	if len(ls) == 0 {
		return ""
	}
	return strings.TrimSpace(ls[0])
}

// ---------- helpers ----------

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }

func fptr(v float64) *float64 { return &v }
func iptr(v int64) *int64     { return &v }

// cpuStat is the aggregate "cpu" line of /proc/stat.
type cpuStat struct {
	Total  uint64 `json:"t"`
	Idle   uint64 `json:"i"` // idle only
	Iowait uint64 `json:"w"`
}

func parseCPUStat(line string) (cpuStat, bool) {
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return cpuStat{}, false
	}
	var vals []uint64
	for _, x := range f[1:] {
		v, err := strconv.ParseUint(x, 10, 64)
		if err != nil {
			return cpuStat{}, false
		}
		vals = append(vals, v)
	}
	// user nice system idle iowait irq softirq steal guest guest_nice
	var total uint64
	for i, v := range vals {
		if i >= 8 { // guest, guest_nice already counted in user/nice
			break
		}
		total += v
	}
	cs := cpuStat{Total: total, Idle: vals[3]}
	if len(vals) > 4 {
		cs.Iowait = vals[4]
	}
	return cs, true
}

// cpuDelta returns (cpu_pct, iowait_pct) between two snapshots, ok=false when
// counters went backwards (reboot) or no time elapsed.
func cpuDelta(prev, cur cpuStat) (float64, float64, bool) {
	if cur.Total <= prev.Total || cur.Idle < prev.Idle || cur.Iowait < prev.Iowait {
		return 0, 0, false
	}
	dt := float64(cur.Total - prev.Total)
	idle := float64(cur.Idle - prev.Idle)
	iow := float64(cur.Iowait - prev.Iowait)
	busy := 100 * (1 - (idle+iow)/dt)
	if busy < 0 {
		busy = 0
	}
	return round1(busy), round1(100 * iow / dt), true
}

func parsePSISomeAvg10(lines []string) *float64 {
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) < 2 || f[0] != "some" {
			continue
		}
		for _, kv := range f[1:] {
			if strings.HasPrefix(kv, "avg10=") {
				if v, err := strconv.ParseFloat(strings.TrimPrefix(kv, "avg10="), 64); err == nil {
					return fptr(round1(v))
				}
			}
		}
	}
	return nil
}

func parseMeminfo(lines []string) map[string]int64 {
	m := make(map[string]int64)
	for _, l := range lines {
		k, rest, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}
		v, err := strconv.ParseInt(f[0], 10, 64)
		if err != nil {
			continue
		}
		if len(f) > 1 && strings.EqualFold(f[1], "kB") {
			v *= 1024
		}
		m[strings.TrimSpace(k)] = v
	}
	return m
}

// Virtual / pseudo filesystems excluded from `disks` (documented in METRICS.md).
var excludedFSTypes = map[string]bool{
	"tmpfs": true, "devtmpfs": true, "overlay": true, "squashfs": true, "proc": true, "sysfs": true,
	"cgroup": true, "cgroup2": true, "devpts": true, "mqueue": true, "debugfs": true, "tracefs": true,
	"securityfs": true, "pstore": true, "efivarfs": true, "bpf": true, "autofs": true, "fusectl": true,
	"configfs": true, "hugetlbfs": true, "nsfs": true, "ramfs": true, "binfmt_misc": true,
	"rpc_pipefs": true, "fuse.lxcfs": true, "fuse.gvfsd-fuse": true, "fuse.portal": true,
	"iso9660": true, "udf": true, "none": true, "aufs": true, "shm": true,
}

// IsSnapshotMount reports read-only snapshot mounts (NFS/NetApp `.snapshot`,
// snapper `.snapshots`, ZFS `.zfs/snapshot`). They always look 100% full and
// would only produce false disk alerts, so they are not collected or shown.
func IsSnapshotMount(mount string) bool {
	for _, seg := range strings.Split(mount, "/") {
		if seg == ".snapshot" || seg == ".snapshots" {
			return true
		}
	}
	return strings.Contains(mount, "/.zfs/snapshot")
}

func parseDF(lines []string) []Disk {
	disks := make([]Disk, 0, 4)
	seen := map[string]bool{}
	for i, l := range lines {
		if i == 0 && strings.HasPrefix(l, "Filesystem") {
			continue
		}
		f := strings.Fields(l)
		if len(f) < 7 {
			continue
		}
		fstype := f[1]
		if excludedFSTypes[fstype] || strings.HasPrefix(fstype, "fuse.snapfuse") {
			continue
		}
		total, err1 := strconv.ParseInt(f[2], 10, 64)
		used, err2 := strconv.ParseInt(f[3], 10, 64)
		avail, err3 := strconv.ParseInt(f[4], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		mount := strings.Join(f[6:], " ")
		if seen[mount] || strings.HasPrefix(mount, "/snap/") || IsSnapshotMount(mount) {
			continue
		}
		seen[mount] = true
		d := Disk{Mount: mount, FSType: fstype, TotalBytes: total * 1024, UsedBytes: used * 1024}
		if used+avail > 0 {
			// Same basis as df "Capacity": used / (used + available) — excludes root-reserved blocks.
			d.Pct = fptr(round1(100 * float64(used) / float64(used+avail)))
		}
		disks = append(disks, d)
	}
	return disks
}

// parseNet picks the default-route interface (fallback: busiest non-lo) and
// returns its cumulative rx/tx bytes.
func parseNet(route, netdev []string) (string, *int64, *int64) {
	defIface := ""
	for i, l := range route {
		if i == 0 {
			continue
		}
		f := strings.Fields(l)
		if len(f) >= 2 && f[1] == "00000000" {
			defIface = f[0]
			break
		}
	}
	type ifc struct {
		name   string
		rx, tx int64
	}
	var all []ifc
	for _, l := range netdev {
		name, rest, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		rx, err1 := strconv.ParseInt(f[0], 10, 64)
		tx, err2 := strconv.ParseInt(f[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		all = append(all, ifc{name, rx, tx})
	}
	for _, i := range all {
		if i.name == defIface {
			return i.name, iptr(i.rx), iptr(i.tx)
		}
	}
	var best *ifc
	for k := range all {
		if all[k].name == "lo" {
			continue
		}
		if best == nil || all[k].rx+all[k].tx > best.rx+best.tx {
			best = &all[k]
		}
	}
	if best == nil {
		return "", nil, nil
	}
	return best.name, iptr(best.rx), iptr(best.tx)
}

// ---------- services ----------

type unitState struct{ load, active string }

func parseUnits(lines []string) map[string]unitState {
	m := map[string]unitState{}
	var id string
	var st unitState
	flush := func() {
		if id != "" {
			m[id] = st
		}
		id, st = "", unitState{}
	}
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			flush()
			continue
		}
		k, v, _ := strings.Cut(l, "=")
		switch k {
		case "Id":
			if id != "" {
				flush()
			}
			id = v
		case "LoadState":
			st.load = v
		case "ActiveState":
			st.active = v
		}
	}
	flush()
	return m
}

func parseKVInts(lines []string) map[string]int {
	m := map[string]int{}
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) != 2 {
			continue
		}
		if v, err := strconv.Atoi(f[1]); err == nil {
			if v > m[f[0]] {
				m[f[0]] = v
			}
		}
	}
	return m
}

func mapActive(a string) string {
	switch a {
	case "active", "reloading":
		return "active"
	case "failed":
		return "failed"
	case "inactive", "deactivating":
		return "inactive"
	default:
		return "unknown"
	}
}

// serviceStatus decides one service state from systemd units, running processes
// and installed binaries (寶塔 starts nginx/mysql via init scripts, so a missing
// systemd unit does not mean "not installed").
func serviceStatus(units map[string]unitState, candidates []string, procCount int, hasBin bool, haveSystemd bool) string {
	loaded := false
	states := []string{}
	for _, c := range candidates {
		if u, ok := units[c]; ok && u.load == "loaded" {
			loaded = true
			states = append(states, mapActive(u.active))
		}
	}
	if procCount > 0 {
		return "active"
	}
	if loaded {
		for _, want := range []string{"active", "failed", "inactive"} {
			for _, s := range states {
				if s == want {
					return s
				}
			}
		}
		return "unknown"
	}
	if hasBin {
		return "inactive"
	}
	if !haveSystemd {
		return "unknown"
	}
	return "not_installed"
}

var phpVerFromUnit = regexp.MustCompile(`php-?(\d+(?:\.\d+)?)-?fpm`)
var phpVerFromConf = regexp.MustCompile(`/php/(\d+(?:\.\d+)?)/`)

func normalizePHPVersion(v string) string {
	if !strings.Contains(v, ".") && len(v) >= 2 { // 寶塔 "82" → "8.2"
		return v[:1] + "." + v[1:]
	}
	return v
}

func phpFPMStatus(snap *rawSnapshot, procs map[string]int, bins map[string]int, haveSystemd bool) (string, []PHPFPMVersion) {
	versions := map[string]*PHPFPMVersion{}
	order := []string{}
	add := func(ver, unit, state string) {
		key := ver
		if key == "" {
			key = unit
		}
		if v, ok := versions[key]; ok {
			if state == "active" || v.State == "" {
				v.State = state
			}
			if v.Unit == "" {
				v.Unit = unit
			}
			return
		}
		versions[key] = &PHPFPMVersion{Version: ver, Unit: unit, State: state}
		order = append(order, key)
	}
	for _, l := range snap.nonEmpty("php_units") {
		f := strings.Fields(l)
		if len(f) < 3 {
			continue
		}
		if f[1] != "loaded" {
			continue
		}
		ver := ""
		if m := phpVerFromUnit.FindStringSubmatch(f[0]); m != nil {
			ver = normalizePHPVersion(m[1])
		}
		add(ver, f[0], mapActive(f[2]))
	}
	for _, l := range snap.nonEmpty("php_masters") {
		ver := ""
		if m := phpVerFromConf.FindStringSubmatch(l); m != nil {
			ver = normalizePHPVersion(m[1])
		}
		add(ver, "", "active")
	}
	list := make([]PHPFPMVersion, 0, len(order))
	for _, k := range order {
		list = append(list, *versions[k])
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Version < list[j].Version })

	if procs["php-fpm"] > 0 {
		return "active", list
	}
	anyFailed, anyInactive := false, false
	for _, v := range list {
		switch v.State {
		case "active":
			return "active", list
		case "failed":
			anyFailed = true
		case "inactive":
			anyInactive = true
		}
	}
	if anyFailed {
		return "failed", list
	}
	if anyInactive {
		return "inactive", list
	}
	if bins["php-fpm"] > 0 {
		return "inactive", list
	}
	if !haveSystemd {
		return "unknown", list
	}
	return "not_installed", list
}

// ---------- processes ----------

type procTick struct {
	Ticks uint64 `json:"k"`
	Start uint64 `json:"s"`
}

type procRow struct {
	pid   int
	comm  string
	ppid  int
	ticks uint64
	start uint64
	rss   int64 // pages
}

func parseProcStat(lines []string) []procRow {
	out := make([]procRow, 0, len(lines))
	for _, l := range lines {
		open := strings.IndexByte(l, '(')
		close := strings.LastIndexByte(l, ')')
		if open <= 0 || close <= open {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(l[:open]))
		if err != nil {
			continue
		}
		comm := l[open+1 : close]
		rest := strings.Fields(l[close+1:])
		// rest[0]=state(3) rest[1]=ppid(4) ... utime(14)=rest[11] stime(15)=rest[12] starttime(22)=rest[19] rss(24)=rest[21]
		if len(rest) < 13 {
			continue
		}
		ppid, _ := strconv.Atoi(rest[1])
		ut, _ := strconv.ParseUint(rest[11], 10, 64)
		stt, _ := strconv.ParseUint(rest[12], 10, 64)
		row := procRow{pid: pid, comm: comm, ppid: ppid, ticks: ut + stt}
		if len(rest) > 19 {
			row.start, _ = strconv.ParseUint(rest[19], 10, 64)
		}
		if len(rest) > 21 {
			row.rss, _ = strconv.ParseInt(rest[21], 10, 64)
		}
		out = append(out, row)
	}
	return out
}
