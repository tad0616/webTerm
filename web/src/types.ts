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
  created_at: string;
  updated_at: string;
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
