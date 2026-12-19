import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Check,
  ChevronDown,
  CornerDownLeft,
  Radio,
  Send,
  Square,
  X,
} from 'lucide-react';
import type { TerminalTab } from '../types';

export const BROADCAST_CMD_EVENT = 'webterm:broadcast-cmd';

export interface BroadcastCmdDetail {
  targetTabIds: string[];
  data: string;
}

type TargetMode = 'all' | 'active' | 'selected';

interface CommandBroadcastBarProps {
  open: boolean;
  tabs: TerminalTab[];
  activeTabId: string | null;
  onClose: () => void;
}

const HISTORY_KEY = 'webterm_broadcast_history';

function loadHistory(): string[] {
  try {
    const raw = localStorage.getItem(HISTORY_KEY);
    const parsed = raw ? (JSON.parse(raw) as unknown) : [];
    return Array.isArray(parsed)
      ? parsed.filter((s): s is string => typeof s === 'string').slice(0, 50)
      : [];
  } catch {
    return [];
  }
}

export function CommandBroadcastBar({
  open,
  tabs,
  activeTabId,
  onClose,
}: CommandBroadcastBarProps) {
  const [command, setCommand] = useState('');
  const [targetMode, setTargetMode] = useState<TargetMode>('all');
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [pickerOpen, setPickerOpen] = useState(false);
  const [autoEnter, setAutoEnter] = useState(true);
  const [history, setHistory] = useState<string[]>(() => loadHistory());
  const [historyIdx, setHistoryIdx] = useState<number>(-1);
  const [lastSentInfo, setLastSentInfo] = useState<string>('');
  const inputRef = useRef<HTMLInputElement>(null);
  const pickerRef = useRef<HTMLDivElement>(null);

  // 清除已關閉分頁的選取狀態
  useEffect(() => {
    const validIds = new Set(tabs.map((t) => t.id));
    setSelectedIds((prev) => {
      let changed = false;
      const next = new Set<string>();
      for (const id of prev) {
        if (validIds.has(id)) next.add(id);
        else changed = true;
      }
      return changed ? next : prev;
    });
  }, [tabs]);

  // 點擊外部自動關閉指定分頁下拉選單
  useEffect(() => {
    if (!pickerOpen) return;
    const onDocClick = (e: MouseEvent) => {
      if (pickerRef.current && !pickerRef.current.contains(e.target as Node)) {
        setPickerOpen(false);
      }
    };
    document.addEventListener('mousedown', onDocClick);
    return () => document.removeEventListener('mousedown', onDocClick);
  }, [pickerOpen]);

  // 開啟時自動聚焦輸入框
  useEffect(() => {
    if (open) {
      requestAnimationFrame(() => inputRef.current?.focus());
    }
  }, [open]);

  const connectedTabs = useMemo(
    () => tabs.filter((t) => t.status === 'connected'),
    [tabs]
  );

  const resolvedTargets = useMemo(() => {
    if (targetMode === 'all') {
      return connectedTabs;
    }
    if (targetMode === 'active') {
      return connectedTabs.filter((t) => t.id === activeTabId);
    }
    return connectedTabs.filter((t) => selectedIds.has(t.id));
  }, [targetMode, connectedTabs, activeTabId, selectedIds]);

  const dispatchData = (raw: string, displayLabel?: string) => {
    if (resolvedTargets.length === 0) {
      setLastSentInfo('沒有已連線的目標終端機');
      return;
    }
    const detail: BroadcastCmdDetail = {
      targetTabIds: resolvedTargets.map((t) => t.id),
      data: raw,
    };
    window.dispatchEvent(new CustomEvent<BroadcastCmdDetail>(BROADCAST_CMD_EVENT, { detail }));
    setLastSentInfo(
      `已送出${displayLabel ? ` ${displayLabel} ` : ' '}至 ${resolvedTargets.length} 個終端機`
    );
  };

  const handleSend = () => {
    if (!command && !autoEnter) return;
    const trimmed = command.trim();
    const payload = autoEnter ? `${command}\r` : command;
    dispatchData(payload);

    if (trimmed) {
      setHistory((prev) => {
        const next = [trimmed, ...prev.filter((item) => item !== trimmed)].slice(0, 50);
        try {
          localStorage.setItem(HISTORY_KEY, JSON.stringify(next));
        } catch {
          // ignore
        }
        return next;
      });
    }
    setCommand('');
    setHistoryIdx(-1);
    inputRef.current?.focus();
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
      e.preventDefault();
      handleSend();
      return;
    }
    if (e.key === 'ArrowUp') {
      if (history.length === 0) return;
      e.preventDefault();
      const nextIdx = Math.min(history.length - 1, historyIdx + 1);
      setHistoryIdx(nextIdx);
      setCommand(history[nextIdx]);
      return;
    }
    if (e.key === 'ArrowDown') {
      if (historyIdx <= 0) {
        setHistoryIdx(-1);
        setCommand('');
      } else {
        const nextIdx = historyIdx - 1;
        setHistoryIdx(nextIdx);
        setCommand(history[nextIdx]);
      }
      e.preventDefault();
    }
  };

  const toggleSelectedTab = (tabId: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(tabId)) next.delete(tabId);
      else next.add(tabId);
      return next;
    });
  };

  const selectAllTabs = () => {
    setSelectedIds(new Set(tabs.map((t) => t.id)));
  };

  const clearSelectedTabs = () => {
    setSelectedIds(new Set());
  };

  if (!open || tabs.length === 0) return null;

  return (
    <div className="broadcast-bar" role="region" aria-label="群發指令列">
      <div className="broadcast-controls">
        <span className="broadcast-badge" title="群發指令模式">
          <Radio size={14} />
          <span className="hide-on-mobile">群發</span>
        </span>

        <div className="broadcast-mode-group" role="group" aria-label="發送目標">
          <button
            type="button"
            className={`broadcast-mode-btn${targetMode === 'all' ? ' active' : ''}`}
            onClick={() => {
              setTargetMode('all');
              setPickerOpen(false);
            }}
            title="發送至全部已連線的終端機"
          >
            全部 ({connectedTabs.length})
          </button>
          <button
            type="button"
            className={`broadcast-mode-btn${targetMode === 'active' ? ' active' : ''}`}
            onClick={() => {
              setTargetMode('active');
              setPickerOpen(false);
            }}
            title="只發送至目前檢視中的分頁"
          >
            目前分頁
          </button>
          <div className="broadcast-picker-wrap" ref={pickerRef}>
            <button
              type="button"
              className={`broadcast-mode-btn${targetMode === 'selected' ? ' active' : ''}`}
              onClick={() => {
                setTargetMode('selected');
                setPickerOpen((v) => !v);
              }}
              title="勾選指定的終端機分頁"
            >
              指定 ({selectedIds.size})
              <ChevronDown size={12} />
            </button>

            {pickerOpen && (
              <div className="broadcast-picker-popover">
                <div className="broadcast-picker-head">
                  <span>選擇接收指令的分頁</span>
                  <div style={{ display: 'flex', gap: 6 }}>
                    <button type="button" className="btn-ghost" onClick={selectAllTabs}>
                      全選
                    </button>
                    <button type="button" className="btn-ghost" onClick={clearSelectedTabs}>
                      清空
                    </button>
                  </div>
                </div>
                <div className="broadcast-picker-list">
                  {tabs.map((t) => {
                    const checked = selectedIds.has(t.id);
                    const isOnline = t.status === 'connected';
                    return (
                      <button
                        key={t.id}
                        type="button"
                        className={`broadcast-picker-item${checked ? ' checked' : ''}`}
                        onClick={() => toggleSelectedTab(t.id)}
                      >
                        <span className="broadcast-picker-check">
                          {checked && <Check size={12} />}
                        </span>
                        <span className={`tab-dot ${t.status}`} />
                        <span className="broadcast-picker-title" title={t.subtitle}>
                          {t.title}
                        </span>
                        {!isOnline && <span className="hint-text">未連線</span>}
                      </button>
                    );
                  })}
                </div>
              </div>
            )}
          </div>
        </div>

        <div className="broadcast-input-wrap">
          <input
            ref={inputRef}
            type="text"
            className="broadcast-input mono"
            value={command}
            onChange={(e) => {
              setCommand(e.target.value);
              if (historyIdx !== -1) setHistoryIdx(-1);
            }}
            onKeyDown={handleKeyDown}
            placeholder={
              resolvedTargets.length > 0
                ? `輸入指令並按 Enter，送至 ${resolvedTargets.length} 個終端機（↑↓ 歷史指令）...`
                : '請先勾選或連線至至少一個終端機...'
            }
          />
        </div>

        <label className="broadcast-enter-toggle" title="送出時自動附加 Enter 執行">
          <input
            type="checkbox"
            checked={autoEnter}
            onChange={(e) => setAutoEnter(e.target.checked)}
          />
          <CornerDownLeft size={13} />
          <span className="hide-on-mobile">自動執行</span>
        </label>

        <button
          type="button"
          className="btn btn-sm"
          title="送出 Ctrl+C 中斷所有目標終端機目前程序"
          disabled={resolvedTargets.length === 0}
          onClick={() => dispatchData('\x03', 'Ctrl+C')}
        >
          <Square size={12} />
          <span className="hide-on-mobile">Ctrl+C</span>
        </button>

        <button
          type="button"
          className="btn btn-primary btn-sm"
          disabled={resolvedTargets.length === 0 || (!command && !autoEnter)}
          onClick={handleSend}
        >
          <Send size={13} />
          送出 ({resolvedTargets.length})
        </button>

        <button
          type="button"
          className="btn-icon"
          title="收合群發指令列"
          aria-label="收合群發指令列"
          onClick={onClose}
        >
          <X size={15} />
        </button>
      </div>

      {lastSentInfo && (
        <div className="broadcast-status hint-text">{lastSentInfo}</div>
      )}
    </div>
  );
}
