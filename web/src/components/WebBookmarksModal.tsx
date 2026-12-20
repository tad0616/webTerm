import { useCallback, useEffect, useId, useMemo, useRef, useState, type FormEvent } from 'react';
import {
  ExternalLink,
  Globe,
  Pencil,
  Plus,
  Search,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api';
import type { WebBookmark } from '../types';

interface WebBookmarksModalProps {
  open: boolean;
  onClose: () => void;
}

export function WebBookmarksModal({ open, onClose }: WebBookmarksModalProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const groupListId = useId();

  const [bookmarks, setBookmarks] = useState<WebBookmark[]>([]);
  const [query, setQuery] = useState('');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  const [editing, setEditing] = useState<WebBookmark | 'new' | null>(null);
  const [name, setName] = useState('');
  const [groupName, setGroupName] = useState('aaPanel');
  const [url, setUrl] = useState('');
  const [notes, setNotes] = useState('');
  const [saving, setSaving] = useState(false);

  const loadBookmarks = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const res = await api.listBookmarks();
      setBookmarks(res.bookmarks);
    } catch (err) {
      setError(err instanceof Error ? err.message : '無法讀取內網網頁書籤');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (open) {
      setEditing(null);
      setError('');
      void loadBookmarks();
      if (!dialog.open) {
        dialog.showModal();
      }
    } else if (dialog.open) {
      dialog.close();
    }
  }, [open, loadBookmarks]);

  const handleClose = (e: React.SyntheticEvent<HTMLDialogElement>) => {
    if (e.target !== dialogRef.current) return;
    if (dialogRef.current) {
      dialogRef.current.returnValue = '';
    }
    onClose();
  };

  const existingGroups = useMemo(() => {
    const set = new Set<string>(['aaPanel', '內網管理', '資料庫']);
    for (const b of bookmarks) {
      if (b.group_name) set.add(b.group_name);
    }
    return Array.from(set);
  }, [bookmarks]);

  const grouped = useMemo(() => {
    const q = query.trim().toLowerCase();
    const map = new Map<string, WebBookmark[]>();
    for (const b of bookmarks) {
      if (
        q &&
        !b.name.toLowerCase().includes(q) &&
        !b.url.toLowerCase().includes(q) &&
        !b.group_name.toLowerCase().includes(q)
      ) {
        continue;
      }
      const g = b.group_name || '內網管理';
      const arr = map.get(g) ?? [];
      arr.push(b);
      map.set(g, arr);
    }
    return Array.from(map.entries());
  }, [bookmarks, query]);

  const startCreate = () => {
    setEditing('new');
    setName('');
    setGroupName('aaPanel');
    setUrl('https://');
    setNotes('');
    setError('');
  };

  const startEdit = (bm: WebBookmark) => {
    setEditing(bm);
    setName(bm.name);
    setGroupName(bm.group_name || '內網管理');
    setUrl(bm.url);
    setNotes(bm.notes || '');
    setError('');
  };

  const handleSave = async (e: FormEvent) => {
    e.preventDefault();
    setError('');
    setSaving(true);
    try {
      const payload = {
        name: name.trim(),
        group_name: groupName.trim() || '內網管理',
        url: url.trim(),
        notes: notes.trim(),
      };
      if (editing === 'new') {
        await api.createBookmark(payload);
      } else if (editing) {
        await api.updateBookmark(editing.id, payload);
      }
      setEditing(null);
      await loadBookmarks();
    } catch (err) {
      setError(err instanceof Error ? err.message : '儲存失敗');
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async (bm: WebBookmark) => {
    if (!window.confirm(`確定要刪除書籤「${bm.name}」嗎？`)) return;
    setError('');
    try {
      await api.deleteBookmark(bm.id);
      await loadBookmarks();
    } catch (err) {
      setError(err instanceof Error ? err.message : '刪除失敗');
    }
  };

  const openViaProxy = (bm: WebBookmark) => {
    window.open(`/webproxy/launch/${bm.id}`, '_blank', 'noopener');
  };

  return (
    <dialog
      ref={dialogRef}
      className="wt-dialog"
      style={{ width: 'min(640px, calc(100vw - 24px))', maxHeight: 'calc(100dvh - 28px)' }}
      aria-labelledby={titleId}
      onClose={handleClose}
    >
      <div className="dialog-header">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <Globe size={18} style={{ color: 'var(--accent)' }} />
          <h1 id={titleId}>內網網頁代理 (aaPanel / 管理後台)</h1>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          {!editing && (
            <button type="button" className="btn btn-primary btn-sm" onClick={startCreate}>
              <Plus size={14} />
              新增網站
            </button>
          )}
          <button type="button" className="btn-icon" aria-label="關閉視窗" onClick={onClose}>
            <X size={18} />
          </button>
        </div>
      </div>

      <div className="dialog-body">
        <div className="import-tip">
          所有連線皆由辦公室電腦的 WebTerm 後端代理發出，可於家裡或手機直接瀏覽限辦公室網段的 aaPanel 或內網管理頁（自動支援自簽 HTTPS 憑證；建議一次只操作一個代理站台以免根路徑衝突）。
        </div>

        {error && <div className="alert-error">{error}</div>}

        {editing ? (
          <form onSubmit={handleSave} style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
            <div className="field-row">
              <div className="field">
                <label htmlFor="bm-name">網站名稱</label>
                <input
                  id="bm-name"
                  type="text"
                  required
                  autoFocus
                  placeholder="例如：aaPanel 192.168.1.20"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </div>
              <div className="field">
                <label htmlFor="bm-group">分組</label>
                <input
                  id="bm-group"
                  type="text"
                  list={groupListId}
                  value={groupName}
                  onChange={(e) => setGroupName(e.target.value)}
                />
                <datalist id={groupListId}>
                  {existingGroups.map((g) => (
                    <option key={g} value={g} />
                  ))}
                </datalist>
              </div>
            </div>

            <div className="field">
              <label htmlFor="bm-url">完整網址（含 Port 與安全入口路徑）</label>
              <input
                id="bm-url"
                type="url"
                required
                placeholder="https://192.168.1.20:8888/your_entry"
                value={url}
                onChange={(e) => setUrl(e.target.value)}
              />
            </div>

            <div className="field">
              <label htmlFor="bm-notes">備註（選填）</label>
              <input
                id="bm-notes"
                type="text"
                placeholder="例如：正式機寶塔面板"
                value={notes}
                onChange={(e) => setNotes(e.target.value)}
              />
            </div>

            <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
              <button type="button" className="btn" onClick={() => setEditing(null)}>
                取消
              </button>
              <button type="submit" className="btn btn-primary" disabled={saving}>
                {saving ? '儲存中...' : editing === 'new' ? '新增網站' : '儲存變更'}
              </button>
            </div>
          </form>
        ) : (
          <>
            <div className="search-box">
              <Search size={14} />
              <input
                type="search"
                placeholder="搜尋網站名稱或網址..."
                aria-label="搜尋內網網站"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
            </div>

            {loading ? (
              <div className="sidebar-empty">載入中...</div>
            ) : bookmarks.length === 0 ? (
              <div className="sidebar-empty">
                尚未新增任何內網網站，點右上角「新增網站」加入您的 aaPanel 網址即可。
              </div>
            ) : grouped.length === 0 ? (
              <div className="sidebar-empty">找不到符合的網站。</div>
            ) : (
              <div className="snippet-groups">
                {grouped.map(([group, items]) => (
                  <div key={group} className="snippet-group">
                    <div className="snippet-group-title">{group}</div>
                    {items.map((bm) => (
                      <div key={bm.id} className="snippet-card">
                        <div className="snippet-card-main" onClick={() => openViaProxy(bm)}>
                          <div className="snippet-card-title">
                            <span>{bm.name}</span>
                            {bm.notes && (
                              <span className="hint-text" style={{ fontSize: 11 }}>
                                · {bm.notes}
                              </span>
                            )}
                          </div>
                          <code className="snippet-card-cmd">{bm.url}</code>
                        </div>
                        <div className="snippet-card-actions">
                          <button
                            type="button"
                            className="btn-icon"
                            title="透過辦公室代理開啟"
                            aria-label={`開啟 ${bm.name}`}
                            onClick={() => openViaProxy(bm)}
                          >
                            <ExternalLink size={14} style={{ color: 'var(--accent)' }} />
                          </button>
                          <button
                            type="button"
                            className="btn-icon"
                            title="編輯"
                            aria-label={`編輯 ${bm.name}`}
                            onClick={() => startEdit(bm)}
                          >
                            <Pencil size={13} />
                          </button>
                          <button
                            type="button"
                            className="btn-icon"
                            title="刪除"
                            aria-label={`刪除 ${bm.name}`}
                            onClick={() => void handleDelete(bm)}
                          >
                            <Trash2 size={13} />
                          </button>
                        </div>
                      </div>
                    ))}
                  </div>
                ))}
              </div>
            )}
          </>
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
