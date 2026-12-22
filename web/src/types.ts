export interface User {
  id: number;
  username: string;
  totp_enabled: boolean;
  created_at: string;
}

export interface LoginLogEntry {
  id: number;
  username: string;
  ip: string;
  user_agent: string;
  success: boolean;
  reason: string;
  created_at: string;
}

export interface AuthStatus {
  initialized: boolean;
  authenticated: boolean;
  user: User | null;
  /** Optional modules switched on by the server (e.g. WEBTERM_DASHBOARD=true). */
  features?: { dashboard?: boolean };
}

export type AuthType = 'password' | 'key';

export interface Host {
  id: number;
  name: string;
  group_name: string;
  hostname: string;
  port: number;
  username: string;
  auth_type: AuthType;
  has_password: boolean;
  has_private_key: boolean;
  has_passphrase: boolean;
  local_dir: string;
  remote_dir: string;
  jump_host_id: number;
  notes: string;
  tags?: string[];
  metadata?: HostMetadata;
  created_at: string;
  updated_at: string;
}

// Non-sensitive host context returned by the automation API (never put secrets here).
export interface HostMetadata {
  role: string;
  cluster: string;
  internal_ip: string;
  shared_storage_id: string;
  depends_on: string[];
}

export interface HostFormPayload {
  name: string;
  group_name: string;
  hostname: string;
  port: number;
  username: string;
  auth_type: AuthType;
  password: string;
  private_key: string;
  passphrase: string;
  clear_password?: boolean;
  clear_private_key?: boolean;
  clear_passphrase?: boolean;
  local_dir?: string;
  remote_dir?: string;
  jump_host_id?: number;
  notes: string;
  tags?: string[];
  metadata?: HostMetadata;
}

export interface QuickConnectParams {
  title: string;
  hostname: string;
  port: number;
  username: string;
  auth_type: AuthType;
  password: string;
  private_key: string;
  passphrase: string;
}

export type TabStatus = 'connecting' | 'connected' | 'closed' | 'error';

export interface TerminalTab {
  id: string;
  title: string;
  subtitle: string;
  mode: 'host' | 'quick';
  hostId?: number;
  defaultLocalDir?: string;
  defaultRemoteDir?: string;
  viewMode?: PaneViewMode;
  quickParams?: QuickConnectParams;
  status: TabStatus;
  reconnectKey: number;
}

export interface WindTermParsedHost {
  name: string;
  group_name: string;
  hostname: string;
  port: number;
  username: string;
  notes: string;
  duplicate: boolean;
}

export interface WindTermImportResult {
  preview: boolean;
  total_entries: number;
  ssh_count: number;
  skipped_other: number;
  duplicate_count: number;
  imported_count: number;
  hosts: WindTermParsedHost[];
}

export interface SftpEntry {
  name: string;
  path: string;
  is_dir: boolean;
  is_symlink: boolean;
  size: number;
  mode: string;
  mod_time: string;
}

export interface SftpListResponse {
  cwd: string;
  entries: SftpEntry[];
}

export type PaneViewMode = 'terminal' | 'split' | 'sftp';

export interface FileZillaParsedHost {
  name: string;
  group_name: string;
  hostname: string;
  port: number;
  username: string;
  has_password: boolean;
  password_crypted: boolean;
  local_dir: string;
  remote_dir: string;
  jump_host_id: number;
  notes: string;
  action: 'create' | 'merge' | 'skip';
  merge_target_id?: number;
  merge_target_name?: string;
  merge_details?: string;
}

export interface FileZillaImportResult {
  preview: boolean;
  total_servers: number;
  sftp_count: number;
  skipped_other: number;
  create_count: number;
  merge_count: number;
  skip_count: number;
  hosts: FileZillaParsedHost[];
}

export interface Snippet {
  id: number;
  title: string;
  group_name: string;
  command: string;
  auto_enter: boolean;
  created_at: string;
  updated_at: string;
}

export interface WebBookmark {
  id: number;
  name: string;
  group_name: string;
  url: string;
  notes: string;
  created_at: string;
  updated_at: string;
}

export interface APIToken {
  id: number;
  name: string;
  token_prefix: string;
  scope: 'exec' | 'readonly';
  scopes: string[];
  allowed_groups: string[];
  ip_allowlist: string;
  expires_at: string | null;
  revoked_at: string | null;
  last_used_at: string | null;
  last_used_ip: string;
  created_at: string;
}

export interface APIAuditLogEntry {
  id: number;
  token_id: number;
  token_name: string;
  ip: string;
  method: string;
  endpoint: string;
  host_id: string;
  host_name: string;
  action_summary: string;
  decision: 'allowed' | 'denied';
  error_code: string;
  exit_code: number | null;
  duration_ms: number;
  created_at: string;
}

export interface MetricsAlertThresholds {
  load_per_core_warning: number;
  load_per_core_warning_sec: number;
  load_per_core_critical: number;
  load_per_core_critical_sec: number;
  iowait_pct_warning: number;
  iowait_pct_warning_sec: number;
  iowait_pct_critical: number;
  iowait_pct_critical_sec: number;
  psi_io_some_pct_warning: number;
  psi_io_some_pct_warning_sec: number;
  disk_pct_warning: number;
  disk_pct_critical: number;
  swap_pct_warning: number;
  swap_rising_window_sec: number;
  unreachable_consecutive_failures: number;
  critical_services: string[];
  resolve_ratio: number;
  disk_resolve_margin_pct: number;
  resolve_samples: number;
}

