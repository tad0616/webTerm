import { useEffect, useRef, useState } from 'react';
import { Code2, Columns2, Eraser, FolderOpen, Link2, RotateCw, Terminal as TerminalIcon } from 'lucide-react';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { WebLinksAddon } from '@xterm/addon-web-links';
import type { PaneViewMode, TabStatus, TerminalTab } from '../types';
import {
  PREFS_CHANGED_EVENT,
  getThemePreset,
  loadPreferences,
  type UserPreferences,
} from '../preferences';
import {
  BROADCAST_CMD_EVENT,
  type BroadcastCmdDetail,
} from './CommandBroadcastBar';
import { ConfirmDialog } from './ConfirmDialog';
import { SftpPane } from './SftpPane';
import { SnippetsModal } from './SnippetsModal';

interface TerminalPaneProps {
  tab: TerminalTab;
  active: boolean;
  onStatusChange: (tabId: string, status: TabStatus) => void;
  onViewModeChange?: (tabId: string, mode: PaneViewMode) => void;
  onReconnect: (tabId: string) => void;
}

const MOBILE_SHORTCUT_KEYS: Array<{ label: string; data: string; title: string }> = [
  { label: 'Esc', data: '\x1b', title: 'Escape' },
  { label: 'Tab', data: '\t', title: 'Tab 補全' },
  { label: 'Ctrl+C', data: '\x03', title: '中斷指令 (Ctrl+C)' },
  { label: 'Ctrl+D', data: '\x04', title: '登出 / EOF (Ctrl+D)' },
  { label: 'Ctrl+L', data: '\x0c', title: '清除畫面 (Ctrl+L)' },
  { label: '↑', data: '\x1b[A', title: '上一個指令' },
  { label: '↓', data: '\x1b[B', title: '下一個指令' },
  { label: '←', data: '\x1b[D', title: '游標左移' },
  { label: '→', data: '\x1b[C', title: '游標右移' },
  { label: '/', data: '/', title: '斜線 /' },
  { label: '-', data: '-', title: '減號 -' },
  { label: '|', data: '|', title: '管線 |' },
  { label: '~', data: '~', title: '家目錄 ~' },
];

const MOBILE_FN_KEYS: Array<{ label: string; data: string; title: string }> = [
  { label: 'F1', data: '\x1bOP', title: 'F1' },
  { label: 'F2', data: '\x1bOQ', title: 'F2' },
  { label: 'F3', data: '\x1bOR', title: 'F3' },
  { label: 'F4', data: '\x1bOS', title: 'F4' },
  { label: 'F5', data: '\x1b[15~', title: 'F5' },
  { label: 'F6', data: '\x1b[17~', title: 'F6' },
  { label: 'F7', data: '\x1b[18~', title: 'F7' },
  { label: 'F8', data: '\x1b[19~', title: 'F8' },
  { label: 'F9', data: '\x1b[20~', title: 'F9' },
  { label: 'F10', data: '\x1b[21~', title: 'F10' },
  { label: 'F11', data: '\x1b[23~', title: 'F11' },
  { label: 'F12', data: '\x1b[24~', title: 'F12' },
  { label: 'PgUp', data: '\x1b[5~', title: 'Page Up' },
  { label: 'PgDn', data: '\x1b[6~', title: 'Page Down' },
  { label: 'Home', data: '\x1b[H', title: 'Home' },
  { label: 'End', data: '\x1b[F', title: 'End' },
  { label: 'Del', data: '\x1b[3~', title: 'Delete' },
];

