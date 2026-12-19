import { useEffect, useId, useRef, useState, type ChangeEvent, type FormEvent } from 'react';
import {
  AlertCircle,
  CheckCircle2,
  Download,
  FileUp,
  Lock,
  ShieldCheck,
  Upload,
  X,
} from 'lucide-react';
import { api } from '../api';

export type BackupModalMode = 'export' | 'import';

interface BackupHostsModalProps {
  open: boolean;
  mode: BackupModalMode;
  hostCount: number;
  onClose: () => void;
  onImported: (summary: string) => Promise<void>;
}

type ImportPreview = Awaited<ReturnType<typeof api.importWebTermBackup>>;

export function BackupHostsModal({
  open,
  mode,
  hostCount,
  onClose,
  onImported,
}: BackupHostsModalProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const titleId = useId();

  const [passphrase, setPassphrase] = useState('');
  const [confirmPassphrase, setConfirmPassphrase] = useState('');
  const [fileName, setFileName] = useState('');
  const [rawContent, setRawContent] = useState('');
  const [overwriteExisting, setOverwriteExisting] = useState(true);
  const [preview, setPreview] = useState<ImportPreview | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (open) {
      setPassphrase('');
      setConfirmPassphrase('');
      setFileName('');
      setRawContent('');
      setOverwriteExisting(true);
      setPreview(null);
      setLoading(false);
      setError('');
      if (!dialog.open) {
        dialog.showModal();
      }
    } else if (dialog.open) {
      dialog.close();
    }
  }, [open, mode]);

  const handleClose = (e: React.SyntheticEvent<HTMLDialogElement>) => {
    e.stopPropagation();
    if (dialogRef.current) {
      dialogRef.current.returnValue = '';
    }
    onClose();
  };

  const handleExportSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError('');
    if (passphrase.trim().length < 4) {
      setError('備份保護密碼至少需要 4 個字元');
      return;
    }
    if (passphrase !== confirmPassphrase) {
      setError('兩次輸入的保護密碼不一致');
      return;
    }
    setLoading(true);
    try {
      const res = await api.exportWebTermBackup(passphrase.trim());
      const now = new Date();
      const pad = (n: number) => String(n).padStart(2, '0');
      const stamp = `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}`;
      const blob = new Blob([JSON.stringify(res.backup, null, 2)], {
        type: 'application/json;charset=utf-8',
      });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `webterm-backup-${stamp}.json`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : '匯出失敗');
    } finally {
      setLoading(false);
    }
  };

  const handleFileChange = async (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    setFileName(file.name);
    const text = await file.text();
    setRawContent(text);
    setPreview(null);
    setError('');
    e.target.value = '';
  };

  const handlePreviewImport = async (e: FormEvent) => {
    e.preventDefault();
    setError('');
    setPreview(null);
    if (!rawContent.trim()) {
      setError('請先選擇 WebTerm 備份檔 (.json)');
      return;
    }
    setLoading(true);
    try {
      const res = await api.importWebTermBackup(
        rawContent,
        passphrase.trim(),
        true,
        overwriteExisting
      );
      setPreview(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : '解密或解析失敗');
    } finally {
      setLoading(false);
    }
  };

  const handleConfirmImport = async () => {
    if (!rawContent.trim()) return;
    setError('');
    setLoading(true);
    try {
      const res = await api.importWebTermBackup(
        rawContent,
        passphrase.trim(),
        false,
        overwriteExisting
      );
      await onImported(
        `備份匯入完成：新增 ${res.create_count} 台、更新 ${res.update_count} 台${res.skip_count > 0 ? `、略過 ${res.skip_count} 台` : ''}`
      );
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : '匯入失敗');
    } finally {
      setLoading(false);
    }
  };

  const actionableCount = preview ? preview.create_count + preview.update_count : 0;

  return (
    <dialog
      ref={dialogRef}
      className="wt-dialog"
      style={{ width: mode === 'import' ? 'min(660px, calc(100vw - 32px))' : 'min(460px, calc(100vw - 32px))' }}
      aria-labelledby={titleId}
      onClose={handleClose}
    >
      <div className="dialog-header">
        <h1 id={titleId}>
          {mode === 'export' ? '匯出站臺加密備份（含密碼）' : '匯入 WebTerm 站臺備份'}
        </h1>
        <button
          type="button"
          className="btn-icon"
          aria-label="關閉視窗"
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </div>

      {mode === 'export' ? (
        <form onSubmit={handleExportSubmit}>
          <div className="dialog-body">
            <div className="import-tip">
              <div>
                即將匯出全部 <strong>{hostCount}</strong> 台站台設定（包含分組、帳號、密碼、SSH 私鑰與預設本地／遠端目錄）。
              </div>
              <div className="hint-text" style={{ marginTop: 4 }}>
                檔案會以您設定的保護密碼透過 PBKDF2 + AES-256-GCM 加密，可直接帶到其他 WebTerm 主機匯入還原。
              </div>
            </div>

            {error && (
              <div className="alert-error" style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <AlertCircle size={16} style={{ flexShrink: 0 }} />
                <span>{error}</span>
              </div>
            )}

            <div className="field">
              <label htmlFor="export-pass">設定備份保護密碼（至少 4 碼）</label>
              <input
                id="export-pass"
                type="password"
                autoComplete="new-password"
                required
                minLength={4}
                autoFocus
                value={passphrase}
                onChange={(e) => setPassphrase(e.target.value)}
              />
            </div>

            <div className="field">
              <label htmlFor="export-pass-confirm">確認備份保護密碼</label>
              <input
                id="export-pass-confirm"
                type="password"
                autoComplete="new-password"
                required
                minLength={4}
                value={confirmPassphrase}
                onChange={(e) => setConfirmPassphrase(e.target.value)}
              />
            </div>
          </div>

          <div className="dialog-footer">
            <button type="button" className="btn" onClick={onClose}>
              取消
            </button>
            <button type="submit" className="btn btn-primary" disabled={loading || hostCount === 0}>
              <Download size={15} />
              {loading ? '加密匯出中...' : '加密並下載備份檔'}
            </button>
          </div>
        </form>
      ) : (
        <>
          <form onSubmit={handlePreviewImport}>
            <div className="dialog-body">
              <div className="import-tip">
                選擇先前由 WebTerm 匯出的 <code>webterm-backup-*.json</code>，輸入保護密碼解密預覽後即可批次還原（含密碼、私鑰與目錄）。
              </div>

              {error && (
                <div className="alert-error" style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                  <AlertCircle size={16} style={{ flexShrink: 0 }} />
                  <span>{error}</span>
                </div>
              )}

              <div className="import-dropzone">
                <input
                  ref={fileInputRef}
                  type="file"
                  accept=".json,application/json"
                  style={{ display: 'none' }}
                  onChange={(e) => void handleFileChange(e)}
                />
                <button
                  type="button"
                  className="btn"
                  autoFocus
                  onClick={() => fileInputRef.current?.click()}
                  disabled={loading}
                >
                  <FileUp size={15} />
                  {fileName ? `已選擇：${fileName}（點此更換）` : '選擇 WebTerm 備份檔 (.json)'}
                </button>
              </div>

              <div className="field">
                <label htmlFor="import-pass">備份保護密碼</label>
                <div style={{ display: 'flex', gap: 8 }}>
                  <input
                    id="import-pass"
                    type="password"
                    autoComplete="off"
                    placeholder="輸入匯出時設定的保護密碼"
                    value={passphrase}
                    onChange={(e) => setPassphrase(e.target.value)}
                  />
                  <button
                    type="submit"
                    className="btn btn-primary"
                    disabled={loading || !rawContent.trim()}
                    style={{ whiteSpace: 'nowrap' }}
                  >
                    <ShieldCheck size={15} />
                    {loading ? '解密中...' : '解密預覽'}
                  </button>
                </div>
              </div>

              <label className="checkbox-inline">
                <input
                  type="checkbox"
                  checked={overwriteExisting}
                  onChange={(e) => {
                    setOverwriteExisting(e.target.checked);
                    setPreview(null);
                  }}
                />
                遇到相同主機（同 IP / Port / 帳號）時覆蓋更新（含帳密與目錄）
              </label>

              {preview && (
                <>
                  <div className="import-summary">
                    <CheckCircle2 size={16} style={{ color: 'var(--success)', flexShrink: 0 }} />
                    <span>
                      解密成功！共 <strong>{preview.total_count}</strong> 台：新增{' '}
                      <strong>{preview.create_count}</strong> 台、更新{' '}
                      <strong>{preview.update_count}</strong> 台
                      {preview.skip_count > 0 && `、略過 ${preview.skip_count} 台`}
                    </span>
                  </div>

                  <div className="import-table-wrap">
                    <table className="import-table">
                      <thead>
                        <tr>
                          <th>站台名稱</th>
                          <th>連線目標</th>
                          <th>憑證</th>
                          <th>動作</th>
                        </tr>
                      </thead>
                      <tbody>
                        {preview.hosts.map((h, i) => (
                          <tr key={`${h.hostname}-${h.port}-${h.username}-${i}`}>
                            <td>
                              <div>{h.name}</div>
                              <div className="hint-text">{h.group_name}</div>
                            </td>
                            <td className="mono">
                              {h.username}@{h.hostname}:{h.port}
                            </td>
                            <td>
                              {h.has_password || h.has_private_key ? (
                                <span className="badge-new">
                                  <Lock size={11} style={{ verticalAlign: '-1px', marginRight: 3 }} />
                                  {h.has_private_key ? '含私鑰' : '含密碼'}
                                </span>
                              ) : (
                                <span className="hint-text">無</span>
                              )}
                            </td>
                            <td>
                              {h.action === 'create' && <span className="badge-new">新增</span>}
                              {h.action === 'update' && <span className="badge-merge">覆蓋更新</span>}
                              {h.action === 'skip' && <span className="badge-dup">已存在（略過）</span>}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </>
              )}
            </div>
          </form>

          <div className="dialog-footer">
            <button type="button" className="btn" onClick={onClose}>
              取消
            </button>
            <button
              type="button"
              className="btn btn-primary"
              disabled={loading || !preview || actionableCount <= 0}
              onClick={() => void handleConfirmImport()}
            >
              <Upload size={15} />
              {loading ? '匯入中...' : `確認匯入 (${actionableCount} 台)`}
            </button>
          </div>
        </>
      )}
    </dialog>
  );
}
