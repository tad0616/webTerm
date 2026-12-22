import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Home, PanelLeft, Plus, Radio, X } from 'lucide-react';
import { api } from './api';
import { BackupHostsModal, type BackupModalMode } from './components/BackupHostsModal';
import { CommandBroadcastBar } from './components/CommandBroadcastBar';
import { ConfirmDialog } from './components/ConfirmDialog';
import { CredentialPromptModal } from './components/CredentialPromptModal';
import { HostModal, type HostModalMode } from './components/HostModal';
import { ImportFileZillaModal } from './components/ImportFileZillaModal';
import { ImportWindTermModal } from './components/ImportWindTermModal';
import { LoginView } from './components/LoginView';
import { PreferencesModal } from './components/PreferencesModal';
import { HelpModal, type HelpTab } from './components/HelpModal';
import { SecurityModal } from './components/SecurityModal';
import { Sidebar } from './components/Sidebar';
import { SiteManagerModal } from './components/SiteManagerModal';
import { TerminalPane } from './components/TerminalPane';
import { WebBookmarksModal } from './components/WebBookmarksModal';
import { WelcomeDashboard } from './components/WelcomeDashboard';
import {
  applyPreferences,
  loadPreferences,
  normalizePreferences,
  savePreferences,
  type UserPreferences,
} from './preferences';
import type {
  AuthStatus,
  Host,
  UpdateStatus,
  HostFormPayload,
  PaneViewMode,
  QuickConnectParams,
  TabStatus,
  TerminalTab,
  User,
} from './types';

let tabSeq = 1;
const OPEN_TABS_KEY = 'webterm_open_tabs_v1';

interface SavedTabItem {
  hostId: number;
  viewMode?: PaneViewMode;
}

interface SavedTabsState {
  items: SavedTabItem[];
  activeIndex: number;
}

const UPDATE_DISMISSED_KEY = 'webterm_update_dismissed';

// After signing in from /dashboard (?next=/dashboard), go back there. Only
// same-site dashboard paths are accepted.
function dashboardReturnPath(): string | null {
  try {
    const next = new URLSearchParams(window.location.search).get('next') || '';
    return next === '/dashboard' || next.startsWith('/dashboard/') ? next : null;
  } catch {
    return null;
  }
}

