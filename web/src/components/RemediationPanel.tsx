import { Fragment, useCallback, useEffect, useState } from 'react';
import { Plus, RefreshCw, Save, Trash2 } from 'lucide-react';
import { api } from '../api';
import type { ActionJob, MaintenanceWindow, RemediationSettings } from '../types';

// 修復動作（第三期）：kill switch、L3 維護窗口（Asia/Taipei）、job 稽核查詢（唯讀）。

const DAY_LABELS = ['日', '一', '二', '三', '四', '五', '六'];

function fmt(ts: string | null): string {
  if (!ts) return '—';
  const d = new Date(ts);
  return Number.isNaN(d.getTime()) ? ts : d.toLocaleString('zh-TW', { hour12: false, timeZone: 'Asia/Taipei' });
}

function statusColor(s: ActionJob['status']): string {
  if (s === 'succeeded') return 'var(--success)';
  if (s === 'running' || s === 'queued') return 'var(--text-muted)';
  return 'var(--danger)';
}

export function RemediationPanel() {
  const [settings, setSettings] = useState<RemediationSettings | null>(null);
  const [inWindow, setInWindow] = useState(false);
  const [nextWindow, setNextWindow] = useState<string | null>(null);
  const [version, setVersion] = useState('');
  const [jobs, setJobs] = useState<ActionJob[]>([]);
  const [expanded, setExpanded] = useState<string | null>(null);
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
  const [saving, setSaving] = useState(false);

  const loadJobs = useCallback(async () => {
    try {
      setJobs((await api.listRemediationJobs(100)).jobs);
    } catch (err) {
      setError(err instanceof Error ? err.message : '讀取 job 失敗');
    }
  }, []);

  useEffect(() => {
    api
      .getRemediationSettings()
      .then((r) => {
        setSettings(r.settings);
        setInWindow(r.in_maintenance_window_now);
        setNextWindow(r.next_maintenance_window);
        setVersion(r.actions_version);
      })
      .catch((err) => setError(err instanceof Error ? err.message : '讀取設定失敗'));
    void loadJobs();
    const t = window.setInterval(() => void loadJobs(), 15000);
    return () => window.clearInterval(t);
  }, [loadJobs]);

  const save = async (next: RemediationSettings, note: string) => {
    setSaving(true);
    setError('');
    setMessage('');
    try {
      const r = await api.saveRemediationSettings(next);
      setSettings(r.settings);
      setInWindow(r.in_maintenance_window_now);
      setNextWindow(r.next_maintenance_window);
      setMessage(note);
    } catch (err) {
      setError(err instanceof Error ? err.message : '儲存失敗');
    } finally {
      setSaving(false);
    }
  };

  const updateWindow = (i: number, patch: Partial<MaintenanceWindow>) => {
    if (!settings) return;
    const ws = settings.maintenance_windows.map((w, idx) => (idx === i ? { ...w, ...patch } : w));
    setSettings({ ...settings, maintenance_windows: ws });
  };

  if (!settings) {
    return <div className="hint-text" style={{ padding: 18, textAlign: 'center' }}>{error || '載入中...'}</div>;
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
      <div className="import-tip">
        Muse 以具備 <code>exec:remediate</code> 的 API 金鑰呼叫具名動作（apt-update、apt-upgrade、reboot、service-restart/reload、move-file、logrotate-debug），
        每一筆都記錄在下方。不提供任意指令、刪除或套件移除。動作版本 <code>{version}</code>。
      </div>
      {error && <div className="alert-error">{error}</div>}
      {message && <div className="import-summary"><span>{message}</span></div>}

      <div style={{ display: 'flex', alignItems: 'center', gap: 12, padding: 12, borderRadius: 8, border: '1px solid var(--border-subtle)', background: 'var(--bg-elevated)' }}>
        <label style={{ display: 'inline-flex', alignItems: 'center', gap: 8, fontSize: 14, fontWeight: 600 }}>
          <input
            type="checkbox"
            checked={settings.enabled}
            disabled={saving}
            onChange={(e) =>
              void save({ ...settings, enabled: e.target.checked }, e.target.checked ? '已啟用 remediation actions。' : '已停用全部 remediation actions（kill switch）。')
            }
          />
          允許 API 執行修復動作
        </label>
        <span className="hint-text" style={{ fontSize: 12 }}>
          取消勾選＝立即停用（API 回 503 actions_disabled），唯讀巡檢與監測不受影響。
        </span>
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 8, padding: 12, borderRadius: 8, border: '1px solid var(--border-subtle)', background: 'var(--bg-elevated)' }}>
        <div style={{ fontSize: 13, fontWeight: 600 }}>L3 高風險動作維護窗口（Asia/Taipei）</div>
        <div className="hint-text" style={{ fontSize: 12 }}>
          L3 = reboot、service-restart 的 ssh / mysql / docker。窗口外呼叫回 403 <code>outside_maintenance_window</code> 並附下一個窗口時間。
          結束時間早於開始時間代表跨午夜。目前{inWindow ? '在' : '不在'}窗口內；下一個窗口：{fmt(nextWindow)}。
        </div>
        {settings.maintenance_windows.length === 0 && (
          <div className="hint-text" style={{ fontSize: 12 }}>尚未設定窗口：L3 動作一律拒絕。</div>
        )}
        {settings.maintenance_windows.map((w, i) => (
          <div key={i} style={{ display: 'flex', gap: 8, alignItems: 'center', flexWrap: 'wrap' }}>
            {DAY_LABELS.map((label, d) => (
              <label key={d} style={{ display: 'inline-flex', alignItems: 'center', gap: 2, fontSize: 12 }}>
                <input
                  type="checkbox"
                  checked={w.days.includes(d)}
                  onChange={() =>
                    updateWindow(i, { days: w.days.includes(d) ? w.days.filter((x) => x !== d) : [...w.days, d].sort() })
                  }
                />
                {label}
              </label>
            ))}
            <input type="time" value={w.start} aria-label="開始時間" onChange={(e) => updateWindow(i, { start: e.target.value })} />
            <span>～</span>
            <input type="time" value={w.end} aria-label="結束時間" onChange={(e) => updateWindow(i, { end: e.target.value })} />
            <button
              type="button"
              className="btn-icon"
              title="刪除此窗口"
              aria-label="刪除此窗口"
              onClick={() => setSettings({ ...settings, maintenance_windows: settings.maintenance_windows.filter((_, idx) => idx !== i) })}
            >
              <Trash2 size={14} />
            </button>
          </div>
        ))}
        <div style={{ display: 'flex', gap: 8 }}>
          <button
            type="button"
            className="btn btn-sm"
            onClick={() =>
              setSettings({ ...settings, maintenance_windows: [...settings.maintenance_windows, { days: [0, 6], start: '05:00', end: '07:00' }] })
            }
          >
            <Plus size={13} /> 新增窗口
          </button>
          <button type="button" className="btn btn-primary btn-sm" disabled={saving} onClick={() => void save(settings, '維護窗口已儲存。')}>
            <Save size={13} /> 儲存窗口
          </button>
        </div>
      </div>

      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <div style={{ fontSize: 13, fontWeight: 600 }}>最近 100 筆動作（稽核紀錄，唯讀）</div>
        <button type="button" className="btn btn-sm" onClick={() => void loadJobs()}>
          <RefreshCw size={13} /> 重新整理
        </button>
      </div>
      <div className="import-table-wrap" style={{ maxHeight: 340 }}>
        <table className="import-table">
          <thead>
            <tr>
              <th>時間</th>
              <th>主機</th>
              <th>動作</th>
              <th>狀態</th>
              <th>緣由 / 金鑰 / IP</th>
            </tr>
          </thead>
          <tbody>
            {jobs.map((j) => (
              <Fragment key={j.job_id}>
                <tr style={{ cursor: 'pointer' }} onClick={() => setExpanded(expanded === j.job_id ? null : j.job_id)}>
                  <td className="mono" style={{ fontSize: 12 }}>{fmt(j.created_at)}</td>
                  <td style={{ fontSize: 12 }}>{j.host_name}<div className="mono hint-text">{j.endpoint_key}</div></td>
                  <td style={{ fontSize: 12 }}>
                    <code>{j.action}</code> <span className="hint-text">{j.risk_level}</span>
                    {Object.keys(j.params || {}).length > 0 && (
                      <div className="mono hint-text" style={{ wordBreak: 'break-all', maxWidth: 260 }}>{JSON.stringify(j.params)}</div>
                    )}
                  </td>
                  <td style={{ fontSize: 12, color: statusColor(j.status) }}>
                    {j.status}
                    {j.error_code ? `（${j.error_code}）` : ''}
                    {j.warnings.length > 0 && <div style={{ color: 'var(--danger)' }}>⚠ {j.warnings[0]}</div>}
                  </td>
                  <td style={{ fontSize: 12, minWidth: 160 }}>
                    {j.reason}
                    <div className="hint-text">{j.token_name}・{j.client_ip}</div>
                  </td>
                </tr>
                {expanded === j.job_id && (
                  <tr>
                    <td colSpan={5}>
                      <div className="mono" style={{ fontSize: 11, whiteSpace: 'pre-wrap' }}>
                        job {j.job_id}・key {j.idempotency_key}・開始 {fmt(j.started_at)}・結束 {fmt(j.finished_at)}
                        {j.host_recovered_at ? `・主機恢復 ${fmt(j.host_recovered_at)}` : ''}・exit {j.exit_code ?? '—'}
                        {'\n'}result: {JSON.stringify(j.result)}
                        {j.output_tail ? `\n--- 輸出${j.output_truncated ? '（最後 8KB）' : ''} ---\n${j.output_tail}` : ''}
                      </div>
                    </td>
                  </tr>
                )}
              </Fragment>
            ))}
            {jobs.length === 0 && (
              <tr>
                <td colSpan={5} className="hint-text" style={{ textAlign: 'center', padding: 18 }}>尚無紀錄</td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
