import {
  forwardRef,
  useCallback,
  useEffect,
  useId,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
  type FormEvent,
} from 'react';
import {
  ArrowRight,
  ArrowUp,
  Check,
  Copy,
  Eye,
  EyeOff,
  File,
  Folder,
  FolderOpen,
  FolderPlus,
  FolderRoot,
  HardDrive,
  RefreshCw,
  RotateCcw,
  Upload,
} from 'lucide-react';
import {
  getRelativeSegments,
  loadHostDirHandle,
  loadSharedRoot,
  resolveSubdirStack,
  saveHostDirHandle,
  saveSharedRoot,
  suggestParentPath,
  type FSDirectoryHandle,
  type FSFileHandle,
} from '../localFsStore';

declare global {
  interface Window {
    showDirectoryPicker?: (options?: {
      mode?: 'read' | 'readwrite';
    }) => Promise<FSDirectoryHandle>;
  }
}

export interface CompareEntryInfo {
  isDir: boolean;
  size: number;
}

export interface AlignedSlot {
  name: string;
  isDir: boolean;
}

export interface LocalUploadBatch {
  dirs: string[];
  files: Array<{ file: File; relPath: string }>;
}

interface LocalEntry {
  name: string;
  isDir: boolean;
  size: number;
  lastModified: number;
  handle: FSFileHandle | FSDirectoryHandle;
}

export interface LocalWalkFile {
  relPath: string;
  size: number;
  modTimeMs: number;
  getFile: () => Promise<File>;
}

export interface LocalFilePaneHandle {
  hasDirectory: () => boolean;
  getCurrentDirLabel: () => string;
  ensureSubdir: (relDirPath: string) => Promise<void>;
  writeRemoteStreamAt: (relFilePath: string, response: Response) => Promise<void>;
  walkTree: (excludeNames: string[]) => Promise<{ dirs: string[]; files: LocalWalkFile[] }>;
  refresh: () => Promise<void>;
  enterSubdir: (name: string) => Promise<boolean>;
  goParent: () => boolean;
  setScrollTop: (top: number) => void;
}

interface LocalFilePaneProps {
  hostId?: number;
  busy: boolean;
  remoteReady: boolean;
  defaultLocalDir?: string;
  remoteMap?: Record<string, CompareEntryInfo>;
  alignedSlots?: AlignedSlot[] | null;
  showDiff?: boolean;
  onlyDiff?: boolean;
  showHidden?: boolean;
  onUploadBatch: (batch: LocalUploadBatch) => Promise<void>;
  onDirStateChange: (hasDir: boolean, label: string) => void;
  onEntriesChange: (map: Record<string, CompareEntryInfo>) => void;
  onSyncNavigate?: (action: { type: 'enter'; name: string } | { type: 'parent' }) => void;
  onScrollSync?: (scrollTop: number) => void;
}

interface PendingRestore {
  kind: 'shared' | 'host';
  handle: FSDirectoryHandle;
  label: string;
  segments?: string[];
}

