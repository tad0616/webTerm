import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ChangeEvent,
  type DragEvent,
  type FormEvent,
} from 'react';
import {
  ArrowLeft,
  ArrowUp,
  Copy,
  Download,
  Eye,
  EyeOff,
  File,
  FileCode2,
  FilePlus,
  Filter,
  Folder,
  FolderPlus,
  GitCompare,
  HardDrive,
  Home,
  Link2,
  Pencil,
  RefreshCw,
  Shield,
  Terminal,
  Trash2,
  Upload,
} from 'lucide-react';
import { api } from '../api';
import type { SftpEntry } from '../types';
import { ConfirmDialog } from './ConfirmDialog';
import { SftpChmodModal } from './SftpChmodModal';
import { SftpEditorModal } from './SftpEditorModal';
import { SyncModal } from './SyncModal';
import {
  LocalFilePane,
  type AlignedSlot,
  type CompareEntryInfo,
  type LocalFilePaneHandle,
  type LocalUploadBatch,
} from './LocalFilePane';

interface SftpPaneProps {
  hostId?: number;
  defaultDualPane?: boolean;
  defaultLocalDir?: string;
  defaultRemoteDir?: string;
  syncRemotePath?: { path: string; seq: number } | null;
  onSendCdToTerminal?: (remotePath: string) => void;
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

function formatTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return d.toLocaleString('zh-TW', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  });
}

function parentPath(p: string): string {
  if (!p || p === '/') return '/';
  const trimmed = p.endsWith('/') ? p.slice(0, -1) : p;
  const idx = trimmed.lastIndexOf('/');
  return idx <= 0 ? '/' : trimmed.slice(0, idx);
}

function joinPosix(dir: string, name: string): string {
  if (!dir || dir === '/') return `/${name}`;
  return `${dir.replace(/\/+$/, '')}/${name}`;
}

