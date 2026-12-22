import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { AlertTriangle, ChevronRight, RefreshCw, Settings, Terminal, X } from 'lucide-react';
import type { DashAlert, DashData, DashHost, DashSettings, HistoryPoint, KnownIssue, Level } from './types';

// 唯讀的手機儀表板：只讀取 WebTerm session 的 /api/dashboard/*，不提供任何會改動主機的操作。

const LEVEL_LABEL: Record<Level, string> = {
  down: '無法連線',
  crit: '嚴重',
  warn: '注意',
  stale: '資料過時',
  maint: '維護中',
  ok: '正常',
};

const SERVICE_LABEL: Record<string, string> = { active: '執行中', inactive: '未執行', failed: '失敗' };

class AuthError extends Error {}

async function getJSON<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, { credentials: 'same-origin', cache: 'no-store', ...init });
  if (res.status === 401) throw new AuthError('未登入');
  const body = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error((body as { error?: string }).error || `HTTP ${res.status}`);
  return body as T;
}

function goLogin() {
  window.location.replace('/?next=/dashboard');
}

const fmtPct = (v: number | null | undefined) => (v == null ? '—' : `${v.toFixed(v >= 100 ? 0 : 1)}%`);
const fmtNum = (v: number | null | undefined, d = 2) => (v == null ? '—' : v.toFixed(d));