export function App() {
  const [authStatus, setAuthStatus] = useState<AuthStatus | null>(null);
  const [hosts, setHosts] = useState<Host[]>([]);
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [tabs, setTabs] = useState<TerminalTab[]>([]);
  const [activeTabId, setActiveTabId] = useState<string | null>(null);
  const [draggingTabId, setDraggingTabId] = useState<string | null>(null);
  const [dropIndicator, setDropIndicator] = useState<{
    tabId: string;
    position: 'before' | 'after';
  } | null>(null);
  const [tabContextMenu, setTabContextMenu] = useState<{
    tabId: string;
    x: number;
    y: number;
  } | null>(null);

  const [modalOpen, setModalOpen] = useState(false);
  const [modalMode, setModalMode] = useState<HostModalMode>('create');
  const [editingHost, setEditingHost] = useState<Host | null>(null);
  const [deletingHost, setDeletingHost] = useState<Host | null>(null);
  const [importOpen, setImportOpen] = useState(false);
  const [importFzOpen, setImportFzOpen] = useState(false);
  const [siteManagerOpen, setSiteManagerOpen] = useState(false);
  const [siteManagerHostId, setSiteManagerHostId] = useState<number | null>(null);
  const [webBookmarksOpen, setWebBookmarksOpen] = useState(false);
  const [preferencesOpen, setPreferencesOpen] = useState(false);
  const [helpOpen, setHelpOpen] = useState(false);
  const [helpTab, setHelpTab] = useState<HelpTab>('guide');
  const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null);
  const [updateDismissed, setUpdateDismissed] = useState<string>(() => {
    try {
      return localStorage.getItem(UPDATE_DISMISSED_KEY) || '';
    } catch {
      return '';
    }
  });
  const [broadcastOpen, setBroadcastOpen] = useState(false);
  const [backupModalMode, setBackupModalMode] = useState<BackupModalMode | null>(null);
  const [preferences, setPreferences] = useState<UserPreferences>(() => loadPreferences());
  const [recentHostIds, setRecentHostIds] = useState<number[]>(() => {
    try {
      const raw = localStorage.getItem('webterm_recent_hosts');
      const parsed = raw ? (JSON.parse(raw) as unknown) : [];
      return Array.isArray(parsed)
        ? parsed.filter((n): n is number => typeof n === 'number').slice(0, 24)
        : [];
    } catch {
      return [];
    }
  });
  const [securityOpen, setSecurityOpen] = useState(false);
  const [promptCredHost, setPromptCredHost] = useState<Host | null>(null);
  const restoredTabsRef = useRef(false);
  const savePrefsTimerRef = useRef<number | null>(null);

  useEffect(() => {
    applyPreferences(preferences);
  }, [preferences]);

  const syncPreferencesFromServer = useCallback(async () => {
    try {
      const res = await api.getPreferences();
      if (res.preferences) {
        const merged = normalizePreferences(res.preferences);
        setPreferences(merged);
        savePreferences(merged);
      } else {
        const local = loadPreferences();
        await api.savePreferences(local as unknown as Record<string, unknown>);
      }
    } catch {
      // ignore network errors and keep local cache
    }
  }, []);

  const handleChangePreferences = (next: UserPreferences) => {
    setPreferences(next);
    savePreferences(next);
    if (!authStatus?.authenticated) return;
    if (savePrefsTimerRef.current !== null) {
      window.clearTimeout(savePrefsTimerRef.current);
    }
    savePrefsTimerRef.current = window.setTimeout(() => {
      savePrefsTimerRef.current = null;
      void api
        .savePreferences(next as unknown as Record<string, unknown>)
        .catch(() => {});
    }, 300);
  };

  const loadHosts = useCallback(async () => {
    const res = await api.listHosts();
    setHosts(res.hosts);

    if (!restoredTabsRef.current) {
      restoredTabsRef.current = true;
      try {
        const raw = localStorage.getItem(OPEN_TABS_KEY);
        if (raw) {
          const saved = JSON.parse(raw) as SavedTabsState;
          if (saved && Array.isArray(saved.items) && saved.items.length > 0) {
            const hostMap = new Map(res.hosts.map((h) => [h.id, h]));
            const restored: TerminalTab[] = [];
            for (const item of saved.items) {
              const h = hostMap.get(item.hostId);
              if (!h || (!h.has_password && !h.has_private_key)) continue;
              const vm: PaneViewMode =
                item.viewMode === 'sftp' || item.viewMode === 'split'
                  ? item.viewMode
                  : 'terminal';
              restored.push({
                id: `tab-${tabSeq++}`,
                title: h.name,
                subtitle: `${h.username}@${h.hostname}:${h.port}`,
                mode: 'host',
                hostId: h.id,
                defaultLocalDir: h.local_dir,
                defaultRemoteDir: h.remote_dir,
                viewMode: vm,
                status: 'connecting',
                reconnectKey: 1,
              });
            }
            if (restored.length > 0) {
              setTabs(restored);
              if (saved.activeIndex === -1) {
                setActiveTabId(null);
              } else {
                const idx = Math.min(
                  Math.max(0, Number(saved.activeIndex) || 0),
                  restored.length - 1
                );
                setActiveTabId(restored[idx].id);
              }
            }
          }
        }
      } catch {
        // ignore invalid saved tab state
      }
    }
  }, []);

  // 持久化已開啟的已儲存主機分頁、順序、作用中分頁與檢視模式
  useEffect(() => {
    if (!restoredTabsRef.current || !authStatus?.authenticated) return;
    const hostTabs = tabs.filter((t) => t.mode === 'host' && t.hostId);
    const activeIndex =
      activeTabId === null ? -1 : hostTabs.findIndex((t) => t.id === activeTabId);
    const payload: SavedTabsState = {
      items: hostTabs.map((t) => ({
        hostId: t.hostId!,
        viewMode: t.viewMode ?? 'terminal',
      })),
      activeIndex: activeTabId === null ? -1 : activeIndex >= 0 ? activeIndex : 0,
    };
    try {
      localStorage.setItem(OPEN_TABS_KEY, JSON.stringify(payload));
    } catch {
      // ignore storage quota errors
    }
  }, [tabs, activeTabId, authStatus?.authenticated]);

  useEffect(() => {
    api
      .authStatus()
      .then((status) => {
        const next = dashboardReturnPath();
        if (status.authenticated && next && status.features?.dashboard) {
          window.location.replace(next);
          return;
        }
        setAuthStatus(status);
        if (status.authenticated) {
          void loadHosts();
          void syncPreferencesFromServer();
        }
      })
      .catch(() => {
        setAuthStatus({ initialized: true, authenticated: false, user: null });
      });
  }, [loadHosts, syncPreferencesFromServer]);

  // 檢查更新：登入後查一次，之後每小時向後端詢問（後端快取 6 小時，不會頻繁連 GitHub）。
  useEffect(() => {
    if (!authStatus?.authenticated) return;
    let alive = true;
    const load = () =>
      api
        .getUpdateStatus()
        .then((s) => alive && setUpdateStatus(s))
        .catch(() => {});
    void load();
    const t = window.setInterval(load, 60 * 60 * 1000);
    return () => {
      alive = false;
      window.clearInterval(t);
    };
  }, [authStatus?.authenticated]);

  const updateAvailable = updateStatus?.status === 'update_available';
  const showUpdateBanner = updateAvailable && !!updateStatus?.latest && updateStatus.latest.sha !== updateDismissed;

  const existingGroups = useMemo(() => {
    const set = new Set<string>(['預設分組']);
    for (const h of hosts) {
      if (h.group_name) set.add(h.group_name);
    }
    return Array.from(set);
  }, [hosts]);

  const handleAuthSuccess = (user: User) => {
    const next = dashboardReturnPath();
    if (next && authStatus?.features?.dashboard) {
      window.location.replace(next);
      return;
    }
    setAuthStatus((prev) => ({ initialized: true, authenticated: true, user, features: prev?.features }));
    void loadHosts();
    void syncPreferencesFromServer();
  };

  const handleLogout = async () => {
    await api.logout();
    restoredTabsRef.current = false;
    try {
      localStorage.removeItem(OPEN_TABS_KEY);
    } catch {
      // ignore
    }
    setTabs([]);
    setActiveTabId(null);
    setHosts([]);
    setAuthStatus({ initialized: true, authenticated: false, user: null });
  };

  const isMobileViewport = () => window.matchMedia('(max-width: 768px)').matches;

  const openHostTab = (host: Host) => {
    // If host was imported without saved password/key, prompt for credentials first.
    if (!host.has_password && !host.has_private_key) {
      if (isMobileViewport()) setSidebarOpen(false);
      setPromptCredHost(host);
      return;
    }
    const id = `tab-${tabSeq++}`;
    const newTab: TerminalTab = {
      id,
      title: host.name,
      subtitle: `${host.username}@${host.hostname}:${host.port}`,
      mode: 'host',
      hostId: host.id,
      defaultLocalDir: host.local_dir,
      defaultRemoteDir: host.remote_dir,
      status: 'connecting',
      reconnectKey: 1,
    };
    setTabs((prev) => [...prev, newTab]);
    setActiveTabId(id);
    setRecentHostIds((prev) => {
      const next = [host.id, ...prev.filter((x) => x !== host.id)].slice(0, 24);
      try {
        localStorage.setItem('webterm_recent_hosts', JSON.stringify(next));
      } catch {
        // ignore
      }
      return next;
    });
    if (isMobileViewport()) setSidebarOpen(false);
  };

  const handleCredentialPromptSubmit = async (
    host: Host,
    cred: {
      authType: 'password' | 'key';
      password: string;
      privateKey: string;
      passphrase: string;
      saveToHost: boolean;
    }
  ) => {
    if (cred.saveToHost) {
      const updated = await api.updateHost(host.id, {
        name: host.name,
        group_name: host.group_name,
        hostname: host.hostname,
        port: host.port,
        username: host.username,
        auth_type: cred.authType,
        password: cred.authType === 'password' ? cred.password : '',
        private_key: cred.authType === 'key' ? cred.privateKey : '',
        passphrase: cred.authType === 'key' ? cred.passphrase : '',
        local_dir: host.local_dir,
        remote_dir: host.remote_dir,
        jump_host_id: host.jump_host_id,
        notes: host.notes,
      });
      await loadHosts();
      const id = `tab-${tabSeq++}`;
      setTabs((prev) => [
        ...prev,
        {
          id,
          title: updated.host.name,
          subtitle: `${updated.host.username}@${updated.host.hostname}:${updated.host.port}`,
          mode: 'host',
          hostId: updated.host.id,
          defaultLocalDir: updated.host.local_dir,
          defaultRemoteDir: updated.host.remote_dir,
          status: 'connecting',
          reconnectKey: 1,
        },
      ]);
      setActiveTabId(id);
      return;
    }

    openQuickTab({
      title: host.name,
      hostname: host.hostname,
      port: host.port,
      username: host.username,
      auth_type: cred.authType,
      password: cred.password,
      private_key: cred.privateKey,
      passphrase: cred.passphrase,
    });
  };

  const openQuickTab = (params: QuickConnectParams) => {
    const id = `tab-${tabSeq++}`;
    const newTab: TerminalTab = {
      id,
      title: params.title,
      subtitle: `${params.username}@${params.hostname}:${params.port}`,
      mode: 'quick',
      quickParams: params,
      status: 'connecting',
      reconnectKey: 1,
    };
    setTabs((prev) => [...prev, newTab]);
    setActiveTabId(id);
    if (isMobileViewport()) setSidebarOpen(false);
  };

  const handleTabStatusChange = useCallback((tabId: string, status: TabStatus) => {
    setTabs((prev) =>
      prev.map((t) => (t.id === tabId ? { ...t, status } : t))
    );
  }, []);

  const handleTabViewModeChange = useCallback((tabId: string, viewMode: PaneViewMode) => {
    setTabs((prev) =>
      prev.map((t) => (t.id === tabId ? { ...t, viewMode } : t))
    );
  }, []);

  const handleReconnectTab = useCallback((tabId: string) => {
    setTabs((prev) =>
      prev.map((t) =>
        t.id === tabId
          ? { ...t, status: 'connecting', reconnectKey: t.reconnectKey + 1 }
          : t
      )
    );
  }, []);

  const handleCloseTab = (tabId: string) => {
    setTabs((prev) => {
      const idx = prev.findIndex((t) => t.id === tabId);
      const next = prev.filter((t) => t.id !== tabId);
      if (activeTabId === tabId) {
        const fallback = next[Math.min(idx, next.length - 1)] ?? null;
        setActiveTabId(fallback ? fallback.id : null);
      }
      return next;
    });
  };

  const handleCloseOtherTabs = (keepTabId: string) => {
    setTabs((prev) => prev.filter((t) => t.id === keepTabId));
    setActiveTabId(keepTabId);
    setTabContextMenu(null);
  };

  const handleCloseTabsToRight = (tabId: string) => {
    setTabs((prev) => {
      const idx = prev.findIndex((t) => t.id === tabId);
      if (idx === -1) return prev;
      const next = prev.slice(0, idx + 1);
      if (activeTabId && !next.some((t) => t.id === activeTabId)) {
        setActiveTabId(tabId);
      }
      return next;
    });
    setTabContextMenu(null);
  };

  const handleCloseAllTabs = () => {
    setTabs([]);
    setActiveTabId(null);
    setBroadcastOpen(false);
    setTabContextMenu(null);
  };

  useEffect(() => {
    if (!tabContextMenu) return;
    const close = () => setTabContextMenu(null);
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') close();
    };
    window.addEventListener('mousedown', close);
    window.addEventListener('resize', close);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('mousedown', close);
      window.removeEventListener('resize', close);
      window.removeEventListener('keydown', onKey);
    };
  }, [tabContextMenu]);

  const handleSaveHost = async (payload: HostFormPayload, editId?: number) => {
    if (editId) {
      await api.updateHost(editId, payload);
    } else {
      await api.createHost(payload);
    }
    await loadHosts();
  };

  const handleConfirmDelete = async () => {
    if (!deletingHost) return;
    await api.deleteHost(deletingHost.id);
    setDeletingHost(null);
    await loadHosts();
  };

  if (!authStatus) {
    return (
      <div className="auth-page">
        <span style={{ color: 'var(--text-secondary)' }}>載入中...</span>
      </div>
    );
  }

  if (!authStatus.authenticated || !authStatus.user) {
    return (
      <LoginView
        initialized={authStatus.initialized}
        onSuccess={handleAuthSuccess}
      />
    );
  }

  return (
    <div className="app-shell">
      {sidebarOpen && (
        <>
          <div
            className="sidebar-backdrop"
            aria-hidden="true"
            onClick={() => setSidebarOpen(false)}
          />
          <Sidebar
            user={authStatus.user}
            dashboardEnabled={!!authStatus.features?.dashboard}
            updateAvailable={updateAvailable}
            hosts={hosts}
            onGoHome={() => {
              if (isMobileViewport()) setSidebarOpen(false);
              setActiveTabId(null);
            }}
            onConnectHost={openHostTab}
            onAddHost={() => {
              if (isMobileViewport()) setSidebarOpen(false);
              setEditingHost(null);
              setModalMode('create');
              setModalOpen(true);
            }}
            onQuickConnect={() => {
              if (isMobileViewport()) setSidebarOpen(false);
              setEditingHost(null);
              setModalMode('quick');
              setModalOpen(true);
            }}
            onOpenSiteManager={() => {
              if (isMobileViewport()) setSidebarOpen(false);
              setSiteManagerHostId(null);
              setSiteManagerOpen(true);
            }}
            onOpenWebBookmarks={() => {
              if (isMobileViewport()) setSidebarOpen(false);
              setWebBookmarksOpen(true);
            }}
            onOpenPreferences={() => {
              if (isMobileViewport()) setSidebarOpen(false);
              setPreferencesOpen(true);
            }}
            onOpenHelp={() => {
              if (isMobileViewport()) setSidebarOpen(false);
              setHelpTab(updateAvailable ? 'about' : 'guide');
              setHelpOpen(true);
            }}
            onEditHost={(h) => {
              if (isMobileViewport()) setSidebarOpen(false);
              setEditingHost(h);
              setModalMode('edit');
              setModalOpen(true);
            }}
            onDeleteHost={(h) => setDeletingHost(h)}
            onOpenSecurity={() => {
              if (isMobileViewport()) setSidebarOpen(false);
              setSecurityOpen(true);
            }}
            onLogout={handleLogout}
            onCloseMobile={() => setSidebarOpen(false)}
          />
        </>
      )}

      <main className="workspace">
        <div className="tabbar" role="tablist" aria-label="終端機分頁">
          <button
            type="button"
            className="btn-icon tabbar-toggle"
            title={sidebarOpen ? '收合左側主機清單' : '展開左側主機清單'}
            aria-label={sidebarOpen ? '收合左側主機清單' : '展開左側主機清單'}
            onClick={() => setSidebarOpen((v) => !v)}
          >
            <PanelLeft size={17} />
          </button>

          <button
            type="button"
            className={`tabbar-home-btn${activeTabId === null ? ' active' : ''}`}
            title="回到首頁（保留所有已開啟的分頁）"
            aria-label="回到首頁"
            onClick={() => setActiveTabId(null)}
          >
            <Home size={15} />
            <span className="hide-on-mobile">首頁</span>
          </button>

          {tabs.map((tab) => {
            const isActive = tab.id === activeTabId;
            const isDragging = draggingTabId === tab.id;
            const dropClass =
              dropIndicator?.tabId === tab.id
                ? dropIndicator.position === 'before'
                  ? ' drop-before'
                  : ' drop-after'
                : '';
            return (
              <div
                key={tab.id}
                role="tab"
                aria-selected={isActive}
                tabIndex={0}
                draggable
                className={`tab-item${isActive ? ' active' : ''}${isDragging ? ' dragging' : ''}${dropClass}`}
                onClick={() => setActiveTabId(tab.id)}
                onContextMenu={(e) => {
                  e.preventDefault();
                  e.stopPropagation();
                  const x = Math.min(e.clientX, window.innerWidth - 190);
                  const y = Math.min(e.clientY, window.innerHeight - 210);
                  setTabContextMenu({ tabId: tab.id, x: Math.max(8, x), y: Math.max(8, y) });
                }}
                onMouseDown={(e) => {
                  if (e.button === 1) {
                    e.preventDefault();
                    handleCloseTab(tab.id);
                  }
                }}
                onDragStart={(e) => {
                  setDraggingTabId(tab.id);
                  e.dataTransfer.effectAllowed = 'move';
                  e.dataTransfer.setData('text/plain', tab.id);
                }}
                onDragOver={(e) => {
                  if (!draggingTabId || draggingTabId === tab.id) return;
                  e.preventDefault();
                  e.dataTransfer.dropEffect = 'move';
                  const rect = e.currentTarget.getBoundingClientRect();
                  const position =
                    e.clientX < rect.left + rect.width / 2 ? 'before' : 'after';
                  setDropIndicator((prev) =>
                    prev?.tabId === tab.id && prev.position === position
                      ? prev
                      : { tabId: tab.id, position }
                  );
                }}
                onDrop={(e) => {
                  e.preventDefault();
                  const sourceId =
                    draggingTabId || e.dataTransfer.getData('text/plain');
                  if (!sourceId || sourceId === tab.id) {
                    setDraggingTabId(null);
                    setDropIndicator(null);
                    return;
                  }
                  const rect = e.currentTarget.getBoundingClientRect();
                  const position =
                    e.clientX < rect.left + rect.width / 2 ? 'before' : 'after';
                  setTabs((prev) => {
                    const fromIdx = prev.findIndex((t) => t.id === sourceId);
                    const targetIdx = prev.findIndex((t) => t.id === tab.id);
                    if (fromIdx === -1 || targetIdx === -1) return prev;
                    const next = [...prev];
                    const [moved] = next.splice(fromIdx, 1);
                    let insertIdx = next.findIndex((t) => t.id === tab.id);
                    if (position === 'after') insertIdx += 1;
                    next.splice(insertIdx, 0, moved);
                    return next;
                  });
                  setDraggingTabId(null);
                  setDropIndicator(null);
                }}
                onDragEnd={() => {
                  setDraggingTabId(null);
                  setDropIndicator(null);
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    setActiveTabId(tab.id);
                  }
                }}
              >
                <span className={`tab-dot ${tab.status}`} />
                <span className="tab-title" title={tab.subtitle}>
                  {tab.title}
                </span>
                <button
                  type="button"
                  className="btn-icon tab-close"
                  aria-label={`關閉分頁 ${tab.title}`}
                  onClick={(e) => {
                    e.stopPropagation();
                    handleCloseTab(tab.id);
                  }}
                >
                  <X size={13} />
                </button>
              </div>
            );
          })}

          <button
            type="button"
            className="btn-icon tabbar-toggle"
            title="快速開新 SSH 連線"
            aria-label="快速開新 SSH 連線"
            onClick={() => {
              setEditingHost(null);
              setModalMode('quick');
              setModalOpen(true);
            }}
          >
            <Plus size={16} />
          </button>

          {tabs.length > 0 && (
            <button
              type="button"
              className={`btn btn-sm tabbar-broadcast-btn${broadcastOpen ? ' btn-active-outline' : ''}`}
              title={broadcastOpen ? '收合底部群發指令列' : '開啟底部群發指令列（一次送指令給多台主機）'}
              onClick={() => setBroadcastOpen((v) => !v)}
            >
              <Radio size={14} />
              <span className="hide-on-mobile">群發指令</span>
            </button>
          )}
        </div>

        <div className="terminal-stage">
          {tabs.map((tab) => (
            <TerminalPane
              key={tab.id}
              tab={tab}
              active={tab.id === activeTabId}
              onStatusChange={handleTabStatusChange}
              onViewModeChange={handleTabViewModeChange}
              onReconnect={handleReconnectTab}
            />
          ))}
          {(tabs.length === 0 || activeTabId === null) && (
            <WelcomeDashboard
              user={authStatus.user}
              hosts={hosts}
              recentHostIds={recentHostIds}
              recentHostsLimit={preferences.recentHostsLimit}
              groupCount={existingGroups.length}
              onConnectHost={openHostTab}
              onOpenSiteManager={() => {
                setSiteManagerHostId(null);
                setSiteManagerOpen(true);
              }}
              onOpenWebBookmarks={() => setWebBookmarksOpen(true)}
              onAddHost={() => {
                setEditingHost(null);
                setModalMode('create');
                setModalOpen(true);
              }}
              onQuickConnect={() => {
                setEditingHost(null);
                setModalMode('quick');
                setModalOpen(true);
              }}
              onOpenPreferences={() => setPreferencesOpen(true)}
              onOpenSecurity={() => setSecurityOpen(true)}
              onOpenHelp={(t) => {
                setHelpTab(t);
                setHelpOpen(true);
              }}
              updateNotice={
                showUpdateBanner && updateStatus?.latest
                  ? {
                      behind: updateStatus.behind,
                      latestMessage: updateStatus.latest.message,
                      onDismiss: () => {
                        const sha = updateStatus.latest?.sha || '';
                        setUpdateDismissed(sha);
                        try {
                          localStorage.setItem(UPDATE_DISMISSED_KEY, sha);
                        } catch {
                          // ignore
                        }
                      },
                    }
                  : null
              }
            />
          )}
        </div>

        <CommandBroadcastBar
          open={broadcastOpen}
          tabs={tabs}
          activeTabId={activeTabId}
          onClose={() => setBroadcastOpen(false)}
        />
      </main>

      <HostModal
        open={modalOpen}
        mode={modalMode}
        host={editingHost}
        allHosts={hosts}
        existingGroups={existingGroups}
        onClose={() => setModalOpen(false)}
        onSaveHost={handleSaveHost}
        onQuickConnect={openQuickTab}
      />

      <ConfirmDialog
        open={deletingHost !== null}
        title="確定要刪除此主機？"
        message={
          deletingHost
            ? `即將刪除「${deletingHost.name}」(${deletingHost.username}@${deletingHost.hostname})，儲存的加密憑證也會一併移除。`
            : ''
        }
        onCancel={() => setDeletingHost(null)}
        onConfirm={() => void handleConfirmDelete()}
      />

      <ImportWindTermModal
        open={importOpen}
        onClose={() => setImportOpen(false)}
        onImported={loadHosts}
      />

      <ImportFileZillaModal
        open={importFzOpen}
        onClose={() => setImportFzOpen(false)}
        onImported={loadHosts}
      />

      <SiteManagerModal
        open={siteManagerOpen}
        hosts={hosts}
        initialHostId={siteManagerHostId}
        onClose={() => setSiteManagerOpen(false)}
        onHostsChanged={loadHosts}
        onConnectHost={openHostTab}
      />

      <SecurityModal
        open={securityOpen}
        user={authStatus.user}
        onClose={() => setSecurityOpen(false)}
        onUserUpdated={(patch) =>
          setAuthStatus((prev) =>
            prev && prev.user ? { ...prev, user: { ...prev.user, ...patch } } : prev
          )
        }
      />

      <WebBookmarksModal
        open={webBookmarksOpen}
        onClose={() => setWebBookmarksOpen(false)}
      />

      <HelpModal
        open={helpOpen}
        tab={helpTab}
        onChangeTab={setHelpTab}
        onClose={() => setHelpOpen(false)}
        updateStatus={updateStatus}
        onUpdateStatus={setUpdateStatus}
      />

      <PreferencesModal
        open={preferencesOpen}
        preferences={preferences}
        onChangePreferences={handleChangePreferences}
        onImportWindTerm={() => setImportOpen(true)}
        onImportFileZilla={() => setImportFzOpen(true)}
        onExportBackup={() => setBackupModalMode('export')}
        onImportBackup={() => setBackupModalMode('import')}
        onClose={() => setPreferencesOpen(false)}
      />

      <BackupHostsModal
        open={backupModalMode !== null}
        mode={backupModalMode ?? 'export'}
        hostCount={hosts.length}
        onClose={() => setBackupModalMode(null)}
        onImported={async () => {
          await loadHosts();
        }}
      />

      <CredentialPromptModal
        host={promptCredHost}
        onClose={() => setPromptCredHost(null)}
        onSubmit={handleCredentialPromptSubmit}
      />

      {tabContextMenu && (() => {
        const idx = tabs.findIndex((t) => t.id === tabContextMenu.tabId);
        const canCloseOthers = tabs.length > 1;
        const canCloseRight = idx !== -1 && idx < tabs.length - 1;
        return (
          <div
            className="tab-context-menu"
            role="menu"
            aria-label="分頁操作選單"
            style={{ left: tabContextMenu.x, top: tabContextMenu.y }}
            onMouseDown={(e) => e.stopPropagation()}
          >
            <button
              type="button"
              role="menuitem"
              className="tab-context-item"
              onClick={() => {
                handleReconnectTab(tabContextMenu.tabId);
                setActiveTabId(tabContextMenu.tabId);
                setTabContextMenu(null);
              }}
            >
              重新連線此分頁
            </button>
            <div className="tab-context-divider" />
            <button
              type="button"
              role="menuitem"
              className="tab-context-item"
              onClick={() => {
                handleCloseTab(tabContextMenu.tabId);
                setTabContextMenu(null);
              }}
            >
              關閉此分頁
            </button>
            <button
              type="button"
              role="menuitem"
              className="tab-context-item"
              disabled={!canCloseOthers}
              onClick={() => handleCloseOtherTabs(tabContextMenu.tabId)}
            >
              關閉其他分頁
            </button>
            <button
              type="button"
              role="menuitem"
              className="tab-context-item"
              disabled={!canCloseRight}
              onClick={() => handleCloseTabsToRight(tabContextMenu.tabId)}
            >
              關閉右側分頁
            </button>
            <div className="tab-context-divider" />
            <button
              type="button"
              role="menuitem"
              className="tab-context-item danger"
              onClick={handleCloseAllTabs}
            >
              關閉全部分頁
            </button>
          </div>
        );
      })()}
    </div>
  );
}
