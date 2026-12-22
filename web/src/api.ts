import type {
  APIAuditLogEntry,
  APIToken,
  MetricsSettings,
  MetricsStatusResponse,
  RemediationSettings,
  HostAuthEvent,
  KeyMode,
  ManagedSSHKey,
  SSHKeyHostRow,
  SSHKeyInstallResult,
  UpdateStatus,
  ActionJob,
  AuthStatus,
  FileZillaImportResult,
  Host,
  HostFormPayload,
  LoginLogEntry,
  SftpListResponse,
  Snippet,
  User,
  WebBookmark,
  WindTermImportResult,
} from './types';

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: 'same-origin',
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers ?? {}),
    },
    ...init,
  });

  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data.error || `請求失敗 (${res.status})`);
  }
  return data as T;
}

export const api = {
  authStatus: () => request<AuthStatus>('/api/auth/status'),
  setup: (username: string, password: string) =>
    request<{ user: User }>('/api/auth/setup', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  login: (username: string, password: string, totpCode?: string) =>
    request<{ user?: User; require_totp?: boolean }>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify({
        username,
        password,
        ...(totpCode ? { totp_code: totpCode } : {}),
      }),
    }),
  logout: () => request<{ ok: boolean }>('/api/auth/logout', { method: 'POST' }),
  changePassword: (currentPassword: string, newPassword: string) =>
    request<{ ok: boolean; message: string }>('/api/auth/change-password', {
      method: 'POST',
      body: JSON.stringify({
        current_password: currentPassword,
        new_password: newPassword,
      }),
    }),
  totpSetup: () =>
    request<{ secret: string; otpauth_uri: string; qr_data_url: string }>(
      '/api/auth/totp/setup',
      { method: 'POST' }
    ),
  totpEnable: (secret: string, code: string) =>
    request<{ ok: boolean; totp_enabled: boolean; message: string }>(
      '/api/auth/totp/enable',
      {
        method: 'POST',
        body: JSON.stringify({ secret, code }),
      }
    ),
  totpDisable: (currentPassword: string, code: string) =>
    request<{ ok: boolean; totp_enabled: boolean; message: string }>(
      '/api/auth/totp/disable',
      {
        method: 'POST',
        body: JSON.stringify({ current_password: currentPassword, code }),
      }
    ),
  listLoginLogs: () => request<{ logs: LoginLogEntry[] }>('/api/auth/logs'),
  listAPITokens: () => request<{ tokens: APIToken[] }>('/api/auth/tokens'),
  createAPIToken: (payload: {
    name: string;
    scopes: string[];
    allowed_groups: string[];
    expires_in_days: number;
  }) =>
    request<{ token: APIToken; raw_token: string }>('/api/auth/tokens', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  rotateAPIToken: (id: number) =>
    request<{ token: APIToken; raw_token: string }>(`/api/auth/tokens/${id}/rotate`, {
      method: 'POST',
    }),
  deleteAPIToken: (id: number) =>
    request<{ ok: boolean }>(`/api/auth/tokens/${id}`, { method: 'DELETE' }),
  updateAPITokenScopes: (id: number, scopes: string[], allowedGroups?: string[]) =>
    request<{ token: APIToken }>(`/api/auth/tokens/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(
        allowedGroups ? { scopes, allowed_groups: allowedGroups } : { scopes }
      ),
    }),
  getMetricsSettings: () =>
    request<{ settings: MetricsSettings; defaults: MetricsSettings }>('/api/metrics/settings'),
  saveMetricsSettings: (patch: Partial<MetricsSettings>) =>
    request<{ settings: MetricsSettings }>('/api/metrics/settings', {
      method: 'PUT',
      body: JSON.stringify(patch),
    }),
  getMetricsStatus: () => request<MetricsStatusResponse>('/api/metrics/status'),
  getRemediationSettings: () =>
    request<{
      settings: RemediationSettings;
      actions_version: string;
      in_maintenance_window_now: boolean;
      next_maintenance_window: string | null;
      server_time: string;
    }>('/api/remediation/settings'),
  saveRemediationSettings: (patch: Partial<RemediationSettings>) =>
    request<{ settings: RemediationSettings; in_maintenance_window_now: boolean; next_maintenance_window: string | null }>(
      '/api/remediation/settings',
      { method: 'PUT', body: JSON.stringify(patch) }
    ),
  listRemediationJobs: (limit = 100) =>
    request<{ jobs: ActionJob[] }>(`/api/remediation/jobs?limit=${limit}`),
  listAPIAuditLogs: (limit = 100) =>
    request<{ logs: APIAuditLogEntry[] }>(`/api/auth/audit-logs?limit=${limit}`),

  listSnippets: () => request<{ snippets: Snippet[] }>('/api/snippets'),
  createSnippet: (payload: {
    title: string;
    group_name: string;
    command: string;
    auto_enter: boolean;
  }) =>
    request<{ snippet: Snippet }>('/api/snippets', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateSnippet: (
    id: number,
    payload: {
      title: string;
      group_name: string;
      command: string;
      auto_enter: boolean;
    }
  ) =>
    request<{ snippet: Snippet }>(`/api/snippets/${id}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  deleteSnippet: (id: number) =>
    request<{ ok: boolean }>(`/api/snippets/${id}`, { method: 'DELETE' }),

  listBookmarks: () => request<{ bookmarks: WebBookmark[] }>('/api/bookmarks'),
  createBookmark: (payload: {
    name: string;
    group_name: string;
    url: string;
    notes: string;
  }) =>
    request<{ bookmark: WebBookmark }>('/api/bookmarks', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateBookmark: (
    id: number,
    payload: {
      name: string;
      group_name: string;
      url: string;
      notes: string;
    }
  ) =>
    request<{ bookmark: WebBookmark }>(`/api/bookmarks/${id}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  deleteBookmark: (id: number) =>
    request<{ ok: boolean }>(`/api/bookmarks/${id}`, { method: 'DELETE' }),

  listHosts: () => request<{ hosts: Host[] }>('/api/hosts'),
  createHost: (payload: HostFormPayload) =>
    request<{ host: Host }>('/api/hosts', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateHost: (id: number, payload: HostFormPayload) =>
    request<{ host: Host }>(`/api/hosts/${id}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  deleteHost: (id: number) =>
    request<{ ok: boolean }>(`/api/hosts/${id}`, {
      method: 'DELETE',
    }),
  renameHostGroup: (oldGroup: string, newGroup: string) =>
    request<{ ok: boolean; updated: number }>('/api/hosts/groups/rename', {
      method: 'POST',
      body: JSON.stringify({ old_group: oldGroup, new_group: newGroup }),
    }),
  testHostSSH: (payload: {
    host_id?: number;
    jump_host_id?: number;
    hostname: string;
    port: number;
    username: string;
    auth_type: string;
    password: string;
    private_key: string;
    passphrase: string;
  }) =>
    request<{ ok: boolean; latency_ms: number; message: string }>('/api/hosts/test', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  importWindTerm: (content: string, preview: boolean, skipDuplicates: boolean) =>
    request<WindTermImportResult>('/api/hosts/import/windterm', {
      method: 'POST',
      body: JSON.stringify({
        content,
        preview,
        skip_duplicates: skipDuplicates,
      }),
    }),
  importFileZilla: (content: string, preview: boolean) =>
    request<FileZillaImportResult>('/api/hosts/import/filezilla', {
      method: 'POST',
      body: JSON.stringify({ content, preview }),
    }),
  exportWebTermBackup: (passphrase: string) =>
    request<{ count: number; backup: Record<string, unknown> }>('/api/hosts/export', {
      method: 'POST',
      body: JSON.stringify({ passphrase }),
    }),
  importWebTermBackup: (
    content: string,
    passphrase: string,
    preview: boolean,
    overwriteExisting: boolean
  ) =>
    request<{
      preview: boolean;
      exported_at: string;
      total_count: number;
      create_count: number;
      update_count: number;
      skip_count: number;
      hosts: Array<{
        name: string;
        group_name: string;
        hostname: string;
        port: number;
        username: string;
        has_password: boolean;
        has_private_key: boolean;
        local_dir: string;
        remote_dir: string;
        action: 'create' | 'update' | 'skip';
      }>;
    }>('/api/hosts/import/webterm', {
      method: 'POST',
      body: JSON.stringify({
        content,
        passphrase,
        preview,
        overwrite_existing: overwriteExisting,
      }),
    }),

  sftpList: (hostId: number, dirPath = '') =>
    request<SftpListResponse>(
      `/api/sftp/${hostId}/list?path=${encodeURIComponent(dirPath)}`
    ),
  sftpWalk: (hostId: number, dirPath: string, exclude?: string[]) => {
    const q = new URLSearchParams({ path: dirPath });
    if (exclude && exclude.length > 0) {
      q.set('exclude', exclude.join(','));
    }
    return request<{
      root: string;
      dirs: string[];
      files: Array<{ rel_path: string; remote_path: string; size: number; mod_time_ms: number }>;
    }>(`/api/sftp/${hostId}/walk?${q.toString()}`);
  },
  sftpReadText: (hostId: number, filePath: string) =>
    request<{
      path: string;
      name: string;
      content: string;
      size: number;
      mod_time: string;
    }>(`/api/sftp/${hostId}/read?path=${encodeURIComponent(filePath)}`),
  sftpWriteText: (hostId: number, filePath: string, content: string) =>
    request<{ ok: boolean; path: string; size: number; message: string }>(
      `/api/sftp/${hostId}/write`,
      {
        method: 'POST',
        body: JSON.stringify({ path: filePath, content }),
      }
    ),
  sftpDownloadUrl: (hostId: number, filePath: string) =>
    `/api/sftp/${hostId}/download?path=${encodeURIComponent(filePath)}`,
  sftpUpload: async (hostId: number, dirPath: string, files: FileList | File[]) => {
    const fd = new FormData();
    Array.from(files).forEach((f) => fd.append('files', f, f.name));
    const res = await fetch(
      `/api/sftp/${hostId}/upload?path=${encodeURIComponent(dirPath)}`,
      {
        method: 'POST',
        credentials: 'same-origin',
        body: fd,
      }
    );
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      throw new Error(data.error || `上傳失敗 (${res.status})`);
    }
    return data as { count: number };
  },
  sftpUploadRelative: async (
    hostId: number,
    dirPath: string,
    items: Array<{ file: File; relPath: string }>
  ) => {
    const fd = new FormData();
    for (const item of items) {
      fd.append('relpath', item.relPath);
      fd.append('files', item.file, item.file.name);
    }
    const res = await fetch(
      `/api/sftp/${hostId}/upload?path=${encodeURIComponent(dirPath)}`,
      {
        method: 'POST',
        credentials: 'same-origin',
        body: fd,
      }
    );
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      throw new Error(data.error || `上傳失敗 (${res.status})`);
    }
    return data as { count: number };
  },
  sftpMkdir: (hostId: number, dirPath: string) =>
    request<{ ok: boolean; path: string }>(`/api/sftp/${hostId}/mkdir`, {
      method: 'POST',
      body: JSON.stringify({ path: dirPath }),
    }),
  sftpRename: (hostId: number, oldPath: string, newPath: string) =>
    request<{ ok: boolean; path: string }>(`/api/sftp/${hostId}/rename`, {
      method: 'POST',
      body: JSON.stringify({ old_path: oldPath, new_path: newPath }),
    }),
  sftpDelete: (hostId: number, targetPath: string) =>
    request<{ ok: boolean }>(`/api/sftp/${hostId}/delete`, {
      method: 'POST',
      body: JSON.stringify({ path: targetPath }),
    }),
  sftpChmod: (
    hostId: number,
    payload: {
      paths: string[];
      mode: string;
      recursive: boolean;
      recursive_scope: 'all' | 'files' | 'dirs';
    }
  ) =>
    request<{
      ok: boolean;
      changed: number;
      mode: string;
      errors?: string[];
      message: string;
    }>(`/api/sftp/${hostId}/chmod`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  listSSHKeys: () =>
    request<{ keys: ManagedSSHKey[]; hosts: SSHKeyHostRow[]; events: HostAuthEvent[] }>('/api/ssh-keys'),
  createSSHKey: (name?: string) =>
    request<{ key: ManagedSSHKey }>('/api/ssh-keys', { method: 'POST', body: JSON.stringify({ name: name ?? '' }) }),
  promoteSSHKey: (id: number, force = false) =>
    request<{ ok: boolean }>(`/api/ssh-keys/${id}/promote`, { method: 'POST', body: JSON.stringify({ force }) }),
  retireSSHKey: (id: number) =>
    request<{ ok: boolean }>(`/api/ssh-keys/${id}/retire`, { method: 'POST', body: '{}' }),
  installHostSSHKey: (hostId: number) =>
    request<SSHKeyInstallResult>(`/api/hosts/${hostId}/ssh-key/install`, {
      method: 'POST',
      body: JSON.stringify({ confirm: true }),
    }),
  testHostSSHKey: (hostId: number) =>
    request<{ keys: { key_id: number; status: string; fingerprint: string; ok: boolean; error: string }[] }>(
      `/api/hosts/${hostId}/ssh-key/test`,
      { method: 'POST', body: '{}' }
    ),
  setHostKeyMode: (hostId: number, mode: KeyMode) =>
    request<{ ok: boolean; key_mode: KeyMode }>(`/api/hosts/${hostId}/ssh-key/mode`, {
      method: 'PUT',
      body: JSON.stringify({ mode }),
    }),
  removeOldHostSSHKeys: (hostId: number) =>
    request<{ ok: boolean; removed_lines?: string; error?: string }>(`/api/hosts/${hostId}/ssh-key/remove-old`, {
      method: 'POST',
      body: JSON.stringify({ confirm: true }),
    }),
  getUpdateStatus: () => request<UpdateStatus>('/api/system/update'),
  checkUpdateNow: () => request<UpdateStatus>('/api/system/update/check', { method: 'POST', body: '{}' }),
  getPreferences: () =>
    request<{ preferences: Record<string, unknown> | null }>('/api/preferences'),
  savePreferences: (preferences: Record<string, unknown>) =>
    request<{ ok: boolean; preferences: Record<string, unknown> }>('/api/preferences', {
      method: 'PUT',
      body: JSON.stringify(preferences),
    }),
};
