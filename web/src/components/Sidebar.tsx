import { useMemo, useState } from 'react';
import {
  BookMarked,
  BookOpen,
  ChevronDown,
  ChevronRight,
  ChevronsDownUp,
  ChevronsUpDown,
  Folder,
  Globe,
  LogOut,
  Pencil,
  Plus,
  LayoutDashboard,
  Search,
  Server,
  Settings,
  ShieldCheck,
  Terminal,
  Trash2,
  X,
  Zap,
} from 'lucide-react';
import type { Host, User } from '../types';

interface SidebarProps {
  user: User;
  hosts: Host[];
  onGoHome: () => void;
  onConnectHost: (host: Host) => void;
  onAddHost: () => void;
  onQuickConnect: () => void;
  onOpenSiteManager: () => void;
  onOpenWebBookmarks: () => void;
  onOpenPreferences: () => void;
  onOpenHelp: () => void;
  onEditHost: (host: Host) => void;
  onDeleteHost: (host: Host) => void;
  onOpenSecurity: () => void;
  /** Shows the link to the optional mobile dashboard. */
  dashboardEnabled?: boolean;
  /** A newer WebTerm version is on GitHub: show a dot on 說明. */
  updateAvailable?: boolean;
  onLogout: () => void;
  onCloseMobile?: () => void;
}

