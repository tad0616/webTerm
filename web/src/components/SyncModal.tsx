import { useEffect, useId, useMemo, useRef, useState } from 'react';
import {
  AlertCircle,
  ArrowLeft,
  ArrowRight,
  CheckCircle2,
  Play,
  RefreshCw,
  Square,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api';
import type { LocalFilePaneHandle, LocalWalkFile } from './LocalFilePane';

export type SyncStrategy = 'update' | 'mirror' | 'twoway';
export type SyncAction = 'upload' | 'download' | 'delete-remote';

interface SyncPlanItem {
  relPath: string;
  reason: string;
  action: SyncAction;
  checked: boolean;
  localSize?: number;
  remoteSize?: number;
  localFile?: LocalWalkFile;
  remotePath?: string;
}

interface SyncModalProps {
  open: boolean;
  hostId?: number;
  remoteCwd: string;
  localLabel: string;
  localPaneRef: React.RefObject<LocalFilePaneHandle | null>;
  onClose: () => void;
  onSyncComplete: () => Promise<void>;
}

function formatBytes(bytes?: number): string {
  if (bytes === undefined) return '—';
  if (bytes < 1024) return `${bytes} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let val = bytes / 1024;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val.toFixed(val >= 100 ? 0 : 1)} ${units[idx]}`;
}

function joinPosix(dir: string, rel: string): string {
  if (!dir || dir === '/') return `/${rel}`;
  return `${dir.replace(/\/+$/, '')}/${rel}`;
}

export function SyncModal({
  open,
  hostId,
  remoteCwd,
  localLabel,
  localPaneRef,
  onClose,
  onSyncComplete,
}: SyncModalProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const cancelRef = useRef(false);

  const [strategy, setStrategy] = useState<SyncStrategy>('update');
  const [excludeText, setExcludeText] = useState<string>(
    () =>
      localStorage.getItem('webterm_sync_exclude') ||
      '.git, node_modules, *.log, .DS_Store, Thumbs.db'
  );
  const [scanning, setScanning] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [hasScanned, setHasScanned] = useState(false);
  const [sameCount, setSameCount] = useState(0);
  const [items, setItems] = useState<SyncPlanItem[]>([]);
  const [progress, setProgress] = useState<{ done: number; total: number; current: string } | null>(
    null
  );
  const [error, setError] = useState('');
  const [summary, setSummary] = useState('');

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (open) {
      setError('');
      setSummary('');
      setProgress(null);
      setHasScanned(false);
      setItems([]);
      setSameCount(0);
      cancelRef.current = false;
      if (!dialog.open) {
        dialog.showModal();
      }
    } else if (dialog.open) {
      dialog.close();
    }
  }, [open]);

  const handleClose = (e: React.SyntheticEvent<HTMLDialogElement>) => {
    if (e.target !== dialogRef.current) return;
    if (syncing) return;
    if (dialogRef.current) {
      dialogRef.current.returnValue = '';
    }
    onClose();
  };

  const handleCompare = async () => {
    if (!hostId || !remoteCwd || !localPaneRef.current?.hasDirectory()) return;
    setScanning(true);
    setError('');
    setSummary('');
    setProgress(null);
    setHasScanned(false);

    const excludes = excludeText
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);

    try {
      const [localRes, remoteRes] = await Promise.all([
        localPaneRef.current.walkTree(excludes),
        api.sftpWalk(hostId, remoteCwd, excludes),
      ]);

      const localMap = new Map<string, LocalWalkFile>();
      for (const f of localRes.files) localMap.set(f.relPath, f);

      const remoteMap = new Map<
        string,
        { rel_path: string; remote_path: string; size: number; mod_time_ms: number }
      >();
      for (const f of remoteRes.files) remoteMap.set(f.rel_path, f);

      const allPaths = Array.from(new Set([...localMap.keys(), ...remoteMap.keys()])).sort((a, b) =>
        a.toLowerCase().localeCompare(b.toLowerCase())
      );

      const plan: SyncPlanItem[] = [];
      let identical = 0;

      for (const rel of allPaths) {
        const l = localMap.get(rel);
        const r = remoteMap.get(rel);

        if (l && !r) {
          plan.push({
            relPath: rel,
            reason: '本地新增',
            action: 'upload',
            checked: true,
            localSize: l.size,
            localFile: l,
          });
          continue;
        }

        if (!l && r) {
          if (strategy === 'mirror') {
            plan.push({
              relPath: rel,
              reason: '僅遠端存在（鏡像刪除）',
              action: 'delete-remote',
              checked: true,
              remoteSize: r.size,
              remotePath: r.remote_path,
            });
          } else if (strategy === 'twoway') {
            plan.push({
              relPath: rel,
              reason: '僅遠端存在',
              action: 'download',
              checked: true,
              remoteSize: r.size,
              remotePath: r.remote_path,
            });
          } else {
            // Update mode keeps remote-only files untouched
            identical++;
          }
          continue;
        }

        if (l && r) {
          if (l.size === r.size) {
            identical++;
            continue;
          }
          if (strategy === 'twoway' && r.mod_time_ms > l.modTimeMs + 2000) {
            plan.push({
              relPath: rel,
              reason: '大小不同（遠端較新）',
              action: 'download',
              checked: true,
              localSize: l.size,
              remoteSize: r.size,
              localFile: l,
              remotePath: r.remote_path,
            });
          } else {
            plan.push({
              relPath: rel,
              reason: '大小不同',
              action: 'upload',
              checked: true,
              localSize: l.size,
              remoteSize: r.size,
              localFile: l,
              remotePath: r.remote_path,
            });
          }
        }
      }

      setItems(plan);
      setSameCount(identical);
      setHasScanned(true);
    } catch (err) {
      setError(err instanceof Error ? err.message : '掃描比對失敗');
    } finally {
      setScanning(false);
    }
  };

  const toggleItem = (relPath: string) => {
    setItems((prev) =>
      prev.map((it) => (it.relPath === relPath ? { ...it, checked: !it.checked } : it))
    );
  };

  const toggleAll = (checked: boolean) => {
    setItems((prev) => prev.map((it) => ({ ...it, checked })));
  };

  const checkedItems = useMemo(() => items.filter((i) => i.checked), [items]);
  const counts = useMemo(() => {
    let up = 0;
    let down = 0;
    let del = 0;
    for (const it of checkedItems) {
      if (it.action === 'upload') up++;
      else if (it.action === 'download') down++;
      else del++;
    }
    return { up, down, del };
  }, [checkedItems]);

  const handleExecuteSync = async () => {
    if (!hostId || !remoteCwd || !localPaneRef.current || checkedItems.length === 0) return;
    setSyncing(true);
    setError('');
    setSummary('');
    cancelRef.current = false;

    const total = checkedItems.length;
    let done = 0;
    let uploaded = 0;
    let downloaded = 0;
    let deleted = 0;

    try {
      for (const item of checkedItems) {
        if (cancelRef.current) break;
        setProgress({ done, total, current: item.relPath });

        if (item.action === 'upload' && item.localFile) {
          const f = await item.localFile.getFile();
          await api.sftpUploadRelative(hostId, remoteCwd, [
            { file: f, relPath: item.relPath },
          ]);
          uploaded++;
        } else if (item.action === 'download' && item.remotePath) {
          const res = await fetch(api.sftpDownloadUrl(hostId, item.remotePath), {
            credentials: 'same-origin',
          });
          if (!res.ok) {
            const data = await res.json().catch(() => ({}));
            throw new Error(data.error || `下載 ${item.relPath} 失敗 (${res.status})`);
          }
          await localPaneRef.current.writeRemoteStreamAt(item.relPath, res);
          downloaded++;
        } else if (item.action === 'delete-remote') {
          await api.sftpDelete(hostId, item.remotePath || joinPosix(remoteCwd, item.relPath));
          deleted++;
        }

        done++;
        setProgress({ done, total, current: item.relPath });
      }

      await onSyncComplete();
      const parts: string[] = [];
      if (uploaded > 0) parts.push(`上傳 ${uploaded} 檔`);
      if (downloaded > 0) parts.push(`下載 ${downloaded} 檔`);
      if (deleted > 0) parts.push(`刪除遠端 ${deleted} 檔`);
      setSummary(
        cancelRef.current
          ? `已手動停止同步（已完成：${parts.join('、') || '0 筆'}）`
          : `同步完成！（${parts.join('、')}）`
      );
      setItems((prev) => prev.filter((it) => !it.checked));
    } catch (err) {
      setError(err instanceof Error ? err.message : '同步執行中發生錯誤');
    } finally {
      setSyncing(false);
    }
  };

  const pct = progress && progress.total > 0 ? Math.round((progress.done / progress.total) * 100) : 0;

  return (
    <dialog
      ref={dialogRef}
      className="wt-dialog sync-modal-dialog"
      aria-labelledby={titleId}
      onClose={handleClose}
    >
      <div className="dialog-header">
        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
          <h1 id={titleId}>FreeFileSync 多層目錄比對同步</h1>
        </div>
        <button
          type="button"
          className="btn-icon"
          aria-label="關閉視窗"
          disabled={syncing}
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </div>

      <div className="dialog-body" style={{ flex: 1, minHeight: 0 }}>
        <div className="sync-endpoints">
          <div className="sync-ep-box">
            <span className="sftp-pane-badge">本地</span>
            <code title={localLabel}>{localLabel}</code>
          </div>
          <span style={{ color: 'var(--text-muted)', fontWeight: 700 }}>⇄</span>
          <div className="sync-ep-box">
            <span className="sftp-pane-badge sftp-pane-badge-remote">遠端</span>
            <code title={remoteCwd}>{remoteCwd}</code>
          </div>
        </div>

        <div className="sync-config-row">
          <div className="field" style={{ flex: '1 1 240px' }}>
            <label htmlFor="sync-strategy">同步模式</label>
            <select
              id="sync-strategy"
              value={strategy}
              disabled={scanning || syncing}
              onChange={(e) => {
                setStrategy(e.target.value as SyncStrategy);
                setHasScanned(false);
              }}
            >
              <option value="update">更新（本地 → 遠端，不刪遠端多餘檔）</option>
              <option value="mirror">鏡像（本地 → 遠端，刪除遠端多餘檔）</option>
              <option value="twoway">雙向同步（本地 ⇄ 遠端，較新覆蓋較舊）</option>
            </select>
          </div>

          <div className="field" style={{ flex: '2 1 280px' }}>
            <label htmlFor="sync-exclude">排除規則（支援 *、? 萬用符號，逗號分隔）</label>
            <input
              id="sync-exclude"
              type="text"
              placeholder=".git, node_modules, *.log, cache/*"
              disabled={scanning || syncing}
              value={excludeText}
              onChange={(e) => {
                setExcludeText(e.target.value);
                localStorage.setItem('webterm_sync_exclude', e.target.value);
              }}
            />
          </div>

          <div style={{ alignSelf: 'flex-end' }}>
            <button
              type="button"
              className="btn btn-primary"
              disabled={scanning || syncing}
              onClick={() => void handleCompare()}
            >
              <RefreshCw size={15} className={scanning ? 'spin' : ''} />
              {scanning ? '掃描比對中...' : '開始比對'}
            </button>
          </div>
        </div>

        {error && (
          <div className="alert-error" style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <AlertCircle size={16} style={{ flexShrink: 0 }} />
            <span>{error}</span>
          </div>
        )}

        {summary && (
          <div className="import-summary">
            <CheckCircle2 size={16} style={{ color: 'var(--success)', flexShrink: 0 }} />
            <span>{summary}</span>
          </div>
        )}

        {progress && syncing && (
          <div className="sync-progress-box">
            <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12 }}>
              <span className="mono" style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                正在處理：{progress.current}
              </span>
              <span className="mono">
                {progress.done} / {progress.total} ({pct}%)
              </span>
            </div>
            <div className="sync-progress-track">
              <div className="sync-progress-fill" style={{ width: `${pct}%` }} />
            </div>
          </div>
        )}

        {hasScanned && (
          <>
            <div className="sync-stats-bar">
              <span>
                比對完成：差異 <strong>{items.length}</strong> 筆、已一致{' '}
                <strong>{sameCount}</strong> 筆
              </span>
              <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
                {counts.up > 0 && <span className="badge-merge">→ 上傳 {counts.up}</span>}
                {counts.down > 0 && <span className="badge-new">← 下載 {counts.down}</span>}
                {counts.del > 0 && <span className="badge-dup">✕ 刪遠端 {counts.del}</span>}
              </div>
            </div>

            {items.length === 0 ? (
              <div className="sidebar-empty">
                左右整個目錄樹已完全一致，沒有需要同步的差異項目！
              </div>
            ) : (
              <div className="import-table-wrap" style={{ flex: 1, maxHeight: 'none' }}>
                <table className="import-table">
                  <thead>
                    <tr>
                      <th style={{ width: 28 }}>
                        <input
                          type="checkbox"
                          aria-label="全選差異項目"
                          checked={items.length > 0 && checkedItems.length === items.length}
                          onChange={(e) => toggleAll(e.target.checked)}
                          disabled={syncing}
                        />
                      </th>
                      <th>相對路徑</th>
                      <th>本地大小</th>
                      <th>動作</th>
                      <th>遠端大小</th>
                      <th>原因</th>
                    </tr>
                  </thead>
                  <tbody>
                    {items.map((it) => (
                      <tr key={it.relPath}>
                        <td>
                          <input
                            type="checkbox"
                            checked={it.checked}
                            disabled={syncing}
                            onChange={() => toggleItem(it.relPath)}
                          />
                        </td>
                        <td className="mono" style={{ maxWidth: 280, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }} title={it.relPath}>
                          {it.relPath}
                        </td>
                        <td className="mono">{formatBytes(it.localSize)}</td>
                        <td>
                          {it.action === 'upload' && (
                            <span className="badge-merge">
                              <ArrowRight size={11} style={{ verticalAlign: '-1px', marginRight: 2 }} />
                              上傳
                            </span>
                          )}
                          {it.action === 'download' && (
                            <span className="badge-new">
                              <ArrowLeft size={11} style={{ verticalAlign: '-1px', marginRight: 2 }} />
                              下載
                            </span>
                          )}
                          {it.action === 'delete-remote' && (
                            <span className="badge-dup">
                              <Trash2 size={11} style={{ verticalAlign: '-1px', marginRight: 2 }} />
                              刪遠端
                            </span>
                          )}
                        </td>
                        <td className="mono">{formatBytes(it.remoteSize)}</td>
                        <td className="hint-text">{it.reason}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </>
        )}
      </div>

      <div className="dialog-footer" style={{ justifyContent: 'space-between' }}>
        <div className="hint-text">
          {hasScanned && checkedItems.length > 0
            ? `已勾選 ${checkedItems.length} 筆待同步項目`
            : '請先點「開始比對」掃描多層子目錄差異'}
        </div>
        <div style={{ display: 'flex', gap: 8 }}>
          {syncing ? (
            <button
              type="button"
              className="btn btn-danger"
              onClick={() => {
                cancelRef.current = true;
              }}
            >
              <Square size={14} />
              停止同步
            </button>
          ) : (
            <>
              <button type="button" className="btn" onClick={onClose}>
                關閉
              </button>
              <button
                type="button"
                className="btn btn-primary"
                disabled={!hasScanned || checkedItems.length === 0}
                onClick={() => void handleExecuteSync()}
              >
                <Play size={14} />
                開始同步 ({checkedItems.length})
              </button>
            </>
          )}
        </div>
      </div>
    </dialog>
  );
}