export interface MetricsSettings {
  enabled: boolean;
  monitored_groups: string[];
  fast_groups: string[];
  fast_interval_sec: number;
  normal_interval_sec: number;
  excluded_addresses: string[];
  concurrency: number;
  timeout_sec: number;
  backoff_after_failures: number;
  backoff_interval_sec: number;
  raw_retention_days: number;
  rollup_retention_days: number;
  alerts: MetricsAlertThresholds;
}

export interface MetricsHostStatus {
  host_id: string;
  host_ids: string[];
  endpoint_key: string;
  name: string;
  display_name: string;
  address: string;
  groups: string[];
  interval_sec: number;
  collected_at: string | null;
  metrics_collected_at: string | null;
  age_sec: number | null;
  stale: boolean;
  ok: boolean;
  error_code: string | null;
  error: string | null;
  duration_ms: number;
  consecutive_failures: number;
  in_backoff: boolean;
  next_attempt_at: string;
  collector_version: string | null;
  metrics: {
    load1: number | null;
    load_per_core: number | null;
    cpu_pct: number | null;
    iowait_pct: number | null;
    disk_max_pct: number | null;
    mem_used_bytes: number | null;
    mem_total_bytes: number | null;
    [key: string]: unknown;
  } | null;
}

export interface MetricsStatusResponse {
  health: {
    enabled: boolean;
    running: boolean;
    targets: number;
    in_flight: number;
    queue_backlog: number;
    open_ssh_connections: number;
    rounds_total: number;
    rounds_failed: number;
    collector_version: string;
    last_success_at: string | null;
  };
  hosts: MetricsHostStatus[];
  alerts: { severity: 'warning' | 'critical'; message: string }[];
}

export interface MaintenanceWindow {
  days: number[]; // 0 = Sunday … 6 = Saturday (Asia/Taipei)
  start: string; // HH:MM
  end: string; // HH:MM (earlier than start = overnight)
}

export interface RemediationSettings {
  enabled: boolean;
  l3_mode: 'maintenance_window';
  maintenance_windows: MaintenanceWindow[];
  global_concurrency: number;
  jobs_per_token_per_min: number;
  reboot_recovery_sec: number;
}

export interface ActionJob {
  job_id: string;
  action: string;
  params: Record<string, unknown>;
  reason: string;
  host_id: string;
  host_name: string;
  endpoint_key: string;
  risk_level: 'L1' | 'L2' | 'L3';
  status: 'queued' | 'running' | 'succeeded' | 'failed' | 'timed_out' | 'rejected';
  done: boolean;
  error_code: string | null;
  exit_code: number | null;
  created_at: string;
  started_at: string | null;
  finished_at: string | null;
  output_tail: string;
  output_truncated: boolean;
  result: Record<string, unknown> | null;
  host_recovered_at: string | null;
  warnings: string[];
  idempotency_key: string;
  token_name: string;
  client_ip: string;
}

// ---- WebTerm-managed SSH login keys ----
export type KeyMode = '' | 'key_preferred' | 'key_only';

export interface ManagedSSHKey {
  id: number;
  name: string;
  algorithm: string;
  public_key: string;
  fingerprint: string;
  status: 'active' | 'standby' | 'retiring' | 'retired';
  created_at: string;
  activated_at: string | null;
  retired_at: string | null;
}

export interface HostKeyInstall {
  host_id: number;
  key_id: number;
  installed_at: string;
  verified_at: string | null;
  removed_at: string | null;
}

export interface HostAuthStatus {
  host_id: number;
  last_method: string;
  last_fingerprint: string;
  last_managed_key: boolean;
  last_at: string | null;
  last_fallback_at: string | null;
  last_error: string;
  fallback_count: number;
  key_ok_count: number;
}

/** One login account (user@address:port); every site on the same machine shares it. */
export interface SSHKeyHostRow {
  id: number;
  account: string;
  address: string;
  port: number;
  username: string;
  via: string;
  sites: { id: number; name: string; group: string }[];
  key_mode: KeyMode;
  installs: HostKeyInstall[];
  auth: HostAuthStatus | null;
  active_key_verified: boolean;
  standby_key_verified: boolean;
}

export interface HostAuthEvent {
  id: number;
  host_id: number;
  host_name: string;
  event: string;
  detail: string;
  created_at: string;
}

export interface SSHKeyInstallResult {
  ok: boolean;
  error?: string;
  added: number;
  already_present: number;
  keys: { key_id: number; status: string; fingerprint: string; verified: boolean; error: string }[];
  authorized_keys_file: string;
  sshd: string[] | null;
  key_mode_set: boolean;
}

// ---- Update check (notify only) ----
export interface UpdateCommit {
  sha: string;
  short: string;
  message: string;
  date: string;
  url: string;
}

export interface UpdateStatus {
  enabled: boolean;
  repo: string;
  branch: string;
  repo_url: string;
  current: {
    commit: string;
    short: string;
    commit_time: string | null;
    modified: boolean;
    build_time: string;
    go_version: string;
  };
  status:
    | 'disabled'
    | 'unchecked'
    | 'up_to_date'
    | 'update_available'
    | 'local_newer'
    | 'unknown_commit'
    | 'no_version'
    | 'error';
  behind: number;
  ahead: number;
  latest: UpdateCommit | null;
  commits: UpdateCommit[];
  compare_url: string;
  checked_at: string | null;
  error: string;
  notice?: string;
}