export function Sidebar({
  user,
  hosts,
  onGoHome,
  onConnectHost,
  onAddHost,
  onQuickConnect,
  onOpenSiteManager,
  onOpenWebBookmarks,
  onOpenPreferences,
  onOpenHelp,
  onEditHost,
  onDeleteHost,
  onOpenSecurity,
  dashboardEnabled = false,
  updateAvailable = false,
  onLogout,
  onCloseMobile,
}: SidebarProps) {
  const [query, setQuery] = useState('');
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});

  const grouped = useMemo(() => {
    const q = query.trim().toLowerCase();
    const map = new Map<string, Host[]>();
    for (const h of hosts) {
      if (
        q &&
        !h.name.toLowerCase().includes(q) &&
        !h.hostname.toLowerCase().includes(q) &&
        !h.group_name.toLowerCase().includes(q) &&
        !h.username.toLowerCase().includes(q)
      ) {
        continue;
      }
      const g = h.group_name || '預設分組';
      const arr = map.get(g) ?? [];
      arr.push(h);
      map.set(g, arr);
    }
    return Array.from(map.entries());
  }, [hosts, query]);

  const toggleGroup = (group: string) => {
    setExpanded((prev) => ({ ...prev, [group]: !prev[group] }));
  };

  const isSearching = query.trim() !== '';
  const allExpanded =
    grouped.length > 0 && grouped.every(([g]) => isSearching || !!expanded[g]);

  const handleToggleAllGroups = () => {
    if (allExpanded) {
      setExpanded({});
    } else {
      const next: Record<string, boolean> = {};
      for (const [g] of grouped) next[g] = true;
      setExpanded(next);
    }
  };

  return (
    <aside className="sidebar" aria-label="主機清單">
      <div className="sidebar-header">
        <button
          type="button"
          className="brand-title brand-home-btn"
          title="回到首頁（保留所有已開啟的分頁）"
          onClick={onGoHome}
        >
          <Terminal size={18} />
          <span>WebTerm</span>
        </button>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          <span className="hint-text">V3 Sync</span>
          {onCloseMobile && (
            <button
              type="button"
              className="btn-icon mobile-only"
              aria-label="收合主機清單"
              onClick={onCloseMobile}
            >
              <X size={18} />
            </button>
          )}
        </div>
      </div>

      <div className="sidebar-actions">
        <div className="sidebar-btn-row">
          <button type="button" className="btn btn-primary btn-sm" onClick={onOpenSiteManager}>
            <BookMarked size={14} />
            站臺管理員
          </button>
          <button type="button" className="btn btn-sm" onClick={onOpenWebBookmarks}>
            <Globe size={14} />
            內網網頁
          </button>
        </div>

        <div className="sidebar-btn-row">
          <button type="button" className="btn btn-sm" onClick={onAddHost}>
            <Plus size={14} />
            新增主機
          </button>
          <button type="button" className="btn btn-sm" onClick={onQuickConnect}>
            <Zap size={14} />
            快速連線
          </button>
        </div>

        <div className="sidebar-search-row">
          <div className="search-box" style={{ flex: 1 }}>
            <Search size={14} />
            <input
              type="search"
              placeholder="搜尋主機名稱或 IP..."
              aria-label="搜尋主機"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </div>
          {grouped.length > 0 && (
            <button
              type="button"
              className="btn-icon sidebar-toggle-all"
              title={allExpanded ? '全部合起' : '全部展開'}
              aria-label={allExpanded ? '全部合起分組' : '全部展開分組'}
              onClick={handleToggleAllGroups}
            >
              {allExpanded ? <ChevronsDownUp size={15} /> : <ChevronsUpDown size={15} />}
            </button>
          )}
        </div>
      </div>

      <div className="host-list">
        {grouped.length === 0 ? (
          <div className="sidebar-empty">
            {hosts.length === 0
              ? '尚未建立任何主機，點上方「新增主機」開始。'
              : '找不到符合條件的主機。'}
          </div>
        ) : (
          grouped.map(([group, items]) => {
            const isExpanded = isSearching || !!expanded[group];
            return (
              <div key={group} className="host-group">
                <button
                  type="button"
                  className="host-group-header"
                  aria-expanded={isExpanded}
                  onClick={() => toggleGroup(group)}
                >
                  {isExpanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                  <Folder size={13} />
                  <span>{group}</span>
                  <span className="host-group-count">{items.length}</span>
                </button>

                {isExpanded &&
                  items.map((host) => (
                    <div
                      key={host.id}
                      className="host-item"
                      role="button"
                      tabIndex={0}
                      title={`${host.username}@${host.hostname}:${host.port}${host.notes ? `\n${host.notes}` : ''}`}
                      onClick={() => onConnectHost(host)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' || e.key === ' ') {
                          e.preventDefault();
                          onConnectHost(host);
                        }
                      }}
                    >
                      <Server size={15} style={{ color: 'var(--accent)', flexShrink: 0 }} />
                      <div className="host-item-main">
                        <div className="host-item-name">{host.name}</div>
                        <div className="host-item-meta">
                          {host.username}@{host.hostname}:{host.port}
                        </div>
                      </div>
                      <div
                        className="host-item-actions"
                        onClick={(e) => e.stopPropagation()}
                      >
                        <button
                          type="button"
                          className="btn-icon"
                          title="編輯主機"
                          aria-label={`編輯 ${host.name}`}
                          onClick={() => onEditHost(host)}
                        >
                          <Pencil size={13} />
                        </button>
                        <button
                          type="button"
                          className="btn-icon"
                          title="刪除主機"
                          aria-label={`刪除 ${host.name}`}
                          onClick={() => onDeleteHost(host)}
                        >
                          <Trash2 size={13} />
                        </button>
                      </div>
                    </div>
                  ))}
              </div>
            );
          })
        )}
      </div>

      <div className="sidebar-footer">
        <div className="sidebar-footer-top">
          <span
            style={{
              overflow: 'hidden',
              textOverflow: 'ellipsis',
              whiteSpace: 'nowrap',
              fontWeight: 500,
              color: 'var(--text-primary)',
            }}
            title={user.username}
          >
            {user.username}
          </span>
          <button
            type="button"
            className="btn-ghost"
            title="登出"
            onClick={onLogout}
            style={{ display: 'inline-flex', alignItems: 'center', gap: 4, flexShrink: 0 }}
          >
            <LogOut size={14} />
            登出
          </button>
        </div>
        <div className="sidebar-footer-actions">
          <button
            type="button"
            className="btn-ghost"
            title="偏好設定（配色、字體、匯入與備份）"
            onClick={onOpenPreferences}
          >
            <Settings size={14} />
            設定
          </button>
          {dashboardEnabled && (
            <a className="btn-ghost" href="/dashboard" title="主機儀表板（手機優先，可加到主畫面）">
              <LayoutDashboard size={14} aria-hidden="true" />
              儀表板
            </a>
          )}
          <button
            type="button"
            className="btn-ghost"
            title={updateAvailable ? '說明、關於與更新（有新版本）' : '使用教學、安裝說明、關於與更新'}
            onClick={onOpenHelp}
            style={{ position: 'relative' }}
          >
            <BookOpen size={14} />
            說明
            {updateAvailable && <span className="update-dot sidebar-update-dot" aria-label="有新版本" role="img" />}
          </button>
          <button
            type="button"
            className="btn-ghost"
            title={user.totp_enabled ? '帳號安全設定（2FA 已啟用）' : '帳號安全設定（建議啟用 2FA）'}
            onClick={onOpenSecurity}
            style={{
              color: user.totp_enabled ? 'var(--success)' : 'var(--warning)',
            }}
          >
            <ShieldCheck size={14} />
            安全
          </button>
        </div>
      </div>
    </aside>
  );
}
