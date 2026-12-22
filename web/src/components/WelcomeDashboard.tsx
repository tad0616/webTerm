import {
  BookMarked,
  BookOpen,
  Clock,
  Download,
  FolderSync,
  Globe,
  Plus,
  Server,
  Settings,
  ShieldCheck,
  Terminal,
  Zap,
} from 'lucide-react';
import type { Host, User } from '../types';

interface WelcomeDashboardProps {
  user: User;
  hosts: Host[];
  recentHostIds: number[];
  recentHostsLimit: number;
  groupCount: number;
  onConnectHost: (host: Host) => void;
  onOpenSiteManager: () => void;
  onOpenWebBookmarks: () => void;
  onAddHost: () => void;
  onQuickConnect: () => void;
  onOpenPreferences: () => void;
  onOpenSecurity: () => void;
  onOpenHelp: (tab: 'guide' | 'install' | 'about') => void;
  /** Shown once per new GitHub version (dismissible). */
  updateNotice?: { behind: number; latestMessage: string; onDismiss: () => void } | null;
}

function getGreeting(): string {
  const hour = new Date().getHours();
  if (hour < 6) return '夜深了';
  if (hour < 12) return '早安';
  if (hour < 18) return '午安';
  return '晚安';
}

export function WelcomeDashboard({
  user,
  hosts,
  recentHostIds,
  recentHostsLimit,
  groupCount,
  onConnectHost,
  onOpenSiteManager,
  onOpenWebBookmarks,
  onAddHost,
  onQuickConnect,
  onOpenPreferences,
  onOpenSecurity,
  onOpenHelp,
  updateNotice = null,
}: WelcomeDashboardProps) {
  const hostMap = new Map(hosts.map((h) => [h.id, h]));
  const recentHosts = recentHostIds
    .map((id) => hostMap.get(id))
    .filter((h): h is Host => Boolean(h));

  const quickHosts =
    recentHostsLimit <= 0
      ? []
      : recentHosts.length > 0
        ? recentHosts.slice(0, recentHostsLimit)
        : hosts.slice(0, recentHostsLimit);
  const showingRecent = recentHosts.length > 0;

  return (
    <div className="welcome-screen">
      <div className="welcome-dashboard">
        {updateNotice && (
          <section className="update-banner" aria-label="新版本通知">
            <Download size={16} aria-hidden="true" />
            <span className="update-banner-text">
              WebTerm 在 GitHub 上有 {updateNotice.behind} 個新的更新
              {updateNotice.latestMessage && <span className="update-banner-sub">最新：{updateNotice.latestMessage}</span>}
            </span>
            <button type="button" className="btn btn-sm btn-primary" onClick={() => onOpenHelp('about')}>
              查看更新內容
            </button>
            <button type="button" className="btn btn-sm" onClick={updateNotice.onDismiss}>
              這個版本不再提示
            </button>
          </section>
        )}
        {/* Hero Card */}
        <section className="welcome-hero">
          <div className="welcome-hero-main">
            <div className="welcome-icon">
              <Terminal size={28} />
            </div>
            <div className="welcome-hero-text">
              <div className="welcome-badge">WebTerm · SSH / SFTP / Sync</div>
              <h2>
                {getGreeting()}，{user.username}
              </h2>
              <p>
                集中管理所有主機終端機、雙欄 SFTP 檔案同步與辦公室限定內網面板。
              </p>
            </div>
          </div>

          <div className="welcome-actions">
            <button
              type="button"
              className="btn btn-primary"
              onClick={onOpenSiteManager}
            >
              <BookMarked size={15} />
              站臺管理員
            </button>
            <button
              type="button"
              className="btn"
              onClick={onOpenWebBookmarks}
            >
              <Globe size={15} />
              內網網頁
            </button>
            <button
              type="button"
              className="btn"
              onClick={onQuickConnect}
            >
              <Zap size={15} />
              快速連線
            </button>
            <button
              type="button"
              className="btn"
              onClick={onAddHost}
            >
              <Plus size={15} />
              新增主機
            </button>
            <button
              type="button"
              className="btn"
              onClick={onOpenPreferences}
            >
              <Settings size={15} />
              偏好設定與匯入
            </button>
          </div>
        </section>

        {/* Stats Row */}
        <section className="welcome-stats" aria-label="系統狀態摘要">
          <button
            type="button"
            className="welcome-stat-card"
            onClick={onOpenSiteManager}
          >
            <div className="welcome-stat-icon accent">
              <Server size={18} />
            </div>
            <div className="welcome-stat-body">
              <div className="welcome-stat-label">已儲存主機</div>
              <div className="welcome-stat-value">
                {hosts.length} <span className="welcome-stat-sub">台 · {groupCount} 個分組</span>
              </div>
            </div>
          </button>

          <button
            type="button"
            className="welcome-stat-card"
            onClick={onOpenWebBookmarks}
          >
            <div className="welcome-stat-icon info">
              <Globe size={18} />
            </div>
            <div className="welcome-stat-body">
              <div className="welcome-stat-label">內網網頁代理</div>
              <div className="welcome-stat-value">
                aaPanel / 管理面板
                <span className="welcome-stat-sub"> 經辦公室網段開啟</span>
              </div>
            </div>
          </button>

          <button
            type="button"
            className="welcome-stat-card"
            onClick={onOpenSecurity}
          >
            <div
              className={`welcome-stat-icon ${user.totp_enabled ? 'ok' : 'warn'}`}
            >
              <ShieldCheck size={18} />
            </div>
            <div className="welcome-stat-body">
              <div className="welcome-stat-label">帳號安全防護</div>
              <div className="welcome-stat-value">
                {user.totp_enabled ? '2FA 已啟用' : '尚未啟用 2FA'}
                <span className="welcome-stat-sub">
                  {user.totp_enabled ? ' · 雙重驗證保護中' : ' · 點此設定'}
                </span>
              </div>
            </div>
          </button>
        </section>

        {/* Recent / Quick Launch Hosts */}
        {quickHosts.length > 0 && (
          <section className="welcome-recent-section">
            <div className="welcome-section-head">
              <div className="welcome-section-title">
                <Clock size={15} />
                <span>{showingRecent ? '最近連線的主機' : '快速連線主機'}</span>
              </div>
              <button
                type="button"
                className="btn-ghost"
                onClick={onOpenSiteManager}
              >
                管理全部 →
              </button>
            </div>
            <div className="welcome-host-grid">
              {quickHosts.map((h) => (
                <button
                  key={h.id}
                  type="button"
                  className="welcome-host-card"
                  onClick={() => onConnectHost(h)}
                >
                  <div className="welcome-host-top">
                    <span className="welcome-host-name">{h.name}</span>
                    <span className="welcome-host-group">
                      {h.group_name || '預設分組'}
                    </span>
                  </div>
                  <div className="welcome-host-addr mono">
                    {h.username}@{h.hostname}:{h.port}
                  </div>
                </button>
              ))}
            </div>
          </section>
        )}

        {/* Feature Highlights Footer */}
        <section className="welcome-tips">
          <button
            type="button"
            className="welcome-tip-pill welcome-tip-link"
            onClick={() => onOpenHelp('guide')}
          >
            <BookOpen size={14} />
            <span>使用教學</span>
          </button>
          <button
            type="button"
            className="welcome-tip-pill welcome-tip-link"
            onClick={() => onOpenHelp('install')}
          >
            <Download size={14} />
            <span>安裝說明（分享給其他人安裝）</span>
          </button>
          <div className="welcome-tip-pill">
            <FolderSync size={14} />
            <span>SFTP 雙欄連動、差異比對與整包目錄同步</span>
          </div>
          <div className="welcome-tip-pill">
            <Terminal size={14} />
            <span>支援多層跳板機、指令庫與線上語法高亮度編輯</span>
          </div>
        </section>
      </div>
    </div>
  );
}
