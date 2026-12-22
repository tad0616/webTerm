export type Level = 'down' | 'crit' | 'warn' | 'stale' | 'maint' | 'ok';

export interface Reason {
  level: 'warn' | 'crit';
  text: string;
}

export interface Disk {
  mount: string;
  fstype: string;
  total_bytes: number;
  used_bytes: number;
  pct: number | null;
}

export interface HostMetrics {
  hostname: string | null;
  uptime_sec: number | null;
  cpu_count: number | null;
  load1: number | null;
  load5: number | null;
  load15: number | null;
  load_per_core: number | null;
  cpu_pct: number | null;
  iowait_pct: number | null;
  mem_total_bytes: number | null;
  mem_used_bytes: number | null;
  swap_total_bytes: number | null;
  swap_used_bytes: number | null;
  disks: Disk[] | null;
  disk_max_pct: number | null;
  tcp_established: number | null;
  failed_units: string[] | null;
  services: Record<string, string> | null;
  reboot_required: boolean | null;
  top_processes: { pid: number; comm: string; cpu_pct: number; rss_bytes: number }[] | null;
}

export interface DashHost {
  host_id: string;
  endpoint_key: string;
  name: string;
  display_name: string;
  address: string;
  groups: string[];
  group: string;
  interval_sec: number;
  collected_at: string | null;
  age_sec: number | null;
  stale: boolean;
  ok: boolean;
  error_code: string | null;
  error: string | null;
  maintenance: boolean;
  maintenance_reason: string | null;
  metrics: HostMetrics | null;
  level: Level;
  reasons: Reason[];
  diagnosis: Reason[];
  known_issues: string[];
  mem_used_pct: number | null;
  swap_used_pct: number | null;
  disk_max: Disk | null;
  alert_count: number;
}

export interface DashAlert {
  id: number;
  host_id: string;
  endpoint_key: string;
  name: string;
  severity: 'critical' | 'warning';
  rule: string;
  message: string;
  hint: string;
  value: number;
  threshold: number;
  detail: string;
  started_at: string;
  duration_sec: number;
}

export interface KnownIssue {
  match: string;
  note: string;
}

export interface DashSettings {
  groups: string[];
  hidden_hosts: string[];
  known_issues: KnownIssue[];
  disk_warn_pct: number;
  disk_crit_pct: number;
  load_per_core_warn: number;
  load_per_core_crit: number;
  iowait_warn_pct: number;
  cpu_busy_pct: number;
  mem_warn_pct: number;
  refresh_sec: number;
}

export interface DashData {
  generated_at: string;
  settings: DashSettings;
  metrics: {
    available: boolean;
    reason: '' | 'collector_disabled' | 'collector_not_running';
    enabled: boolean;
    running: boolean;
    last_success_at: string | null;
    last_tick_at: string | null;
    targets: number;
  };
  summary: { crit: number; warn: number; ok: number; maint: number };
  total: number;
  alerts: DashAlert[];
  groups: { name: string; worst: Level; hosts: DashHost[] }[];
}

export interface HistoryPoint {
  t: string;
  load_per_core: number | null;
  load_per_core_max: number | null;
  cpu_pct: number | null;
  iowait_pct: number | null;
  mem_used_pct: number | null;
  disk_max_pct: number | null;
}
