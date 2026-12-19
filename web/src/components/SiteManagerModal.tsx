import { useEffect, useId, useMemo, useRef, useState, type FormEvent } from 'react';
import {
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Copy,
  Download,
  Folder,
  KeyRound,
  Lock,
  LockOpen,
  Pencil,
  Plug,
  Plus,
  Save,
  Search,
  Server,
  Trash2,
  Upload,
  X,
} from 'lucide-react';
import { api } from '../api';
import type { AuthType, Host, HostFormPayload } from '../types';
import { BackupHostsModal, type BackupModalMode } from './BackupHostsModal';
import { ConfirmDialog } from './ConfirmDialog';

interface SiteManagerModalProps {
  open: boolean;
  hosts: Host[];
  initialHostId?: number | null;
  onClose: () => void;
  onHostsChanged: () => Promise<void>;
  onConnectHost: (host: Host) => void;
}

type EditorTab = 'general' | 'advanced';

export function SiteManagerModal({
  open,
  hosts,
  initialHostId,
  onClose,
  onHostsChanged,
  onConnectHost,
}: SiteManagerModalProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const groupListId = useId();

  const [query, setQuery] = useState('');
  const [onlyMissingCred, setOnlyMissingCred] = useState(false);
  const [expandedGroups, setExpandedGroups] = useState<Record<string, boolean>>({});
  const [selectedId, setSelectedId] = useState<number | 'new' | null>(null);
  const [editorTab, setEditorTab] = useState<EditorTab>('general');

  // Form fields
  const [name, setName] = useState('');
  const [groupName, setGroupName] = useState('預設分組');
  const [hostname, setHostname] = useState('');
  const [port, setPort] = useState('22');
  const [username, setUsername] = useState('root');
  const [authType, setAuthType] = useState<AuthType>('password');
  const [password, setPassword] = useState('');
  const [privateKey, setPrivateKey] = useState('');
  const [passphrase, setPassphrase] = useState('');
  const [clearPassword, setClearPassword] = useState(false);
  const [clearPrivateKey, setClearPrivateKey] = useState(false);
  const [localDir, setLocalDir] = useState('');
  const [remoteDir, setRemoteDir] = useState('');
  const [jumpHostId, setJumpHostId] = useState<number>(0);
  const [notes, setNotes] = useState('');

  // Status & sub-dialogs
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<{ ok: boolean; message: string } | null>(null);
  const [error, setError] = useState('');
  const [statusMsg, setStatusMsg] = useState('');
  const [confirmDelete, setConfirmDelete] = useState<Host | null>(null);
  const [backupModal, setBackupModal] = useState<BackupModalMode | null>(null);
  const [renamingGroup, setRenamingGroup] = useState<{ oldName: string; newName: string } | null>(
    null
  );

  const selectedHost = useMemo(
    () => (typeof selectedId === 'number' ? hosts.find((h) => h.id === selectedId) ?? null : null),
    [hosts, selectedId]
  );

  const existingGroups = useMemo(() => {
    const set = new Set<string>(['預設分組']);
    for (const h of hosts) {
      if (h.group_name) set.add(h.group_name);
    }
    return Array.from(set);
  }, [hosts]);

  const grouped = useMemo(() => {
    const q = query.trim().toLowerCase();
    const map = new Map<string, Host[]>();
    for (const h of hosts) {
      if (onlyMissingCred && (h.has_password || h.has_private_key)) {
        continue;
      }
      if (
        q &&
        !h.name.toLowerCase().includes(q) &&
        !h.hostname.toLowerCase().includes(q) &&
        !h.group_name.toLowerCase().includes(q) &&
        !h.username.toLowerCase().includes(q)
      ) {
        continue;
      }
      const g = h.group_name || '預設分組';
      const arr = map.get(g) ?? [];
      arr.push(h);
      map.set(g, arr);
    }
    return Array.from(map.entries());
  }, [hosts, query, onlyMissingCred]);

  const loadFormFromHost = (h: Host | null, defaultGroup = '預設分組') => {
    setError('');
    setStatusMsg('');
    setTestResult(null);
    setPassword('');
    setPrivateKey('');
    setPassphrase('');
    setClearPassword(false);
    setClearPrivateKey(false);
    if (h) {
      setName(h.name);
      setGroupName(h.group_name || '預設分組');
      setHostname(h.hostname);
      setPort(String(h.port || 22));
      setUsername(h.username);
      setAuthType(h.auth_type || 'password');
      setLocalDir(h.local_dir || '');
      setRemoteDir(h.remote_dir || '');
      setJumpHostId(h.jump_host_id || 0);
      setNotes(h.notes || '');
    } else {
      setName('');
      setGroupName(defaultGroup);
      setHostname('');
      setPort('22');
      setUsername('root');
      setAuthType('password');
      setLocalDir('');
      setRemoteDir('');
      setJumpHostId(0);
      setNotes('');
    }
  };

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (open) {
      setError('');
      setStatusMsg('');
      setEditorTab('general');
      setExpandedGroups({});
      if (initialHostId && hosts.some((h) => h.id === initialHostId)) {
        const target = hosts.find((h) => h.id === initialHostId) ?? null;
        setSelectedId(initialHostId);
        loadFormFromHost(target);
        if (target?.group_name) {
          setExpandedGroups({ [target.group_name]: true });
        }
      } else if (hosts.length > 0) {
        setSelectedId(hosts[0].id);
        loadFormFromHost(hosts[0]);
      } else {
        setSelectedId('new');
        loadFormFromHost(null);
      }
      if (!dialog.open) {
        dialog.showModal();
      }
    } else if (dialog.open) {
      dialog.close();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, initialHostId]);

  const handleClose = (e: React.SyntheticEvent<HTMLDialogElement>) => {
    if (e.target !== dialogRef.current) return;
    if (dialogRef.current) {
      dialogRef.current.returnValue = '';
    }
    onClose();
  };

  const handleSelectHost = (h: Host) => {
    setSelectedId(h.id);
    loadFormFromHost(h);
  };

  const handleStartNew = () => {
    const grp = selectedHost?.group_name || existingGroups[0] || '預設分組';
    setSelectedId('new');
    setEditorTab('general');
    loadFormFromHost(null, grp);
  };

  const handleDuplicate = async () => {
    if (!selectedHost) return;
    setSaving(true);
    setError('');
    setStatusMsg('');
    try {
      const created = await api.createHost({
        name: `${selectedHost.name} (複本)`,
        group_name: selectedHost.group_name,
        hostname: selectedHost.hostname,
        port: selectedHost.port,
        username: selectedHost.username,
        auth_type: selectedHost.auth_type,
        password: '',
        private_key: '',
        passphrase: '',
        local_dir: selectedHost.local_dir,
        remote_dir: selectedHost.remote_dir,
        jump_host_id: selectedHost.jump_host_id,
        notes: selectedHost.notes,
      });
      await onHostsChanged();
      setSelectedId(created.host.id);
      loadFormFromHost(created.host);
      setStatusMsg('已複製站台設定（基於安全考量，請重新確認或輸入密碼）');
    } catch (err) {
      setError(err instanceof Error ? err.message : '複製站台失敗');
    } finally {
      setSaving(false);
    }
  };

  const buildPayload = (): HostFormPayload => ({
    name: name.trim() || `${username.trim()}@${hostname.trim()}`,
    group_name: groupName.trim() || '預設分組',
    hostname: hostname.trim(),
    port: Number.parseInt(port, 10) || 22,
    username: username.trim(),
    auth_type: authType,
    password,
    private_key: privateKey,
    passphrase,
    clear_password: clearPassword,
    clear_private_key: clearPrivateKey,
    local_dir: localDir.trim(),
    remote_dir: remoteDir.trim(),
    jump_host_id: jumpHostId,
    notes,
  });

  const saveCurrent = async (): Promise<Host | null> => {
    setError('');
    setStatusMsg('');
    if (!hostname.trim() || !username.trim()) {
      setError('請輸入主機位址與 SSH 使用者帳號');
      return null;
    }
    setSaving(true);
    try {
      const payload = buildPayload();
      const res =
        selectedId === 'new' || !selectedHost
          ? await api.createHost(payload)
          : await api.updateHost(selectedHost.id, payload);
      await onHostsChanged();
      setSelectedId(res.host.id);
      loadFormFromHost(res.host);
      setStatusMsg('已儲存站台設定');
      return res.host;
    } catch (err) {
      setError(err instanceof Error ? err.message : '儲存失敗');
      return null;
    } finally {
      setSaving(false);
    }
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    await saveCurrent();
  };

  const handleSaveAndConnect = async () => {
    const saved = await saveCurrent();
    if (saved) {
      onClose();
      onConnectHost(saved);
    }
  };

  const handleTestSSH = async () => {
    setError('');
    setStatusMsg('');
    setTestResult(null);
    if (!hostname.trim() || !username.trim()) {
      setError('請先輸入主機位址與使用者帳號');
      return;
    }
    setTesting(true);
    try {
      const res = await api.testHostSSH({
        host_id: selectedHost?.id,
        jump_host_id: jumpHostId,
        hostname: hostname.trim(),
        port: Number.parseInt(port, 10) || 22,
        username: username.trim(),
        auth_type: authType,
        password,
        private_key: privateKey,
        passphrase,
      });
      setTestResult({ ok: res.ok, message: res.message });
      if (res.ok) {
        setStatusMsg(res.message);
      } else {
        setError(res.message);
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : '連線測試失敗';
      setTestResult({ ok: false, message: msg });
      setError(msg);
    } finally {
      setTesting(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!confirmDelete) return;
    const deletedId = confirmDelete.id;
    setConfirmDelete(null);
    setError('');
    try {
      await api.deleteHost(deletedId);
      await onHostsChanged();
      const remaining = hosts.filter((h) => h.id !== deletedId);
      if (remaining.length > 0) {
        setSelectedId(remaining[0].id);
        loadFormFromHost(remaining[0]);
      } else {
        setSelectedId('new');
        loadFormFromHost(null);
      }
      setStatusMsg('已刪除站台');
    } catch (err) {
      setError(err instanceof Error ? err.message : '刪除失敗');
    }
  };

  const handleRenameGroupSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!renamingGroup) return;
    const oldG = renamingGroup.oldName.trim();
    const newG = renamingGroup.newName.trim();
    if (!newG || oldG === newG) {
      setRenamingGroup(null);
      return;
    }
    setError('');
    try {
      const res = await api.renameHostGroup(oldG, newG);
      setRenamingGroup(null);
      await onHostsChanged();
      if (groupName === oldG) setGroupName(newG);
      setStatusMsg(`已將分組「${oldG}」改名為「${newG}」（更新 ${res.updated} 台主機）`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '重新命名分組失敗');
    }
  };

  const missingCredCount = useMemo(
    () => hosts.filter((h) => !h.has_password && !h.has_private_key).length,
    [hosts]
  );

  return (
    <dialog
      ref={dialogRef}
      className="wt-dialog site-manager-dialog"
      aria-labelledby={titleId}
      onClose={handleClose}
    >
      <div className="dialog-header">
        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
          <h1 id={titleId}>站臺管理員</h1>
          <span className="hint-text">共 {hosts.length} 台主機</span>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <button
            type="button"
            className="btn btn-sm"
            disabled={hosts.length === 0}
            title="將全部站台設定（含密碼與目錄）加密匯出成備份檔"
            onClick={() => setBackupModal('export')}
          >
            <Download size={14} />
            匯出備份
          </button>
          <button
            type="button"
            className="btn btn-sm"
            title="從 WebTerm 加密備份檔還原站台設定（含密碼與目錄）"
            onClick={() => setBackupModal('import')}
          >
            <Upload size={14} />
            匯入備份
          </button>
          <button
            type="button"
            className="btn-icon"
            aria-label="關閉站臺管理員"
            onClick={onClose}
          >
            <X size={18} />
          </button>
        </div>
      </div>

      <div className="sm-body">
        {/* Left Tree Pane */}
        <div className="sm-tree-pane">
          <div className="sm-tree-tools">
            <div className="search-box">
              <Search size={14} />
              <input
                type="search"
                placeholder="搜尋站台、IP 或分組..."
                aria-label="搜尋站台"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
            </div>

            {missingCredCount > 0 && (
              <label className="checkbox-inline" style={{ marginTop: 2 }}>
                <input
                  type="checkbox"
                  checked={onlyMissingCred}
                  onChange={(e) => setOnlyMissingCred(e.target.checked)}
                />
                只看尚未設密碼 ({missingCredCount})
              </label>
            )}

            <div className="sidebar-btn-row" style={{ marginTop: 2 }}>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => {
                  const all: Record<string, boolean> = {};
                  for (const [g] of grouped) all[g] = true;
                  setExpandedGroups(all);
                }}
              >
                全部展開
              </button>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => setExpandedGroups({})}
              >
                全部合起
              </button>
            </div>
          </div>

          <div className="sm-tree-list">
            {grouped.length === 0 ? (
              <div className="sidebar-empty">沒有符合的站台</div>
            ) : (
              grouped.map(([group, items]) => {
                const isFiltering = query.trim() !== '' || onlyMissingCred;
                const isExpanded = isFiltering || !!expandedGroups[group];
                return (
                  <div key={group} className="host-group">
                    {renamingGroup?.oldName === group ? (
                      <form className="sm-rename-group-form" onSubmit={handleRenameGroupSubmit}>
                        <input
                          type="text"
                          autoFocus
                          value={renamingGroup.newName}
                          onChange={(e) =>
                            setRenamingGroup({ oldName: group, newName: e.target.value })
                          }
                          onBlur={() => setRenamingGroup(null)}
                          onKeyDown={(e) => {
                            if (e.key === 'Escape') {
                              e.stopPropagation();
                              setRenamingGroup(null);
                            }
                          }}
                        />
                      </form>
                    ) : (
                      <div className="sm-group-row">
                        <button
                          type="button"
                          className="host-group-header"
                          aria-expanded={isExpanded}
                          onClick={() =>
                            setExpandedGroups((prev) => ({ ...prev, [group]: !prev[group] }))
                          }
                        >
                          {isExpanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                          <Folder size={13} />
                          <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                            {group}
                          </span>
                          <span className="host-group-count">{items.length}</span>
                        </button>
                        <button
                          type="button"
                          className="btn-icon sm-group-edit-btn"
                          title="重新命名整個分組"
                          aria-label={`重新命名分組 ${group}`}
                          onClick={() => setRenamingGroup({ oldName: group, newName: group })}
                        >
                          <Pencil size={12} />
                        </button>
                      </div>
                    )}

                    {isExpanded &&
                      items.map((h) => {
                        const isSelected = selectedId === h.id;
                        const hasCred = h.has_password || h.has_private_key;
                        return (
                          <div
                            key={h.id}
                            className={`sm-site-item${isSelected ? ' active' : ''}`}
                            role="button"
                            tabIndex={0}
                            onClick={() => handleSelectHost(h)}
                            onDoubleClick={() => {
                              onClose();
                              onConnectHost(h);
                            }}
                            onKeyDown={(e) => {
                              if (e.key === 'Enter' || e.key === ' ') {
                                e.preventDefault();
                                handleSelectHost(h);
                              }
                            }}
                          >
                            <Server
                              size={14}
                              style={{ color: isSelected ? 'var(--accent-hover)' : 'var(--accent)', flexShrink: 0 }}
                            />
                            <div className="host-item-main">
                              <div className="host-item-name">{h.name}</div>
                              <div className="host-item-meta">
                                {h.username}@{h.hostname}:{h.port}
                              </div>
                            </div>
                            <span
                              title={hasCred ? '已加密儲存登入憑證' : '尚未設定密碼或私鑰'}
                              style={{ color: hasCred ? 'var(--success)' : 'var(--warning)', flexShrink: 0 }}
                            >
                              {hasCred ? <Lock size={12} /> : <LockOpen size={12} />}
                            </span>
                          </div>
                        );
                      })}
                  </div>
                );
              })
            )}
          </div>

          <div className="sm-tree-footer">
            <button type="button" className="btn btn-primary btn-sm" onClick={handleStartNew}>
              <Plus size={14} />
              新增站台
            </button>
            <button
              type="button"
              className="btn btn-sm"
              disabled={!selectedHost || saving}
              title="複製目前選取的站台"
              onClick={() => void handleDuplicate()}
            >
              <Copy size={13} />
              複製
            </button>
            <button
              type="button"
              className="btn btn-danger btn-sm"
              disabled={!selectedHost || saving}
              title="刪除目前選取的站台"
              onClick={() => selectedHost && setConfirmDelete(selectedHost)}
            >
              <Trash2 size={13} />
              刪除
            </button>
          </div>
        </div>

        {/* Right Editor Pane */}
        <form className="sm-editor-pane" onSubmit={handleSubmit}>
          <div className="sm-editor-tabs" role="tablist">
            <button
              type="button"
              role="tab"
              aria-selected={editorTab === 'general'}
              className={`sm-tab-btn${editorTab === 'general' ? ' active' : ''}`}
              onClick={() => setEditorTab('general')}
            >
              一般設定
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={editorTab === 'advanced'}
              className={`sm-tab-btn${editorTab === 'advanced' ? ' active' : ''}`}
              onClick={() => setEditorTab('advanced')}
            >
              進階／預設目錄
            </button>
            <span className="hint-text" style={{ marginLeft: 'auto', alignSelf: 'center' }}>
              {selectedId === 'new' ? '新增站台中' : selectedHost ? `編輯 ID #${selectedHost.id}` : ''}
            </span>
          </div>

          <div className="sm-editor-scroll">
            {error && <div className="alert-error">{error}</div>}
            {statusMsg && (
              <div className="import-summary">
                <CheckCircle2 size={15} style={{ color: 'var(--success)', flexShrink: 0 }} />
                <span>{statusMsg}</span>
              </div>
            )}

            {editorTab === 'general' ? (
              <>
                <div className="field-row">
                  <div className="field">
                    <label htmlFor="sm-name">站台名稱</label>
                    <input
                      id="sm-name"
                      type="text"
                      placeholder="例如：正式機 Web-01"
                      value={name}
                      onChange={(e) => setName(e.target.value)}
                      required
                    />
                  </div>
                  <div className="field">
                    <label htmlFor="sm-group">分組資料夾</label>
                    <div className="group-combo">
                      <input
                        id="sm-group"
                        type="text"
                        list={groupListId}
                        placeholder="輸入新分組或右側選取"
                        value={groupName}
                        onChange={(e) => setGroupName(e.target.value)}
                      />
                      <select
                        aria-label="選擇現有分組"
                        value={existingGroups.includes(groupName) ? groupName : ''}
                        onChange={(e) => {
                          if (e.target.value) setGroupName(e.target.value);
                        }}
                      >
                        <option value="">選擇現有分組...</option>
                        {existingGroups.map((g) => (
                          <option key={g} value={g}>
                            {g}
                          </option>
                        ))}
                      </select>
                    </div>
                    <datalist id={groupListId}>
                      {existingGroups.map((g) => (
                        <option key={g} value={g} />
                      ))}
                    </datalist>
                  </div>
                </div>

                <div className="field-row-host">
                  <div className="field">
                    <label htmlFor="sm-hostname">主機位址 (IP / Domain)</label>
                    <input
                      id="sm-hostname"
                      type="text"
                      placeholder="192.168.1.10 或 server.example.com"
                      value={hostname}
                      onChange={(e) => setHostname(e.target.value)}
                      required
                    />
                  </div>
                  <div className="field">
                    <label htmlFor="sm-port">Port</label>
                    <input
                      id="sm-port"
                      type="number"
                      min={1}
                      max={65535}
                      value={port}
                      onChange={(e) => setPort(e.target.value)}
                      required
                    />
                  </div>
                </div>

                <div className="field">
                  <label htmlFor="sm-username">SSH 使用者帳號</label>
                  <input
                    id="sm-username"
                    type="text"
                    placeholder="root / ubuntu / admin"
                    value={username}
                    onChange={(e) => setUsername(e.target.value)}
                    required
                  />
                </div>

                <div className="field">
                  <label>驗證方式</label>
                  <div className="segmented" role="group" aria-label="SSH 驗證方式">
                    <button
                      type="button"
                      className={authType === 'password' ? 'active' : ''}
                      onClick={() => setAuthType('password')}
                    >
                      <Lock size={13} style={{ verticalAlign: '-2px', marginRight: 5 }} />
                      密碼登入
                    </button>
                    <button
                      type="button"
                      className={authType === 'key' ? 'active' : ''}
                      onClick={() => setAuthType('key')}
                    >
                      <KeyRound size={13} style={{ verticalAlign: '-2px', marginRight: 5 }} />
                      SSH 私鑰
                    </button>
                  </div>
                </div>

                {authType === 'password' ? (
                  <div className="field">
                    <label htmlFor="sm-password">
                      SSH 密碼
                      {selectedHost?.has_password && '（已加密儲存，留空維持原密碼）'}
                    </label>
                    <input
                      id="sm-password"
                      type="password"
                      autoComplete="off"
                      placeholder={
                        selectedHost?.has_password
                          ? '••••••••（留空不變更）'
                          : '輸入 SSH 登入密碼'
                      }
                      value={password}
                      onChange={(e) => setPassword(e.target.value)}
                      disabled={clearPassword}
                    />
                    {selectedHost?.has_password && (
                      <label className="checkbox-inline">
                        <input
                          type="checkbox"
                          checked={clearPassword}
                          onChange={(e) => setClearPassword(e.target.checked)}
                        />
                        清除已儲存的密碼
                      </label>
                    )}
                  </div>
                ) : (
                  <>
                    <div className="field">
                      <label htmlFor="sm-key">
                        SSH 私鑰內容 (PEM / OpenSSH)
                        {selectedHost?.has_private_key && '（已加密儲存，留空維持原私鑰）'}
                      </label>
                      <textarea
                        id="sm-key"
                        rows={4}
                        placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                        value={privateKey}
                        onChange={(e) => setPrivateKey(e.target.value)}
                        disabled={clearPrivateKey}
                      />
                      {selectedHost?.has_private_key && (
                        <label className="checkbox-inline">
                          <input
                            type="checkbox"
                            checked={clearPrivateKey}
                            onChange={(e) => setClearPrivateKey(e.target.checked)}
                          />
                          清除已儲存的私鑰
                        </label>
                      )}
                    </div>
                    <div className="field">
                      <label htmlFor="sm-passphrase">私鑰密碼 Passphrase（選填）</label>
                      <input
                        id="sm-passphrase"
                        type="password"
                        autoComplete="off"
                        value={passphrase}
                        onChange={(e) => setPassphrase(e.target.value)}
                      />
                    </div>
                  </>
                )}

                <div className="field">
                  <label htmlFor="sm-notes">備註（選填）</label>
                  <input
                    id="sm-notes"
                    type="text"
                    placeholder="例如：正式站台、Ubuntu 24.04"
                    value={notes}
                    onChange={(e) => setNotes(e.target.value)}
                  />
                </div>
              </>
            ) : (
              <>
                <div className="field">
                  <label htmlFor="sm-jump-host">跳板機 / 跳轉伺服器（ProxyJump，選填）</label>
                  <select
                    id="sm-jump-host"
                    value={jumpHostId}
                    onChange={(e) => setJumpHostId(Number(e.target.value) || 0)}
                  >
                    <option value={0}>不使用跳板機（直連）</option>
                    {hosts
                      .filter((h) => h.id !== selectedHost?.id)
                      .map((h) => (
                        <option key={h.id} value={h.id}>
                          [{h.group_name}] {h.name} ({h.username}@{h.hostname}:{h.port})
                        </option>
                      ))}
                  </select>
                  <div className="hint-text">
                    設定後，連線此主機（含 SSH 終端機與 SFTP）將先登入所選跳板機再轉跳連入；若跳板機本身也設了跳板機，將自動串聯多層跳轉。
                  </div>
                </div>
                <div className="field">
                  <label htmlFor="sm-remote-dir">預設遠端目錄（開啟 SFTP 時自動跳轉）</label>
                  <input
                    id="sm-remote-dir"
                    type="text"
                    placeholder="/var/www/html"
                    value={remoteDir}
                    onChange={(e) => setRemoteDir(e.target.value)}
                  />
                </div>
                <div className="field">
                  <label htmlFor="sm-local-dir">預設本地目錄（搭配共用根目錄可自動進入子資料夾）</label>
                  <input
                    id="sm-local-dir"
                    type="text"
                    placeholder="C:\Users\tad\tn\UniServerZ\www\modules"
                    value={localDir}
                    onChange={(e) => setLocalDir(e.target.value)}
                  />
                </div>
                <div className="hint-text">
                  提示：所有密碼與私鑰皆於伺服器端以 AES-256-GCM 加密儲存，不會以明碼回傳至瀏覽器。
                </div>
              </>
            )}
          </div>

          {testResult && (
            <div
              className={testResult.ok ? 'sftp-banner sftp-banner-ok' : 'sftp-banner sftp-banner-error'}
              style={{ borderTop: '1px solid var(--border-subtle)', borderBottom: 'none' }}
            >
              {testResult.message}
            </div>
          )}

          <div className="dialog-footer" style={{ justifyContent: 'space-between' }}>
            <button
              type="button"
              className="btn"
              disabled={testing || saving}
              onClick={() => void handleTestSSH()}
            >
              <Plug size={15} />
              {testing ? '測試連線中...' : '測試 SSH 連線'}
            </button>

            <div style={{ display: 'flex', gap: 8 }}>
              <button type="button" className="btn" onClick={onClose}>
                關閉
              </button>
              <button type="submit" className="btn" disabled={saving}>
                <Save size={15} />
                {saving ? '儲存中...' : '儲存'}
              </button>
              <button
                type="button"
                className="btn btn-primary"
                disabled={saving}
                onClick={() => void handleSaveAndConnect()}
              >
                儲存並連線
              </button>
            </div>
          </div>
        </form>
      </div>

      <ConfirmDialog
        open={confirmDelete !== null}
        title="確定要刪除此站台？"
        message={
          confirmDelete
            ? `即將刪除「${confirmDelete.name}」(${confirmDelete.username}@${confirmDelete.hostname})，儲存的加密憑證也會一併移除。`
            : ''
        }
        onCancel={() => setConfirmDelete(null)}
        onConfirm={() => void handleConfirmDelete()}
      />

      <BackupHostsModal
        open={backupModal !== null}
        mode={backupModal ?? 'export'}
        hostCount={hosts.length}
        onClose={() => setBackupModal(null)}
        onImported={async (summary) => {
          await onHostsChanged();
          setStatusMsg(summary);
        }}
      />
    </dialog>
  );
}
