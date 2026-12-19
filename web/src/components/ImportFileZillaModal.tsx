import { useEffect, useId, useRef, useState, type ChangeEvent } from 'react';
import { AlertCircle, CheckCircle2, FileUp, Lock, Upload, X } from 'lucide-react';
import { api } from '../api';
import type { FileZillaImportResult } from '../types';

interface ImportFileZillaModalProps {
  open: boolean;
  onClose: () => void;
  onImported: () => Promise<void>;
}

export function ImportFileZillaModal({
  open,
  onClose,
  onImported,
}: ImportFileZillaModalProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const titleId = useId();

  const [fileName, setFileName] = useState('');
  const [rawContent, setRawContent] = useState('');
  const [preview, setPreview] = useState<FileZillaImportResult | null>(null);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (open) {
      setFileName('');
      setRawContent('');
      setPreview(null);
      setError('');
      setLoading(false);
      if (!dialog.open) {
        dialog.showModal();
      }
    } else if (dialog.open) {
      dialog.close();
    }
  }, [open]);

  const handleClose = () => {
    if (dialogRef.current) {
      dialogRef.current.returnValue = '';
    }
    onClose();
  };

  const runPreview = async (text: string) => {
    setError('');
    setPreview(null);
    if (!text.trim()) return;
    setLoading(true);
    try {
      const res = await api.importFileZilla(text, true);
      setPreview(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : '解析失敗');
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
    await runPreview(text);
    e.target.value = '';
  };

  const handleConfirmImport = async () => {
    if (!rawContent.trim()) return;
    setError('');
    setLoading(true);
    try {
      await api.importFileZilla(rawContent, false);
      await onImported();
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : '匯入失敗');
    } finally {
      setLoading(false);
    }
  };

  const actionableCount = preview ? preview.create_count + preview.merge_count : 0;

  return (
    <dialog
      ref={dialogRef}
      className="wt-dialog"
      style={{ width: 'min(740px, calc(100vw - 32px))' }}
      aria-labelledby={titleId}
      onClose={handleClose}
    >
      <div className="dialog-header">
        <h1 id={titleId}>匯入 FileZilla 主機設定檔</h1>
        <button
          type="button"
          className="btn-icon"
          aria-label="關閉視窗"
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </div>

      <div className="dialog-body">
        <div className="import-tip">
          <div>
            請選擇 FileZilla 的 <code>sitemanager.xml</code>（通常位於{' '}
            <code>%APPDATA%\FileZilla\sitemanager.xml</code>，或由 FileZilla「檔案 → 匯出」取得）。
          </div>
          <div className="hint-text" style={{ marginTop: 4 }}>
            自動匯入 SFTP 站台、解碼 Base64 密碼（轉以 AES-256-GCM 加密儲存）與預設本地／遠端目錄。遇到同網域但<strong>遠端路徑不同</strong>時，會一併匯入並自動以該網域建立分組；同網域同路徑且缺帳密時則自動補齊。
          </div>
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
            accept=".xml,text/xml,application/xml"
            style={{ display: 'none' }}
            onChange={(e) => void handleFileChange(e)}
          />
          <button
            type="button"
            className="btn btn-primary"
            autoFocus
            onClick={() => fileInputRef.current?.click()}
            disabled={loading}
          >
            <FileUp size={15} />
            {fileName ? `重新選擇檔案（已選：${fileName}）` : '選擇 sitemanager.xml 檔案'}
          </button>
        </div>

        <details>
          <summary className="hint-text" style={{ cursor: 'pointer', userSelect: 'none' }}>
            或直接貼上 FileZilla XML 內容
          </summary>
          <div className="field" style={{ marginTop: 8 }}>
            <textarea
              rows={4}
              placeholder="<FileZilla3><Servers><Server>...</Server></Servers></FileZilla3>"
              value={rawContent}
              onChange={(e) => setRawContent(e.target.value)}
            />
            <div>
              <button
                type="button"
                className="btn"
                disabled={loading || !rawContent.trim()}
                onClick={() => void runPreview(rawContent)}
              >
                解析預覽
              </button>
            </div>
          </div>
        </details>

        {preview && (
          <>
            <div className="import-summary">
              <CheckCircle2 size={16} style={{ color: 'var(--success)', flexShrink: 0 }} />
              <span>
                共讀取 {preview.total_servers} 筆站台：找到{' '}
                <strong>{preview.sftp_count}</strong> 台 SFTP
                {preview.skipped_other > 0 && `（略過 ${preview.skipped_other} 筆非 SFTP）`}
                {' — '}
                新增 <strong>{preview.create_count}</strong> 台、
                智慧補齊 <strong>{preview.merge_count}</strong> 台
                {preview.skip_count > 0 && `、略過 ${preview.skip_count} 台`}
              </span>
            </div>

            {preview.hosts.length > 0 && (
              <div className="import-table-wrap">
                <table className="import-table">
                  <thead>
                    <tr>
                      <th>站台名稱</th>
                      <th>連線目標</th>
                      <th>密碼</th>
                      <th>預設目錄</th>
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
                          {h.has_password ? (
                            <span className="badge-new" title="已解碼，匯入後會加密保存">
                              <Lock size={11} style={{ verticalAlign: '-1px', marginRight: 3 }} />
                              含密碼
                            </span>
                          ) : h.password_crypted ? (
                            <span className="badge-dup" title="FileZilla 啟用了主密碼保護，無法直接解密">
                              主密碼鎖定
                            </span>
                          ) : (
                            <span className="hint-text">無</span>
                          )}
                        </td>
                        <td className="mono" style={{ maxWidth: 180 }}>
                          {h.remote_dir && (
                            <div
                              style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
                              title={`遠端：${h.remote_dir}`}
                            >
                              遠：{h.remote_dir}
                            </div>
                          )}
                          {h.local_dir && (
                            <div
                              style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
                              title={`本地：${h.local_dir}`}
                            >
                              本：{h.local_dir}
                            </div>
                          )}
                          {!h.remote_dir && !h.local_dir && <span className="hint-text">—</span>}
                        </td>
                        <td>
                          {h.action === 'create' && (
                            <span className="badge-new">
                              {h.merge_details ? `新增（${h.merge_details}）` : '新增'}
                            </span>
                          )}
                          {h.action === 'merge' && (
                            <span
                              className="badge-merge"
                              title={`將合併至既有主機：${h.merge_target_name}`}
                            >
                              補齊（{h.merge_details}）
                            </span>
                          )}
                          {h.action === 'skip' && <span className="badge-dup">已存在（略過）</span>}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </>
        )}
      </div>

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
          {loading ? '處理中...' : `確認執行（新增 ${preview?.create_count ?? 0} / 補齊 ${preview?.merge_count ?? 0}）`}
        </button>
      </div>
    </dialog>
  );
}