export function SftpPane({
  hostId,
  defaultDualPane = false,
  defaultLocalDir,
  defaultRemoteDir,
  syncRemotePath,
  onSendCdToTerminal,
}: SftpPaneProps) {
  const canUseLocalDualPane =
    typeof window !== 'undefined' &&
    typeof window.showDirectoryPicker === 'function' &&
    !window.matchMedia('(max-width: 768px)').matches;

  const [showLocal, setShowLocal] = useState(defaultDualPane && canUseLocalDualPane);
  const [leftPct, setLeftPct] = useState<number>(() => {
    const saved = Number(localStorage.getItem('webterm_sftp_split_pct'));
    return Number.isFinite(saved) && saved >= 20 && saved <= 80 ? saved : 50;
  });
  const dualContainerRef = useRef<HTMLDivElement>(null);
  const [draggingSplit, setDraggingSplit] = useState(false);

  // Synchronized browsing & diff comparison
  const [syncBrowse, setSyncBrowse] = useState<boolean>(
    () => localStorage.getItem('webterm_sftp_sync_browse') !== 'false'
  );
  const [showDiff, setShowDiff] = useState<boolean>(true);
  const [onlyDiff, setOnlyDiff] = useState<boolean>(false);
  const [localMap, setLocalMap] = useState<Record<string, CompareEntryInfo>>({});

  const [hasLocalDir, setHasLocalDir] = useState(false);
  const [localDirLabel, setLocalDirLabel] = useState('');

  const [cwd, setCwd] = useState('');
  const [pathInput, setPathInput] = useState('');
  const [entries, setEntries] = useState<SftpEntry[]>([]);
  const [selectedPaths, setSelectedPaths] = useState<Set<string>>(new Set());
  const lastSelectedIdxRef = useRef<number | null>(null);
  const [showHidden, setShowHidden] = useState(false);
  const [loading, setLoading] = useState(false);
  const [transferring, setTransferring] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  const [deleteTargets, setDeleteTargets] = useState<SftpEntry[]>([]);
  const [chmodTargets, setChmodTargets] = useState<SftpEntry[]>([]);
  const [editingFilePath, setEditingFilePath] = useState<string | null>(null);
  const [syncModalOpen, setSyncModalOpen] = useState(false);
  const [inputModal, setInputModal] = useState<
    | { mode: 'mkdir'; value: string }
    | { mode: 'mkfile'; value: string }
    | { mode: 'rename'; entry: SftpEntry; value: string }
    | null
  >(null);

  const localPaneRef = useRef<LocalFilePaneHandle>(null);
  const remoteTableWrapRef = useRef<HTMLDivElement>(null);
  const ignoreNextRemoteScrollRef = useRef(false);
  const homeDirRef = useRef<string>('');
  const lastSyncSeqRef = useRef<number>(0);
  const cwdRef = useRef<string>('');
  cwdRef.current = cwd;
  const fileInputRef = useRef<HTMLInputElement>(null);
  const inputDialogRef = useRef<HTMLDialogElement>(null);
  const inputDialogTitleId = useId();

  const handleLocalScrollSync = useCallback((top: number) => {
    const el = remoteTableWrapRef.current;
    if (!el || Math.abs(el.scrollTop - top) < 1) return;
    ignoreNextRemoteScrollRef.current = true;
    el.scrollTop = top;
  }, []);

  const toggleSyncBrowse = () => {
    setSyncBrowse((prev) => {
      const next = !prev;
      localStorage.setItem('webterm_sftp_sync_browse', String(next));
      return next;
    });
  };

  const handleStartDragSplit = (e: React.PointerEvent<HTMLDivElement>) => {
    e.preventDefault();
    const container = dualContainerRef.current;
    if (!container) return;
    setDraggingSplit(true);
    const rect = container.getBoundingClientRect();

    const onMove = (ev: PointerEvent) => {
      const pct = ((ev.clientX - rect.left) / rect.width) * 100;
      const clamped = Math.min(80, Math.max(20, Math.round(pct * 10) / 10));
      setLeftPct(clamped);
    };
    const onUp = () => {
      setDraggingSplit(false);
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
      setLeftPct((curr) => {
        localStorage.setItem('webterm_sftp_split_pct', String(curr));
        return curr;
      });
    };
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
  };

  useEffect(() => {
    if (defaultDualPane && canUseLocalDualPane) {
      setShowLocal(true);
    }
  }, [defaultDualPane, canUseLocalDualPane]);

  const loadDir = useCallback(
    async (targetPath = '') => {
      if (!hostId) return;
      setLoading(true);
      setError('');
      setSelectedPaths(new Set());
      lastSelectedIdxRef.current = null;
      try {
        const res = await api.sftpList(hostId, targetPath);
        if ((targetPath === '' || targetPath === '~') && res.cwd) {
          homeDirRef.current = res.cwd;
        }
        setCwd(res.cwd);
        setPathInput(res.cwd);
        setEntries(res.entries);
      } catch (err) {
        setError(err instanceof Error ? err.message : '無法讀取遠端目錄');
      } finally {
        setLoading(false);
      }
    },
    [hostId]
  );

  useEffect(() => {
    if (hostId) {
      void loadDir(defaultRemoteDir || '');
    }
  }, [hostId, defaultRemoteDir, loadDir]);

  // 跟隨終端機 cd 切換路徑（靜默同步，解析失敗不干擾既有瀏覽）
  useEffect(() => {
    if (!hostId || !syncRemotePath || syncRemotePath.seq === lastSyncSeqRef.current) {
      return;
    }
    lastSyncSeqRef.current = syncRemotePath.seq;
    let target = syncRemotePath.path.trim();
    if (!target) return;
    if (target === '~') {
      target = homeDirRef.current || '~';
    } else if (target.startsWith('~/')) {
      if (homeDirRef.current) {
        target = `${homeDirRef.current.replace(/\/+$/, '')}${target.slice(1)}`;
      } else {
        return;
      }
    }
    if (!target.startsWith('/') && target !== '~') return;
    if (target === cwdRef.current) return;

    let cancelled = false;
    api
      .sftpList(hostId, target)
      .then((res) => {
        if (cancelled) return;
        setCwd(res.cwd);
        setPathInput(res.cwd);
        setEntries(res.entries);
        setError('');
        setSelectedPaths(new Set());
        lastSelectedIdxRef.current = null;
      })
      .catch(() => {
        // 忽略自動解析誤判或無權限目錄
      });

    return () => {
      cancelled = true;
    };
  }, [hostId, syncRemotePath]);

  useEffect(() => {
    const dialog = inputDialogRef.current;
    if (!dialog) return;
    if (inputModal && !dialog.open) {
      dialog.showModal();
    } else if (!inputModal && dialog.open) {
      dialog.close();
    }
  }, [inputModal]);

  const remoteMap = useMemo(() => {
    const map: Record<string, CompareEntryInfo> = {};
    for (const e of entries) {
      map[e.name] = { isDir: e.is_dir, size: e.size };
    }
    return map;
  }, [entries]);

  const compareActive = showLocal && hasLocalDir && showDiff;

  const getRemoteDiffState = useCallback(
    (entry: SftpEntry): 'same' | 'size-diff' | 'only-remote' => {
      if (!compareActive) return 'same';
      const peer = localMap[entry.name];
      if (!peer) return 'only-remote';
      if (!entry.is_dir && !peer.isDir && entry.size !== peer.size) {
        return 'size-diff';
      }
      if (entry.is_dir !== peer.isDir) return 'size-diff';
      return 'same';
    },
    [compareActive, localMap]
  );

  const remoteEntryByName = useMemo(() => {
    const m = new Map<string, SftpEntry>();
    for (const e of entries) m.set(e.name, e);
    return m;
  }, [entries]);

  const alignedSlots = useMemo<AlignedSlot[] | null>(() => {
    if (!compareActive) return null;
    const union = new Map<string, { isDir: boolean }>();

    for (const [name, info] of Object.entries(localMap)) {
      if (!showHidden && name.startsWith('.')) continue;
      union.set(name, { isDir: info.isDir });
    }
    for (const e of entries) {
      if (!showHidden && e.name.startsWith('.')) continue;
      if (!union.has(e.name)) {
        union.set(e.name, { isDir: e.is_dir });
      }
    }

    let list: AlignedSlot[] = Array.from(union.entries()).map(([name, meta]) => ({
      name,
      isDir: meta.isDir,
    }));

    if (onlyDiff) {
      list = list.filter((slot) => {
        const l = localMap[slot.name];
        const r = remoteMap[slot.name];
        if (!l || !r) return true;
        if (l.isDir !== r.isDir) return true;
        if (!l.isDir && l.size !== r.size) return true;
        return false;
      });
    }

    list.sort((a, b) => {
      if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
      return a.name.toLowerCase().localeCompare(b.name.toLowerCase());
    });
    return list;
  }, [compareActive, localMap, remoteMap, entries, showHidden, onlyDiff]);

  const visibleEntries = useMemo(() => {
    let list = showHidden ? entries : entries.filter((e) => !e.name.startsWith('.'));
    if (onlyDiff && compareActive) {
      list = list.filter((e) => getRemoteDiffState(e) !== 'same');
    }
    return list;
  }, [entries, showHidden, onlyDiff, compareActive, getRemoteDiffState]);

  const breadcrumbs = useMemo(() => {
    if (!cwd || cwd === '/') return [{ label: '/', path: '/' }];
    const parts = cwd.split('/').filter(Boolean);
    const list = [{ label: '/', path: '/' }];
    let acc = '';
    for (const part of parts) {
      acc += `/${part}`;
      list.push({ label: part, path: acc });
    }
    return list;
  }, [cwd]);

  const handleLocalDirStateChange = useCallback((hasDir: boolean, label: string) => {
    setHasLocalDir(hasDir);
    setLocalDirLabel(label);
  }, []);

  // Local -> Remote synchronized navigation
  const handleLocalSyncNavigate = useCallback(
    (action: { type: 'enter'; name: string } | { type: 'parent' }) => {
      if (!syncBrowse || !cwd) return;
      if (action.type === 'parent') {
        if (cwd !== '/') {
          void loadDir(parentPath(cwd));
        }
        return;
      }
      const match = entries.find((e) => e.is_dir && e.name === action.name);
      if (match) {
        setNotice('');
        void loadDir(match.path);
      } else {
        setNotice(`左右連動提示：遠端目前目錄找不到資料夾「${action.name}」`);
      }
    },
    [syncBrowse, cwd, entries, loadDir]
  );

  // Remote -> Local synchronized navigation
  const handleRemoteEnterDir = async (entry: SftpEntry) => {
    if (!entry.is_dir) return;
    setNotice('');
    void loadDir(entry.path);
    if (syncBrowse && showLocal && hasLocalDir && localPaneRef.current) {
      const ok = await localPaneRef.current.enterSubdir(entry.name);
      if (!ok) {
        setNotice(`左右連動提示：本地目前目錄找不到資料夾「${entry.name}」`);
      }
    }
  };

  const handleRemoteGoParent = () => {
    if (!cwd || cwd === '/') return;
    setNotice('');
    void loadDir(parentPath(cwd));
    if (syncBrowse && showLocal && hasLocalDir && localPaneRef.current) {
      localPaneRef.current.goParent();
    }
  };

  const handleUploadFiles = async (files: FileList | File[]) => {
    if (!hostId || !cwd || files.length === 0) return;
    setTransferring(true);
    setError('');
    setNotice(`正在上傳 ${files.length} 個檔案至 ${cwd} ...`);
    try {
      const res = await api.sftpUpload(hostId, cwd, files);
      setNotice(`已上傳 ${res.count} 個檔案至 ${cwd}`);
      await loadDir(cwd);
    } catch (err) {
      setNotice('');
      setError(err instanceof Error ? err.message : '上傳失敗');
    } finally {
      setTransferring(false);
    }
  };

  const handleUploadBatch = async (batch: LocalUploadBatch) => {
    if (!hostId || !cwd) return;
    if (batch.dirs.length === 0 && batch.files.length === 0) return;

    setTransferring(true);
    setError('');
    try {
      for (let i = 0; i < batch.dirs.length; i++) {
        setNotice(`正在建立遠端資料夾 (${i + 1}/${batch.dirs.length}): ${batch.dirs[i]}`);
        await api.sftpMkdir(hostId, joinPosix(cwd, batch.dirs[i]));
      }

      const totalFiles = batch.files.length;
      let uploadedCount = 0;
      const chunkSize = 15;
      for (let i = 0; i < totalFiles; i += chunkSize) {
        const chunk = batch.files.slice(i, i + chunkSize);
        setNotice(
          `正在上傳檔案 (${Math.min(i + chunk.length, totalFiles)}/${totalFiles}): ${chunk[0].relPath}`
        );
        await api.sftpUploadRelative(hostId, cwd, chunk);
        uploadedCount += chunk.length;
      }

      if (batch.dirs.length > 0 && uploadedCount > 0) {
        setNotice(`已上傳 ${batch.dirs.length} 個資料夾、共 ${uploadedCount} 個檔案至 ${cwd}`);
      } else if (batch.dirs.length > 0) {
        setNotice(`已建立 ${batch.dirs.length} 個資料夾至 ${cwd}`);
      } else {
        setNotice(`已上傳 ${uploadedCount} 個檔案至 ${cwd}`);
      }
      await loadDir(cwd);
    } catch (err) {
      setNotice('');
      setError(err instanceof Error ? err.message : '上傳失敗');
    } finally {
      setTransferring(false);
    }
  };

  const handleDownloadToLocal = async (targets: SftpEntry[]) => {
    if (!hostId || !localPaneRef.current?.hasDirectory() || targets.length === 0) return;
    setTransferring(true);
    setError('');
    try {
      const dirsToCreate: string[] = [];
      const filesToDownload: Array<{ remotePath: string; relPath: string }> = [];

      for (const entry of targets) {
        if (entry.is_dir) {
          setNotice(`正在掃描遠端資料夾「${entry.name}」...`);
          dirsToCreate.push(entry.name);
          const walked = await api.sftpWalk(hostId, entry.path);
          for (const d of walked.dirs) {
            dirsToCreate.push(`${entry.name}/${d}`);
          }
          for (const f of walked.files) {
            filesToDownload.push({
              remotePath: f.remote_path,
              relPath: `${entry.name}/${f.rel_path}`,
            });
          }
        } else {
          filesToDownload.push({
            remotePath: entry.path,
            relPath: entry.name,
          });
        }
      }

      for (const d of dirsToCreate) {
        await localPaneRef.current.ensureSubdir(d);
      }

      let done = 0;
      for (const f of filesToDownload) {
        setNotice(
          `正在下載 (${done + 1}/${filesToDownload.length}): ${f.relPath} → ${localDirLabel}`
        );
        const res = await fetch(api.sftpDownloadUrl(hostId, f.remotePath), {
          credentials: 'same-origin',
        });
        if (!res.ok) {
          const data = await res.json().catch(() => ({}));
          throw new Error(data.error || `下載 ${f.relPath} 失敗 (${res.status})`);
        }
        await localPaneRef.current.writeRemoteStreamAt(f.relPath, res);
        done++;
      }

      if (dirsToCreate.length > 0 && done > 0) {
        setNotice(
          `已下載 ${dirsToCreate.length} 個資料夾、共 ${done} 個檔案至本地「${localDirLabel}」`
        );
      } else if (dirsToCreate.length > 0) {
        setNotice(`已建立 ${dirsToCreate.length} 個資料夾至本地「${localDirLabel}」`);
      } else {
        setNotice(`已下載 ${done} 個檔案至本地資料夾「${localDirLabel}」`);
      }
      setSelectedPaths(new Set());
      await localPaneRef.current.refresh();
    } catch (err) {
      setNotice('');
      setError(err instanceof Error ? err.message : '下載至本地失敗');
    } finally {
      setTransferring(false);
    }
  };

  const handleFileInputChange = (e: ChangeEvent<HTMLInputElement>) => {
    if (e.target.files && e.target.files.length > 0) {
      void handleUploadFiles(e.target.files);
    }
    e.target.value = '';
  };

  const handleDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragOver(false);
    if (e.dataTransfer.files && e.dataTransfer.files.length > 0) {
      void handleUploadFiles(e.dataTransfer.files);
    }
  };

  const handlePathSubmit = (e: FormEvent) => {
    e.preventDefault();
    void loadDir(pathInput.trim() || '/');
  };

  const renderedSelectablePaths = useMemo(() => {
    if (alignedSlots) {
      const list: string[] = [];
      for (const slot of alignedSlots) {
        const e = remoteEntryByName.get(slot.name);
        if (e) list.push(e.path);
      }
      return list;
    }
    return visibleEntries.map((e) => e.path);
  }, [alignedSlots, remoteEntryByName, visibleEntries]);

  const handleRemoteFileRowSelect = (
    filePath: string,
    e: { ctrlKey: boolean; metaKey: boolean; shiftKey: boolean; preventDefault?: () => void },
    fromCheckbox = false
  ) => {
    const idx = renderedSelectablePaths.indexOf(filePath);
    if (idx === -1) return;

    if (e.shiftKey && lastSelectedIdxRef.current !== null) {
      e.preventDefault?.();
      const start = Math.min(lastSelectedIdxRef.current, idx);
      const end = Math.max(lastSelectedIdxRef.current, idx);
      const range = renderedSelectablePaths.slice(start, end + 1);
      setSelectedPaths((prev) => {
        const next = e.ctrlKey || e.metaKey || fromCheckbox ? new Set(prev) : new Set<string>();
        for (const p of range) next.add(p);
        return next;
      });
      return;
    }

    if (e.ctrlKey || e.metaKey || fromCheckbox) {
      setSelectedPaths((prev) => {
        const next = new Set(prev);
        if (next.has(filePath)) next.delete(filePath);
        else next.add(filePath);
        return next;
      });
      lastSelectedIdxRef.current = idx;
      return;
    }

    setSelectedPaths(new Set([filePath]));
    lastSelectedIdxRef.current = idx;
  };

  const allRemoteFilesSelected =
    renderedSelectablePaths.length > 0 &&
    renderedSelectablePaths.every((p) => selectedPaths.has(p));

  const toggleSelectAllRemote = () => {
    if (allRemoteFilesSelected) {
      setSelectedPaths(new Set());
    } else {
      setSelectedPaths(new Set(renderedSelectablePaths));
    }
  };

  const handleRemoteTableKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    const target = e.target as HTMLElement | null;
    if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA')) {
      if ((target as HTMLInputElement).type !== 'checkbox') return;
    }
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a') {
      e.preventDefault();
      setSelectedPaths(new Set(renderedSelectablePaths));
    } else if (e.key === 'Escape') {
      setSelectedPaths(new Set());
      lastSelectedIdxRef.current = null;
    }
  };

  const handleInputModalSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!hostId || !inputModal) return;
    const val = inputModal.value.trim();
    if (!val) return;
    setError('');
    setNotice('');
    try {
      if (inputModal.mode === 'mkdir') {
        await api.sftpMkdir(hostId, joinPosix(cwd, val));
        setNotice(`已建立資料夾「${val}」`);
        setInputModal(null);
        await loadDir(cwd);
      } else if (inputModal.mode === 'mkfile') {
        if (val.includes('/')) {
          setError('檔名不可包含斜線 /');
          return;
        }
        if (entries.some((item) => item.name === val)) {
          setError(`遠端已存在同名項目「${val}」，請輸入其他檔名`);
          return;
        }
        const targetPath = joinPosix(cwd, val);
        await api.sftpWriteText(hostId, targetPath, '');
        setNotice(`已建立檔案「${val}」`);
        setInputModal(null);
        await loadDir(cwd);
        setEditingFilePath(targetPath);
      } else {
        const dest = val.startsWith('/') ? val : joinPosix(cwd, val);
        await api.sftpRename(hostId, inputModal.entry.path, dest);
        setNotice(`已重新命名為「${val}」`);
        setInputModal(null);
        await loadDir(cwd);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '操作失敗');
    }
  };

  const handleCopyPath = async (remotePath: string) => {
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(remotePath);
      } else {
        const ta = document.createElement('textarea');
        ta.value = remotePath;
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        document.execCommand('copy');
        document.body.removeChild(ta);
      }
      setNotice(`已複製路徑：${remotePath}`);
    } catch {
      setError('複製失敗，請手動選取路徑');
    }
  };

  const handleConfirmDelete = async () => {
    if (!hostId || deleteTargets.length === 0) return;
    const targets = [...deleteTargets];
    setDeleteTargets([]);
    setError('');
    setNotice('');
    setLoading(true);
    let deleted = 0;
    const errors: string[] = [];
    for (const item of targets) {
      try {
        await api.sftpDelete(hostId, item.path);
        deleted++;
      } catch (err) {
        errors.push(`${item.name}: ${err instanceof Error ? err.message : '刪除失敗'}`);
      }
    }
    if (errors.length > 0) {
      setError(`已刪除 ${deleted} 個項目，另有 ${errors.length} 個失敗：${errors[0]}`);
    } else if (targets.length === 1) {
      setNotice(`已刪除「${targets[0].name}」`);
    } else {
      setNotice(`已成功批次刪除 ${deleted} 個遠端項目`);
    }
    await loadDir(cwd);
  };

  if (!hostId) {
    return (
      <div className="sftp-pane sftp-empty-state">
        <p>「快速連線」分頁未儲存主機設定，請先將主機加入左側清單即可使用 SFTP 檔案管理。</p>
      </div>
    );
  }

  const selectedItems = entries.filter((e) => selectedPaths.has(e.path));

  return (
    <div className="sftp-root">
      <div className="sftp-global-bar">
        <div className="sftp-global-controls">
          <button
            type="button"
            className={`btn btn-sm${showLocal ? ' btn-active-outline' : ''}`}
            title={showLocal ? '隱藏左側本地資料夾' : '開啟 FileZilla 本地雙欄'}
            onClick={() => setShowLocal((v) => !v)}
          >
            <HardDrive size={13} />
            {showLocal ? '收合本地' : '本地資料夾'}
          </button>
          {showLocal && hasLocalDir && (
            <>
              <button
                type="button"
                className={`btn btn-sm${syncBrowse ? ' btn-active-outline' : ''}`}
                title="開啟後，左邊或右邊切換資料夾時另一邊會自動同步切換"
                onClick={toggleSyncBrowse}
              >
                <Link2 size={13} />
                左右連動
              </button>
              <button
                type="button"
                className={`btn btn-sm${showDiff ? ' btn-active-outline' : ''}`}
                title="以檔案大小比對左右差異、對齊同名檔案並用顏色標示"
                onClick={() => setShowDiff((v) => !v)}
              >
                <GitCompare size={13} />
                差異對齊
              </button>
              {showDiff && (
                <button
                  type="button"
                  className={`btn btn-sm${onlyDiff ? ' btn-active-outline' : ''}`}
                  title="只顯示大小不同或僅單側存在的項目"
                  onClick={() => setOnlyDiff((v) => !v)}
                >
                  <Filter size={13} />
                  只看差異
                </button>
              )}
              <button
                type="button"
                className="btn btn-primary btn-sm"
                title="FreeFileSync 風格：遞迴掃描整個目錄樹並一鍵同步差異檔案"
                disabled={!cwd || transferring}
                onClick={() => setSyncModalOpen(true)}
              >
                <RefreshCw size={13} />
                比對同步
              </button>
            </>
          )}
          <button
            type="button"
            className={`btn btn-sm${showHidden ? ' btn-active-outline' : ''}`}
            title={showHidden ? '隱藏 . 開頭檔案' : '顯示隱藏檔'}
            onClick={() => setShowHidden((v) => !v)}
          >
            {showHidden ? <Eye size={13} /> : <EyeOff size={13} />}
            隱藏檔
          </button>
        </div>

        {compareActive && (
          <div className="sftp-diff-legend" aria-label="差異顏色說明">
            <span className="legend-item">
              <span className="legend-dot legend-dot-size" />
              大小不同
            </span>
            <span className="legend-item">
              <span className="legend-dot legend-dot-local" />
              僅本地
            </span>
            <span className="legend-item">
              <span className="legend-dot legend-dot-remote" />
              僅遠端
            </span>
          </div>
        )}
      </div>

      {error && <div className="sftp-banner sftp-banner-error">{error}</div>}
      {notice && <div className="sftp-banner sftp-banner-ok">{notice}</div>}

      <div
        ref={dualContainerRef}
        className={`sftp-dual-container${showLocal ? ' dual-open' : ''}${draggingSplit ? ' is-resizing' : ''}`}
      >
        {showLocal && (
          <>
            <div className="sftp-dual-left" style={{ flex: `0 0 ${leftPct}%` }}>
              <LocalFilePane
                ref={localPaneRef}
                hostId={hostId}
                busy={transferring}
                remoteReady={Boolean(cwd)}
                defaultLocalDir={defaultLocalDir}
                remoteMap={remoteMap}
                alignedSlots={alignedSlots}
                showDiff={showDiff}
                onlyDiff={onlyDiff}
                showHidden={showHidden}
                onUploadBatch={handleUploadBatch}
                onDirStateChange={handleLocalDirStateChange}
                onEntriesChange={setLocalMap}
                onSyncNavigate={handleLocalSyncNavigate}
                onScrollSync={handleLocalScrollSync}
              />
            </div>
            <div
              className="split-resizer"
              role="separator"
              aria-orientation="vertical"
              aria-label="拖曳調整本地與遠端欄位寬度（雙擊回復 50/50）"
              title="拖曳調整寬度（雙擊回復 50 / 50）"
              onPointerDown={handleStartDragSplit}
              onDoubleClick={() => {
                setLeftPct(50);
                localStorage.setItem('webterm_sftp_split_pct', '50');
              }}
            />
          </>
        )}

        <div
          className={`sftp-pane sftp-dual-right${dragOver ? ' drag-over' : ''}`}
          onDragOver={(e) => {
            e.preventDefault();
            setDragOver(true);
          }}
          onDragLeave={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
              setDragOver(false);
            }
          }}
          onDrop={handleDrop}
        >
          <div className="sftp-toolbar">
            <div className="sftp-nav-btns">
              <button
                type="button"
                className="btn-icon"
                title="回上一層"
                aria-label="遠端回上一層"
                disabled={loading || cwd === '/'}
                onClick={handleRemoteGoParent}
              >
                <ArrowUp size={15} />
              </button>
              <button
                type="button"
                className="btn-icon"
                title="回到家目錄"
                aria-label="遠端回到家目錄"
                disabled={loading}
                onClick={() => void loadDir('~')}
              >
                <Home size={15} />
              </button>
              <button
                type="button"
                className="btn-icon"
                title="重新整理"
                aria-label="重新整理遠端目錄"
                disabled={loading}
                onClick={() => void loadDir(cwd)}
              >
                <RefreshCw size={14} className={loading ? 'spin' : ''} />
              </button>
              {onSendCdToTerminal && (
                <button
                  type="button"
                  className="btn-icon"
                  title={`在終端機切換至此目錄 (cd ${cwd || '/'})`}
                  aria-label="在終端機切換至此目錄"
                  disabled={!cwd}
                  onClick={() => onSendCdToTerminal(cwd)}
                >
                  <Terminal size={14} style={{ color: 'var(--accent)' }} />
                </button>
              )}
            </div>

            <span className="sftp-pane-badge sftp-pane-badge-remote">遠端</span>

            <form className="sftp-path-form" onSubmit={handlePathSubmit}>
              <input
                type="text"
                aria-label="遠端目錄路徑"
                value={pathInput}
                onChange={(e) => setPathInput(e.target.value)}
                placeholder="/path/to/dir"
              />
            </form>

            <div className="sftp-action-btns">
              {showLocal && hasLocalDir && selectedItems.length > 0 && (
                <button
                  type="button"
                  className="btn btn-primary btn-sm"
                  disabled={transferring}
                  onClick={() => void handleDownloadToLocal(selectedItems)}
                >
                  <ArrowLeft size={13} />
                  下載 ({selectedItems.length})
                </button>
              )}
              {selectedItems.length > 0 && (
                <button
                  type="button"
                  className="btn btn-sm"
                  title="批次變更已選取項目的權限 (chmod)"
                  onClick={() => setChmodTargets(selectedItems)}
                >
                  <Shield size={13} />
                  權限 ({selectedItems.length})
                </button>
              )}
              {selectedItems.length > 0 && (
                <button
                  type="button"
                  className="btn btn-sm"
                  style={{ color: 'var(--danger)', borderColor: 'color-mix(in srgb, var(--danger) 45%, transparent)' }}
                  title="批次刪除已選取的遠端檔案與資料夾"
                  disabled={loading}
                  onClick={() => setDeleteTargets(selectedItems)}
                >
                  <Trash2 size={13} />
                  刪除 ({selectedItems.length})
                </button>
              )}
              <button
                type="button"
                className="btn btn-sm"
                title="建立遠端檔案"
                aria-label="建立遠端檔案"
                disabled={loading || !cwd}
                onClick={() => setInputModal({ mode: 'mkfile', value: '' })}
              >
                <FilePlus size={14} />
              </button>
              <button
                type="button"
                className="btn btn-sm"
                title="建立遠端資料夾"
                aria-label="建立遠端資料夾"
                disabled={loading || !cwd}
                onClick={() => setInputModal({ mode: 'mkdir', value: '' })}
              >
                <FolderPlus size={14} />
              </button>
              <input
                ref={fileInputRef}
                type="file"
                multiple
                style={{ display: 'none' }}
                onChange={handleFileInputChange}
              />
              <button
                type="button"
                className="btn btn-primary btn-sm"
                disabled={transferring || !cwd}
                onClick={() => fileInputRef.current?.click()}
              >
                <Upload size={14} />
                {transferring ? '傳輸中...' : '上傳'}
              </button>
            </div>
          </div>

          <div className="sftp-breadcrumbs" aria-label="遠端目錄路徑導覽">
            {breadcrumbs.map((b, idx) => (
              <span key={b.path} className="sftp-crumb-item">
                {idx > 0 && <span className="sftp-crumb-sep">/</span>}
                <button
                  type="button"
                  className="sftp-crumb-btn"
                  onClick={() => void loadDir(b.path)}
                >
                  {b.label}
                </button>
              </span>
            ))}
            <span className="sftp-count">{visibleEntries.length} 個項目</span>
          </div>

          <div
            ref={remoteTableWrapRef}
            className="sftp-table-wrap sftp-selectable"
            tabIndex={0}
            role="region"
            aria-label="遠端 SFTP 檔案清單"
            onKeyDown={handleRemoteTableKeyDown}
            onScroll={(e) => {
              if (ignoreNextRemoteScrollRef.current) {
                ignoreNextRemoteScrollRef.current = false;
                return;
              }
              localPaneRef.current?.setScrollTop(e.currentTarget.scrollTop);
            }}
          >
            <table className="sftp-table">
              <thead>
                <tr>
                  {showLocal && hasLocalDir && (
                    <th style={{ width: 28 }}>
                      {renderedSelectablePaths.length > 0 && (
                        <input
                          type="checkbox"
                          aria-label="全選遠端檔案"
                          title="全選 / 取消全選 (Ctrl+A)"
                          checked={allRemoteFilesSelected}
                          onChange={toggleSelectAllRemote}
                        />
                      )}
                    </th>
                  )}
                  <th>遠端名稱</th>
                  <th className="col-size">大小</th>
                  <th className="col-mode">權限</th>
                  <th className="col-time">修改時間</th>
                  <th className="col-actions">操作</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  className={cwd && cwd !== '/' ? 'sftp-row-dir' : 'sftp-row-placeholder'}
                  onClick={cwd && cwd !== '/' ? handleRemoteGoParent : undefined}
                >
                  {showLocal && hasLocalDir && <td></td>}
                  <td colSpan={5}>
                    <div className="sftp-name-cell">
                      {cwd && cwd !== '/' ? (
                        <>
                          <Folder size={15} style={{ color: 'var(--warning)' }} />
                          <span>..</span>
                        </>
                      ) : (
                        <span className="hint-text">（根目錄 /）</span>
                      )}
                    </div>
                  </td>
                </tr>
                {alignedSlots ? (
                  alignedSlots.length === 0 && !loading ? (
                    <tr>
                      <td colSpan={showLocal && hasLocalDir ? 6 : 5} className="sftp-empty-row">
                        {onlyDiff
                          ? '此目錄沒有與本地不同的項目'
                          : '此目錄為空（可直接拖拉檔案到此處上傳）'}
                      </td>
                    </tr>
                  ) : (
                    alignedSlots.map((slot) => {
                      const entry = remoteEntryByName.get(slot.name);
                      if (!entry) {
                        return (
                          <tr key={`rph-${slot.name}`} className="sftp-row-placeholder">
                            {showLocal && hasLocalDir && <td></td>}
                            <td colSpan={5}>
                              <span className="placeholder-dash">—</span>
                            </td>
                          </tr>
                        );
                      }
                      const diff = getRemoteDiffState(entry);
                      const peer = localMap[entry.name];
                      const isSelected = selectedPaths.has(entry.path);
                      const rowClass = [
                        entry.is_dir ? 'sftp-row-dir' : 'sftp-row-file',
                        diff === 'size-diff' ? 'row-diff-size' : '',
                        diff === 'only-remote' ? 'row-diff-only-remote' : '',
                        isSelected ? 'row-selected' : '',
                      ]
                        .filter(Boolean)
                        .join(' ');
                      const sizeTip =
                        diff === 'size-diff' && peer && !peer.isDir
                          ? `大小不同（遠端 ${formatBytes(entry.size)} ≠ 本地 ${formatBytes(peer.size)}）`
                          : diff === 'only-remote'
                            ? '僅遠端存在（本地無此項目）'
                            : entry.is_dir
                              ? '單擊選取、雙擊進入資料夾'
                              : undefined;

                      return (
                        <tr
                          key={entry.path}
                          className={rowClass}
                          title={sizeTip}
                          onClick={(e) => {
                            if (showLocal && hasLocalDir) {
                              remoteTableWrapRef.current?.focus({ preventScroll: true });
                              handleRemoteFileRowSelect(entry.path, e, false);
                            }
                          }}
                          onDoubleClick={() => {
                            if (entry.is_dir) {
                              void handleRemoteEnterDir(entry);
                            } else if (showLocal && hasLocalDir) {
                              void handleDownloadToLocal([entry]);
                            } else {
                              window.location.href = api.sftpDownloadUrl(hostId, entry.path);
                            }
                          }}
                        >
                          {showLocal && hasLocalDir && (
                            <td onClick={(e) => e.stopPropagation()}>
                              <input
                                type="checkbox"
                                aria-label={`選取 ${entry.name}`}
                                checked={isSelected}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  handleRemoteFileRowSelect(entry.path, e, true);
                                }}
                                onChange={() => {}}
                              />
                            </td>
                          )}
                          <td>
                            <div className="sftp-name-cell">
                              {entry.is_dir ? (
                                <Folder size={15} style={{ color: 'var(--warning)', flexShrink: 0 }} />
                              ) : (
                                <File
                                  size={15}
                                  style={{
                                    color:
                                      diff === 'size-diff'
                                        ? 'var(--warning)'
                                        : diff === 'only-remote'
                                          ? '#c084fc'
                                          : 'var(--text-secondary)',
                                    flexShrink: 0,
                                  }}
                                />
                              )}
                              <span className="sftp-entry-name" title={entry.name}>
                                {entry.name}
                                {entry.is_symlink ? ' →' : ''}
                              </span>
                              {diff === 'size-diff' && (
                                <span className="diff-tag diff-tag-size">大小不同</span>
                              )}
                              {diff === 'only-remote' && (
                                <span className="diff-tag diff-tag-remote">僅遠端</span>
                              )}
                            </div>
                          </td>
                          <td className="col-size mono">
                            {entry.is_dir ? '—' : formatBytes(entry.size)}
                          </td>
                          <td
                            className="col-mode mono sftp-mode-clickable"
                            title="點擊變更權限 (chmod)"
                            onClick={(e) => {
                              e.stopPropagation();
                              setChmodTargets([entry]);
                            }}
                          >
                            {entry.mode}
                          </td>
                          <td className="col-time mono">{formatTime(entry.mod_time)}</td>
                          <td className="col-actions" onClick={(e) => e.stopPropagation()}>
                            <div className="sftp-row-actions">
                              {showLocal && hasLocalDir && (
                                <button
                                  type="button"
                                  className="btn-icon"
                                  title={
                                    entry.is_dir
                                      ? '整包下載資料夾至左側本地資料夾'
                                      : '直接下載至左側本地資料夾'
                                  }
                                  aria-label={`下載 ${entry.name} 至左側本地資料夾`}
                                  disabled={transferring}
                                  onClick={() => void handleDownloadToLocal([entry])}
                                >
                                  <ArrowLeft size={15} style={{ color: 'var(--success)' }} />
                                </button>
                              )}
                              {!entry.is_dir && (
                                <button
                                  type="button"
                                  className="btn-icon"
                                  title="線上編輯文字檔"
                                  aria-label={`編輯 ${entry.name}`}
                                  onClick={() => setEditingFilePath(entry.path)}
                                >
                                  <FileCode2 size={14} style={{ color: 'var(--accent)' }} />
                                </button>
                              )}
                              {!entry.is_dir && (
                                <a
                                  className="btn-icon"
                                  href={api.sftpDownloadUrl(hostId, entry.path)}
                                  download={entry.name}
                                  title="透過瀏覽器下載"
                                  aria-label={`下載 ${entry.name}`}
                                >
                                  <Download size={14} />
                                </a>
                              )}
                              <button
                                type="button"
                                className="btn-icon"
                                title="複製完整遠端路徑"
                                aria-label={`複製 ${entry.name} 完整路徑`}
                                onClick={() => void handleCopyPath(entry.path)}
                              >
                                <Copy size={13} />
                              </button>
                              <button
                                type="button"
                                className="btn-icon"
                                title="變更權限 (chmod)"
                                aria-label={`變更 ${entry.name} 權限`}
                                onClick={() => setChmodTargets([entry])}
                              >
                                <Shield size={13} />
                              </button>
                              <button
                                type="button"
                                className="btn-icon"
                                title="重新命名"
                                aria-label={`重新命名 ${entry.name}`}
                                onClick={() =>
                                  setInputModal({ mode: 'rename', entry, value: entry.name })
                                }
                              >
                                <Pencil size={13} />
                              </button>
                              <button
                                type="button"
                                className="btn-icon"
                                title="刪除"
                                aria-label={`刪除 ${entry.name}`}
                                onClick={() => setDeleteTargets([entry])}
                              >
                                <Trash2 size={13} />
                              </button>
                            </div>
                          </td>
                        </tr>
                      );
                    })
                  )
                ) : visibleEntries.length === 0 && !loading ? (
                <tr>
                  <td colSpan={showLocal && hasLocalDir ? 6 : 5} className="sftp-empty-row">
                    {onlyDiff
                      ? '此目錄沒有與本地不同的項目'
                      : '此目錄為空（可直接拖拉檔案到此處上傳）'}
                  </td>
                </tr>
              ) : (
                visibleEntries.map((entry) => {
                  const diff = getRemoteDiffState(entry);
                  const peer = localMap[entry.name];
                  const isSelected = selectedPaths.has(entry.path);
                  const rowClass = [
                    entry.is_dir ? 'sftp-row-dir' : 'sftp-row-file',
                    diff === 'size-diff' ? 'row-diff-size' : '',
                    diff === 'only-remote' ? 'row-diff-only-remote' : '',
                    isSelected ? 'row-selected' : '',
                  ]
                    .filter(Boolean)
                    .join(' ');
                  const sizeTip =
                    diff === 'size-diff' && peer && !peer.isDir
                      ? `大小不同（遠端 ${formatBytes(entry.size)} ≠ 本地 ${formatBytes(peer.size)}）`
                      : diff === 'only-remote'
                        ? '僅遠端存在（本地無此項目）'
                        : entry.is_dir
                          ? '單擊選取、雙擊進入資料夾'
                          : undefined;

                  return (
                    <tr
                      key={entry.path}
                      className={rowClass}
                      title={sizeTip}
                      onClick={(e) => {
                        if (showLocal && hasLocalDir) {
                          remoteTableWrapRef.current?.focus({ preventScroll: true });
                          handleRemoteFileRowSelect(entry.path, e, false);
                        }
                      }}
                      onDoubleClick={() => {
                        if (entry.is_dir) {
                          void handleRemoteEnterDir(entry);
                        } else if (showLocal && hasLocalDir) {
                          void handleDownloadToLocal([entry]);
                        } else {
                          window.location.href = api.sftpDownloadUrl(hostId, entry.path);
                        }
                      }}
                    >
                      {showLocal && hasLocalDir && (
                        <td onClick={(e) => e.stopPropagation()}>
                          <input
                            type="checkbox"
                            aria-label={`選取 ${entry.name}`}
                            checked={isSelected}
                            onClick={(e) => {
                              e.stopPropagation();
                              handleRemoteFileRowSelect(entry.path, e, true);
                            }}
                            onChange={() => {}}
                          />
                        </td>
                      )}
                      <td>
                        <div className="sftp-name-cell">
                          {entry.is_dir ? (
                            <Folder size={15} style={{ color: 'var(--warning)', flexShrink: 0 }} />
                          ) : (
                            <File
                              size={15}
                              style={{
                                color:
                                  diff === 'size-diff'
                                    ? 'var(--warning)'
                                    : diff === 'only-remote'
                                      ? '#c084fc'
                                      : 'var(--text-secondary)',
                                flexShrink: 0,
                              }}
                            />
                          )}
                          <span className="sftp-entry-name" title={entry.name}>
                            {entry.name}
                            {entry.is_symlink ? ' →' : ''}
                          </span>
                          {diff === 'size-diff' && (
                            <span className="diff-tag diff-tag-size">大小不同</span>
                          )}
                          {diff === 'only-remote' && (
                            <span className="diff-tag diff-tag-remote">僅遠端</span>
                          )}
                        </div>
                      </td>
                      <td className="col-size mono">
                        {entry.is_dir ? '—' : formatBytes(entry.size)}
                      </td>
                      <td
                        className="col-mode mono sftp-mode-clickable"
                        title="點擊變更權限 (chmod)"
                        onClick={(e) => {
                          e.stopPropagation();
                          setChmodTargets([entry]);
                        }}
                      >
                        {entry.mode}
                      </td>
                      <td className="col-time mono">{formatTime(entry.mod_time)}</td>
                      <td className="col-actions" onClick={(e) => e.stopPropagation()}>
                        <div className="sftp-row-actions">
                          {showLocal && hasLocalDir && (
                            <button
                              type="button"
                              className="btn-icon"
                              title={
                                entry.is_dir
                                  ? '整包下載資料夾至左側本地資料夾'
                                  : '直接下載至左側本地資料夾'
                              }
                              aria-label={`下載 ${entry.name} 至左側本地資料夾`}
                              disabled={transferring}
                              onClick={() => void handleDownloadToLocal([entry])}
                            >
                              <ArrowLeft size={15} style={{ color: 'var(--success)' }} />
                            </button>
                          )}
                          {!entry.is_dir && (
                            <button
                              type="button"
                              className="btn-icon"
                              title="線上編輯文字檔"
                              aria-label={`編輯 ${entry.name}`}
                              onClick={() => setEditingFilePath(entry.path)}
                            >
                              <FileCode2 size={14} style={{ color: 'var(--accent)' }} />
                            </button>
                          )}
                          {!entry.is_dir && (
                            <a
                              className="btn-icon"
                              href={api.sftpDownloadUrl(hostId, entry.path)}
                              download={entry.name}
                              title="透過瀏覽器下載"
                              aria-label={`下載 ${entry.name}`}
                            >
                              <Download size={14} />
                            </a>
                          )}
                          <button
                            type="button"
                            className="btn-icon"
                            title="複製完整遠端路徑"
                            aria-label={`複製 ${entry.name} 完整路徑`}
                            onClick={() => void handleCopyPath(entry.path)}
                          >
                            <Copy size={13} />
                          </button>
                          <button
                            type="button"
                            className="btn-icon"
                            title="變更權限 (chmod)"
                            aria-label={`變更 ${entry.name} 權限`}
                            onClick={() => setChmodTargets([entry])}
                          >
                            <Shield size={13} />
                          </button>
                          <button
                            type="button"
                            className="btn-icon"
                            title="重新命名"
                            aria-label={`重新命名 ${entry.name}`}
                            onClick={() =>
                              setInputModal({ mode: 'rename', entry, value: entry.name })
                            }
                          >
                            <Pencil size={13} />
                          </button>
                          <button
                            type="button"
                            className="btn-icon"
                            title="刪除"
                            aria-label={`刪除 ${entry.name}`}
                            onClick={() => setDeleteTargets([entry])}
                          >
                            <Trash2 size={13} />
                          </button>
                        </div>
                      </td>
                    </tr>
                  );
                })
              )}
            </tbody>
          </table>
        </div>

        {dragOver && (
          <div className="sftp-drop-overlay">
            <Upload size={32} />
            <div>放開以上傳檔案至 {cwd}</div>
          </div>
        )}

        <dialog
          ref={inputDialogRef}
          className="wt-dialog"
          style={{ width: 'min(420px, calc(100vw - 32px))' }}
          aria-labelledby={inputDialogTitleId}
          onClose={() => {
            if (inputDialogRef.current) inputDialogRef.current.returnValue = '';
            setInputModal(null);
          }}
        >
          <div className="dialog-header">
            <h1 id={inputDialogTitleId}>
              {inputModal?.mode === 'mkdir'
                ? '建立遠端資料夾'
                : inputModal?.mode === 'mkfile'
                  ? '建立遠端檔案'
                  : '重新命名'}
            </h1>
          </div>
          <form onSubmit={handleInputModalSubmit}>
            <div className="dialog-body">
              <div className="field">
                <label htmlFor="sftp-name-input">
                  {inputModal?.mode === 'mkdir'
                    ? '資料夾名稱'
                    : inputModal?.mode === 'mkfile'
                      ? '檔案名稱（建立後將自動開啟編輯器）'
                      : '新名稱（或完整路徑）'}
                </label>
                <input
                  id="sftp-name-input"
                  type="text"
                  autoFocus
                  required
                  placeholder={
                    inputModal?.mode === 'mkfile' ? '例如：index.php、notes.txt' : undefined
                  }
                  value={inputModal?.value ?? ''}
                  onChange={(e) =>
                    setInputModal((prev) => (prev ? { ...prev, value: e.target.value } : null))
                  }
                />
              </div>
            </div>
            <div className="dialog-footer">
              <button type="button" className="btn" onClick={() => setInputModal(null)}>
                取消
              </button>
              <button type="submit" className="btn btn-primary">
                確定
              </button>
            </div>
          </form>
        </dialog>

        <ConfirmDialog
          open={deleteTargets.length > 0}
          title={
            deleteTargets.length > 1
              ? `確定要批次刪除這 ${deleteTargets.length} 個遠端項目？`
              : '確定要刪除此遠端項目？'
          }
          message={
            deleteTargets.length === 1
              ? `即將永久刪除遠端${deleteTargets[0].is_dir ? '資料夾（含所有子檔案）' : '檔案'}「${deleteTargets[0].path}」，此操作無法復原。`
              : deleteTargets.length > 1
                ? (() => {
                    const dirCount = deleteTargets.filter((t) => t.is_dir).length;
                    const fileCount = deleteTargets.length - dirCount;
                    const preview = deleteTargets
                      .slice(0, 6)
                      .map((t) => `${t.is_dir ? '[目錄] ' : ''}${t.name}`)
                      .join('\n');
                    const more =
                      deleteTargets.length > 6
                        ? `\n...（另有 ${deleteTargets.length - 6} 個項目）`
                        : '';
                    return `即將永久刪除 ${dirCount} 個資料夾（含所有子檔案）與 ${fileCount} 個檔案，此操作無法復原：\n\n${preview}${more}`;
                  })()
                : ''
          }
          onCancel={() => setDeleteTargets([])}
          onConfirm={() => void handleConfirmDelete()}
        />

        <SftpEditorModal
          hostId={hostId}
          filePath={editingFilePath}
          onClose={() => setEditingFilePath(null)}
          onSaved={() => loadDir(cwd)}
        />

        <SftpChmodModal
          hostId={hostId}
          targets={chmodTargets}
          onClose={() => setChmodTargets([])}
          onApplied={async (message) => {
            setNotice(message);
            await loadDir(cwd);
          }}
        />

        <SyncModal
          open={syncModalOpen}
          hostId={hostId}
          remoteCwd={cwd}
          localLabel={localDirLabel}
          localPaneRef={localPaneRef}
          onClose={() => setSyncModalOpen(false)}
          onSyncComplete={async () => {
            await loadDir(cwd);
            await localPaneRef.current?.refresh();
          }}
        />
      </div>
    </div>
    </div>
  );
}