function fmtBytes(n: number | null | undefined): string {
  if (n == null) return '—';
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < u.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(v >= 10 || i === 0 ? 0 : 1)} ${u[i]}`;
}

function fmtDuration(sec: number): string {
  if (sec < 60) return `${sec} 秒`;
  if (sec < 3600) return `${Math.floor(sec / 60)} 分`;
  if (sec < 86400) return `${Math.floor(sec / 3600)} 小時 ${Math.floor((sec % 3600) / 60)} 分`;
  return `${Math.floor(sec / 86400)} 天 ${Math.floor((sec % 86400) / 3600)} 小時`;
}

function fmtClock(iso: string | null | undefined): string {
  if (!iso) return '—';
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleTimeString('zh-TW', { hour12: false });
}

function metricLevel(v: number | null | undefined, warn: number, crit?: number): '' | 'warn' | 'crit' {
  if (v == null) return '';
  if (crit != null && v >= crit) return 'crit';
  return v >= warn ? 'warn' : '';
}

function useNow(active: boolean) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, [active]);
  return now;
}

function usePageVisible() {
  const [visible, setVisible] = useState(() => document.visibilityState !== 'hidden');
  useEffect(() => {
    const on = () => setVisible(document.visibilityState !== 'hidden');
    document.addEventListener('visibilitychange', on);
    return () => document.removeEventListener('visibilitychange', on);
  }, []);
  return visible;
}

export function Dashboard() {
  const [data, setData] = useState<DashData | null>(null);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);
  const [fetchedAt, setFetchedAt] = useState<number | null>(null);
  const [openHostId, setOpenHostId] = useState<string | null>(null);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const visible = usePageVisible();
  const now = useNow(visible);
  const inflight = useRef(false);

  const load = useCallback(async () => {
    if (inflight.current) return;
    inflight.current = true;
    setLoading(true);
    try {
      const d = await getJSON<DashData>('/api/dashboard/data');
      setData(d);
      setError('');
      setFetchedAt(Date.now());
    } catch (e) {
      if (e instanceof AuthError) {
        goLogin();
        return;
      }
      setError(e instanceof Error ? e.message : '讀取失敗');
    } finally {
      inflight.current = false;
      setLoading(false);
    }
  }, []);

  const refreshSec = data?.settings.refresh_sec ?? 30;
  useEffect(() => {
    if (!visible) return; // 頁面隱藏時暫停輪詢
    void load();
    const t = window.setInterval(() => void load(), refreshSec * 1000);
    return () => window.clearInterval(t);
  }, [visible, refreshSec, load]);

  const hostsById = useMemo(() => {
    const m = new Map<string, DashHost>();
    data?.groups.forEach((g) => g.hosts.forEach((h) => m.set(h.host_id, h)));
    return m;
  }, [data]);
  const openHost = openHostId ? hostsById.get(openHostId) ?? null : null;

  const dataAgeSec = data && fetchedAt ? Math.max(0, Math.round((now - new Date(data.generated_at).getTime()) / 1000)) : null;
  const lastSuccessAge =
    data?.metrics.last_success_at != null ? Math.max(0, Math.round((now - new Date(data.metrics.last_success_at).getTime()) / 1000)) : null;
  const collectorHealthy = !!data?.metrics.available && lastSuccessAge != null && lastSuccessAge < 180;

  return (
    <div className="db-app">
      <header className="db-header">
        <div className="db-header-row">
          <h1>主機儀表板</h1>
          <div className="db-header-actions">
            <a className="db-home-link" href="/" aria-label="回到 WebTerm">
              <Terminal size={18} aria-hidden="true" />
              <span>WebTerm</span>
            </a>
            <button type="button" className="db-icon-btn" onClick={() => void load()} aria-label="立即更新" disabled={loading}>
              <RefreshCw size={20} aria-hidden="true" className={loading ? 'db-spin' : ''} />
            </button>
            <button type="button" className="db-icon-btn" onClick={() => setSettingsOpen(true)} aria-label="儀表板設定">
              <Settings size={20} aria-hidden="true" />
            </button>
          </div>
        </div>
        {data && (
          <div className="db-summary" role="status" aria-live="polite">
            <span className="db-chip crit">紅 {data.summary.crit}</span>
            <span className="db-chip warn">黃 {data.summary.warn}</span>
            <span className="db-chip ok">正常 {data.summary.ok}</span>
            {data.summary.maint > 0 && <span className="db-chip maint">維護 {data.summary.maint}</span>}
            <span className="db-time">
              資料 {fmtClock(data.generated_at)}
              {dataAgeSec != null && <>（{dataAgeSec} 秒前）</>}
            </span>
            <span className={`db-collector ${collectorHealthy ? 'ok' : 'bad'}`}>
              collector {collectorHealthy ? '正常' : '異常'}
              {lastSuccessAge != null && `・最近成功 ${fmtDuration(lastSuccessAge)}前`}
            </span>
          </div>
        )}
        {!visible && <div className="db-paused">頁面在背景，已暫停更新</div>}
      </header>

      <main className="db-main">
        {error && (
          <div className="db-notice bad" role="alert">
            讀取失敗：{error}（{refreshSec} 秒後自動重試）
          </div>
        )}
        {!data && !error && <div className="db-notice">載入中…</div>}
        {data && !data.metrics.available && (
          <div className="db-notice warn" role="alert">
            <strong>需先啟用 metrics。</strong>
            {data.metrics.reason === 'collector_disabled'
              ? '即時監測目前關閉：請到 WebTerm「安全設定 → 即時監測」開啟 collector 並設定要監測的分組。'
              : 'metrics collector 沒有在執行：請確認啟動 WebTerm 時沒有設定 WEBTERM_METRICS_DISABLED=true，並查看伺服器 log。'}
          </div>
        )}
        {data && data.metrics.available && data.total === 0 && (
          <div className="db-notice">
            沒有可顯示的主機。請確認即時監測的分組設定，或在右上角「儀表板設定」調整要顯示的分組。
          </div>
        )}

        {data && data.alerts.length > 0 && (
          <section className="db-section" aria-labelledby="db-alerts-h">
            <h2 id="db-alerts-h">
              <AlertTriangle size={18} aria-hidden="true" /> 進行中告警（{data.alerts.length}）
            </h2>
            <ul className="db-alerts">
              {data.alerts.map((a) => (
                <AlertRow key={a.id} alert={a} host={hostsById.get(a.host_id)} onOpen={() => setOpenHostId(a.host_id)} />
              ))}
            </ul>
          </section>
        )}

        {data?.groups.map((g) => (
          <section key={g.name || '(未分組)'} className="db-section" aria-label={`分組 ${g.name || '未分組'}`}>
            <h2 className="db-group-h">
              <span className={`db-dot ${g.worst}`} aria-hidden="true" />
              {g.name || '未分組'}
              <span className="db-group-count">{g.hosts.length} 台</span>
            </h2>
            <div className="db-grid">
              {g.hosts.map((h) => (
                <HostTile key={h.endpoint_key} host={h} settings={data.settings} onOpen={() => setOpenHostId(h.host_id)} />
              ))}
            </div>
          </section>
        ))}
        <p className="db-footer">
          唯讀頁面・每 {refreshSec} 秒更新（頁面在背景時暫停）
        </p>
      </main>

      {openHost && data && <HostDetail host={openHost} settings={data.settings} onClose={() => setOpenHostId(null)} />}
      {settingsOpen && (
        <SettingsDialog
          onClose={() => setSettingsOpen(false)}
          onSaved={() => {
            setSettingsOpen(false);
            void load();
          }}
        />
      )}
    </div>
  );
}

// The alert message starts with the host name, which the row already shows.
function shortAlert(a: DashAlert, host?: DashHost): string {
  let m = a.message.trim();
  for (const n of [a.name, host?.display_name, host?.name]) {
    if (n && m.startsWith(n)) {
      m = m.slice(n.length).trim();
      break;
    }
  }
  return m;
}

function AlertRow({ alert, host, onOpen }: { alert: DashAlert; host?: DashHost; onOpen: () => void }) {
  const sev = alert.severity === 'critical' ? 'crit' : 'warn';
  return (
    <li>
      <button type="button" className={`db-alert ${sev}`} onClick={onOpen}>
        <span className={`db-badge ${sev}`}>{sev === 'crit' ? '紅' : '黃'}</span>
        <span className="db-alert-body">
          <span className="db-alert-host">{host?.display_name || alert.name}</span>
          <span className="db-alert-msg">{shortAlert(alert, host)}</span>
        </span>
        <ChevronRight size={18} aria-hidden="true" />
      </button>
    </li>
  );
}

function HostTile({ host, settings, onOpen }: { host: DashHost; settings: DashSettings; onOpen: () => void }) {
  const m = host.metrics;
  const reason = host.reasons[0]?.text;
  return (
    <button
      type="button"
      className={`db-tile ${host.level}`}
      onClick={onOpen}
      aria-label={`${host.display_name}，${LEVEL_LABEL[host.level]}${reason ? `，${reason}` : ''}，查看詳情`}
    >
      <span className="db-tile-head">
        <span className="db-tile-name">{host.display_name}</span>
        <span className={`db-badge ${host.level}`}>{LEVEL_LABEL[host.level]}</span>
      </span>
      {reason && <span className="db-tile-reason">{reason}{host.reasons.length > 1 ? ` 等 ${host.reasons.length} 項` : ''}</span>}
      <span className="db-tile-metrics">
        <Metric label="load/核" value={fmtNum(m?.load_per_core)} lvl={metricLevel(m?.load_per_core, settings.load_per_core_warn, settings.load_per_core_crit)} />
        <Metric label="CPU" value={fmtPct(m?.cpu_pct)} lvl={metricLevel(m?.cpu_pct, settings.cpu_busy_pct)} />
        <Metric label="記憶體" value={fmtPct(host.mem_used_pct)} lvl={metricLevel(host.mem_used_pct, settings.mem_warn_pct)} />
        <Metric label="磁碟" value={fmtPct(host.disk_max?.pct)} lvl={metricLevel(host.disk_max?.pct, settings.disk_warn_pct, settings.disk_crit_pct)} />
      </span>
      {host.known_issues.length > 0 && <span className="db-tile-known">已知：{host.known_issues[0]}</span>}
    </button>
  );
}

function Metric({ label, value, lvl }: { label: string; value: string; lvl: '' | 'warn' | 'crit' }) {
  return (
    <span className={`db-metric ${lvl}`}>
      <span className="db-metric-label">{label}</span>
      <span className="db-metric-value">{value}</span>
    </span>
  );
}

// ---------- detail ----------

function useDialog(onClose: () => void) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current;
    if (d && !d.open) d.showModal();
    const prev = document.activeElement as HTMLElement | null;
    return () => prev?.focus?.();
  }, []);
  const onCancel = (e: React.SyntheticEvent) => {
    e.preventDefault();
    onClose();
  };
  return { ref, onCancel };
}

function HostDetail({ host, settings, onClose }: { host: DashHost; settings: DashSettings; onClose: () => void }) {
  const { ref, onCancel } = useDialog(onClose);
  const [range, setRange] = useState<'1h' | '6h' | '24h'>('1h');
  const [points, setPoints] = useState<HistoryPoint[] | null>(null);
  const [histErr, setHistErr] = useState('');
  const m = host.metrics;

  useEffect(() => {
    let alive = true;
    setPoints(null);
    setHistErr('');
    getJSON<{ points: HistoryPoint[] }>(`/api/dashboard/hosts/${encodeURIComponent(host.host_id)}/history?range=${range}`)
      .then((r) => alive && setPoints(r.points))
      .catch((e) => {
        if (e instanceof AuthError) return goLogin();
        if (alive) setHistErr(e instanceof Error ? e.message : '讀取趨勢失敗');
      });
    return () => {
      alive = false;
    };
  }, [host.host_id, range]);

  const titleId = `db-detail-${host.host_id}`;
  const services = Object.entries(m?.services ?? {})
    .filter(([, st]) => st !== 'not_installed' && st !== 'unknown')
    .sort(([a], [b]) => a.localeCompare(b));
  return (
    <dialog ref={ref} className="db-dialog" aria-labelledby={titleId} onCancel={onCancel}>
      <div className="db-dialog-head">
        <div>
          <h2 id={titleId}>{host.display_name}</h2>
          <div className="db-sub">
            {host.address}・{host.group || '未分組'}・資料 {fmtClock(host.collected_at)}
            {host.age_sec != null && `（${host.age_sec} 秒前）`}
          </div>
        </div>
        <button type="button" className="db-icon-btn" onClick={onClose} aria-label="關閉">
          <X size={22} aria-hidden="true" />
        </button>
      </div>
      <div className="db-dialog-body">
        <p className={`db-level-line ${host.level}`}>
          狀態：<strong>{LEVEL_LABEL[host.level]}</strong>
          {host.maintenance_reason && `（${host.maintenance_reason}）`}
        </p>

        {host.known_issues.length > 0 && (
          <div className="db-block known">
            <h3>已知事項</h3>
            <ul>{host.known_issues.map((k, i) => <li key={i}>{k}</li>)}</ul>
          </div>
        )}

        <div className="db-block">
          <h3>初步診斷與建議</h3>
          {host.diagnosis.length === 0 ? (
            <p className="db-muted">目前沒有異常。</p>
          ) : (
            <ul className="db-diag">
              {host.diagnosis.map((d, i) => (
                <li key={i} className={d.level}>
                  <span className="db-visually-hidden">{d.level === 'crit' ? '嚴重：' : '注意：'}</span>
                  {d.text}
                </li>
              ))}
            </ul>
          )}
        </div>

        <div className="db-block">
          <div className="db-block-head">
            <h3>趨勢</h3>
            <div className="db-seg" role="group" aria-label="時間範圍">
              {(['1h', '6h', '24h'] as const).map((r) => (
                <button key={r} type="button" aria-pressed={range === r} onClick={() => setRange(r)}>
                  {r === '1h' ? '1 小時' : r === '6h' ? '6 小時' : '24 小時'}
                </button>
              ))}
            </div>
          </div>
          {histErr && <p className="db-muted">{histErr}</p>}
          {!points && !histErr && <p className="db-muted">載入中…</p>}
          {points && (
            <>
              <Spark label="load/核" points={points} pick={(p) => p.load_per_core} warn={settings.load_per_core_warn} crit={settings.load_per_core_crit} fmt={(v) => v.toFixed(2)} />
              <Spark label="CPU %" points={points} pick={(p) => p.cpu_pct} warn={settings.cpu_busy_pct} fmt={(v) => `${v.toFixed(0)}%`} max={100} />
              <Spark label="iowait %" points={points} pick={(p) => p.iowait_pct} warn={settings.iowait_warn_pct} fmt={(v) => `${v.toFixed(1)}%`} />
              <Spark label="記憶體 %" points={points} pick={(p) => p.mem_used_pct} warn={settings.mem_warn_pct} fmt={(v) => `${v.toFixed(0)}%`} max={100} />
            </>
          )}
        </div>

        <div className="db-block">
          <h3>CPU 與負載</h3>
          <dl className="db-kv">
            <dt>load 1/5/15</dt>
            <dd>{fmtNum(m?.load1)} / {fmtNum(m?.load5)} / {fmtNum(m?.load15)}（{m?.cpu_count ?? '—'} 核）</dd>
            <dt>load/核</dt>
            <dd>{fmtNum(m?.load_per_core)}</dd>
            <dt>CPU</dt>
            <dd>{fmtPct(m?.cpu_pct)}</dd>
            <dt>iowait</dt>
            <dd>{fmtPct(m?.iowait_pct)}</dd>
            <dt>開機時間</dt>
            <dd>{m?.uptime_sec != null ? fmtDuration(m.uptime_sec) : '—'}</dd>
          </dl>
        </div>

        <div className="db-block">
          <h3>記憶體</h3>
          <dl className="db-kv">
            <dt>記憶體</dt>
            <dd>{fmtPct(host.mem_used_pct)}（{fmtBytes(m?.mem_used_bytes)} / {fmtBytes(m?.mem_total_bytes)}）</dd>
            <dt>swap</dt>
            <dd>{m?.swap_total_bytes ? `${fmtPct(host.swap_used_pct)}（${fmtBytes(m?.swap_used_bytes)} / ${fmtBytes(m?.swap_total_bytes)}）` : '未使用'}</dd>
          </dl>
        </div>

        <div className="db-block">
          <h3>磁碟</h3>
          {(m?.disks ?? []).length === 0 ? (
            <p className="db-muted">沒有資料。</p>
          ) : (
            <ul className="db-disks">
              {(m?.disks ?? []).map((d) => {
                const lvl = metricLevel(d.pct, settings.disk_warn_pct, settings.disk_crit_pct);
                return (
                  <li key={d.mount}>
                    <div className="db-disk-row">
                      <span className="db-disk-mount">{d.mount}</span>
                      <span className={`db-disk-pct ${lvl}`}>{fmtPct(d.pct)}</span>
                    </div>
                    <div className="db-bar" aria-hidden="true">
                      <span className={lvl} style={{ width: `${Math.min(100, d.pct ?? 0)}%` }} />
                    </div>
                    <div className="db-muted db-small">
                      {fmtBytes(d.used_bytes)} / {fmtBytes(d.total_bytes)}・{d.fstype}
                    </div>
                  </li>
                );
              })}
            </ul>
          )}
          <p className="db-muted db-small">唯讀快照掛載（.snapshot）不列入顯示與告警。</p>
        </div>

        <div className="db-block">
          <h3>服務</h3>
          {(m?.failed_units ?? []).length > 0 && (
            <p className="db-warn-text">失敗的 systemd 服務：{(m?.failed_units ?? []).join('、')}</p>
          )}
          {services.length === 0 ? (
            <p className="db-muted">沒有關鍵服務資料。</p>
          ) : (
            <ul className="db-services">
              {services.map(([name, st]) => (
                <li key={name} className={st === 'active' ? 'ok' : st === 'failed' ? 'warn' : 'idle'}>
                  {name}：{SERVICE_LABEL[st] ?? st}
                </li>
              ))}
            </ul>
          )}
          {m?.reboot_required && <p className="db-warn-text">主機提示需要重新開機。</p>}
        </div>

        {(m?.top_processes ?? []).length > 0 && (
          <div className="db-block">
            <h3>最忙的程序</h3>
            <ul className="db-procs">
              {(m?.top_processes ?? []).slice(0, 5).map((p) => (
                <li key={p.pid}>
                  <span>{p.comm}</span>
                  <span>
                    CPU {p.cpu_pct.toFixed(0)}%・{fmtBytes(p.rss_bytes)}
                  </span>
                </li>
              ))}
            </ul>
          </div>
        )}

        {host.error && (
          <div className="db-block">
            <h3>收集錯誤</h3>
            <p className="db-warn-text">{host.error}</p>
          </div>
        )}
      </div>
    </dialog>
  );
}

function Spark({
  label,
  points,
  pick,
  warn,
  crit,
  fmt,
  max,
}: {
  label: string;
  points: HistoryPoint[];
  pick: (p: HistoryPoint) => number | null;
  warn?: number;
  crit?: number;
  fmt: (v: number) => string;
  max?: number;
}) {
  const vals = points.map(pick);
  const nums = vals.filter((v): v is number => v != null);
  if (nums.length === 0) {
    return (
      <div className="db-spark">
        <span className="db-spark-label">{label}</span>
        <span className="db-muted db-small">沒有資料</span>
      </div>
    );
  }
  const W = 300;
  const H = 56;
  const top = Math.max(max ?? 0, ...nums, crit ?? warn ?? 0) * 1.05 || 1;
  const x = (i: number) => (vals.length <= 1 ? W : (i / (vals.length - 1)) * W);
  const y = (v: number) => H - (v / top) * H;
  let d = '';
  vals.forEach((v, i) => {
    if (v == null) return;
    d += `${d && vals[i - 1] != null ? 'L' : 'M'}${x(i).toFixed(1)},${y(v).toFixed(1)}`;
  });
  const last = nums[nums.length - 1];
  const peak = Math.max(...nums);
  const lvl = metricLevel(last, warn ?? Infinity, crit);
  return (
    <div className="db-spark">
      <div className="db-spark-head">
        <span className="db-spark-label">{label}</span>
        <span className={`db-spark-val ${lvl}`}>
          現在 {fmt(last)}・最高 {fmt(peak)}
        </span>
      </div>
      <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" role="img" aria-label={`${label}：現在 ${fmt(last)}，區間最高 ${fmt(peak)}`}>
        {warn != null && warn < top && <line x1="0" x2={W} y1={y(warn)} y2={y(warn)} className="db-th warn" />}
        {crit != null && crit < top && <line x1="0" x2={W} y1={y(crit)} y2={y(crit)} className="db-th crit" />}
        <path d={d} className={`db-line ${lvl}`} />
      </svg>
    </div>
  );
}

// ---------- settings ----------

function linesToList(s: string) {
  return s
    .split(/\n/)
    .map((v) => v.trim())
    .filter(Boolean);
}

function SettingsDialog({ onClose, onSaved }: { onClose: () => void; onSaved: () => void }) {
  const { ref, onCancel } = useDialog(onClose);
  const [s, setS] = useState<DashSettings | null>(null);
  const [groups, setGroups] = useState<string[]>([]);
  const [hidden, setHidden] = useState('');
  const [known, setKnown] = useState('');
  const [err, setErr] = useState('');
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    getJSON<{ settings: DashSettings; monitored_groups: string[] }>('/api/dashboard/settings')
      .then((r) => {
        setS(r.settings);
        setGroups(r.monitored_groups);
        setHidden(r.settings.hidden_hosts.join('\n'));
        setKnown(r.settings.known_issues.map((k) => `${k.match} | ${k.note}`).join('\n'));
      })
      .catch((e) => {
        if (e instanceof AuthError) return goLogin();
        setErr(e instanceof Error ? e.message : '讀取設定失敗');
      });
  }, []);

  const num = (k: keyof DashSettings) => ({
    value: String(s?.[k] ?? ''),
    onChange: (e: React.ChangeEvent<HTMLInputElement>) => s && setS({ ...s, [k]: Number(e.target.value) }),
  });

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!s) return;
    const known_issues: KnownIssue[] = [];
    for (const line of linesToList(known)) {
      const i = line.indexOf('|');
      if (i <= 0) {
        setErr(`已知事項格式為「主機關鍵字 | 說明」：${line}`);
        return;
      }
      known_issues.push({ match: line.slice(0, i).trim(), note: line.slice(i + 1).trim() });
    }
    setSaving(true);
    setErr('');
    try {
      await getJSON('/api/dashboard/settings', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ...s, hidden_hosts: linesToList(hidden), known_issues }),
      });
      onSaved();
    } catch (e2) {
      if (e2 instanceof AuthError) return goLogin();
      setErr(e2 instanceof Error ? e2.message : '儲存失敗');
    } finally {
      setSaving(false);
    }
  };

  const toggleGroup = (g: string) => {
    if (!s) return;
    const has = s.groups.includes(g);
    setS({ ...s, groups: has ? s.groups.filter((x) => x !== g) : [...s.groups, g] });
  };

  return (
    <dialog ref={ref} className="db-dialog" aria-labelledby="db-settings-h" onCancel={onCancel}>
      <form onSubmit={save}>
        <div className="db-dialog-head">
          <h2 id="db-settings-h">儀表板設定</h2>
          <button type="button" className="db-icon-btn" onClick={onClose} aria-label="關閉">
            <X size={22} aria-hidden="true" />
          </button>
        </div>
        <div className="db-dialog-body">
          {err && (
            <div className="db-notice bad" role="alert">
              {err}
            </div>
          )}
          {!s ? (
            <p className="db-muted">載入中…</p>
          ) : (
            <>
              <fieldset className="db-fieldset">
                <legend>要顯示的分組</legend>
                <p className="db-muted db-small">都不勾＝顯示所有已監測的分組。勾選上層分組會包含其下的子分組。</p>
                {groups.length === 0 && <p className="db-muted">目前沒有被監測的分組。</p>}
                {groups.map((g) => (
                  <label key={g} className="db-check">
                    <input type="checkbox" checked={s.groups.includes(g)} onChange={() => toggleGroup(g)} />
                    {g}
                  </label>
                ))}
                {s.groups
                  .filter((g) => !groups.includes(g))
                  .map((g) => (
                    <label key={g} className="db-check">
                      <input type="checkbox" checked onChange={() => toggleGroup(g)} />
                      {g}（目前沒有被監測）
                    </label>
                  ))}
              </fieldset>

              <fieldset className="db-fieldset">
                <legend>門檻</legend>
                <div className="db-form-grid">
                  <label>
                    磁碟黃燈（%）
                    <input type="number" min={1} max={100} step={1} inputMode="decimal" {...num('disk_warn_pct')} />
                  </label>
                  <label>
                    磁碟紅燈（%）
                    <input type="number" min={1} max={100} step={1} inputMode="decimal" {...num('disk_crit_pct')} />
                  </label>
                  <label>
                    load/核 黃燈
                    <input type="number" min={0.1} step={0.1} inputMode="decimal" {...num('load_per_core_warn')} />
                  </label>
                  <label>
                    load/核 紅燈
                    <input type="number" min={0.1} step={0.1} inputMode="decimal" {...num('load_per_core_crit')} />
                  </label>
                  <label>
                    iowait 偏高（%）
                    <input type="number" min={1} max={100} step={1} inputMode="decimal" {...num('iowait_warn_pct')} />
                  </label>
                  <label>
                    CPU 忙碌（%）
                    <input type="number" min={1} max={100} step={1} inputMode="decimal" {...num('cpu_busy_pct')} />
                  </label>
                  <label>
                    記憶體黃燈（%）
                    <input type="number" min={1} max={100} step={1} inputMode="decimal" {...num('mem_warn_pct')} />
                  </label>
                  <label>
                    更新間隔（秒）
                    <input type="number" min={15} max={300} step={5} inputMode="numeric" {...num('refresh_sec')} />
                  </label>
                </div>
                <p className="db-muted db-small">這些門檻只影響儀表板的燈號；告警本身仍依「即時監測」的門檻。</p>
              </fieldset>

              <label className="db-field">
                不顯示的主機（每行一個：主機名稱、IP 或 IP:port）
                <textarea rows={3} value={hidden} onChange={(e) => setHidden(e.target.value)} />
              </label>

              <label className="db-field">
                已知事項（每行「主機關鍵字 | 說明」，關鍵字比對主機名稱或 IP）
                <textarea rows={4} value={known} onChange={(e) => setKnown(e.target.value)} placeholder="例：nas-01 | 每晚 02:00 備份，load 偏高屬正常" />
              </label>
            </>
          )}
        </div>
        <div className="db-dialog-foot">
          <button type="button" className="db-btn" onClick={onClose}>
            取消
          </button>
          <button type="submit" className="db-btn primary" disabled={!s || saving}>
            {saving ? '儲存中…' : '儲存'}
          </button>
        </div>
      </form>
    </dialog>
  );
}
