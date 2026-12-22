import { useCallback, useEffect, useRef, useState } from 'react';
import { Check, Copy, KeyRound, Plus, RefreshCw } from 'lucide-react';
import { api } from '../api';
import type { HostAuthEvent, KeyMode, ManagedSSHKey, SSHKeyHostRow } from '../types';

// WebTerm 登入金鑰（待修改清單第 2 項）：WebTerm 專用 Ed25519 金鑰，私鑰只加密存在 WebTerm、不能匯出。
// 每台主機可選「密碼／金鑰優先（失敗退回密碼）／只用金鑰」，安裝公鑰需逐台確認。

const STATUS_LABEL: Record<ManagedSSHKey['status'], string> = {
  active: '使用中',
  standby: '輪替中的新金鑰',
  retiring: '舊金鑰（退役中）',
  retired: '已作廢',
};

const MODE_LABEL: Record<KeyMode, string> = {
  '': '密碼（原設定）',
  key_preferred: '金鑰優先，失敗退回密碼',
  key_only: '只用金鑰',
};

const EVENT_LABEL: Record<string, string> = {
  key_fallback_password: '金鑰被拒，退回密碼',
  key_only_failed: '只用金鑰：登入失敗',
  key_installed: '安裝公鑰',
  key_removed: '移除舊金鑰',
  mode_changed: '變更登入方式',
};

function fmt(ts: string | null | undefined): string {
  if (!ts) return '—';
  const d = new Date(ts);
  return Number.isNaN(d.getTime()) ? ts : d.toLocaleString('zh-TW', { hour12: false, timeZone: 'Asia/Taipei' });
}

function methodLabel(row: SSHKeyHostRow): string {
  const a = row.auth;
  if (!a || !a.last_method) return '尚無紀錄';
  if (a.last_error && !a.last_method) return '失敗';
  if (a.last_method === 'publickey') return a.last_managed_key ? 'WebTerm 金鑰' : '主機自訂私鑰';
  return a.last_method === 'keyboard-interactive' ? '密碼（互動式）' : '密碼';
}

// 以主機（IP）為單位；登入帳號不是 root 或 port 不是 22 時一併標示，避免混淆。
function hostLabel(h: SSHKeyHostRow): string {
  return `${h.username === 'root' ? '' : `${h.username}@`}${h.address}${h.port === 22 ? '' : `:${h.port}`}`;
}

type Pending = { kind: 'install' | 'remove-old'; host: SSHKeyHostRow } | null;