export function TerminalPane({
  tab,
  active,
  onStatusChange,
  onViewModeChange,
  onReconnect,
}: TerminalPaneProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const statusCallbackRef = useRef(onStatusChange);
  statusCallbackRef.current = onStatusChange;
  const [viewMode, setViewMode] = useState<PaneViewMode>(tab.viewMode ?? 'terminal');
  const [sftpMounted, setSftpMounted] = useState((tab.viewMode ?? 'terminal') !== 'terminal');
  const [fnMode, setFnMode] = useState(false);
  const [snippetsOpen, setSnippetsOpen] = useState(false);
  const [followTermDir, setFollowTermDir] = useState<boolean>(
    () => localStorage.getItem('webterm_follow_term_dir') !== 'false'
  );
  const [syncRemoteTarget, setSyncRemoteTarget] = useState<{
    path: string;
    seq: number;
  } | null>(null);
  const followTermDirRef = useRef(followTermDir);
  followTermDirRef.current = followTermDir;
  const viewModeRef = useRef<PaneViewMode>(viewMode);
  viewModeRef.current = viewMode;
  const lastDetectedDirRef = useRef<string>('');
  const syncSeqRef = useRef(1);
  const [termToast, setTermToast] = useState('');
  const [pendingPaste, setPendingPaste] = useState<string | null>(null);
  const toastTimerRef = useRef<number | null>(null);
  const prefsRef = useRef<UserPreferences>(loadPreferences());

  const showToast = (msg: string) => {
    setTermToast(msg);
    if (toastTimerRef.current !== null) {
      window.clearTimeout(toastTimerRef.current);
    }
    toastTimerRef.current = window.setTimeout(() => {
      setTermToast('');
      toastTimerRef.current = null;
    }, 1800);
  };
  const [termSplitPct, setTermSplitPct] = useState<number>(() => {
    const saved = Number(localStorage.getItem('webterm_term_split_pct'));
    return Number.isFinite(saved) && saved >= 20 && saved <= 80 ? saved : 50;
  });
  const paneBodyRef = useRef<HTMLDivElement>(null);
  const [draggingSplit, setDraggingSplit] = useState(false);

  const handleStartDragSplit = (e: React.PointerEvent<HTMLDivElement>) => {
    e.preventDefault();
    const container = paneBodyRef.current;
    if (!container) return;
    setDraggingSplit(true);
    const rect = container.getBoundingClientRect();

    const onMove = (ev: PointerEvent) => {
      const pct = ((ev.clientX - rect.left) / rect.width) * 100;
      const clamped = Math.min(80, Math.max(20, Math.round(pct * 10) / 10));
      setTermSplitPct(clamped);
    };
    const onUp = () => {
      setDraggingSplit(false);
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
      setTermSplitPct((curr) => {
        localStorage.setItem('webterm_term_split_pct', String(curr));
        return curr;
      });
    };
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
  };

  const handleSetViewMode = (mode: PaneViewMode) => {
    setViewMode(mode);
    onViewModeChange?.(tab.id, mode);
    if (mode !== 'terminal') {
      setSftpMounted(true);
    }
    if (mode === 'split' && followTermDirRef.current && lastDetectedDirRef.current) {
      setSyncRemoteTarget({
        path: lastDetectedDirRef.current,
        seq: syncSeqRef.current++,
      });
    }
  };

  const handleToggleFollowTermDir = () => {
    setFollowTermDir((prev) => {
      const next = !prev;
      try {
        localStorage.setItem('webterm_follow_term_dir', String(next));
      } catch {
        // ignore
      }
      if (next && lastDetectedDirRef.current) {
        setSyncRemoteTarget({
          path: lastDetectedDirRef.current,
          seq: syncSeqRef.current++,
        });
        showToast(`已同步至 ${lastDetectedDirRef.current}`);
      } else {
        showToast(next ? '已開啟路徑同步' : '已暫停路徑同步');
      }
      return next;
    });
  };

  const sendKeyInput = (data: string) => {
    if (wsRef.current?.readyState === WebSocket.OPEN) {
      wsRef.current.send(JSON.stringify({ type: 'input', data }));
    }
    termRef.current?.focus();
  };

  useEffect(() => {
    const hostEl = containerRef.current;
    if (!hostEl) return;

    const isSmallScreen = window.matchMedia('(max-width: 768px)').matches;
    const initialPrefs = loadPreferences();
    const initialTheme = getThemePreset(initialPrefs.theme).terminalTheme;
    const term = new Terminal({
      cursorBlink: true,
      fontSize: isSmallScreen
        ? Math.max(11, initialPrefs.terminalFontSize - 1)
        : initialPrefs.terminalFontSize,
      fontFamily: "'Cascadia Code', 'JetBrains Mono', 'Fira Code', Consolas, monospace",
      scrollback: 5000,
      theme: initialTheme,
    });

    const handlePrefsChanged = (ev: Event) => {
      const next = (ev as CustomEvent<UserPreferences>).detail ?? loadPreferences();
      prefsRef.current = next;
      const small = window.matchMedia('(max-width: 768px)').matches;
      term.options.fontSize = small
        ? Math.max(11, next.terminalFontSize - 1)
        : next.terminalFontSize;
      term.options.theme = getThemePreset(next.theme).terminalTheme;
      try {
        fitAddon.fit();
      } catch {
        // ignore
      }
    };
    window.addEventListener(PREFS_CHANGED_EVENT, handlePrefsChanged);

    // PuTTY 經典滑鼠模式：左鍵反白放開即複製
    const handleMouseUp = (e: MouseEvent) => {
      if (e.button !== 0 || !prefsRef.current.copyOnSelect) return;
      if (!term.hasSelection()) return;
      const selected = term.getSelection();
      if (!selected) return;
      if (navigator.clipboard?.writeText) {
        navigator.clipboard
          .writeText(selected)
          .then(() => showToast(`已複製 (${selected.length} 字元)`))
          .catch(() => {});
      }
    };
    hostEl.addEventListener('mouseup', handleMouseUp);

    // PuTTY 經典滑鼠模式：右鍵直接貼上（Shift + 右鍵保留瀏覽器原生選單）
    const handleContextMenu = (e: MouseEvent) => {
      if (!prefsRef.current.rightClickPaste || e.shiftKey) return;
      e.preventDefault();
      if (!navigator.clipboard?.readText) {
        showToast('此瀏覽器環境不支援直接讀取剪貼簿，請用 Ctrl+Shift+V');
        return;
      }
      navigator.clipboard
        .readText()
        .then((text) => {
          if (!text) return;
          if (prefsRef.current.confirmMultilinePaste && /[\r\n]/.test(text)) {
            setPendingPaste(text);
          } else {
            term.paste(text);
            term.focus();
          }
        })
        .catch(() => {
          showToast('請允許瀏覽器讀取剪貼簿權限，或改用 Ctrl+Shift+V');
        });
    };
    hostEl.addEventListener('contextmenu', handleContextMenu);

    const handleBroadcastCmd = (ev: Event) => {
      const detail = (ev as CustomEvent<BroadcastCmdDetail>).detail;
      if (!detail || !detail.targetTabIds.includes(tab.id)) return;
      if (wsRef.current?.readyState === WebSocket.OPEN) {
        wsRef.current.send(JSON.stringify({ type: 'input', data: detail.data }));
      }
    };
    window.addEventListener(BROADCAST_CMD_EVENT, handleBroadcastCmd);

    const fitAddon = new FitAddon();
    term.loadAddon(fitAddon);
    term.loadAddon(new WebLinksAddon());
    term.open(hostEl);
    fitAddon.fit();

    const notifyTermDir = (rawDir: string) => {
      const dir = rawDir.trim();
      if (!dir) return;
      if (dir === lastDetectedDirRef.current) return;
      lastDetectedDirRef.current = dir;
      if (viewModeRef.current === 'split' && followTermDirRef.current) {
        setSyncRemoteTarget({ path: dir, seq: syncSeqRef.current++ });
      }
    };

    // 支援現代 Shell 的 OSC 7 路徑回報 (file://host/path)
    const osc7Disposable = term.parser.registerOscHandler(7, (data) => {
      try {
        const u = new URL(data);
        if (u.protocol === 'file:' && u.pathname) {
          notifyTermDir(decodeURIComponent(u.pathname));
        }
      } catch {
        // ignore malformed OSC 7
      }
      return false;
    });

    const textDecoder = new TextDecoder();
    let promptBuf = '';
    let detectTimer: number | null = null;
    const ansiRe = /\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b[@-Z\\-_]/g;
    // 常見 Prompt 格式：
    //   user@host:/www/wwwroot# 
    //   user@host:~/modules$ 
    //   [user@host /etc/nginx]# 
    const promptDirRe =
      /(?:[A-Za-z0-9._-]+@[A-Za-z0-9._-]+:(\/[^\s#$%>]*|~(?:\/[^\s#$%>]*)?)\s*[#$%>]\s*$|\[[A-Za-z0-9._-]+@[A-Za-z0-9._-]+\s+(\/[^\s\]#$%>]*|~(?:\/[^\s\]#$%>]*)?)\]\s*[#$%>]\s*$)/;

    const inspectPromptChunk = (chunk: string) => {
      const clean = chunk.replace(ansiRe, '');
      promptBuf = (promptBuf + clean).slice(-400);
      if (detectTimer !== null) window.clearTimeout(detectTimer);
      detectTimer = window.setTimeout(() => {
        detectTimer = null;
        const lines = promptBuf.split(/\r\n|\r|\n/);
        for (let i = lines.length - 1; i >= Math.max(0, lines.length - 2); i--) {
          const line = lines[i];
          if (!line.trim()) continue;
          const m = promptDirRe.exec(line);
          if (m) {
            const matchedDir = m[1] || m[2];
            if (matchedDir) notifyTermDir(matchedDir);
          }
          break;
        }
      }, 160);
    };

    termRef.current = term;
    fitRef.current = fitAddon;

    term.writeln(`\x1b[36m[WebTerm]\x1b[0m 正在連線至 ${tab.subtitle} ...`);
    statusCallbackRef.current(tab.id, 'connecting');

    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const wsUrl =
      tab.mode === 'host' && tab.hostId
        ? `${proto}//${window.location.host}/ws/ssh/${tab.hostId}?cols=${term.cols}&rows=${term.rows}`
        : `${proto}//${window.location.host}/ws/ssh/quick`;

    const ws = new WebSocket(wsUrl);
    ws.binaryType = 'arraybuffer';
    wsRef.current = ws;

    let closedByServer = false;

    ws.onopen = () => {
      if (tab.mode === 'quick' && tab.quickParams) {
        ws.send(
          JSON.stringify({
            type: 'connect',
            hostname: tab.quickParams.hostname,
            port: tab.quickParams.port,
            username: tab.quickParams.username,
            auth_type: tab.quickParams.auth_type,
            password: tab.quickParams.password,
            private_key: tab.quickParams.private_key,
            passphrase: tab.quickParams.passphrase,
            cols: term.cols,
            rows: term.rows,
          })
        );
      }
    };

    ws.onmessage = (ev) => {
      if (ev.data instanceof ArrayBuffer) {
        const bytes = new Uint8Array(ev.data);
        term.write(bytes);
        inspectPromptChunk(textDecoder.decode(bytes, { stream: true }));
        return;
      }
      if (typeof ev.data === 'string') {
        try {
          const msg = JSON.parse(ev.data) as {
            type: string;
            status?: string;
            message?: string;
          };
          if (msg.type === 'status' && msg.status === 'connected') {
            statusCallbackRef.current(tab.id, 'connected');
            term.focus();
          } else if (msg.type === 'error') {
            closedByServer = true;
            statusCallbackRef.current(tab.id, 'error');
            term.writeln(`\r\n\x1b[31m[錯誤] ${msg.message || '連線失敗'}\x1b[0m`);
          } else if (msg.type === 'closed') {
            closedByServer = true;
            statusCallbackRef.current(tab.id, 'closed');
            term.writeln(`\r\n\x1b[33m[系統] ${msg.message || '連線已中斷'}\x1b[0m`);
          }
        } catch {
          term.write(ev.data);
        }
      }
    };

    ws.onerror = () => {
      if (!closedByServer) {
        statusCallbackRef.current(tab.id, 'error');
      }
    };

    ws.onclose = () => {
      if (!closedByServer) {
        statusCallbackRef.current(tab.id, 'closed');
        term.writeln('\r\n\x1b[33m[系統] WebSocket 連線已關閉\x1b[0m');
      }
    };

    const dataDisposable = term.onData((data) => {
      if (ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: 'input', data }));
      }
    });

    const sendResize = () => {
      try {
        fitAddon.fit();
        if (ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }));
        }
      } catch {
        // ignore resize errors while hidden
      }
    };

    const resizeObserver = new ResizeObserver(() => {
      sendResize();
    });
    resizeObserver.observe(hostEl);

    const vv = window.visualViewport;
    const onViewportResize = () => {
      requestAnimationFrame(() => sendResize());
    };
    vv?.addEventListener('resize', onViewportResize);

    return () => {
      if (detectTimer !== null) window.clearTimeout(detectTimer);
      osc7Disposable.dispose();
      hostEl.removeEventListener('mouseup', handleMouseUp);
      hostEl.removeEventListener('contextmenu', handleContextMenu);
      window.removeEventListener(PREFS_CHANGED_EVENT, handlePrefsChanged);
      window.removeEventListener(BROADCAST_CMD_EVENT, handleBroadcastCmd);
      vv?.removeEventListener('resize', onViewportResize);
      resizeObserver.disconnect();
      dataDisposable.dispose();
      ws.close();
      term.dispose();
      termRef.current = null;
      fitRef.current = null;
      wsRef.current = null;
    };
  }, [tab.id, tab.hostId, tab.mode, tab.quickParams, tab.subtitle, tab.reconnectKey]);

  useEffect(() => {
    if (active && viewMode !== 'sftp' && fitRef.current && termRef.current) {
      requestAnimationFrame(() => {
        fitRef.current?.fit();
        if (wsRef.current?.readyState === WebSocket.OPEN && termRef.current) {
          wsRef.current.send(
            JSON.stringify({
              type: 'resize',
              cols: termRef.current.cols,
              rows: termRef.current.rows,
            })
          );
        }
        termRef.current?.focus();
      });
    }
  }, [active, viewMode]);

  const statusLabel: Record<TabStatus, string> = {
    connecting: '連線中...',
    connected: '已連線',
    closed: '已斷線',
    error: '連線錯誤',
  };

  return (
    <div className={`terminal-pane${active ? '' : ' hidden'}`}>
      <div className="terminal-toolbar">
        <div className="terminal-toolbar-info">
          <span className={`tab-dot ${tab.status}`} />
          <span>{tab.subtitle}</span>
          <span style={{ color: 'var(--text-muted)' }}>· {statusLabel[tab.status]}</span>
          {termToast && <span className="term-toast">{termToast}</span>}
        </div>
        <div className="terminal-toolbar-right">
          <div className="view-switch" role="group" aria-label="檢視模式">
            <button
              type="button"
              className={viewMode === 'terminal' ? 'active' : ''}
              title="純終端機"
              onClick={() => handleSetViewMode('terminal')}
            >
              <TerminalIcon size={13} />
              終端機
            </button>
            <button
              type="button"
              className={`hide-on-mobile${viewMode === 'split' ? ' active' : ''}`}
              title="左右分割（終端機 + SFTP）"
              onClick={() => handleSetViewMode('split')}
            >
              <Columns2 size={13} />
              分割
            </button>
            <button
              type="button"
              className={viewMode === 'sftp' ? 'active' : ''}
              title="SFTP 檔案管理"
              onClick={() => handleSetViewMode('sftp')}
            >
              <FolderOpen size={13} />
              SFTP
            </button>
          </div>

          {viewMode === 'split' && (
            <button
              type="button"
              className="btn-ghost"
              style={{
                display: 'inline-flex',
                alignItems: 'center',
                gap: 4,
                fontSize: 12,
                color: followTermDir ? 'var(--accent)' : undefined,
                fontWeight: followTermDir ? 600 : undefined,
              }}
              title={
                followTermDir
                  ? '路徑同步開啟中：終端機 cd 時右側 SFTP 自動跟著切換（點擊暫停）'
                  : '路徑同步已暫停（點擊開啟並立即同步）'
              }
              aria-pressed={followTermDir}
              onClick={handleToggleFollowTermDir}
            >
              <Link2 size={13} />
              路徑同步
            </button>
          )}
          <button
            type="button"
            className="btn-ghost"
            style={{ display: 'inline-flex', alignItems: 'center', gap: 4, fontSize: 12 }}
            title="開啟常用指令片段庫 (Snippets)"
            onClick={() => setSnippetsOpen(true)}
          >
            <Code2 size={13} />
            指令
          </button>
          <button
            type="button"
            className="btn-ghost"
            style={{ display: 'inline-flex', alignItems: 'center', gap: 4, fontSize: 12 }}
            onClick={() => termRef.current?.clear()}
          >
            <Eraser size={13} />
            清空
          </button>
          <button
            type="button"
            className="btn-ghost"
            style={{ display: 'inline-flex', alignItems: 'center', gap: 4, fontSize: 12 }}
            onClick={() => onReconnect(tab.id)}
          >
            <RotateCw size={13} />
            重連
          </button>
        </div>
      </div>

      <div
        ref={paneBodyRef}
        className={`pane-body mode-${viewMode}${draggingSplit ? ' is-resizing' : ''}`}
      >
        <div
          ref={containerRef}
          className={`terminal-xterm-host${viewMode === 'sftp' ? ' pane-hidden' : ''}`}
          style={viewMode === 'split' ? { flex: `0 0 ${termSplitPct}%` } : undefined}
        />
        {viewMode === 'split' && (
          <div
            className="split-resizer"
            role="separator"
            aria-orientation="vertical"
            aria-label="拖曳調整終端機與 SFTP 寬度（雙擊回復 50/50）"
            title="拖曳調整寬度（雙擊回復 50 / 50）"
            onPointerDown={handleStartDragSplit}
            onDoubleClick={() => {
              setTermSplitPct(50);
              localStorage.setItem('webterm_term_split_pct', '50');
            }}
          />
        )}
        {sftpMounted && (
          <div className={`sftp-host-wrap${viewMode === 'terminal' ? ' pane-hidden' : ''}`}>
            <SftpPane
              hostId={tab.hostId}
              defaultDualPane={viewMode === 'sftp'}
              defaultLocalDir={tab.defaultLocalDir}
              defaultRemoteDir={tab.defaultRemoteDir}
              syncRemotePath={viewMode === 'split' ? syncRemoteTarget : null}
              onSendCdToTerminal={(remotePath) => {
                const quoted = `'${remotePath.replace(/'/g, `'\\''`)}'`;
                sendKeyInput(`cd ${quoted}\r`);
                lastDetectedDirRef.current = remotePath;
                showToast(`終端機已切換至 ${remotePath}`);
              }}
            />
          </div>
        )}
      </div>

      {viewMode !== 'sftp' && (
        <div className="mobile-keybar" role="toolbar" aria-label="終端機快捷鍵">
          <button
            type="button"
            className={`mobile-key-btn${fnMode ? ' active' : ''}`}
            title="切換 F1~F12 功能鍵"
            aria-pressed={fnMode}
            onPointerDown={(e) => e.preventDefault()}
            onClick={() => setFnMode((v) => !v)}
          >
            Fn
          </button>
          {(fnMode ? MOBILE_FN_KEYS : MOBILE_SHORTCUT_KEYS).map((k) => (
            <button
              key={k.label}
              type="button"
              className="mobile-key-btn"
              title={k.title}
              onPointerDown={(e) => e.preventDefault()}
              onClick={() => sendKeyInput(k.data)}
            >
              {k.label}
            </button>
          ))}
        </div>
      )}

      <SnippetsModal
        open={snippetsOpen}
        onClose={() => setSnippetsOpen(false)}
        onRunCommand={(cmd, autoEnter) => {
          const normalized = cmd.replace(/\r\n/g, '\n').replace(/\n/g, '\r');
          sendKeyInput(autoEnter ? normalized + '\r' : normalized);
        }}
      />

      <ConfirmDialog
        open={pendingPaste !== null}
        title="確認貼上多行內容至終端機？"
        confirmLabel="確定貼上"
        message={
          pendingPaste
            ? (() => {
                const lines = pendingPaste.split(/\r\n|\r|\n/);
                const preview = lines.slice(0, 6).join('\n');
                const more =
                  lines.length > 6 ? `\n...（另有 ${lines.length - 6} 行）` : '';
                return `偵測到剪貼簿包含 ${lines.length} 行文字，貼上後可能會立刻逐行執行。預覽內容：\n\n${preview}${more}`;
              })()
            : ''
        }
        onCancel={() => {
          setPendingPaste(null);
          termRef.current?.focus();
        }}
        onConfirm={() => {
          if (pendingPaste && termRef.current) {
            termRef.current.paste(pendingPaste);
            termRef.current.focus();
          }
          setPendingPaste(null);
        }}
      />
    </div>
  );
}
