import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import {
  Check,
  CheckCircle2,
  Copy,
  FileSearch,
  History,
  Activity,
  KeyRound,
  Wrench,
  Pencil,
  Plus,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api';
import { MetricsPanel } from './MetricsPanel';
import { SSHKeyPanel } from './SSHKeyPanel';
import { RemediationPanel } from './RemediationPanel';
import type { APIAuditLogEntry, APIToken, LoginLogEntry, User } from '../types';

interface SecurityModalProps {
  open: boolean;
  user: User;
  onClose: () => void;
  onUserUpdated: (updated: Partial<User>) => void;
}

type SecurityTab = 'totp' | 'tokens' | 'sshkeys' | 'metrics' | 'remediation' | 'audit' | 'password' | 'logs';

const TOKEN_SCOPES: { scope: string; title: string }[] = [
  { scope: 'hosts:read', title: '讀取授權主機清單' },
  { scope: 'exec:readonly', title: '唯讀白名單診斷指令' },
  { scope: 'metrics:read', title: '讀取即時監測 metrics／告警（第二期）' },
  { scope: 'exec:remediate', title: '具名修復動作（apt 升級、reboot、服務重啟…；預設不勾選）' },
];

function formatLogTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString('zh-TW', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  });
}

export function SecurityModal({
  open,
  user,
  onClose,
  onUserUpdated,
}: SecurityModalProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const titleId = useId();

  const [tab, setTab] = useState<SecurityTab>('totp');
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
  const [busy, setBusy] = useState(false);

  // TOTP setup / disable state
  const [setupData, setSetupData] = useState<{ secret: string; qr_data_url: string } | null>(null);
  const [totpCode, setTotpCode] = useState('');
  const [disablePwd, setDisablePwd] = useState('');
  const [copiedSecret, setCopiedSecret] = useState(false);

  // Change password state
  const [curPwd, setCurPwd] = useState('');
  const [newPwd, setNewPwd] = useState('');
  const [confirmNewPwd, setConfirmNewPwd] = useState('');

  // Login logs state
  const [logs, setLogs] = useState<LoginLogEntry[]>([]);
  const [logsLoading, setLogsLoading] = useState(false);

  // API Tokens state (for Muse AI / automated inspection)
  const [tokens, setTokens] = useState<APIToken[]>([]);
  const [tokensLoading, setTokensLoading] = useState(false);
  const [newTokenName, setNewTokenName] = useState('');
  const [newTokenScopes, setNewTokenScopes] = useState<string[]>([
    'hosts:read',
    'exec:readonly',
    'metrics:read',
  ]);
  const [editingTokenId, setEditingTokenId] = useState<number | null>(null);
  const [editingScopes, setEditingScopes] = useState<string[]>([]);
  const [newTokenGroups, setNewTokenGroups] = useState('tn');
  const [newTokenExpireDays, setNewTokenExpireDays] = useState<number>(90);
  const [createdRawToken, setCreatedRawToken] = useState<string | null>(null);
  const [copiedToken, setCopiedToken] = useState(false);
  const [copiedPrompt, setCopiedPrompt] = useState(false);

  // API Audit logs state
  const [auditLogs, setAuditLogs] = useState<APIAuditLogEntry[]>([]);
  const [auditLoading, setAuditLoading] = useState(false);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (open) {
      setError('');
      setMessage('');
      setSetupData(null);
      setTotpCode('');
      setDisablePwd('');
      setCurPwd('');
      setNewPwd('');
      setConfirmNewPwd('');
      setNewTokenName('');
      setNewTokenScopes(['hosts:read', 'exec:readonly', 'metrics:read']);
      setEditingTokenId(null);
      setNewTokenGroups('tn');
      setNewTokenExpireDays(90);
      setCreatedRawToken(null);
      if (!dialog.open) {
        dialog.showModal();
      }
    } else if (dialog.open) {
      dialog.close();
    }
  }, [open]);

  useEffect(() => {
    if (open && tab === 'logs') {
      setLogsLoading(true);
      api
        .listLoginLogs()
        .then((res) => setLogs(res.logs))
        .catch(() => {})
        .finally(() => setLogsLoading(false));
    }
    if (open && tab === 'tokens') {
      setTokensLoading(true);
      api
        .listAPITokens()
        .then((res) => setTokens(res.tokens))
        .catch(() => {})
        .finally(() => setTokensLoading(false));
    }
    if (open && tab === 'audit') {
      setAuditLoading(true);
      api
        .listAPIAuditLogs(120)
        .then((res) => setAuditLogs(res.logs))
        .catch(() => {})
        .finally(() => setAuditLoading(false));
    }
  }, [open, tab]);

  const toggleTokenScope = (sc: string) => {
    setNewTokenScopes((prev) =>
      prev.includes(sc) ? prev.filter((x) => x !== sc) : [...prev, sc]
    );
  };

  const handleCreateToken = async (e: FormEvent) => {
    e.preventDefault();
    const name = newTokenName.trim();
    if (!name) return;
    if (newTokenScopes.length === 0) {
      setError('請至少勾選一項權限範圍');
      return;
    }
    setError('');
    setMessage('');
    setBusy(true);
    try {
      const allowedGroups = newTokenGroups
        .split(',')
        .map((g) => g.trim())
        .filter(Boolean);
      const res = await api.createAPIToken({
        name,
        scopes: newTokenScopes,
        allowed_groups: allowedGroups,
        expires_in_days: newTokenExpireDays,
      });
      setCreatedRawToken(res.raw_token);
      setTokens((prev) => [res.token, ...prev]);
      setNewTokenName('');
      setMessage('API 金鑰已建立！請立即複製保存，關閉後將無法再次檢視完整金鑰。');
    } catch (err) {
      setError(err instanceof Error ? err.message : '建立 API 金鑰失敗');
    } finally {
      setBusy(false);
    }
  };

  const handleSaveTokenScopes = async (id: number, name: string) => {
    if (editingScopes.length === 0) {
      setError('請至少保留一項權限範圍');
      return;
    }
    setError('');
    setMessage('');
    setBusy(true);
    try {
      const res = await api.updateAPITokenScopes(id, editingScopes);
      setTokens((prev) => prev.map((t) => (t.id === id ? res.token : t)));
      setEditingTokenId(null);
      setMessage(`已更新金鑰「${name}」的權限（金鑰本身不變，串接端不需更換）。`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '更新權限失敗');
    } finally {
      setBusy(false);
    }
  };

  const handleRotateToken = async (id: number, name: string) => {
    if (!window.confirm(`確定要輪替金鑰「${name}」？舊金鑰將立即失效並產生新金鑰。`)) {
      return;
    }
    setError('');
    setMessage('');
    setBusy(true);
    try {
      const res = await api.rotateAPIToken(id);
      setCreatedRawToken(res.raw_token);
      setTokens((prev) => prev.map((t) => (t.id === id ? res.token : t)));
      setMessage(`已輪替金鑰「${name}」，請立即複製新金鑰！`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '輪替金鑰失敗');
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteToken = async (id: number, name: string) => {
    if (!window.confirm(`確定要撤銷 API 金鑰「${name}」？使用此金鑰的自動化巡檢將立即失效。`)) {
      return;
    }
    setError('');
    setMessage('');
    try {
      await api.deleteAPIToken(id);
      setTokens((prev) => prev.filter((t) => t.id !== id));
      setMessage(`已撤銷 API 金鑰「${name}」`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '撤銷失敗');
    }
  };

  const buildMuseGuideText = (rawToken: string) => {
    const base = window.location.origin;
    const grp = newTokenGroups.trim() || 'tn';
    return `WebTerm Automation API v1（Muse AI 巡檢串接）
Base URL: ${base}
OpenAPI Spec: ${base}/api/v1/openapi.json
Header: Authorization: Bearer ${rawToken}

1. 驗證金鑰與授權範圍：
curl -s -H "Authorization: Bearer ${rawToken}" "${base}/api/v1/ping"

2. 取得授權主機清單（穩定 UUID、含 endpoint_key 去重、不含備註/憑證）：
curl -s -H "Authorization: Bearer ${rawToken}" "${base}/api/v1/hosts?group=${encodeURIComponent(grp)}"

3. 唯讀診斷執行（只接受 argv 陣列、受白名單與敏感路徑保護）：
curl -s -X POST -H "Authorization: Bearer ${rawToken}" -H "Content-Type: application/json" \\
  -d '{"argv":["df","-h"],"timeout_sec":30}' \\
  "${base}/api/v1/hosts/<HOST_UUID>/exec"

4. 即時監測（需 metrics:read；讀 WebTerm 快取、不打主機，配額與 exec 分開）：
curl -s -H "Authorization: Bearer ${rawToken}" "${base}/api/v1/metrics?group=${encodeURIComponent(grp)}"
curl -s -H "Authorization: Bearer ${rawToken}" "${base}/api/v1/hosts/<HOST_UUID>/metrics/history?range=24h"
curl -s -H "Authorization: Bearer ${rawToken}" "${base}/api/v1/alerts?since=<上次回應的 next_since>"
curl -s -H "Authorization: Bearer ${rawToken}" "${base}/api/v1/metrics/health"`;
  };

  const handleClose = (e: React.SyntheticEvent<HTMLDialogElement>) => {
    if (e.target !== dialogRef.current) return;
    if (dialogRef.current) {
      dialogRef.current.returnValue = '';
    }
    onClose();
  };

  const handleStartTOTPSetup = async () => {
    setError('');
    setMessage('');
    setBusy(true);
    try {
      const res = await api.totpSetup();
      setSetupData({ secret: res.secret, qr_data_url: res.qr_data_url });
      setTotpCode('');
    } catch (err) {
      setError(err instanceof Error ? err.message : '無法產生 2FA 金鑰');
    } finally {
      setBusy(false);
    }
  };

  const handleEnableTOTP = async (e: FormEvent) => {
    e.preventDefault();
    if (!setupData) return;
    setError('');
    setMessage('');
    setBusy(true);
    try {
      const res = await api.totpEnable(setupData.secret, totpCode);
      setSetupData(null);
      setTotpCode('');
      setMessage(res.message);
      onUserUpdated({ totp_enabled: true });
    } catch (err) {
      setError(err instanceof Error ? err.message : '啟用失敗');
    } finally {
      setBusy(false);
    }
  };

  const handleDisableTOTP = async (e: FormEvent) => {
    e.preventDefault();
    setError('');
    setMessage('');
    setBusy(true);
    try {
      const res = await api.totpDisable(disablePwd, totpCode);
      setDisablePwd('');
      setTotpCode('');
      setMessage(res.message);
      onUserUpdated({ totp_enabled: false });
    } catch (err) {
      setError(err instanceof Error ? err.message : '停用失敗');
    } finally {
      setBusy(false);
    }
  };

  const handleChangePassword = async (e: FormEvent) => {
    e.preventDefault();
    setError('');
    setMessage('');
    if (newPwd !== confirmNewPwd) {
      setError('兩次輸入的新密碼不一致');
      return;
    }
    setBusy(true);
    try {
      const res = await api.changePassword(curPwd, newPwd);
      setCurPwd('');
      setNewPwd('');
      setConfirmNewPwd('');
      setMessage(res.message);
    } catch (err) {
      setError(err instanceof Error ? err.message : '修改密碼失敗');
    } finally {
      setBusy(false);
    }
  };

  return (
    <dialog
      ref={dialogRef}
      className="wt-dialog"
      style={{ width: 'min(720px, calc(100vw - 24px))' }}
      aria-labelledby={titleId}
      onClose={handleClose}
    >
      <div className="dialog-header">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <ShieldCheck size={18} style={{ color: user.totp_enabled ? 'var(--success)' : 'var(--accent)' }} />
          <h1 id={titleId}>帳號與安全設定</h1>
        </div>
        <button type="button" className="btn-icon" aria-label="關閉視窗" onClick={onClose}>
          <X size={18} />
        </button>
      </div>

      <div className="sm-editor-tabs" role="tablist">
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'totp'}
          className={`sm-tab-btn${tab === 'totp' ? ' active' : ''}`}
          onClick={() => {
            setTab('totp');
            setError('');
            setMessage('');
          }}
        >
          兩步驟驗證 (2FA)
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'tokens'}
          className={`sm-tab-btn${tab === 'tokens' ? ' active' : ''}`}
          onClick={() => {
            setTab('tokens');
            setError('');
            setMessage('');
          }}
        >
          <KeyRound size={13} style={{ verticalAlign: '-2px', marginRight: 4 }} />
          API 金鑰
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'metrics'}
          className={`sm-tab-btn${tab === 'metrics' ? ' active' : ''}`}
          onClick={() => {
            setTab('metrics');
            setError('');
            setMessage('');
          }}
        >
          <Activity size={13} style={{ verticalAlign: '-2px', marginRight: 4 }} />
          即時監測
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'sshkeys'}
          className={`sm-tab-btn${tab === 'sshkeys' ? ' active' : ''}`}
          onClick={() => {
            setTab('sshkeys');
            setError('');
            setMessage('');
          }}
        >
          <KeyRound size={13} style={{ verticalAlign: '-2px', marginRight: 4 }} />
          SSH 金鑰
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'remediation'}
          className={`sm-tab-btn${tab === 'remediation' ? ' active' : ''}`}
          onClick={() => {
            setTab('remediation');
            setError('');
            setMessage('');
          }}
        >
          <Wrench size={13} style={{ verticalAlign: '-2px', marginRight: 4 }} />
          修復動作
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'audit'}
          className={`sm-tab-btn${tab === 'audit' ? ' active' : ''}`}
          onClick={() => {
            setTab('audit');
            setError('');
            setMessage('');
          }}
        >
          <FileSearch size={13} style={{ verticalAlign: '-2px', marginRight: 4 }} />
          API 稽核
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'password'}
          className={`sm-tab-btn${tab === 'password' ? ' active' : ''}`}
          onClick={() => {
            setTab('password');
            setError('');
            setMessage('');
          }}
        >
          修改密碼
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'logs'}
          className={`sm-tab-btn${tab === 'logs' ? ' active' : ''}`}
          onClick={() => {
            setTab('logs');
            setError('');
            setMessage('');
          }}
        >
          <History size={13} style={{ verticalAlign: '-2px', marginRight: 4 }} />
          登入紀錄
        </button>
      </div>

      <div className="dialog-body">
        {error && <div className="alert-error">{error}</div>}
        {message && (
          <div className="import-summary">
            <CheckCircle2 size={16} style={{ color: 'var(--success)', flexShrink: 0 }} />
            <span>{message}</span>
          </div>
        )}

        {tab === 'totp' && (
          <>
            {user.totp_enabled ? (
              <>
                <div className="import-summary">
                  <ShieldCheck size={18} style={{ color: 'var(--success)', flexShrink: 0 }} />
                  <span>
                    您的帳號 <strong>{user.username}</strong> 目前已啟用兩步驟驗證（Authenticator 動態碼保護中）。
                  </span>
                </div>

                <form onSubmit={handleDisableTOTP} style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
                  <div className="hint-text">如需停用兩步驟驗證，請輸入目前密碼與 Authenticator 上的 6 位數驗證碼：</div>
                  <div className="field">
                    <label htmlFor="sec-dis-pwd">目前密碼</label>
                    <input
                      id="sec-dis-pwd"
                      type="password"
                      autoComplete="current-password"
                      required
                      value={disablePwd}
                      onChange={(e) => setDisablePwd(e.target.value)}
                    />
                  </div>
                  <div className="field">
                    <label htmlFor="sec-dis-code">6 位數驗證碼</label>
                    <input
                      id="sec-dis-code"
                      type="text"
                      inputMode="numeric"
                      maxLength={7}
                      placeholder="123456"
                      required
                      value={totpCode}
                      onChange={(e) => setTotpCode(e.target.value)}
                    />
                  </div>
                  <div>
                    <button type="submit" className="btn btn-danger" disabled={busy}>
                      {busy ? '處理中...' : '停用兩步驟驗證'}
                    </button>
                  </div>
                </form>
              </>
            ) : !setupData ? (
              <>
                <div className="import-tip" style={{ display: 'flex', gap: 10, alignItems: 'flex-start' }}>
                  <ShieldAlert size={18} style={{ color: 'var(--warning)', flexShrink: 0, marginTop: 2 }} />
                  <div>
                    <div>尚未啟用兩步驟驗證（2FA）。</div>
                    <div className="hint-text" style={{ marginTop: 4 }}>
                      啟用後登入除了密碼外，還需要手機 Google Authenticator / Microsoft Authenticator / Authy 的 6 位數動態碼，大幅強化公網存取安全。
                    </div>
                  </div>
                </div>
                <div>
                  <button
                    type="button"
                    className="btn btn-primary"
                    disabled={busy}
                    onClick={() => void handleStartTOTPSetup()}
                  >
                    <KeyRound size={15} />
                    {busy ? '產生中...' : '開始設定 2FA（產生 QR Code）'}
                  </button>
                </div>
              </>
            ) : (
              <form onSubmit={handleEnableTOTP} style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
                <div className="hint-text">
                  步驟 1：使用手機 Authenticator App 掃描下方 QR Code（或手動輸入金鑰）：
                </div>
                <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 10 }}>
                  <img
                    src={setupData.qr_data_url}
                    alt="WebTerm 2FA QR Code"
                    width={190}
                    height={190}
                    style={{ borderRadius: 10, background: '#fff', padding: 8 }}
                  />
                  <div className="default-dir-row" style={{ maxWidth: '100%' }}>
                    <code style={{ letterSpacing: '0.08em' }}>{setupData.secret}</code>
                    <button
                      type="button"
                      className="btn btn-sm"
                      onClick={() => {
                        void navigator.clipboard?.writeText(setupData.secret);
                        setCopiedSecret(true);
                        setTimeout(() => setCopiedSecret(false), 1800);
                      }}
                    >
                      {copiedSecret ? <Check size={13} /> : <Copy size={13} />}
                      {copiedSecret ? '已複製' : '複製金鑰'}
                    </button>
                  </div>
                </div>

                <div className="field">
                  <label htmlFor="sec-enable-code">步驟 2：輸入 App 顯示的 6 位數驗證碼以確認啟用</label>
                  <input
                    id="sec-enable-code"
                    type="text"
                    inputMode="numeric"
                    maxLength={7}
                    placeholder="123456"
                    required
                    autoFocus
                    value={totpCode}
                    onChange={(e) => setTotpCode(e.target.value)}
                  />
                </div>

                <div style={{ display: 'flex', gap: 8 }}>
                  <button type="submit" className="btn btn-primary" disabled={busy}>
                    {busy ? '驗證中...' : '驗證並啟用 2FA'}
                  </button>
                  <button
                    type="button"
                    className="btn"
                    onClick={() => {
                      setSetupData(null);
                      setTotpCode('');
                    }}
                  >
                    取消
                  </button>
                </div>
              </form>
            )}
          </>
        )}

        {tab === 'password' && (
          <form onSubmit={handleChangePassword} style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <div className="field">
              <label htmlFor="sec-cur-pwd">目前密碼</label>
              <input
                id="sec-cur-pwd"
                type="password"
                autoComplete="current-password"
                required
                value={curPwd}
                onChange={(e) => setCurPwd(e.target.value)}
              />
            </div>
            <div className="field">
              <label htmlFor="sec-new-pwd">新密碼（至少 8 個字元）</label>
              <input
                id="sec-new-pwd"
                type="password"
                autoComplete="new-password"
                minLength={8}
                required
                value={newPwd}
                onChange={(e) => setNewPwd(e.target.value)}
              />
            </div>
            <div className="field">
              <label htmlFor="sec-confirm-pwd">確認新密碼</label>
              <input
                id="sec-confirm-pwd"
                type="password"
                autoComplete="new-password"
                minLength={8}
                required
                value={confirmNewPwd}
                onChange={(e) => setConfirmNewPwd(e.target.value)}
              />
            </div>
            <div>
              <button type="submit" className="btn btn-primary" disabled={busy}>
                {busy ? '儲存中...' : '更新密碼'}
              </button>
            </div>
          </form>
        )}

        {tab === 'tokens' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <div className="import-tip">
              供 <strong>Muse AI</strong> 呼叫 <code>/api/v1/ping</code>、<code>/api/v1/hosts</code>、唯讀白名單 <code>/api/v1/hosts/{'{id}'}/exec</code> 與即時監測 <code>/api/v1/metrics</code>（需 <code>metrics:read</code>，既有金鑰可按 ✏️ 加授）。伺服器端強制封鎖刪除類操作、敏感路徑與備註憑證外洩；OpenAPI 規格：<code>/api/v1/openapi.json</code>。
            </div>

            <form
              onSubmit={handleCreateToken}
              style={{ display: 'flex', flexDirection: 'column', gap: 10, padding: 12, borderRadius: 8, border: '1px solid var(--border-subtle)', background: 'var(--bg-elevated)' }}
            >
              <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
                <div className="field" style={{ flex: '1 1 180px', margin: 0 }}>
                  <label htmlFor="api-token-name">金鑰名稱</label>
                  <input
                    id="api-token-name"
                    type="text"
                    required
                    placeholder="例如：Muse AI 台南 tn 巡檢"
                    value={newTokenName}
                    onChange={(e) => setNewTokenName(e.target.value)}
                  />
                </div>
                <div className="field" style={{ flex: '1 1 140px', margin: 0 }}>
                  <label htmlFor="api-token-groups">授權分組（逗號分隔，空白=全部）</label>
                  <input
                    id="api-token-groups"
                    type="text"
                    placeholder="例如：tn"
                    value={newTokenGroups}
                    onChange={(e) => setNewTokenGroups(e.target.value)}
                  />
                </div>
                <div className="field" style={{ flex: '0 0 120px', margin: 0 }}>
                  <label htmlFor="api-token-expire">有效期限</label>
                  <select
                    id="api-token-expire"
                    value={newTokenExpireDays}
                    onChange={(e) => setNewTokenExpireDays(Number(e.target.value))}
                  >
                    <option value={30}>30 天</option>
                    <option value={90}>90 天</option>
                    <option value={180}>180 天</option>
                    <option value={365}>365 天</option>
                    <option value={0}>永不過期</option>
                  </select>
                </div>
              </div>

              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: 8 }}>
                <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap', fontSize: 12 }}>
                  {TOKEN_SCOPES.map(({ scope, title }) => (
                    <label key={scope} style={{ display: 'inline-flex', alignItems: 'center', gap: 5, cursor: 'pointer' }} title={title}>
                      <input
                        type="checkbox"
                        checked={newTokenScopes.includes(scope)}
                        onChange={() => toggleTokenScope(scope)}
                      />
                      <code>{scope}</code>
                    </label>
                  ))}
                </div>
                <button type="submit" className="btn btn-primary btn-sm" disabled={busy || !newTokenName.trim()}>
                  <Plus size={14} />
                  產生金鑰
                </button>
              </div>
            </form>

            {createdRawToken && (
              <div
                style={{
                  padding: 12,
                  borderRadius: 8,
                  border: '1px solid var(--accent)',
                  background: 'var(--bg-elevated)',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 8,
                }}
              >
                <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--accent)' }}>
                  新建立／輪替的 API 金鑰（僅顯示這一次，請妥善保存）：
                </div>
                <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
                  <input
                    type="text"
                    readOnly
                    className="mono"
                    value={createdRawToken}
                    style={{ flex: 1, fontSize: 12 }}
                    onFocus={(e) => e.currentTarget.select()}
                  />
                  <button
                    type="button"
                    className="btn btn-sm"
                    onClick={() => {
                      void navigator.clipboard?.writeText(createdRawToken);
                      setCopiedToken(true);
                      setTimeout(() => setCopiedToken(false), 1800);
                    }}
                  >
                    {copiedToken ? <Check size={13} /> : <Copy size={13} />}
                    {copiedToken ? '已複製' : '複製金鑰'}
                  </button>
                </div>
                <div>
                  <button
                    type="button"
                    className="btn btn-sm"
                    onClick={() => {
                      void navigator.clipboard?.writeText(buildMuseGuideText(createdRawToken));
                      setCopiedPrompt(true);
                      setTimeout(() => setCopiedPrompt(false), 2000);
                    }}
                  >
                    {copiedPrompt ? <Check size={13} /> : <Copy size={13} />}
                    {copiedPrompt ? '已複製 Muse AI v1 串接說明！' : '一鍵複製 Muse AI (v1 API) 串接說明'}
                  </button>
                </div>
              </div>
            )}

            <div className="import-table-wrap" style={{ maxHeight: 240 }}>
              <table className="import-table">
                <thead>
                  <tr>
                    <th>名稱 / 前綴</th>
                    <th>權限與範圍</th>
                    <th>到期日</th>
                    <th>最後使用</th>
                    <th style={{ width: 112 }}>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {tokensLoading ? (
                    <tr>
                      <td colSpan={5} style={{ textAlign: 'center', padding: 18 }}>
                        載入中...
                      </td>
                    </tr>
                  ) : tokens.length === 0 ? (
                    <tr>
                      <td colSpan={5} style={{ textAlign: 'center', padding: 18 }} className="hint-text">
                        尚未建立任何 API 金鑰
                      </td>
                    </tr>
                  ) : (
                    tokens.map((t) => (
                      <tr key={t.id}>
                        <td>
                          <div>{t.name}</div>
                          <div className="mono hint-text">{t.token_prefix}</div>
                        </td>
                        <td>
                          {editingTokenId === t.id ? (
                            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8, fontSize: 11, alignItems: 'center' }}>
                              {TOKEN_SCOPES.map(({ scope, title }) => (
                                <label key={scope} style={{ display: 'inline-flex', alignItems: 'center', gap: 3, cursor: 'pointer' }} title={title}>
                                  <input
                                    type="checkbox"
                                    checked={editingScopes.includes(scope)}
                                    onChange={() =>
                                      setEditingScopes((prev) =>
                                        prev.includes(scope) ? prev.filter((x) => x !== scope) : [...prev, scope]
                                      )
                                    }
                                  />
                                  <code>{scope}</code>
                                </label>
                              ))}
                              <button type="button" className="btn btn-primary btn-sm" disabled={busy} onClick={() => void handleSaveTokenScopes(t.id, t.name)}>
                                儲存
                              </button>
                              <button type="button" className="btn btn-sm" onClick={() => setEditingTokenId(null)}>
                                取消
                              </button>
                            </div>
                          ) : (
                            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4 }}>
                              {(t.scopes || []).map((sc) => (
                                <span key={sc} className="badge-new mono" style={{ fontSize: 11 }}>
                                  {sc}
                                </span>
                              ))}
                            </div>
                          )}
                          <div className="hint-text" style={{ marginTop: 2 }}>
                            範圍：{t.allowed_groups && t.allowed_groups.length > 0 ? t.allowed_groups.join(', ') : '全部主機'}
                          </div>
                        </td>
                        <td className="mono" style={{ fontSize: 12 }}>
                          {t.expires_at ? formatLogTime(t.expires_at) : '永不過期'}
                        </td>
                        <td className="mono" style={{ fontSize: 12 }} title={t.last_used_ip || ''}>
                          {t.last_used_at
                            ? `${formatLogTime(t.last_used_at)}${t.last_used_ip ? ` (${t.last_used_ip})` : ''}`
                            : '尚未使用'}
                        </td>
                        <td>
                          <div style={{ display: 'flex', gap: 4 }}>
                            <button
                              type="button"
                              className="btn-icon"
                              title="編輯權限（不更換金鑰，例如加授 metrics:read）"
                              aria-label={`編輯 ${t.name} 權限`}
                              disabled={busy}
                              onClick={() => {
                                setEditingTokenId(t.id);
                                setEditingScopes(t.scopes || []);
                              }}
                            >
                              <Pencil size={14} />
                            </button>
                            <button
                              type="button"
                              className="btn-icon"
                              title="輪替金鑰（立即作廢舊金鑰並產生新金鑰）"
                              aria-label={`輪替 ${t.name}`}
                              disabled={busy}
                              onClick={() => void handleRotateToken(t.id, t.name)}
                            >
                              <RefreshCw size={14} />
                            </button>
                            <button
                              type="button"
                              className="btn-icon"
                              title="撤銷此 API 金鑰"
                              aria-label={`撤銷 ${t.name}`}
                              style={{ color: 'var(--danger)' }}
                              onClick={() => void handleDeleteToken(t.id, t.name)}
                            >
                              <Trash2 size={14} />
                            </button>
                          </div>
                        </td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          </div>
        )}

        {tab === 'metrics' && <MetricsPanel />}

        {tab === 'sshkeys' && <SSHKeyPanel />}
        {tab === 'remediation' && <RemediationPanel />}

        {tab === 'audit' && (
          <div className="import-table-wrap" style={{ maxHeight: 360 }}>
            <table className="import-table">
              <thead>
                <tr>
                  <th>時間</th>
                  <th>金鑰 / IP</th>
                  <th>主機 / 動作</th>
                  <th>結果</th>
                </tr>
              </thead>
              <tbody>
                {auditLoading ? (
                  <tr>
                    <td colSpan={4} style={{ textAlign: 'center', padding: 20 }}>
                      載入中...
                    </td>
                  </tr>
                ) : auditLogs.length === 0 ? (
                  <tr>
                    <td colSpan={4} style={{ textAlign: 'center', padding: 20 }} className="hint-text">
                      尚無 API 稽核紀錄
                    </td>
                  </tr>
                ) : (
                  auditLogs.map((a) => (
                    <tr key={a.id}>
                      <td className="mono" style={{ fontSize: 11, whiteSpace: 'nowrap' }}>
                        {formatLogTime(a.created_at)}
                      </td>
                      <td>
                        <div style={{ fontSize: 12 }}>{a.token_name || `#${a.token_id}`}</div>
                        <div className="mono hint-text">{a.ip || '—'}</div>
                      </td>
                      <td>
                        <div style={{ fontSize: 12 }}>
                          {a.host_name ? <strong>{a.host_name}</strong> : <span className="mono">{a.endpoint}</span>}
                        </div>
                        <div className="mono hint-text" style={{ maxWidth: 260, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }} title={a.action_summary}>
                          {a.action_summary || `${a.method} ${a.endpoint}`}
                        </div>
                      </td>
                      <td>
                        <span className={a.decision === 'allowed' && !a.error_code ? 'badge-new' : 'badge-dup'}>
                          {a.error_code
                            ? a.error_code
                            : a.exit_code !== null
                              ? `exit=${a.exit_code}`
                              : 'ok'}
                        </span>
                        {a.duration_ms > 0 && (
                          <div className="mono hint-text">{a.duration_ms}ms</div>
                        )}
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        )}

        {tab === 'logs' && (
          <div className="import-table-wrap" style={{ maxHeight: 320 }}>
            <table className="import-table">
              <thead>
                <tr>
                  <th>時間</th>
                  <th>來源 IP</th>
                  <th>帳號</th>
                  <th>結果</th>
                </tr>
              </thead>
              <tbody>
                {logsLoading ? (
                  <tr>
                    <td colSpan={4} style={{ textAlign: 'center', padding: 20 }}>
                      載入中...
                    </td>
                  </tr>
                ) : logs.length === 0 ? (
                  <tr>
                    <td colSpan={4} style={{ textAlign: 'center', padding: 20 }} className="hint-text">
                      尚無登入紀錄
                    </td>
                  </tr>
                ) : (
                  logs.map((l) => (
                    <tr key={l.id} title={l.user_agent}>
                      <td className="mono">{formatLogTime(l.created_at)}</td>
                      <td className="mono">{l.ip || '—'}</td>
                      <td>{l.username || '—'}</td>
                      <td>
                        <span className={l.success ? 'badge-new' : 'badge-dup'}>
                          {l.reason || (l.success ? '成功' : '失敗')}
                        </span>
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <div className="dialog-footer">
        <button type="button" className="btn" onClick={onClose}>
          關閉
        </button>
      </div>
    </dialog>
  );
}
