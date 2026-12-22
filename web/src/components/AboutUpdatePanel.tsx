import { useState } from 'react';
import { ExternalLink, RefreshCw } from 'lucide-react';
import { api } from '../api';
import type { UpdateStatus } from '../types';

// 「關於與更新」：顯示目前版本，與 GitHub 上的最新 commit 比對。只通知，不會自動下載或安裝。

function fmtDate(iso: string | null | undefined): string {
  if (!iso) return '—';
  const d = new Date(iso);
  return Number.isNaN(d.getTime())
    ? iso
    : d.toLocaleString('zh-TW', { hour12: false, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' });
}

function statusText(s: UpdateStatus): { tone: 'ok' | 'warn' | 'muted' | 'bad'; text: string } {
  switch (s.status) {
    case 'up_to_date':
      return { tone: 'ok', text: '目前已是最新版本。' };
    case 'update_available':
      return { tone: 'warn', text: `GitHub 上有 ${s.behind} 個新的更新。` };
    case 'local_newer':
      return { tone: 'muted', text: `這個版本比 GitHub 還新（有 ${s.ahead} 個尚未推上 GitHub 的 commit）。` };
    case 'unknown_commit':
      return { tone: 'muted', text: '目前的版本不在 GitHub 上（可能是本機尚未推送的 commit），無法比對差異。' };
    case 'no_version':
      return { tone: 'muted', text: '這個執行檔沒有記錄版本（不是在 git 專案資料夾內編譯），無法比對。' };
    case 'disabled':
      return { tone: 'muted', text: '已關閉檢查更新（WEBTERM_UPDATE_CHECK=false）。' };
    case 'unchecked':
      return { tone: 'muted', text: '尚未檢查。' };
    default:
      return { tone: 'bad', text: `檢查失敗：${s.error || '未知錯誤'}` };
  }
}

interface Props {
  status: UpdateStatus | null;
  onStatus: (s: UpdateStatus) => void;
}

export function AboutUpdatePanel({ status, onStatus }: Props) {
  const [checking, setChecking] = useState(false);
  const [notice, setNotice] = useState('');

  const checkNow = async () => {
    setChecking(true);
    setNotice('');
    try {
      const s = await api.checkUpdateNow();
      onStatus(s);
      setNotice(s.notice || '');
    } catch (err) {
      setNotice(err instanceof Error ? err.message : '檢查失敗');
    } finally {
      setChecking(false);
    }
  };

  if (!status) return <p className="hint-text">載入中…</p>;
  const cur = status.current;
  const st = statusText(status);
  const toneColor = { ok: 'var(--success)', warn: 'var(--warning)', muted: 'var(--text-secondary)', bad: 'var(--danger)' }[st.tone];

  return (
    <div className="about-panel">
      <h2>目前版本</h2>
      <dl className="about-kv">
        <dt>版本（commit）</dt>
        <dd>
          {cur.short ? (
            <a href={`${status.repo_url}/commit/${cur.commit}`} target="_blank" rel="noopener noreferrer">
              <code>{cur.short}</code>
            </a>
          ) : (
            '未記錄'
          )}
          {cur.modified && <span className="about-tag">含本機未提交的修改</span>}
        </dd>
        <dt>commit 時間</dt>
        <dd>{fmtDate(cur.commit_time)}</dd>
        <dt>GitHub 專案</dt>
        <dd>
          <a href={status.repo_url} target="_blank" rel="noopener noreferrer">
            {status.repo}
          </a>
          （{status.branch} 分支）
        </dd>
      </dl>

      <h2>檢查更新</h2>
      <p role="status" style={{ color: toneColor, fontWeight: 600, margin: '0 0 6px' }}>
        {st.text}
      </p>
      <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
        {status.enabled && (
          <button type="button" className="btn btn-sm" onClick={() => void checkNow()} disabled={checking}>
            <RefreshCw size={14} aria-hidden="true" />
            {checking ? '檢查中…' : '立即檢查'}
          </button>
        )}
        <span className="hint-text" style={{ fontSize: 12 }}>
          上次檢查：{fmtDate(status.checked_at)}（每 6 小時自動檢查一次）
        </span>
      </div>
      {notice && (
        <p className="hint-text" style={{ fontSize: 12 }}>
          {notice}
        </p>
      )}

      {status.latest && status.status !== 'update_available' && status.status !== 'up_to_date' && (
        <p className="hint-text" style={{ fontSize: 13 }}>
          GitHub 最新：<code>{status.latest.short}</code> {status.latest.message}（{fmtDate(status.latest.date)}）
        </p>
      )}

      {status.status === 'update_available' && (
        <>
          <h2>新版內容（新的在上）</h2>
          <ul className="about-commits">
            {status.commits.map((c) => (
              <li key={c.sha}>
                <span className="about-commit-msg">{c.message}</span>
                <span className="hint-text" style={{ fontSize: 12 }}>
                  {fmtDate(c.date)}・
                  <a href={c.url} target="_blank" rel="noopener noreferrer">
                    <code>{c.short}</code>
                  </a>
                </span>
              </li>
            ))}
          </ul>
          {status.behind > status.commits.length && (
            <p className="hint-text" style={{ fontSize: 12 }}>
              只列出最近 {status.commits.length} 筆。
            </p>
          )}
          {status.compare_url && (
            <p>
              <a href={status.compare_url} target="_blank" rel="noopener noreferrer">
                在 GitHub 查看完整差異 <ExternalLink size={12} aria-hidden="true" />
              </a>
            </p>
          )}

          <h2>如何更新</h2>
          <ol className="about-steps">
            <li>
              Windows：在 WebTerm 專案資料夾執行 <code>git pull</code>，再按工作匣的「重新編譯並更新」。
            </li>
            <li>
              Linux：在原始碼資料夾 <code>git pull</code> 後執行 <code>build-linux.ps1</code>（或 <code>go build</code>），以新執行檔覆蓋並重新啟動服務；<code>data/</code> 目錄請保留。
            </li>
          </ol>
          {cur.modified && (
            <p className="hint-text" style={{ fontSize: 12 }}>
              目前版本含本機未提交的修改，<code>git pull</code> 前請先 commit 或 stash，以免衝突。
            </p>
          )}
        </>
      )}
    </div>
  );
}
