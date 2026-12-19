import { useEffect, useId, useRef, useState } from 'react';
import {
  Check,
  Database,
  Download,
  Palette,
  RotateCcw,
  Settings,
  Upload,
  X,
} from 'lucide-react';
import {
  DEFAULT_PREFERENCES,
  THEME_PRESETS,
  type ThemeId,
  type UserPreferences,
} from '../preferences';

interface PreferencesModalProps {
  open: boolean;
  preferences: UserPreferences;
  onChangePreferences: (next: UserPreferences) => void;
  onImportWindTerm: () => void;
  onImportFileZilla: () => void;
  onExportBackup: () => void;
  onImportBackup: () => void;
  onClose: () => void;
}

type PrefTab = 'appearance' | 'import';

export function PreferencesModal({
  open,
  preferences,
  onChangePreferences,
  onImportWindTerm,
  onImportFileZilla,
  onExportBackup,
  onImportBackup,
  onClose,
}: PreferencesModalProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const [activeTab, setActiveTab] = useState<PrefTab>('appearance');

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (open) {
      if (!dialog.open) {
        dialog.showModal();
      }
    } else if (dialog.open) {
      dialog.close();
    }
  }, [open]);

  const handleDialogClose = (e: React.SyntheticEvent<HTMLDialogElement>) => {
    if (e.target !== dialogRef.current) return;
    if (dialogRef.current) {
      dialogRef.current.returnValue = '';
    }
    onClose();
  };

  const updatePref = <K extends keyof UserPreferences>(
    key: K,
    value: UserPreferences[K]
  ) => {
    onChangePreferences({
      ...preferences,
      [key]: value,
    });
  };

  const handleReset = () => {
    onChangePreferences({ ...DEFAULT_PREFERENCES });
  };

  const triggerSubModal = (fn: () => void) => {
    onClose();
    requestAnimationFrame(() => fn());
  };

  return (
    <dialog
      ref={dialogRef}
      className="wt-dialog pref-dialog"
      aria-labelledby={titleId}
      onClose={handleDialogClose}
    >
      <div className="dialog-header">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <Settings size={18} style={{ color: 'var(--accent)' }} />
          <h1 id={titleId}>偏好設定</h1>
        </div>
        <button
          type="button"
          className="btn-icon"
          aria-label="關閉偏好設定"
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </div>

      <div className="pref-tabs" role="tablist" aria-label="偏好設定分類">
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'appearance'}
          className={`pref-tab-btn${activeTab === 'appearance' ? ' active' : ''}`}
          onClick={() => setActiveTab('appearance')}
        >
          <Palette size={15} />
          外觀與字體
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'import'}
          className={`pref-tab-btn${activeTab === 'import' ? ' active' : ''}`}
          onClick={() => setActiveTab('import')}
        >
          <Database size={15} />
          資料匯入與備份
        </button>
      </div>

      <div className="dialog-body" style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
        {activeTab === 'appearance' ? (
          <>
            <section className="pref-section">
              <div className="pref-section-title">介面配色主題</div>
              <div className="pref-theme-grid">
                {THEME_PRESETS.map((preset) => {
                  const selected = preferences.theme === preset.id;
                  return (
                    <button
                      key={preset.id}
                      type="button"
                      className={`pref-theme-card${selected ? ' selected' : ''}`}
                      onClick={() => updatePref('theme', preset.id as ThemeId)}
                    >
                      <div className="pref-theme-top">
                        <div className="pref-swatches" aria-hidden="true">
                          {preset.swatches.map((color, idx) => (
                            <span
                              key={idx}
                              className="pref-swatch-dot"
                              style={{ background: color }}
                            />
                          ))}
                        </div>
                        {selected && (
                          <span className="pref-theme-check">
                            <Check size={13} />
                          </span>
                        )}
                      </div>
                      <div className="pref-theme-name">{preset.name}</div>
                      <div className="pref-theme-desc">{preset.description}</div>
                    </button>
                  );
                })}
              </div>
            </section>

            <section className="pref-section">
              <div className="pref-section-title">文字大小調整（即時預覽）</div>

              <div className="pref-slider-row">
                <div className="pref-slider-label">
                  <span>介面基準文字大小</span>
                  <strong className="mono">{preferences.uiFontSize} px</strong>
                </div>
                <input
                  type="range"
                  min={12}
                  max={18}
                  step={1}
                  value={preferences.uiFontSize}
                  onChange={(e) => updatePref('uiFontSize', Number(e.target.value))}
                />
              </div>

              <div className="pref-slider-row">
                <div className="pref-slider-label">
                  <span>SSH 終端機字體大小</span>
                  <strong className="mono">{preferences.terminalFontSize} px</strong>
                </div>
                <input
                  type="range"
                  min={11}
                  max={22}
                  step={1}
                  value={preferences.terminalFontSize}
                  onChange={(e) =>
                    updatePref('terminalFontSize', Number(e.target.value))
                  }
                />
              </div>

              <div className="pref-slider-row">
                <div className="pref-slider-label">
                  <span>SFTP 線上編輯器預設字體大小</span>
                  <strong className="mono">{preferences.editorFontSize} px</strong>
                </div>
                <input
                  type="range"
                  min={11}
                  max={22}
                  step={1}
                  value={preferences.editorFontSize}
                  onChange={(e) =>
                    updatePref('editorFontSize', Number(e.target.value))
                  }
                />
              </div>

              <div className="pref-slider-row">
                <div className="pref-slider-label">
                  <span>首頁「最近連線主機」顯示數量</span>
                  <strong className="mono">
                    {preferences.recentHostsLimit === 0
                      ? '隱藏'
                      : `${preferences.recentHostsLimit} 台`}
                  </strong>
                </div>
                <input
                  type="range"
                  min={0}
                  max={24}
                  step={1}
                  value={preferences.recentHostsLimit}
                  onChange={(e) =>
                    updatePref('recentHostsLimit', Number(e.target.value))
                  }
                />
              </div>
            </section>

            <section className="pref-section">
              <div className="pref-section-title">終端機滑鼠操作（PuTTY 經典模式）</div>

              <label className="pref-toggle-row">
                <div className="pref-toggle-text">
                  <div className="pref-toggle-title">反白選取即自動複製</div>
                  <div className="pref-toggle-desc">
                    在終端機拖曳反白文字放開左鍵後，自動複製至剪貼簿。
                  </div>
                </div>
                <input
                  type="checkbox"
                  checked={preferences.copyOnSelect}
                  onChange={(e) => updatePref('copyOnSelect', e.target.checked)}
                />
              </label>

              <label className="pref-toggle-row">
                <div className="pref-toggle-text">
                  <div className="pref-toggle-title">滑鼠右鍵直接貼上剪貼簿</div>
                  <div className="pref-toggle-desc">
                    在終端機按右鍵貼上文字；按住 Shift + 右鍵可保留瀏覽器原生選單。
                  </div>
                </div>
                <input
                  type="checkbox"
                  checked={preferences.rightClickPaste}
                  onChange={(e) => updatePref('rightClickPaste', e.target.checked)}
                />
              </label>

              <label className="pref-toggle-row">
                <div className="pref-toggle-text">
                  <div className="pref-toggle-title">多行貼上防呆確認</div>
                  <div className="pref-toggle-desc">
                    右鍵貼上包含換行的多行內容前先顯示預覽確認，避免誤觸立刻執行。
                  </div>
                </div>
                <input
                  type="checkbox"
                  disabled={!preferences.rightClickPaste}
                  checked={preferences.confirmMultilinePaste}
                  onChange={(e) =>
                    updatePref('confirmMultilinePaste', e.target.checked)
                  }
                />
              </label>
            </section>
          </>
        ) : (
          <section className="pref-section">
            <div className="pref-section-title">主機清單匯入與加密備份</div>
            <p className="hint-text" style={{ margin: '0 0 10px' }}>
              可從常用 SSH / SFTP 工具快速匯入主機連線資料，或將 WebTerm 站臺清單（含密碼與金鑰）加密備份轉移至其他主機。
            </p>

            <div className="pref-import-list">
              <button
                type="button"
                className="pref-import-card"
                onClick={() => triggerSubModal(onImportWindTerm)}
              >
                <div className="pref-import-icon">
                  <Upload size={18} />
                </div>
                <div className="pref-import-info">
                  <div className="pref-import-title">匯入 WindTerm 主機設定</div>
                  <div className="pref-import-desc">
                    解析 WindTerm 的 user.sessions 設定檔，自動篩選 SSH 主機並依分組匯入。
                  </div>
                </div>
              </button>

              <button
                type="button"
                className="pref-import-card"
                onClick={() => triggerSubModal(onImportFileZilla)}
              >
                <div className="pref-import-icon">
                  <Upload size={18} />
                </div>
                <div className="pref-import-info">
                  <div className="pref-import-title">匯入 FileZilla 站臺設定</div>
                  <div className="pref-import-desc">
                    解析 sitemanager.xml，一併匯入帳號、密碼、本地與遠端預設目錄（同網域不同路徑自動分組）。
                  </div>
                </div>
              </button>

              <button
                type="button"
                className="pref-import-card"
                onClick={() => triggerSubModal(onExportBackup)}
              >
                <div className="pref-import-icon">
                  <Download size={18} />
                </div>
                <div className="pref-import-info">
                  <div className="pref-import-title">匯出 WebTerm 加密備份</div>
                  <div className="pref-import-desc">
                    以自訂密碼 AES-256-GCM 加密匯出完整站臺清單（含密碼、私鑰、跳板機與目錄）。
                  </div>
                </div>
              </button>

              <button
                type="button"
                className="pref-import-card"
                onClick={() => triggerSubModal(onImportBackup)}
              >
                <div className="pref-import-icon">
                  <Upload size={18} />
                </div>
                <div className="pref-import-info">
                  <div className="pref-import-title">還原 WebTerm 加密備份</div>
                  <div className="pref-import-desc">
                    匯入先前匯出的 .webterm.json 加密備份檔，快速跨機器還原所有站臺。
                  </div>
                </div>
              </button>
            </div>
          </section>
        )}
      </div>

      <div className="dialog-footer" style={{ justifyContent: 'space-between' }}>
        {activeTab === 'appearance' ? (
          <button type="button" className="btn btn-sm" onClick={handleReset}>
            <RotateCcw size={14} />
            還原預設值
          </button>
        ) : (
          <span />
        )}
        <button type="button" className="btn btn-primary" onClick={onClose}>
          完成
        </button>
      </div>
    </dialog>
  );
}