export function SSHKeyPanel() {
  const [keys, setKeys] = useState<ManagedSSHKey[]>([]);
  const [hosts, setHosts] = useState<SSHKeyHostRow[]>([]);
  const [events, setEvents] = useState<HostAuthEvent[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState<string>('');
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
  const [copied, setCopied] = useState<number | null>(null);
  const [filter, setFilter] = useState('');
  const [pending, setPending] = useState<Pending>(null);
  const confirmRef = useRef<HTMLButtonElement>(null);

  const load = useCallback(async () => {
    try {
      const r = await api.listSSHKeys();
      setKeys(r.keys);
      setHosts(r.hosts);
      setEvents(r.events);
    } catch (err) {
      setError(err instanceof Error ? err.message : '讀取失敗');
    } finally {
      setLoaded(true);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (pending) confirmRef.current?.focus();
  }, [pending]);

  const run = async (label: string, fn: () => Promise<string>) => {
    setBusy(label);
    setError('');
    setMessage('');
    try {
      setMessage(await fn());
    } catch (err) {
      setError(err instanceof Error ? err.message : '操作失敗');
    } finally {
      setBusy('');
      await load();
    }
  };

  const active = keys.find((k) => k.status === 'active');
  const standby = keys.find((k) => k.status === 'standby');
  const oldKeys = keys.filter((k) => k.status === 'retiring');
  const keyHosts = hosts.filter((h) => h.key_mode !== '');
  const standbyMissing = standby ? keyHosts.filter((h) => !h.standby_key_verified) : [];
  const q = filter.trim().toLowerCase();
  const shownHosts = q
    ? hosts.filter((h) => `${h.account} ${h.sites.map((x) => `${x.name} ${x.group}`).join(' ')}`.toLowerCase().includes(q))
    : hosts;

  const copy = async (k: ManagedSSHKey) => {
    try {
      await navigator.clipboard.writeText(k.public_key);
      setCopied(k.id);
      window.setTimeout(() => setCopied(null), 1500);
    } catch {
      setError('無法寫入剪貼簿，請手動選取公鑰文字');
    }
  };

  const doConfirm = async () => {
    if (!pending) return;
    const { kind, host } = pending;
    setPending(null);
    if (kind === 'install') {
      await run(`install-${host.id}`, async () => {
        const r = await api.installHostSSHKey(host.id);
        if (!r.ok) {
          const diag = r.sshd?.length ? `（主機 sshd：${r.sshd.join('；')}）` : '';
          throw new Error((r.error || '安裝失敗') + diag);
        }
        return `「${hostLabel(host)}」：新增 ${r.added} 把公鑰、已存在 ${r.already_present} 把，金鑰登入驗證成功${
          r.key_mode_set ? '，登入方式已設為「金鑰優先，失敗退回密碼」' : ''
        }。`;
      });
    } else {
      await run(`remove-${host.id}`, async () => {
        const r = await api.removeOldHostSSHKeys(host.id);
        if (!r.ok) throw new Error(r.error || '移除失敗');
        return `「${hostLabel(host)}」：已從 authorized_keys 移除 ${r.removed_lines} 行舊 WebTerm 金鑰（原檔已備份在主機上）。`;
      });
    }
  };

  if (!loaded) return <div className="hint-text" style={{ padding: 18, textAlign: 'center' }}>載入中...</div>;

  const box = { padding: 12, borderRadius: 8, border: '1px solid var(--border-subtle)', background: 'var(--bg-elevated)' } as const;

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
      <div className="import-tip">
        WebTerm 專用的 Ed25519 登入金鑰。私鑰只以主金鑰加密存在 WebTerm，任何 API、畫面與備份都不會匯出；主機只需要下方的公鑰。
        終端機、SFTP、即時監測、唯讀巡檢與修復動作都會一起改用這把金鑰。
      </div>
      {error && <div className="alert-error" role="alert">{error}</div>}
      {message && <div className="import-summary" role="status"><span>{message}</span></div>}

      <section style={{ ...box, display: 'flex', flexDirection: 'column', gap: 10 }} aria-labelledby="sk-keys-title">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <h3 id="sk-keys-title" style={{ fontSize: 13, fontWeight: 600, margin: 0 }}>
            <KeyRound size={13} style={{ verticalAlign: '-2px', marginRight: 4 }} aria-hidden="true" />
            金鑰
          </h3>
          <span style={{ flex: 1 }} />
          {!standby && (
            <button
              type="button"
              className="btn btn-primary btn-sm"
              disabled={!!busy}
              onClick={() =>
                void run('create', async () => {
                  const r = await api.createSSHKey();
                  return r.key.status === 'active'
                    ? '已產生 WebTerm 登入金鑰。接著在下方逐台「安裝公鑰」。'
                    : '已產生輪替用的新金鑰。請逐台安裝後再「升級為使用中」。';
                })
              }
            >
              <Plus size={13} aria-hidden="true" /> {active ? '產生新金鑰（輪替）' : '產生登入金鑰'}
            </button>
          )}
        </div>
        {keys.filter((k) => k.status !== 'retired').length === 0 && (
          <div className="hint-text" style={{ fontSize: 12 }}>尚未產生金鑰；所有主機維持原本的密碼登入。</div>
        )}
        {keys
          .filter((k) => k.status !== 'retired')
          .map((k) => (
            <div key={k.id} style={{ display: 'flex', flexDirection: 'column', gap: 4, paddingTop: 6, borderTop: '1px solid var(--border-subtle)' }}>
              <div style={{ display: 'flex', gap: 8, alignItems: 'center', flexWrap: 'wrap', fontSize: 13 }}>
                <strong>{k.name}</strong>
                <span className="hint-text" style={{ fontSize: 12 }}>
                  {STATUS_LABEL[k.status]} · {k.algorithm} · 建立 {fmt(k.created_at)}
                </span>
                <span style={{ flex: 1 }} />
                <button type="button" className="btn btn-secondary btn-sm" onClick={() => void copy(k)} aria-label={`複製「${k.name}」的公鑰`}>
                  {copied === k.id ? <Check size={13} aria-hidden="true" /> : <Copy size={13} aria-hidden="true" />} 複製公鑰
                </button>
                {k.status === 'standby' && (
                  <>
                    <button
                      type="button"
                      className="btn btn-primary btn-sm"
                      disabled={!!busy || standbyMissing.length > 0}
                      title={standbyMissing.length > 0 ? `還有 ${standbyMissing.length} 台使用金鑰的主機未安裝新金鑰` : ''}
                      onClick={() =>
                        void run('promote', async () => {
                          await api.promoteSSHKey(k.id);
                          return '新金鑰已升級為使用中；舊金鑰仍會被嘗試，確認各主機正常後可逐台「移除舊金鑰」，再作廢舊金鑰。';
                        })
                      }
                    >
                      升級為使用中
                    </button>
                    <button
                      type="button"
                      className="btn btn-secondary btn-sm"
                      disabled={!!busy}
                      onClick={() =>
                        void run('retire', async () => {
                          await api.retireSSHKey(k.id);
                          return '已作廢輪替中的新金鑰。';
                        })
                      }
                    >
                      取消輪替
                    </button>
                  </>
                )}
                {k.status === 'retiring' && (
                  <button
                    type="button"
                    className="btn btn-danger btn-sm"
                    disabled={!!busy}
                    onClick={() =>
                      void run('retire', async () => {
                        await api.retireSSHKey(k.id);
                        return '舊金鑰已作廢：私鑰已清除，WebTerm 不會再使用它。';
                      })
                    }
                  >
                    作廢舊金鑰
                  </button>
                )}
              </div>
              <code style={{ fontSize: 11, wordBreak: 'break-all' }}>{k.fingerprint}</code>
              <div className="field" style={{ margin: 0 }}>
                <textarea
                  readOnly
                  value={k.public_key}
                  rows={2}
                  aria-label={`「${k.name}」公鑰（authorized_keys 格式）`}
                  style={{ fontSize: 11 }}
                  onFocus={(e) => e.currentTarget.select()}
                />
              </div>
            </div>
          ))}
        {standby && standbyMissing.length > 0 && (
          <div className="hint-text" style={{ fontSize: 12 }}>
            輪替中：還有 {standbyMissing.length} 台使用金鑰的主機未安裝新金鑰（{standbyMissing.slice(0, 6).map(hostLabel).join('、')}
            {standbyMissing.length > 6 ? '…' : ''}）。在下表按「安裝公鑰」會一併安裝新舊兩把。
          </div>
        )}
      </section>

      {pending && (
        <div role="alertdialog" aria-modal="false" aria-labelledby="sk-confirm-title" aria-describedby="sk-confirm-desc" style={{ ...box, borderColor: 'var(--warning, #d97706)' }}>
          <div id="sk-confirm-title" style={{ fontWeight: 600, fontSize: 13 }}>
            {pending.kind === 'install' ? `確認安裝公鑰到「${hostLabel(pending.host)}」？` : `確認從「${hostLabel(pending.host)}」移除舊金鑰？`}
          </div>
          <p id="sk-confirm-desc" className="hint-text" style={{ fontSize: 12, margin: '6px 0 10px' }}>
            {pending.kind === 'install'
              ? `會用目前儲存的登入資訊連到 ${pending.host.username}@${pending.host.address}:${pending.host.port}，只在 ~/.ssh/authorized_keys 末端加入 WebTerm 公鑰（已存在就略過，不修改或刪除其他行），接著用金鑰實際登入驗證。${pending.host.sites.length > 1 ? `這台主機的 ${pending.host.sites.length} 個站台會一起套用。` : ''}`
              : `會先確認使用中的金鑰可以登入，備份 authorized_keys 後只刪除舊 WebTerm 金鑰那幾行；若使用中的金鑰不在檔案裡會拒絕執行。`}
          </p>
          <div style={{ display: 'flex', gap: 8 }}>
            <button ref={confirmRef} type="button" className="btn btn-primary btn-sm" onClick={() => void doConfirm()}>
              {pending.kind === 'install' ? '確認安裝' : '確認移除'}
            </button>
            <button type="button" className="btn btn-secondary btn-sm" onClick={() => setPending(null)}>
              取消
            </button>
          </div>
        </div>
      )}

      <section style={{ ...box, display: 'flex', flexDirection: 'column', gap: 8 }} aria-labelledby="sk-hosts-title">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <h3 id="sk-hosts-title" style={{ fontSize: 13, fontWeight: 600, margin: 0 }}>主機登入方式</h3>
          <span className="hint-text" style={{ fontSize: 12 }}>
            使用金鑰 {keyHosts.length} / {hosts.length} 台
          </span>
          <span style={{ flex: 1 }} />
          <div className="field" style={{ margin: 0, width: 180 }}>
            <input type="search" placeholder="篩選 IP 或站台" aria-label="篩選主機 IP 或站台名稱" value={filter} onChange={(e) => setFilter(e.target.value)} />
          </div>
          <button type="button" className="btn-icon" aria-label="重新整理" onClick={() => void load()}>
            <RefreshCw size={14} aria-hidden="true" />
          </button>
        </div>
        <div className="hint-text" style={{ fontSize: 12 }}>
          每台主機只需設定一次：同一個 IP 底下的所有站台共用設定，之後新增的站台也會自動套用。
        </div>
        <div style={{ overflowX: 'auto' }}>
          <table className="import-table">
            <caption style={{ position: 'absolute', width: 1, height: 1, overflow: 'hidden', clip: 'rect(0 0 0 0)', whiteSpace: 'nowrap' }}>各主機的登入方式、金鑰驗證狀態與最近一次登入結果</caption>
            <thead>
              <tr>
                <th scope="col">主機</th>
                <th scope="col" style={{ whiteSpace: 'nowrap' }}>登入方式</th>
                <th scope="col" style={{ whiteSpace: 'nowrap' }}>金鑰驗證</th>
                <th scope="col" style={{ whiteSpace: 'nowrap' }}>最近登入</th>
                <th scope="col" style={{ whiteSpace: 'nowrap' }}>操作</th>
              </tr>
            </thead>
            <tbody>
              {shownHosts.map((h) => {
                const hasOld = oldKeys.some((k) => h.installs.some((i) => i.key_id === k.id && !i.removed_at));
                return (
                  <tr key={h.account}>
                    <th scope="row" style={{ fontWeight: 500, minWidth: 130 }}>
                      {hostLabel(h)}
                      {h.via && <div className="hint-text" style={{ fontSize: 11 }}>經由跳板機 {h.via}</div>}
                      {h.sites.length === 1 ? (
                        <div className="hint-text" style={{ fontSize: 11 }}>{h.sites[0].name}</div>
                      ) : (
                        <details className="hint-text" style={{ fontSize: 11 }}>
                          <summary style={{ cursor: 'pointer' }}>{h.sites.length} 個站台共用</summary>
                          <ul style={{ margin: '4px 0 0', paddingLeft: 16 }}>
                            {h.sites.map((x) => (
                              <li key={x.id}>{x.name}</li>
                            ))}
                          </ul>
                        </details>
                      )}
                    </th>
                    <td className="field" style={{ display: 'table-cell', minWidth: 190 }}>
                      <select
                        aria-label={`「${hostLabel(h)}」登入方式`}
                        value={h.key_mode}
                        disabled={!!busy || !active}
                        onChange={(e) => {
                          const mode = e.target.value as KeyMode;
                          void run(`mode-${h.id}`, async () => {
                            await api.setHostKeyMode(h.id, mode);
                            return `「${hostLabel(h)}」登入方式改為「${MODE_LABEL[mode]}」。`;
                          });
                        }}
                      >
                        {(Object.keys(MODE_LABEL) as KeyMode[]).map((m) => (
                          <option key={m} value={m} disabled={m === 'key_only' && !h.active_key_verified}>
                            {MODE_LABEL[m]}
                            {m === 'key_only' && !h.active_key_verified ? '（需先驗證金鑰）' : ''}
                          </option>
                        ))}
                      </select>
                    </td>
                    <td style={{ fontSize: 12, whiteSpace: 'nowrap' }}>
                      {!active ? '—' : h.active_key_verified ? '✓ 使用中金鑰' : '未安裝'}
                      {standby && <div>{h.standby_key_verified ? '✓ 新金鑰' : '新金鑰未安裝'}</div>}
                    </td>
                    <td style={{ fontSize: 12, whiteSpace: 'nowrap' }}>
                      {methodLabel(h)}
                      <div className="hint-text" style={{ fontSize: 11 }}>{fmt(h.auth?.last_at)}</div>
                      <div
                        style={{ fontSize: 11, color: h.auth?.fallback_count ? 'var(--warning, #b45309)' : 'var(--text-secondary)' }}
                        title={h.auth?.last_fallback_at ? `最近一次退回：${fmt(h.auth.last_fallback_at)}` : undefined}
                      >
                        退回密碼 {h.auth?.fallback_count ?? 0} 次
                      </div>
                      {h.auth?.last_error && (
                        <div style={{ color: 'var(--danger)', fontSize: 11, whiteSpace: 'normal' }} title={h.auth.last_error}>
                          {h.auth.last_error.slice(0, 60)}
                        </div>
                      )}
                    </td>
                    <td>
                      <div style={{ display: 'flex', gap: 4, flexDirection: 'column', alignItems: 'flex-start', whiteSpace: 'nowrap' }}>
                        <button
                          type="button"
                          className="btn btn-secondary btn-sm"
                          disabled={!!busy || !active}
                          aria-label={`安裝公鑰到「${hostLabel(h)}」`}
                          onClick={() => setPending({ kind: 'install', host: h })}
                        >
                          {busy === `install-${h.id}` ? '安裝中…' : '安裝公鑰'}
                        </button>
                        <button
                          type="button"
                          className="btn btn-secondary btn-sm"
                          disabled={!!busy || !active}
                          aria-label={`測試「${hostLabel(h)}」金鑰登入`}
                          onClick={() =>
                            void run(`test-${h.id}`, async () => {
                              const r = await api.testHostSSHKey(h.id);
                              return `「${hostLabel(h)}」金鑰登入測試：` + r.keys.map((k) => `${STATUS_LABEL[k.status as ManagedSSHKey['status']] ?? k.status} ${k.ok ? '成功' : '失敗（' + k.error + '）'}`).join('；');
                            })
                          }
                        >
                          {busy === `test-${h.id}` ? '測試中…' : '測試'}
                        </button>
                        {hasOld && (
                          <button
                            type="button"
                            className="btn btn-secondary btn-sm"
                            disabled={!!busy}
                            aria-label={`從「${hostLabel(h)}」移除舊金鑰`}
                            onClick={() => setPending({ kind: 'remove-old', host: h })}
                          >
                            移除舊金鑰
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </section>

      <section style={{ ...box, display: 'flex', flexDirection: 'column', gap: 6 }} aria-labelledby="sk-events-title">
        <h3 id="sk-events-title" style={{ fontSize: 13, fontWeight: 600, margin: 0 }}>登入方式事件（退回密碼、安裝、移除）</h3>
        {events.length === 0 ? (
          <div className="hint-text" style={{ fontSize: 12 }}>尚無事件。</div>
        ) : (
          <ul style={{ margin: 0, paddingLeft: 18, fontSize: 12 }}>
            {events.slice(0, 50).map((e) => (
              <li key={e.id}>
                {fmt(e.created_at)} · {e.host_name} · {EVENT_LABEL[e.event] ?? e.event} · <span className="hint-text">{e.detail}</span>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}