function formatBytes(bytes: number): string {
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

export const LocalFilePane = forwardRef<LocalFilePaneHandle, LocalFilePaneProps>(
  function LocalFilePane(
    {
      hostId,
      busy,
      remoteReady,
      defaultLocalDir,
      remoteMap,
      alignedSlots,
      showDiff = true,
      onlyDiff = false,
      showHidden: controlledHidden,
      onUploadBatch,
      onDirStateChange,
      onEntriesChange,
      onSyncNavigate,
      onScrollSync,
    },
    ref
  ) {
    const supported =
      typeof window !== 'undefined' && typeof window.showDirectoryPicker === 'function';

    const [dirStack, setDirStack] = useState<FSDirectoryHandle[]>([]);
    const [entries, setEntries] = useState<LocalEntry[]>([]);
    const [selectedNames, setSelectedNames] = useState<Set<string>>(new Set());
    const lastSelectedIdxRef = useRef<number | null>(null);
    const [localShowHidden, setLocalShowHidden] = useState(false);
    const showHidden = controlledHidden ?? localShowHidden;
    const tableWrapRef = useRef<HTMLDivElement>(null);
    const ignoreNextScrollRef = useRef(false);
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState('');
    const [copiedDir, setCopiedDir] = useState(false);

    const [pendingRestore, setPendingRestore] = useState<PendingRestore | null>(null);
    const [sharedRootPath, setSharedRootPath] = useState('');
    const [rootDialogOpen, setRootDialogOpen] = useState(false);
    const [rootPathInput, setRootPathInput] = useState('');

    const [mkdirOpen, setMkdirOpen] = useState(false);
    const [mkdirName, setMkdirName] = useState('');

    const mkdirDialogRef = useRef<HTMLDialogElement>(null);
    const mkdirTitleId = useId();
    const rootDialogRef = useRef<HTMLDialogElement>(null);
    const rootTitleId = useId();

    const currentDir = dirStack.length > 0 ? dirStack[dirStack.length - 1] : null;
    const currentLabel = useMemo(
      () => dirStack.map((d) => d.name).join('/'),
      [dirStack]
    );

    const loadDirectory = useCallback(
      async (dir: FSDirectoryHandle) => {
        setLoading(true);
        setError('');
        setSelectedNames(new Set());
        lastSelectedIdxRef.current = null;
        try {
          const list: LocalEntry[] = [];
          for await (const handle of dir.values()) {
            if (handle.kind === 'directory') {
              list.push({
                name: handle.name,
                isDir: true,
                size: 0,
                lastModified: 0,
                handle,
              });
            } else {
              try {
                const f = await handle.getFile();
                list.push({
                  name: handle.name,
                  isDir: false,
                  size: f.size,
                  lastModified: f.lastModified,
                  handle,
                });
              } catch {
                list.push({
                  name: handle.name,
                  isDir: false,
                  size: 0,
                  lastModified: 0,
                  handle,
                });
              }
            }
          }
          list.sort((a, b) => {
            if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
            return a.name.toLowerCase().localeCompare(b.name.toLowerCase());
          });
          setEntries(list);

          const map: Record<string, CompareEntryInfo> = {};
          for (const e of list) {
            map[e.name] = { isDir: e.isDir, size: e.size };
          }
          onEntriesChange(map);
        } catch (err) {
          setError(err instanceof Error ? err.message : '無法讀取本地資料夾');
        } finally {
          setLoading(false);
        }
      },
      [onEntriesChange]
    );

    // Auto-restore from shared root (drilling into defaultLocalDir) or saved host handle.
    useEffect(() => {
      if (!supported) return;
      let cancelled = false;

      const tryAutoRestore = async () => {
        const shared = await loadSharedRoot();
        if (cancelled) return;
        if (shared) {
          setSharedRootPath(shared.basePath);
          if (defaultLocalDir) {
            const segments = getRelativeSegments(shared.basePath, defaultLocalDir);
            if (segments !== null) {
              const perm = await shared.handle.queryPermission?.({ mode: 'readwrite' });
              if (cancelled) return;
              if (perm === 'granted') {
                const stack = await resolveSubdirStack(shared.handle, segments);
                if (cancelled) return;
                if (stack) {
                  setDirStack(stack);
                  setPendingRestore(null);
                  return;
                }
                setError(`共用根目錄下找不到指定子目錄：${segments.join('/')}`);
              } else if (perm === 'prompt') {
                setPendingRestore({
                  kind: 'shared',
                  handle: shared.handle,
                  label:
                    segments.length > 0
                      ? segments[segments.length - 1]
                      : shared.handle.name,
                  segments,
                });
                return;
              }
            }
          }
        }

        if (hostId) {
          const savedHandle = await loadHostDirHandle(hostId);
          if (cancelled) return;
          if (savedHandle) {
            const perm = await savedHandle.queryPermission?.({ mode: 'readwrite' });
            if (cancelled) return;
            if (perm === 'granted') {
              setDirStack([savedHandle]);
              setPendingRestore(null);
              return;
            }
            if (perm === 'prompt') {
              setPendingRestore({
                kind: 'host',
                handle: savedHandle,
                label: savedHandle.name,
              });
              return;
            }
          }
        }
      };

      void tryAutoRestore();
      return () => {
        cancelled = true;
      };
    }, [supported, hostId, defaultLocalDir]);

    useEffect(() => {
      onDirStateChange(currentDir !== null, currentLabel);
      if (currentDir) {
        void loadDirectory(currentDir);
      } else {
        setEntries([]);
        onEntriesChange({});
      }
    }, [currentDir, currentLabel, loadDirectory, onDirStateChange, onEntriesChange]);

    useEffect(() => {
      const dialog = mkdirDialogRef.current;
      if (!dialog) return;
      if (mkdirOpen && !dialog.open) {
        dialog.showModal();
      } else if (!mkdirOpen && dialog.open) {
        dialog.close();
      }
    }, [mkdirOpen]);

    useEffect(() => {
      const dialog = rootDialogRef.current;
      if (!dialog) return;
      if (rootDialogOpen && !dialog.open) {
        dialog.showModal();
      } else if (!rootDialogOpen && dialog.open) {
        dialog.close();
      }
    }, [rootDialogOpen]);

    useImperativeHandle(
      ref,
      () => ({
        hasDirectory: () => currentDir !== null,
        getCurrentDirLabel: () => currentLabel,
        ensureSubdir: async (relDirPath: string) => {
          if (!currentDir) throw new Error('請先在左側選擇本地資料夾');
          const segs = relDirPath.split('/').filter(Boolean);
          let dir = currentDir;
          for (const seg of segs) {
            dir = await dir.getDirectoryHandle(seg, { create: true });
          }
        },
        writeRemoteStreamAt: async (relFilePath: string, response: Response) => {
          if (!currentDir) {
            throw new Error('請先在左側選擇本地資料夾');
          }
          const segs = relFilePath.split('/').filter(Boolean);
          if (segs.length === 0) throw new Error('無效的檔案路徑');
          let dir = currentDir;
          for (let i = 0; i < segs.length - 1; i++) {
            dir = await dir.getDirectoryHandle(segs[i], { create: true });
          }
          const fileName = segs[segs.length - 1];
          const fileHandle = await dir.getFileHandle(fileName, { create: true });
          const writable = await fileHandle.createWritable();
          try {
            if (response.body && typeof response.body.pipeTo === 'function') {
              await response.body.pipeTo(writable);
            } else {
              const blob = await response.blob();
              await writable.write(blob);
              await writable.close();
            }
          } catch (err) {
            try {
              await writable.close();
            } catch {
              // ignore close error on failure
            }
            throw err;
          }
        },
        walkTree: async (excludePatterns: string[]) => {
          if (!currentDir) {
            throw new Error('請先在左側選擇本地資料夾');
          }
          const matchers = excludePatterns
            .map((p) => p.trim().replace(/\\/g, '/'))
            .filter(Boolean)
            .map((pat) => {
              const escaped = pat.replace(/[.+^${}()|[\]\\]/g, '\\$&');
              const rxStr = '^' + escaped.replace(/\*/g, '.*').replace(/\?/g, '.') + '$';
              return {
                hasSlash: pat.includes('/'),
                regex: new RegExp(rxStr, 'i'),
              };
            });

          const isExcluded = (name: string, rel: string) =>
            matchers.some((m) => (m.hasSlash ? m.regex.test(rel) : m.regex.test(name)));

          const dirs: string[] = [];
          const files: LocalWalkFile[] = [];
          const maxItems = 10000;

          const walk = async (dirHandle: FSDirectoryHandle, prefix: string) => {
            if (dirs.length + files.length >= maxItems) {
              throw new Error(`本地資料夾項目超過單次掃描上限 (${maxItems})`);
            }
            for await (const handle of dirHandle.values()) {
              const rel = prefix ? `${prefix}/${handle.name}` : handle.name;
              if (isExcluded(handle.name, rel)) continue;
              if (handle.kind === 'directory') {
                dirs.push(rel);
                await walk(handle, rel);
              } else {
                const f = await handle.getFile();
                files.push({
                  relPath: rel,
                  size: f.size,
                  modTimeMs: f.lastModified,
                  getFile: () => handle.getFile(),
                });
              }
            }
          };

          await walk(currentDir, '');
          return { dirs, files };
        },
        refresh: async () => {
          if (currentDir) {
            await loadDirectory(currentDir);
          }
        },
        enterSubdir: async (name: string) => {
          if (!currentDir) return false;
          try {
            const sub = await currentDir.getDirectoryHandle(name, { create: false });
            setDirStack((prev) => [...prev, sub]);
            return true;
          } catch {
            return false;
          }
        },
        goParent: () => {
          if (dirStack.length <= 1) return false;
          setDirStack((prev) => (prev.length > 1 ? prev.slice(0, -1) : prev));
          return true;
        },
        setScrollTop: (top: number) => {
          const el = tableWrapRef.current;
          if (!el || Math.abs(el.scrollTop - top) < 1) return;
          ignoreNextScrollRef.current = true;
          el.scrollTop = top;
        },
      }),
      [currentDir, currentLabel, dirStack.length, loadDirectory]
    );

    const handleUserEnterDir = (entry: LocalEntry) => {
      if (!entry.isDir) return;
      setDirStack((prev) => [...prev, entry.handle as FSDirectoryHandle]);
      onSyncNavigate?.({ type: 'enter', name: entry.name });
    };

    const handleUserGoParent = () => {
      if (dirStack.length <= 1) return;
      setDirStack((prev) => prev.slice(0, -1));
      onSyncNavigate?.({ type: 'parent' });
    };

    const handlePickDirectory = async () => {
      if (!window.showDirectoryPicker) return;
      setError('');
      try {
        const handle = await window.showDirectoryPicker({ mode: 'readwrite' });
        setDirStack([handle]);
        setPendingRestore(null);
        if (hostId) {
          await saveHostDirHandle(hostId, handle);
        }
      } catch (err) {
        if (err instanceof DOMException && err.name === 'AbortError') return;
        setError(err instanceof Error ? err.message : '無法開啟本地資料夾');
      }
    };

    const handleRestorePending = async () => {
      if (!pendingRestore) return;
      setError('');
      try {
        const res = await pendingRestore.handle.requestPermission?.({ mode: 'readwrite' });
        if (res !== 'granted') return;
        if (pendingRestore.kind === 'shared' && pendingRestore.segments) {
          const stack = await resolveSubdirStack(
            pendingRestore.handle,
            pendingRestore.segments
          );
          if (stack) {
            setDirStack(stack);
            setPendingRestore(null);
          } else {
            setError(
              `共用根目錄下找不到指定子目錄：${pendingRestore.segments.join('/')}`
            );
          }
        } else {
          setDirStack([pendingRestore.handle]);
          setPendingRestore(null);
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : '恢復授權失敗');
      }
    };

    const openSharedRootDialog = () => {
      setRootPathInput(sharedRootPath || suggestParentPath(defaultLocalDir));
      setRootDialogOpen(true);
    };

    const handleSaveSharedRoot = async (e: FormEvent) => {
      e.preventDefault();
      if (!window.showDirectoryPicker || !rootPathInput.trim()) return;
      setError('');
      try {
        const handle = await window.showDirectoryPicker({ mode: 'readwrite' });
        const basePath = rootPathInput.trim();
        await saveSharedRoot(basePath, handle);
        setSharedRootPath(basePath);
        setRootDialogOpen(false);
        setPendingRestore(null);

        if (defaultLocalDir) {
          const segments = getRelativeSegments(basePath, defaultLocalDir);
          if (segments !== null) {
            const stack = await resolveSubdirStack(handle, segments);
            if (stack) {
              setDirStack(stack);
              return;
            }
            setError(`已設定共用根目錄，但找不到子目錄：${segments.join('/')}`);
          }
        }
        setDirStack([handle]);
      } catch (err) {
        if (err instanceof DOMException && err.name === 'AbortError') return;
        setError(err instanceof Error ? err.message : '設定共用根目錄失敗');
      }
    };

    const getDiffState = useCallback(
      (entry: LocalEntry): 'same' | 'size-diff' | 'only-local' => {
        if (!showDiff || !remoteMap || !remoteReady) return 'same';
        const peer = remoteMap[entry.name];
        if (!peer) return 'only-local';
        if (!entry.isDir && !peer.isDir && entry.size !== peer.size) {
          return 'size-diff';
        }
        if (entry.isDir !== peer.isDir) return 'size-diff';
        return 'same';
      },
      [showDiff, remoteMap, remoteReady]
    );

    const entryByName = useMemo(() => {
      const m = new Map<string, LocalEntry>();
      for (const e of entries) m.set(e.name, e);
      return m;
    }, [entries]);

    const visibleEntries = useMemo(() => {
      let list = showHidden ? entries : entries.filter((e) => !e.name.startsWith('.'));
      if (onlyDiff && showDiff && remoteMap && remoteReady) {
        list = list.filter((e) => getDiffState(e) !== 'same');
      }
      return list;
    }, [entries, showHidden, onlyDiff, showDiff, remoteMap, remoteReady, getDiffState]);

    // Ordered list of all displayed items (files + folders) for Shift-select & Ctrl+A
    const renderedSelectableNames = useMemo(() => {
      if (alignedSlots) {
        const list: string[] = [];
        for (const slot of alignedSlots) {
          const e = entryByName.get(slot.name);
          if (e) list.push(e.name);
        }
        return list;
      }
      return visibleEntries.map((e) => e.name);
    }, [alignedSlots, entryByName, visibleEntries]);

    const handleFileRowSelect = (
      name: string,
      e: { ctrlKey: boolean; metaKey: boolean; shiftKey: boolean; preventDefault?: () => void },
      fromCheckbox = false
    ) => {
      const idx = renderedSelectableNames.indexOf(name);
      if (idx === -1) return;

      if (e.shiftKey && lastSelectedIdxRef.current !== null) {
        e.preventDefault?.();
        const start = Math.min(lastSelectedIdxRef.current, idx);
        const end = Math.max(lastSelectedIdxRef.current, idx);
        const range = renderedSelectableNames.slice(start, end + 1);
        setSelectedNames((prev) => {
          const next = e.ctrlKey || e.metaKey || fromCheckbox ? new Set(prev) : new Set<string>();
          for (const n of range) next.add(n);
          return next;
        });
        return;
      }

      if (e.ctrlKey || e.metaKey || fromCheckbox) {
        setSelectedNames((prev) => {
          const next = new Set(prev);
          if (next.has(name)) next.delete(name);
          else next.add(name);
          return next;
        });
        lastSelectedIdxRef.current = idx;
        return;
      }

      setSelectedNames(new Set([name]));
      lastSelectedIdxRef.current = idx;
    };

    const allFilesSelected =
      renderedSelectableNames.length > 0 &&
      renderedSelectableNames.every((n) => selectedNames.has(n));

    const toggleSelectAll = () => {
      if (allFilesSelected) {
        setSelectedNames(new Set());
      } else {
        setSelectedNames(new Set(renderedSelectableNames));
      }
    };

    const handleTableKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA')) {
        if ((target as HTMLInputElement).type !== 'checkbox') return;
      }
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a') {
        e.preventDefault();
        setSelectedNames(new Set(renderedSelectableNames));
      } else if (e.key === 'Escape') {
        setSelectedNames(new Set());
        lastSelectedIdxRef.current = null;
      }
    };

    const collectLocalBatch = async (targets: LocalEntry[]): Promise<LocalUploadBatch> => {
      const dirs: string[] = [];
      const files: Array<{ file: File; relPath: string }> = [];

      const walkDir = async (dirHandle: FSDirectoryHandle, prefix: string) => {
        dirs.push(prefix);
        for await (const handle of dirHandle.values()) {
          const rel = `${prefix}/${handle.name}`;
          if (handle.kind === 'directory') {
            await walkDir(handle, rel);
          } else {
            const f = await handle.getFile();
            files.push({ file: f, relPath: rel });
          }
        }
      };

      for (const entry of targets) {
        if (entry.isDir) {
          await walkDir(entry.handle as FSDirectoryHandle, entry.name);
        } else {
          const f = await (entry.handle as FSFileHandle).getFile();
          files.push({ file: f, relPath: entry.name });
        }
      }
      return { dirs, files };
    };

    const handleUploadSingle = async (entry: LocalEntry) => {
      if (!remoteReady) return;
      setError('');
      try {
        const batch = await collectLocalBatch([entry]);
        await onUploadBatch(batch);
      } catch (err) {
        setError(err instanceof Error ? err.message : '讀取本地項目失敗');
      }
    };

    const handleUploadSelected = async () => {
      if (!remoteReady || selectedNames.size === 0) return;
      setError('');
      try {
        const targets = entries.filter((e) => selectedNames.has(e.name));
        if (targets.length === 0) return;
        const batch = await collectLocalBatch(targets);
        await onUploadBatch(batch);
        setSelectedNames(new Set());
      } catch (err) {
        setError(err instanceof Error ? err.message : '批次讀取本地項目失敗');
      }
    };

    const handleMkdirSubmit = async (e: FormEvent) => {
      e.preventDefault();
      if (!currentDir || !mkdirName.trim()) return;
      setError('');
      try {
        await currentDir.getDirectoryHandle(mkdirName.trim(), { create: true });
        setMkdirOpen(false);
        setMkdirName('');
        await loadDirectory(currentDir);
      } catch (err) {
        setError(err instanceof Error ? err.message : '建立本地資料夾失敗');
      }
    };

    const sharedRootDialog = (
      <dialog
        ref={rootDialogRef}
        className="wt-dialog"
        style={{ width: 'min(480px, calc(100vw - 32px))' }}
        aria-labelledby={rootTitleId}
        onClose={() => {
          if (rootDialogRef.current) rootDialogRef.current.returnValue = '';
          setRootDialogOpen(false);
        }}
      >
        <div className="dialog-header">
          <h1 id={rootTitleId}>設定共用本機根目錄</h1>
        </div>
        <form onSubmit={handleSaveSharedRoot}>
          <div className="dialog-body">
            <p className="hint-text" style={{ margin: 0 }}>
              輸入您多數站台共用的上層目錄路徑（例如 <code>C:\Users\tad\tn\UniServerZ\www</code>），接著點「選擇並授權該資料夾」。之後只要任何主機的預設本地目錄在它底下，開啟 SFTP 時就會自動直接進入對應子目錄！
            </p>
            <div className="field">
              <label htmlFor="shared-root-path">本機根目錄完整路徑</label>
              <input
                id="shared-root-path"
                type="text"
                autoFocus
                required
                placeholder="C:\Users\tad\tn\UniServerZ\www"
                value={rootPathInput}
                onChange={(e) => setRootPathInput(e.target.value)}
              />
            </div>
          </div>
          <div className="dialog-footer">
            <button type="button" className="btn" onClick={() => setRootDialogOpen(false)}>
              取消
            </button>
            <button type="submit" className="btn btn-primary">
              <FolderRoot size={15} />
              選擇並授權該資料夾
            </button>
          </div>
        </form>
      </dialog>
    );

    if (!supported) {
      return (
        <div className="sftp-pane sftp-empty-state">
          <HardDrive size={28} style={{ color: 'var(--text-muted)', marginBottom: 8 }} />
          <p style={{ margin: '0 0 6px', fontWeight: 600 }}>目前瀏覽器不支援本地資料夾直接存取</p>
          <p className="hint-text" style={{ margin: 0, maxWidth: 300 }}>
            請使用 Chrome 或 Edge（並透過 localhost 或 HTTPS 連線）即可啟用 FileZilla 風格本地資料夾；目前仍可直接使用右側「上傳檔案」或拖拉上傳。
          </p>
        </div>
      );
    }

    if (!currentDir) {
      return (
        <div className="sftp-pane sftp-empty-state">
          <HardDrive size={30} style={{ color: 'var(--accent)', marginBottom: 10 }} />
          <p style={{ margin: '0 0 6px', fontWeight: 600 }}>本地電腦資料夾</p>
          <p className="hint-text" style={{ margin: '0 0 14px', maxWidth: 320 }}>
            授權一次後系統會自動記住；若設定「共用根目錄」，同目錄下的所有主機都會自動進入各自子資料夾。
          </p>

          {error && (
            <div className="alert-error" style={{ marginBottom: 12, maxWidth: 380 }}>
              {error}
            </div>
          )}

          {defaultLocalDir && (
            <div className="default-dir-hint">
              <div className="hint-text" style={{ marginBottom: 4 }}>
                此主機設定的預設本地目錄：
              </div>
              <div className="default-dir-row">
                <code title={defaultLocalDir}>{defaultLocalDir}</code>
                <button
                  type="button"
                  className="btn btn-sm"
                  onClick={() => {
                    void navigator.clipboard?.writeText(defaultLocalDir);
                    setCopiedDir(true);
                    setTimeout(() => setCopiedDir(false), 1800);
                  }}
                >
                  {copiedDir ? <Check size={13} /> : <Copy size={13} />}
                  {copiedDir ? '已複製' : '複製路徑'}
                </button>
              </div>
            </div>
          )}

          <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', justifyContent: 'center' }}>
            {pendingRestore && (
              <button
                type="button"
                className="btn btn-primary"
                onClick={() => void handleRestorePending()}
              >
                <RotateCcw size={15} />
                一鍵恢復開啟「{pendingRestore.label}」
              </button>
            )}
            <button
              type="button"
              className={pendingRestore ? 'btn' : 'btn btn-primary'}
              onClick={() => void handlePickDirectory()}
            >
              <FolderOpen size={15} />
              選擇本地資料夾
            </button>
            <button
              type="button"
              className="btn"
              onClick={openSharedRootDialog}
              title="設定共用上層目錄後，所有子資料夾主機將自動套用"
            >
              <FolderRoot size={15} />
              {sharedRootPath ? '更換共用根目錄' : '設定共用根目錄'}
            </button>
          </div>
          {sharedRootDialog}
        </div>
      );
    }

    return (
      <div className="sftp-pane">
        <div className="sftp-toolbar">
          <div className="sftp-nav-btns">
            <button
              type="button"
              className="btn-icon"
              title="回上一層"
              aria-label="本地回上一層"
              disabled={dirStack.length <= 1 || loading}
              onClick={handleUserGoParent}
            >
              <ArrowUp size={15} />
            </button>
            <button
              type="button"
              className="btn-icon"
              title="重新整理本地目錄"
              aria-label="重新整理本地目錄"
              disabled={loading}
              onClick={() => void loadDirectory(currentDir)}
            >
              <RefreshCw size={14} className={loading ? 'spin' : ''} />
            </button>
            {controlledHidden === undefined && (
              <button
                type="button"
                className="btn-icon"
                title={showHidden ? '隱藏 . 開頭檔案' : '顯示隱藏檔'}
                aria-label={showHidden ? '隱藏本地隱藏檔' : '顯示本地隱藏檔'}
                onClick={() => setLocalShowHidden((v) => !v)}
              >
                {showHidden ? <Eye size={15} /> : <EyeOff size={15} />}
              </button>
            )}
          </div>

          <span className="sftp-pane-badge">本地</span>

          <div className="sftp-action-btns" style={{ marginLeft: 'auto' }}>
            {selectedNames.size > 0 && (
              <button
                type="button"
                className="btn btn-primary btn-sm"
                disabled={busy || !remoteReady}
                onClick={() => void handleUploadSelected()}
              >
                <Upload size={13} />
                上傳已選 ({selectedNames.size})
              </button>
            )}
            <button
              type="button"
              className="btn btn-sm"
              title="建立本地資料夾"
              onClick={() => {
                setMkdirName('');
                setMkdirOpen(true);
              }}
            >
              <FolderPlus size={14} />
            </button>
            <button
              type="button"
              className="btn btn-sm"
              title={sharedRootPath ? `共用根目錄：${sharedRootPath}` : '設定共用根目錄'}
              onClick={openSharedRootDialog}
            >
              <FolderRoot size={14} />
            </button>
            <button
              type="button"
              className="btn btn-sm"
              onClick={() => void handlePickDirectory()}
            >
              更換資料夾
            </button>
          </div>
        </div>

        <div className="sftp-breadcrumbs" aria-label="本地目錄路徑">
          {dirStack.map((dir, idx) => (
            <span key={`${dir.name}-${idx}`} className="sftp-crumb-item">
              {idx > 0 && <span className="sftp-crumb-sep">/</span>}
              <button
                type="button"
                className="sftp-crumb-btn"
                onClick={() => setDirStack((prev) => prev.slice(0, idx + 1))}
              >
                {dir.name}
              </button>
            </span>
          ))}
          <span className="sftp-count">{visibleEntries.length} 個項目</span>
        </div>

        {error && <div className="sftp-banner sftp-banner-error">{error}</div>}

        <div
          ref={tableWrapRef}
          className="sftp-table-wrap sftp-selectable"
          tabIndex={0}
          role="region"
          aria-label="本地資料夾檔案清單"
          onKeyDown={handleTableKeyDown}
          onScroll={(e) => {
            if (ignoreNextScrollRef.current) {
              ignoreNextScrollRef.current = false;
              return;
            }
            onScrollSync?.(e.currentTarget.scrollTop);
          }}
        >
          <table className="sftp-table">
            <thead>
              <tr>
                <th style={{ width: 28 }}>
                  {renderedSelectableNames.length > 0 && (
                    <input
                      type="checkbox"
                      aria-label="全選本地檔案"
                      title="全選 / 取消全選 (Ctrl+A)"
                      checked={allFilesSelected}
                      onChange={toggleSelectAll}
                    />
                  )}
                </th>
                <th>本地名稱</th>
                <th className="col-size">大小</th>
                <th className="col-actions">傳送</th>
              </tr>
            </thead>
            <tbody>
              <tr
                className={dirStack.length > 1 ? 'sftp-row-dir' : 'sftp-row-placeholder'}
                onClick={dirStack.length > 1 ? handleUserGoParent : undefined}
              >
                <td></td>
                <td colSpan={3}>
                  <div className="sftp-name-cell">
                    {dirStack.length > 1 ? (
                      <>
                        <Folder size={15} style={{ color: 'var(--warning)' }} />
                        <span>..</span>
                      </>
                    ) : (
                      <span className="hint-text">（已達授權根目錄）</span>
                    )}
                  </div>
                </td>
              </tr>
              {alignedSlots ? (
                alignedSlots.length === 0 && !loading ? (
                  <tr>
                    <td colSpan={4} className="sftp-empty-row">
                      {onlyDiff ? '此目錄沒有與遠端不同的項目' : '此本地資料夾為空'}
                    </td>
                  </tr>
                ) : (
                  alignedSlots.map((slot) => {
                    const entry = entryByName.get(slot.name);
                    if (!entry) {
                      return (
                        <tr key={`ph-${slot.name}`} className="sftp-row-placeholder">
                          <td></td>
                          <td colSpan={3}>
                            <span className="placeholder-dash">—</span>
                          </td>
                        </tr>
                      );
                    }
                    const diff = getDiffState(entry);
                    const peer = remoteMap?.[entry.name];
                    const isSelected = selectedNames.has(entry.name);
                    const rowClass = [
                      entry.isDir ? 'sftp-row-dir' : 'sftp-row-file',
                      diff === 'size-diff' ? 'row-diff-size' : '',
                      diff === 'only-local' ? 'row-diff-only-local' : '',
                      isSelected ? 'row-selected' : '',
                    ]
                      .filter(Boolean)
                      .join(' ');
                    const sizeTip =
                      diff === 'size-diff' && peer && !peer.isDir
                        ? `大小不同（本地 ${formatBytes(entry.size)} ≠ 遠端 ${formatBytes(peer.size)}）`
                        : diff === 'only-local'
                          ? '僅本地存在（遠端無此項目）'
                          : entry.isDir
                            ? '單擊選取、雙擊進入資料夾'
                            : undefined;

                    return (
                      <tr
                        key={entry.name}
                        className={rowClass}
                        title={sizeTip}
                        onClick={(e) => {
                          tableWrapRef.current?.focus({ preventScroll: true });
                          handleFileRowSelect(entry.name, e, false);
                        }}
                        onDoubleClick={() => {
                          if (entry.isDir) {
                            handleUserEnterDir(entry);
                          } else {
                            void handleUploadSingle(entry);
                          }
                        }}
                      >
                        <td onClick={(e) => e.stopPropagation()}>
                          <input
                            type="checkbox"
                            aria-label={`選取 ${entry.name}`}
                            checked={isSelected}
                            onClick={(e) => {
                              e.stopPropagation();
                              handleFileRowSelect(entry.name, e, true);
                            }}
                            onChange={() => {}}
                          />
                        </td>
                        <td>
                          <div className="sftp-name-cell">
                            {entry.isDir ? (
                              <Folder size={15} style={{ color: 'var(--warning)', flexShrink: 0 }} />
                            ) : (
                              <File
                                size={15}
                                style={{
                                  color:
                                    diff === 'size-diff'
                                      ? 'var(--warning)'
                                      : diff === 'only-local'
                                        ? 'var(--accent)'
                                        : 'var(--text-secondary)',
                                  flexShrink: 0,
                                }}
                              />
                            )}
                            <span className="sftp-entry-name" title={entry.name}>
                              {entry.name}
                            </span>
                            {diff === 'size-diff' && (
                              <span className="diff-tag diff-tag-size">大小不同</span>
                            )}
                            {diff === 'only-local' && (
                              <span className="diff-tag diff-tag-local">僅本地</span>
                            )}
                          </div>
                        </td>
                        <td className="col-size mono">
                          {entry.isDir ? '—' : formatBytes(entry.size)}
                        </td>
                        <td className="col-actions" onClick={(e) => e.stopPropagation()}>
                          <button
                            type="button"
                            className="btn-icon"
                            title={entry.isDir ? '整包上傳資料夾至右側遠端目錄' : '上傳至右側遠端目錄'}
                            aria-label={`上傳 ${entry.name} 至遠端`}
                            disabled={busy || !remoteReady}
                            onClick={() => void handleUploadSingle(entry)}
                          >
                            <ArrowRight size={15} style={{ color: 'var(--accent)' }} />
                          </button>
                        </td>
                      </tr>
                    );
                  })
                )
              ) : visibleEntries.length === 0 && !loading ? (
                <tr>
                  <td colSpan={4} className="sftp-empty-row">
                    {onlyDiff ? '此目錄沒有與遠端不同的項目' : '此本地資料夾為空'}
                  </td>
                </tr>
              ) : (
                visibleEntries.map((entry) => {
                  const diff = getDiffState(entry);
                  const peer = remoteMap?.[entry.name];
                  const isSelected = selectedNames.has(entry.name);
                  const rowClass = [
                    entry.isDir ? 'sftp-row-dir' : 'sftp-row-file',
                    diff === 'size-diff' ? 'row-diff-size' : '',
                    diff === 'only-local' ? 'row-diff-only-local' : '',
                    isSelected ? 'row-selected' : '',
                  ]
                    .filter(Boolean)
                    .join(' ');
                  const sizeTip =
                    diff === 'size-diff' && peer && !peer.isDir
                      ? `大小不同（本地 ${formatBytes(entry.size)} ≠ 遠端 ${formatBytes(peer.size)}）`
                      : diff === 'only-local'
                        ? '僅本地存在（遠端無此項目）'
                        : entry.isDir
                          ? '單擊選取、雙擊進入資料夾'
                          : undefined;

                  return (
                    <tr
                      key={entry.name}
                      className={rowClass}
                      title={sizeTip}
                      onClick={(e) => {
                        tableWrapRef.current?.focus({ preventScroll: true });
                        handleFileRowSelect(entry.name, e, false);
                      }}
                      onDoubleClick={() => {
                        if (entry.isDir) {
                          handleUserEnterDir(entry);
                        } else {
                          void handleUploadSingle(entry);
                        }
                      }}
                    >
                      <td onClick={(e) => e.stopPropagation()}>
                        <input
                          type="checkbox"
                          aria-label={`選取 ${entry.name}`}
                          checked={isSelected}
                          onClick={(e) => {
                            e.stopPropagation();
                            handleFileRowSelect(entry.name, e, true);
                          }}
                          onChange={() => {}}
                        />
                      </td>
                      <td>
                        <div className="sftp-name-cell">
                          {entry.isDir ? (
                            <Folder size={15} style={{ color: 'var(--warning)', flexShrink: 0 }} />
                          ) : (
                            <File
                              size={15}
                              style={{
                                color:
                                  diff === 'size-diff'
                                    ? 'var(--warning)'
                                    : diff === 'only-local'
                                      ? 'var(--accent)'
                                      : 'var(--text-secondary)',
                                flexShrink: 0,
                              }}
                            />
                          )}
                          <span className="sftp-entry-name" title={entry.name}>
                            {entry.name}
                          </span>
                          {diff === 'size-diff' && <span className="diff-tag diff-tag-size">大小不同</span>}
                          {diff === 'only-local' && <span className="diff-tag diff-tag-local">僅本地</span>}
                        </div>
                      </td>
                      <td className="col-size mono">
                        {entry.isDir ? '—' : formatBytes(entry.size)}
                      </td>
                      <td className="col-actions" onClick={(e) => e.stopPropagation()}>
                        <button
                          type="button"
                          className="btn-icon"
                          title={entry.isDir ? '整包上傳資料夾至右側遠端目錄' : '上傳至右側遠端目錄'}
                          aria-label={`上傳 ${entry.name} 至遠端`}
                          disabled={busy || !remoteReady}
                          onClick={() => void handleUploadSingle(entry)}
                        >
                          <ArrowRight size={15} style={{ color: 'var(--accent)' }} />
                        </button>
                      </td>
                    </tr>
                  );
                })
              )}
            </tbody>
          </table>
        </div>

        <dialog
          ref={mkdirDialogRef}
          className="wt-dialog"
          style={{ width: 'min(400px, calc(100vw - 32px))' }}
          aria-labelledby={mkdirTitleId}
          onClose={() => {
            if (mkdirDialogRef.current) mkdirDialogRef.current.returnValue = '';
            setMkdirOpen(false);
          }}
        >
          <div className="dialog-header">
            <h1 id={mkdirTitleId}>建立本地資料夾</h1>
          </div>
          <form onSubmit={handleMkdirSubmit}>
            <div className="dialog-body">
              <div className="field">
                <label htmlFor="local-mkdir-input">資料夾名稱</label>
                <input
                  id="local-mkdir-input"
                  type="text"
                  autoFocus
                  required
                  value={mkdirName}
                  onChange={(e) => setMkdirName(e.target.value)}
                />
              </div>
            </div>
            <div className="dialog-footer">
              <button type="button" className="btn" onClick={() => setMkdirOpen(false)}>
                取消
              </button>
              <button type="submit" className="btn btn-primary">
                建立
              </button>
            </div>
          </form>
        </dialog>

        {sharedRootDialog}
      </div>
    );
  }
);
