import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { Activity, RefreshCw, Save } from 'lucide-react';
import { api } from '../api';
import type { MetricsSettings, MetricsStatusResponse } from '../types';

// 即時監測（Metrics API 第二期）：collector 狀態、目前告警與監測設定（排除清單等）。

function listToText(list: string[] | undefined): string {
  return (list || []).join('\n');
}

function textToList(text: string): string[] {
  return text
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

function fmtAge(sec: number | null): string {
  if (sec === null || sec === undefined) return '—';
  if (sec < 60) return `${sec} 秒前`;
  if (sec < 3600) return `${Math.floor(sec / 60)} 分前`;
  return `${Math.floor(sec / 3600)} 小時前`;
}

function fmtNum(v: unknown, digits = 1, suffix = ''): string {
  return typeof v === 'number' ? `${v.toFixed(digits)}${suffix}` : '—';
}

export function MetricsPanel() {
  const [status, setStatus] = useState<MetricsStatusResponse | null>(null);
  const [settings, setSettings] = useState<MetricsSettings | null>(null);
  const [excludedText, setExcludedText] = useState('');
  const [groupsText, setGroupsText] = useState('');
  const [fastGroupsText, setFastGroupsText] = useState('');
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');

  const loadStatus = useCallback(async () => {
    try {
      setStatus(await api.getMetricsStatus());
    } catch (err) {
      setError(err instanceof Error ? err.message : '讀取監測狀態失敗');
    }
  }, []);

  useEffect(() => {
    setLoading(true);
    Promise.all([api.getMetricsSettings(), api.getMetricsStatus()])
      .then(([s, st]) => {
        setSettings(s.settings);
        setExcludedText(listToText(s.settings.excluded_addresses));
        setGroupsText(listToText(s.settings.monitored_groups));
        setFastGroupsText(listToText(s.settings.fast_groups));
        setStatus(st);
      })
      .catch((err) => setError(err instanceof Error ? err.message : '讀取監測設定失敗'))
      .finally(() => setLoading(false));
    const timer = window.setInterval(() => void loadStatus(), 15000);
    return () => window.clearInterval(timer);
  }, [loadStatus]);

  const handleSave = async (e: FormEvent) => {
    e.preventDefault();
    if (!settings) return;
    setSaving(true);
    setError('');
    setMessage('');
    try {
      const res = await api.saveMetricsSettings({
        enabled: settings.enabled,
        monitored_groups: textToList(groupsText),
        fast_groups: textToList(fastGroupsText),
        fast_interval_sec: settings.fast_interval_sec,
        normal_interval_sec: settings.normal_interval_sec,
        excluded_addresses: textToList(excludedText),
        alerts: settings.alerts,
      });
      setSettings(res.settings);
      setExcludedText(listToText(res.settings.excluded_addresses));
      setGroupsText(listToText(res.settings.monitored_groups));
      setFastGroupsText(listToText(res.settings.fast_groups));
      setMessage('監測設定已儲存，主機清單已重新整理。');
      await loadStatus();
    } catch (err) {
      setError(err instanceof Error ? err.message : '儲存監測設定失敗');
    } finally {
      setSaving(false);
    }
  };

  if (loading && !settings) {
    return <div className="hint-text" style={{ padding: 18, textAlign: 'center' }}>載入中...</div>;
  }

  const h = status?.health;
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
      <div className="import-tip">
        WebTerm 伺服器端以固定唯讀腳本定時 SSH 收集主機指標（不安裝 agent、不寫入主機檔案），供 Muse 透過{' '}
        <code>/api/v1/metrics</code>、<code>/api/v1/alerts</code> 查詢（需 <code>metrics:read</code> 權限）。
      </div>
      {error && <div className="alert-error">{error}</div>}
      {message && <div className="import-summary"><span>{message}</span></div>}

      {h && (
        <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap', fontSize: 12, alignItems: 'center' }}>
          <span>
            <Activity size={13} style={{ verticalAlign: '-2px', marginRight: 4 }} />
            {h.enabled ? (h.running ? 'collector 運行中' : 'collector 未啟動') : '監測已停用'}
          </span>
          <span>監測 {h.targets} 台</span>
          <span>SSH 連線 {h.open_ssh_connections}</span>
          <span>收集中 {h.in_flight}／佇列 {h.queue_backlog}</span>
          <span>累計 {h.rounds_total} 輪（失敗 {h.rounds_failed}）</span>
          <span className="mono">collector {h.collector_version}</span>
          <button type="button" className="btn btn-sm" onClick={() => void loadStatus()}>
            <RefreshCw size={13} /> 重新整理
          </button>
        </div>
      )}

      {status && status.alerts.length > 0 && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
          {status.alerts.map((a, i) => (
            <div
              key={i}
              className={a.severity === 'critical' ? 'alert-error' : 'import-tip'}
              style={{ margin: 0, fontSize: 12 }}
            >
              {a.severity === 'critical' ? '🔴' : '🟡'} {a.message}
            </div>
          ))}
        </div>
      )}

      <div className="import-table-wrap" style={{ maxHeight: 260 }}>
        <table className="import-table">
          <thead>
            <tr>
              <th>主機</th>
              <th>狀態</th>
              <th>load/核心</th>
              <th>CPU%</th>
              <th>iowait%</th>
              <th>磁碟最高</th>
              <th>更新</th>
            </tr>
          </thead>
          <tbody>
            {(status?.hosts || []).map((x) => (
              <tr key={x.endpoint_key}>
                <td>
                  <div>{x.display_name}</div>
                  <div className="mono hint-text">
                    {x.endpoint_key}・每 {x.interval_sec} 秒
                  </div>
                </td>
                <td style={{ fontSize: 12 }}>
                  {x.ok && !x.stale ? (
                    <span style={{ color: 'var(--success)' }}>正常</span>
                  ) : (
                    <span style={{ color: 'var(--danger)' }} title={x.error || ''}>
                      {x.error_code || '過期'}
                      {x.consecutive_failures > 0 ? `（連續 ${x.consecutive_failures} 次）` : ''}
                      {x.in_backoff ? '・退避中' : ''}
                    </span>
                  )}
                </td>
                <td className="mono">{fmtNum(x.metrics?.load_per_core, 2)}</td>
                <td className="mono">{fmtNum(x.metrics?.cpu_pct, 1)}</td>
                <td className="mono">{fmtNum(x.metrics?.iowait_pct, 1)}</td>
                <td className="mono">{fmtNum(x.metrics?.disk_max_pct, 1, '%')}</td>
                <td className="mono" style={{ fontSize: 12 }}>{fmtAge(x.age_sec)}</td>
              </tr>
            ))}
            {status && status.hosts.length === 0 && (
              <tr>
                <td colSpan={7} className="hint-text" style={{ textAlign: 'center', padding: 18 }}>
                  目前沒有監測中的主機
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {settings && (
        <form
          onSubmit={handleSave}
          style={{ display: 'flex', flexDirection: 'column', gap: 10, padding: 12, borderRadius: 8, border: '1px solid var(--border-subtle)', background: 'var(--bg-elevated)' }}
        >
          <label style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 13 }}>
            <input
              type="checkbox"
              checked={settings.enabled}
              onChange={(e) => setSettings({ ...settings, enabled: e.target.checked })}
            />
            啟用即時監測 collector
          </label>
          <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
            <div className="field" style={{ flex: '1 1 160px', margin: 0 }}>
              <label htmlFor="metrics-groups">監測分組（每行一個）</label>
              <textarea id="metrics-groups" rows={3} value={groupsText} onChange={(e) => setGroupsText(e.target.value)} />
            </div>
            <div className="field" style={{ flex: '1 1 160px', margin: 0 }}>
              <label htmlFor="metrics-fast-groups">高頻分組（每行一個）</label>
              <textarea id="metrics-fast-groups" rows={3} value={fastGroupsText} onChange={(e) => setFastGroupsText(e.target.value)} />
            </div>
            <div className="field" style={{ flex: '1 1 200px', margin: 0 }}>
              <label htmlFor="metrics-excluded">排除清單（IP 或 IP:port，每行一個）</label>
              <textarea id="metrics-excluded" rows={3} className="mono" value={excludedText} onChange={(e) => setExcludedText(e.target.value)} />
            </div>
          </div>
          <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', alignItems: 'flex-end' }}>
            <div className="field" style={{ flex: '0 0 140px', margin: 0 }}>
              <label htmlFor="metrics-fast-interval">高頻間隔（秒）</label>
              <input
                id="metrics-fast-interval"
                type="number"
                min={10}
                max={3600}
                value={settings.fast_interval_sec}
                onChange={(e) => setSettings({ ...settings, fast_interval_sec: Number(e.target.value) })}
              />
            </div>
            <div className="field" style={{ flex: '0 0 140px', margin: 0 }}>
              <label htmlFor="metrics-normal-interval">一般間隔（秒）</label>
              <input
                id="metrics-normal-interval"
                type="number"
                min={10}
                max={3600}
                value={settings.normal_interval_sec}
                onChange={(e) => setSettings({ ...settings, normal_interval_sec: Number(e.target.value) })}
              />
            </div>
            <div className="field" style={{ flex: '0 0 140px', margin: 0 }}>
              <label htmlFor="metrics-disk-warn">磁碟 warning（%）</label>
              <input
                id="metrics-disk-warn"
                type="number"
                min={1}
                max={100}
                step={1}
                value={settings.alerts.disk_pct_warning}
                aria-describedby="metrics-disk-hint"
                onChange={(e) => setSettings({ ...settings, alerts: { ...settings.alerts, disk_pct_warning: Number(e.target.value) } })}
              />
            </div>
            <div className="field" style={{ flex: '0 0 140px', margin: 0 }}>
              <label htmlFor="metrics-disk-crit">磁碟 critical（%）</label>
              <input
                id="metrics-disk-crit"
                type="number"
                min={1}
                max={100}
                step={1}
                value={settings.alerts.disk_pct_critical}
                aria-describedby="metrics-disk-hint"
                onChange={(e) => setSettings({ ...settings, alerts: { ...settings.alerts, disk_pct_critical: Number(e.target.value) } })}
              />
            </div>
            <button type="submit" className="btn btn-primary btn-sm" disabled={saving}>
              <Save size={14} /> 儲存監測設定
            </button>
          </div>
          <div id="metrics-disk-hint" className="hint-text" style={{ fontSize: 12 }}>
            磁碟目前 warning ≥ {settings.alerts.disk_pct_warning}%、critical ≥ {settings.alerts.disk_pct_critical}%（預設 90／95）；
            改門檻後，已不符合新門檻的進行中事件會標記為已解除（保留紀錄，不刪除），仍符合的事件改顯示新門檻。
            其餘門檻（load/核心 1.5／2.5、iowait 20／40…）可透過 <code>PUT /api/metrics/settings</code> 的 <code>alerts</code> 欄位調整。
          </div>
        </form>
      )}
    </div>
  );
}
