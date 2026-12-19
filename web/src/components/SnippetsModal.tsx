import { useCallback, useEffect, useId, useMemo, useRef, useState, type FormEvent } from 'react';
import {
  Code2,
  CornerDownLeft,
  Pencil,
  Play,
  Plus,
  Search,
  Sparkles,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api';
import type { Snippet } from '../types';

interface SnippetsModalProps {
  open: boolean;
  onClose: () => void;
  onRunCommand: (cmd: string, autoEnter: boolean) => void;
}

const BUILTIN_TEMPLATES: Array<{
  title: string;
  group_name: string;
  command: string;
  auto_enter: boolean;
}> = [
  { title: '查看硬碟空間', group_name: '系統監控', command: 'df -h', auto_enter: true },
  { title: '查看記憶體使用', group_name: '系統監控', command: 'free -h', auto_enter: true },
  { title: '系統即時資源 (htop)', group_name: '系統監控', command: 'htop', auto_enter: true },
  { title: '查看監聽埠號', group_name: '網路與服務', command: 'ss -tulpn', auto_enter: true },
  { title: '測試並重載 Nginx', group_name: '網路與服務', command: 'nginx -t && nginx -s reload', auto_enter: true },
  { title: '查看最近 50 筆系統日誌', group_name: '系統監控', command: 'journalctl -n 50 --no-pager', auto_enter: true },
];

export function SnippetsModal({ open, onClose, onRunCommand }: SnippetsModalProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const groupListId = useId();

  const [snippets, setSnippets] = useState<Snippet[]>([]);
  const [query, setQuery] = useState('');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  // Form state for create / edit
  const [editing, setEditing] = useState<Snippet | 'new' | null>(null);
  const [title, setTitle] = useState('');
  const [groupName, setGroupName] = useState('常用指令');
  const [command, setCommand] = useState('');
  const [autoEnter, setAutoEnter] = useState(true);
  const [saving, setSaving] = useState(false);

  const loadSnippets = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const res = await api.listSnippets();
      setSnippets(res.snippets);
    } catch (err) {
      setError(err instanceof Error ? err.message : '無法讀取指令片段');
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
      void loadSnippets();
      if (!dialog.open) {
        dialog.showModal();
      }
    } else if (dialog.open) {
      dialog.close();
    }
  }, [open, loadSnippets]);

  const handleClose = (e: React.SyntheticEvent<HTMLDialogElement>) => {
    if (e.target !== dialogRef.current) return;
    if (dialogRef.current) {
      dialogRef.current.returnValue = '';
    }
    onClose();
  };

  const existingGroups = useMemo(() => {
    const set = new Set<string>(['常用指令', '系統監控', '網路與服務']);
    for (const s of snippets) {
      if (s.group_name) set.add(s.group_name);
    }
    return Array.from(set);
  }, [snippets]);

  const grouped = useMemo(() => {
    const q = query.trim().toLowerCase();
    const map = new Map<string, Snippet[]>();
    for (const s of snippets) {
      if (
        q &&
        !s.title.toLowerCase().includes(q) &&
        !s.command.toLowerCase().includes(q) &&
        !s.group_name.toLowerCase().includes(q)
      ) {
        continue;
      }
      const g = s.group_name || '常用指令';
      const arr = map.get(g) ?? [];
      arr.push(s);
      map.set(g, arr);
    }
    return Array.from(map.entries());
  }, [snippets, query]);

  const startCreate = () => {
    setEditing('new');
    setTitle('');
    setGroupName('常用指令');
    setCommand('');
    setAutoEnter(true);
    setError('');
  };

  const startEdit = (sn: Snippet) => {
    setEditing(sn);
    setTitle(sn.title);
    setGroupName(sn.group_name || '常用指令');
    setCommand(sn.command);
    setAutoEnter(sn.auto_enter);
    setError('');
  };

  const handleSave = async (e: FormEvent) => {
    e.preventDefault();
    setError('');
    setSaving(true);
    try {
      const payload = {
        title: title.trim(),
        group_name: groupName.trim() || '常用指令',
        command: command.trim(),
        auto_enter: autoEnter,
      };
      if (editing === 'new') {
        await api.createSnippet(payload);
      } else if (editing) {
        await api.updateSnippet(editing.id, payload);
      }
      setEditing(null);
      await loadSnippets();
    } catch (err) {
      setError(err instanceof Error ? err.message : '儲存失敗');
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async (sn: Snippet) => {
    if (!window.confirm(`確定要刪除指令「${sn.title}」嗎？`)) return;
    setError('');
    try {
      await api.deleteSnippet(sn.id);
      await loadSnippets();
    } catch (err) {
      setError(err instanceof Error ? err.message : '刪除失敗');
    }
  };

  const handleSeedTemplates = async () => {
    setSaving(true);
    setError('');
    try {
      for (const tpl of BUILTIN_TEMPLATES) {
        await api.createSnippet(tpl);
      }
      await loadSnippets();
    } catch (err) {
      setError(err instanceof Error ? err.message : '匯入範本失敗');
    } finally {
      setSaving(false);
    }
  };

  const handleRun = (sn: Snippet, forceNoEnter = false) => {
    onRunCommand(sn.command, forceNoEnter ? false : sn.auto_enter);
    onClose();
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
          <Code2 size={18} style={{ color: 'var(--accent)' }} />
          <h1 id={titleId}>常用指令片段 (Snippets)</h1>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          {!editing && (
            <button type="button" className="btn btn-primary btn-sm" onClick={startCreate}>
              <Plus size={14} />
              新增指令
            </button>
          )}
          <button type="button" className="btn-icon" aria-label="關閉視窗" onClick={onClose}>
            <X size={18} />
          </button>
        </div>
      </div>

      <div className="dialog-body">
        {error && <div className="alert-error">{error}</div>}

        {editing ? (
          <form onSubmit={handleSave} style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
            <div className="field-row">
              <div className="field">
                <label htmlFor="sn-title">指令名稱</label>
                <input
                  id="sn-title"
                  type="text"
                  required
                  autoFocus
                  placeholder="例如：重啟 Nginx"
                  value={title}
                  onChange={(e) => setTitle(e.target.value)}
                />
              </div>
              <div className="field">
                <label htmlFor="sn-group">分組</label>
                <input
                  id="sn-group"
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
              <label htmlFor="sn-cmd">指令內容（支援多行）</label>
              <textarea
                id="sn-cmd"
                rows={4}
                required
                placeholder="nginx -t && nginx -s reload"
                value={command}
                onChange={(e) => setCommand(e.target.value)}
              />
            </div>

            <label className="checkbox-inline">
              <input
                type="checkbox"
                checked={autoEnter}
                onChange={(e) => setAutoEnter(e.target.checked)}
              />
              點擊發送時自動送出 Enter 立即執行（取消勾選則只貼上文字，方便先修改參數）
            </label>

            <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
              <button type="button" className="btn" onClick={() => setEditing(null)}>
                取消
              </button>
              <button type="submit" className="btn btn-primary" disabled={saving}>
                {saving ? '儲存中...' : editing === 'new' ? '新增指令' : '儲存變更'}
              </button>
            </div>
          </form>
        ) : (
          <>
            <div className="search-box">
              <Search size={14} />
              <input
                type="search"
                placeholder="搜尋指令名稱或內容..."
                aria-label="搜尋指令片段"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
            </div>

            {loading ? (
              <div className="sidebar-empty">載入中...</div>
            ) : snippets.length === 0 ? (
              <div className="sidebar-empty" style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 12 }}>
                <div>尚未建立任何常用指令片段。</div>
                <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', justifyContent: 'center' }}>
                  <button
                    type="button"
                    className="btn btn-primary"
                    disabled={saving}
                    onClick={() => void handleSeedTemplates()}
                  >
                    <Sparkles size={15} />
                    {saving ? '匯入中...' : '匯入 6 條常用 Linux 範本'}
                  </button>
                  <button type="button" className="btn" onClick={startCreate}>
                    <Plus size={15} />
                    自行新增指令
                  </button>
                </div>
              </div>
            ) : grouped.length === 0 ? (
              <div className="sidebar-empty">找不到符合的指令片段。</div>
            ) : (
              <div className="snippet-groups">
                {grouped.map(([group, items]) => (
                  <div key={group} className="snippet-group">
                    <div className="snippet-group-title">{group}</div>
                    {items.map((sn) => (
                      <div key={sn.id} className="snippet-card">
                        <div className="snippet-card-main" onClick={() => handleRun(sn)}>
                          <div className="snippet-card-title">
                            <span>{sn.title}</span>
                            {!sn.auto_enter && (
                              <span className="hint-text" style={{ fontSize: 11 }}>
                                （僅貼上）
                              </span>
                            )}
                          </div>
                          <code className="snippet-card-cmd">{sn.command}</code>
                        </div>
                        <div className="snippet-card-actions">
                          <button
                            type="button"
                            className="btn-icon"
                            title={sn.auto_enter ? '立即送出並執行' : '貼上至終端機'}
                            aria-label={`執行 ${sn.title}`}
                            onClick={() => handleRun(sn)}
                          >
                            <Play size={14} style={{ color: 'var(--success)' }} />
                          </button>
                          {sn.auto_enter && (
                            <button
                              type="button"
                              className="btn-icon"
                              title="僅貼上文字（不自動按 Enter）"
                              aria-label={`僅貼上 ${sn.title}`}
                              onClick={() => handleRun(sn, true)}
                            >
                              <CornerDownLeft size={13} />
                            </button>
                          )}
                          <button
                            type="button"
                            className="btn-icon"
                            title="編輯"
                            aria-label={`編輯 ${sn.title}`}
                            onClick={() => startEdit(sn)}
                          >
                            <Pencil size={13} />
                          </button>
                          <button
                            type="button"
                            className="btn-icon"
                            title="刪除"
                            aria-label={`刪除 ${sn.title}`}
                            onClick={() => void handleDelete(sn)}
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
