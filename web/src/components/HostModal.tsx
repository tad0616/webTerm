import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { X, KeyRound, Lock } from 'lucide-react';
import type { AuthType, Host, HostFormPayload, QuickConnectParams } from '../types';

export type HostModalMode = 'create' | 'edit' | 'quick';

interface HostModalProps {
  open: boolean;
  mode: HostModalMode;
  host: Host | null;
  allHosts: Host[];
  existingGroups: string[];
  onClose: () => void;
  onSaveHost: (payload: HostFormPayload, editId?: number) => Promise<void>;
  onQuickConnect: (params: QuickConnectParams) => void;
}

export function HostModal({
  open,
  mode,
  host,
  allHosts,
  existingGroups,
  onClose,
  onSaveHost,
  onQuickConnect,
}: HostModalProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const groupListId = useId();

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
  const [tagsText, setTagsText] = useState('');
  const [role, setRole] = useState('');
  const [cluster, setCluster] = useState('');
  const [internalIP, setInternalIP] = useState('');
  const [sharedStorage, setSharedStorage] = useState('');
  const [dependsText, setDependsText] = useState('');
  const [error, setError] = useState('');
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;

    if (open) {
      setError('');
      setSubmitting(false);
      setPassword('');
      setPrivateKey('');
      setPassphrase('');
      setClearPassword(false);
      setClearPrivateKey(false);

      if (mode === 'edit' && host) {
        setName(host.name);
        setGroupName(host.group_name || '預設分組');
        setHostname(host.hostname);
        setPort(String(host.port || 22));
        setUsername(host.username);
        setAuthType(host.auth_type || 'password');
        setLocalDir(host.local_dir || '');
        setRemoteDir(host.remote_dir || '');
        setJumpHostId(host.jump_host_id || 0);
        setNotes(host.notes || '');
        setTagsText((host.tags || []).join(', '));
        setRole(host.metadata?.role || '');
        setCluster(host.metadata?.cluster || '');
        setInternalIP(host.metadata?.internal_ip || '');
        setSharedStorage(host.metadata?.shared_storage_id || '');
        setDependsText((host.metadata?.depends_on || []).join(', '));
      } else {
        setName('');
        setGroupName(existingGroups[0] || '預設分組');
        setHostname('');
        setPort('22');
        setUsername('root');
        setAuthType('password');
        setLocalDir('');
        setRemoteDir('');
        setJumpHostId(0);
        setNotes('');
        setTagsText('');
        setRole('');
        setCluster('');
        setInternalIP('');
        setSharedStorage('');
        setDependsText('');
      }

      if (!dialog.open) {
        dialog.showModal();
      }
    } else if (dialog.open) {
      dialog.close();
    }
  }, [open, mode, host, existingGroups]);

  const handleDialogClose = () => {
    if (dialogRef.current) {
      dialogRef.current.returnValue = '';
    }
    onClose();
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError('');
    const parsedPort = Number.parseInt(port, 10) || 22;

    if (mode === 'quick') {
      if (!hostname.trim() || !username.trim()) {
        setError('請輸入主機位址與使用者名稱');
        return;
      }
      if (authType === 'password' && !password) {
        setError('請輸入登入密碼');
        return;
      }
      if (authType === 'key' && !privateKey.trim()) {
        setError('請貼上 SSH 私鑰');
        return;
      }
      onQuickConnect({
        title: `${username.trim()}@${hostname.trim()}`,
        hostname: hostname.trim(),
        port: parsedPort,
        username: username.trim(),
        auth_type: authType,
        password,
        private_key: privateKey,
        passphrase,
      });
      onClose();
      return;
    }

    setSubmitting(true);
    try {
      await onSaveHost(
        {
          name: name.trim() || `${username.trim()}@${hostname.trim()}`,
          group_name: groupName.trim() || '預設分組',
          hostname: hostname.trim(),
          port: parsedPort,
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
          tags: splitList(tagsText),
          metadata: {
            role: role.trim(),
            cluster: cluster.trim(),
            internal_ip: internalIP.trim(),
            shared_storage_id: sharedStorage.trim(),
            depends_on: splitList(dependsText),
          },
        },
        mode === 'edit' && host ? host.id : undefined
      );
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : '儲存失敗');
    } finally {
      setSubmitting(false);
    }
  };

  const titleText =
    mode === 'edit'
      ? '編輯 SSH 主機'
      : mode === 'quick'
        ? '快速 SSH 連線（不儲存）'
        : '新增 SSH 主機';

  return (
    <dialog
      ref={dialogRef}
      className="wt-dialog"
      aria-labelledby={titleId}
      onClose={handleDialogClose}
    >
      <div className="dialog-header">
        <h1 id={titleId}>{titleText}</h1>
        <button
          type="button"
          className="btn-icon"
          aria-label="關閉視窗"
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </div>

      <form onSubmit={handleSubmit}>
        <div className="dialog-body">
          {error && <div className="alert-error">{error}</div>}

          {mode !== 'quick' && (
            <div className="field-row">
              <div className="field">
                <label htmlFor="host-name">顯示名稱</label>
                <input
                  id="host-name"
                  type="text"
                  placeholder="例如：正式機 Web-01"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  required
                  autoFocus
                />
              </div>
              <div className="field">
                <label htmlFor="host-group">分組資料夾</label>
                <div className="group-combo">
                  <input
                    id="host-group"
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
                    <option value="">選擇現有...</option>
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
          )}

          <div className="field-row-host">
            <div className="field">
              <label htmlFor="host-addr">主機位址 (IP / Domain)</label>
              <input
                id="host-addr"
                type="text"
                placeholder="192.168.1.10 或 server.example.com"
                value={hostname}
                onChange={(e) => setHostname(e.target.value)}
                required
                autoFocus={mode === 'quick'}
              />
            </div>
            <div className="field">
              <label htmlFor="host-port">Port</label>
              <input
                id="host-port"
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
            <label htmlFor="host-user">SSH 使用者帳號</label>
            <input
              id="host-user"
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
              <label htmlFor="host-password">
                SSH 密碼
                {mode === 'edit' && host?.has_password && '（已加密儲存，留空維持原密碼）'}
              </label>
              <input
                id="host-password"
                type="password"
                autoComplete="off"
                placeholder={
                  mode === 'edit' && host?.has_password
                    ? '••••••••（留空不變更）'
                    : '輸入 SSH 登入密碼'
                }
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                disabled={clearPassword}
              />
              {mode === 'edit' && host?.has_password && (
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
                <label htmlFor="host-key">
                  SSH 私鑰內容 (PEM / OpenSSH)
                  {mode === 'edit' && host?.has_private_key && '（已加密儲存，留空維持原私鑰）'}
                </label>
                <textarea
                  id="host-key"
                  rows={5}
                  placeholder="-----BEGIN OPENSSH PRIVATE KEY-----&#10;..."
                  value={privateKey}
                  onChange={(e) => setPrivateKey(e.target.value)}
                  disabled={clearPrivateKey}
                />
                {mode === 'edit' && host?.has_private_key && (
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
                <label htmlFor="host-passphrase">
                  私鑰密碼 Passphrase（選填）
                  {mode === 'edit' && host?.has_passphrase && '（已儲存，留空不變更）'}
                </label>
                <input
                  id="host-passphrase"
                  type="password"
                  autoComplete="off"
                  placeholder="若私鑰未加密可留空"
                  value={passphrase}
                  onChange={(e) => setPassphrase(e.target.value)}
                />
              </div>
            </>
          )}

          {mode !== 'quick' && (
            <>
              <div className="field">
                <label htmlFor="host-jump">跳板機 / 跳轉伺服器（ProxyJump，選填）</label>
                <select
                  id="host-jump"
                  value={jumpHostId}
                  onChange={(e) => setJumpHostId(Number(e.target.value) || 0)}
                >
                  <option value={0}>不使用跳板機（直連）</option>
                  {allHosts
                    .filter((h) => h.id !== host?.id)
                    .map((h) => (
                      <option key={h.id} value={h.id}>
                        [{h.group_name}] {h.name} ({h.username}@{h.hostname}:{h.port})
                      </option>
                    ))}
                </select>
              </div>
              <div className="field-row">
                <div className="field">
                  <label htmlFor="host-remote-dir">預設遠端目錄（SFTP，選填）</label>
                  <input
                    id="host-remote-dir"
                    type="text"
                    placeholder="/var/www/html"
                    value={remoteDir}
                    onChange={(e) => setRemoteDir(e.target.value)}
                  />
                </div>
                <div className="field">
                  <label htmlFor="host-local-dir">預設本地目錄（提示，選填）</label>
                  <input
                    id="host-local-dir"
                    type="text"
                    placeholder="C:\Users\...\project"
                    value={localDir}
                    onChange={(e) => setLocalDir(e.target.value)}
                  />
                </div>
              </div>
              <div className="field">
                <label htmlFor="host-notes">備註（選填）</label>
                <input
                  id="host-notes"
                  type="text"
                  placeholder="例如：公司內網 Ubuntu 24.04"
                  value={notes}
                  onChange={(e) => setNotes(e.target.value)}
                />
              </div>
              <details className="host-meta-details">
                <summary style={{ cursor: 'pointer', fontSize: 13 }}>
                  自動化中繼資料（選填：標籤、角色、叢集、共享儲存）
                </summary>
                <div className="hint-text" style={{ margin: '6px 0' }}>
                  這些欄位會透過 Automation API（<code>/api/v1/hosts</code>）提供給 Muse 判斷叢集與相依關係；備註不會。請勿填入密碼等機密。
                </div>
                <div className="field-row">
                  <div className="field">
                    <label htmlFor="host-tags">標籤（逗號分隔）</label>
                    <input id="host-tags" type="text" placeholder="例如：schoolweb, nfs" value={tagsText} onChange={(e) => setTagsText(e.target.value)} />
                  </div>
                  <div className="field">
                    <label htmlFor="host-role">角色</label>
                    <input id="host-role" type="text" list="host-role-options" placeholder="db / web / panel / backup" value={role} onChange={(e) => setRole(e.target.value)} />
                    <datalist id="host-role-options">
                      <option value="db" />
                      <option value="web" />
                      <option value="panel" />
                      <option value="backup" />
                      <option value="proxy" />
                    </datalist>
                  </div>
                </div>
                <div className="field-row">
                  <div className="field">
                    <label htmlFor="host-cluster">叢集</label>
                    <input id="host-cluster" type="text" placeholder="例如：schoolweb" value={cluster} onChange={(e) => setCluster(e.target.value)} />
                  </div>
                  <div className="field">
                    <label htmlFor="host-internal-ip">內網 IP</label>
                    <input id="host-internal-ip" type="text" placeholder="例如：10.0.0.84" value={internalIP} onChange={(e) => setInternalIP(e.target.value)} />
                  </div>
                </div>
                <div className="field-row">
                  <div className="field">
                    <label htmlFor="host-shared-storage">共享儲存 ID</label>
                    <input id="host-shared-storage" type="text" placeholder="共用同一 NFS 的主機填相同值，例如 nfs-schoolweb" value={sharedStorage} onChange={(e) => setSharedStorage(e.target.value)} />
                  </div>
                  <div className="field">
                    <label htmlFor="host-depends">相依主機（逗號分隔）</label>
                    <input id="host-depends" type="text" placeholder="例如：schooldb1, schooldb2" value={dependsText} onChange={(e) => setDependsText(e.target.value)} />
                  </div>
                </div>
              </details>
            </>
          )}

          {mode !== 'quick' && (
            <div className="hint-text">
              密碼與私鑰會以 AES-256-GCM 加密儲存於伺服器資料庫，不會明碼回傳至瀏覽器。
            </div>
          )}
        </div>

        <div className="dialog-footer">
          <button type="button" className="btn" onClick={onClose}>
            取消
          </button>
          <button type="submit" className="btn btn-primary" disabled={submitting}>
            {submitting
              ? '儲存中...'
              : mode === 'quick'
                ? '立即連線'
                : mode === 'edit'
                  ? '儲存變更'
                  : '新增主機'}
          </button>
        </div>
      </form>
    </dialog>
  );
}

function splitList(text: string): string[] {
  return text
    .split(/[,，\n]/)
    .map((s) => s.trim())
    .filter(Boolean);
}
