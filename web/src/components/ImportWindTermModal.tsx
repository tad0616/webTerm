import { useEffect, useId, useRef, useState, type ChangeEvent } from 'react';
import { FileUp, Upload, X, CheckCircle2, AlertCircle } from 'lucide-react';
import { api } from '../api';
import type { WindTermImportResult } from '../types';

interface ImportWindTermModalProps {
  open: boolean;
  onClose: () => void;
  onImported: () => Promise<void>;
}

export function ImportWindTermModal({
  open,
  onClose,
  onImported,
}: ImportWindTermModalProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const titleId = useId();

  const [fileName, setFileName] = useState('');
  const [rawContent, setRawContent] = useState('');
  const [skipDuplicates, setSkipDuplicates] = useState(true);
  const [preview, setPreview] = useState<WindTermImportResult | null>(null);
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
      setSkipDuplicates(true);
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
      const res = await api.importWindTerm(text, true, skipDuplicates);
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
      await api.importWindTerm(rawContent, false, skipDuplicates);
      await onImported();
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : '匯入失敗');
    } finally {
      setLoading(false);
    }
  };

  const willImportCount = preview
    ? skipDuplicates
      ? preview.ssh_count - preview.duplicate_count
      : preview.ssh_count
    : 0;

  return (
    <dialog
      ref={dialogRef}
      className="wt-dialog"
      style={{ width: 'min(640px, calc(100vw - 32px))' }}
      aria-labelledby={titleId}
      onClose={handleClose}
    >
      <div className="dialog-header">
        <h1 id={titleId}>匯入 WindTerm 主機設定檔</h1>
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
            請選擇 WindTerm 的 <code>user.sessions</code> 設定檔（通常位於{' '}
            <code>WindTerm目錄\profiles\default.v10\terminal\user.sessions</code>）。
          </div>
          <div className="hint-text" style={{ marginTop: 4 }}>
            系統會自動篩選 SSH 連線、略過 Local Shell／Serial；因 WindTerm 密碼另行加密存放，匯入後首次點擊主機時會提示輸入密碼並可順便加密儲存。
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
            accept=".sessions,.json,application/json,text/plain,*"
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
            {fileName ? `重新選擇檔案（已選：${fileName}）` : '選擇 user.sessions 檔案'}
          </button>
        </div>

        <details>
          <summary className="hint-text" style={{ cursor: 'pointer', userSelect: 'none' }}>
            或直接貼上 user.sessions 的 JSON 內容
          </summary>
          <div className="field" style={{ marginTop: 8 }}>
            <textarea
              rows={4}
              placeholder='[{"session.label":"Web-01","session.protocol":"SSH","session.target":"root@192.168.1.10","session.port":22}]'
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
                共讀取 {preview.total_entries} 筆設定：找到{' '}
                <strong>{preview.ssh_count}</strong> 台 SSH 主機
                {preview.skipped_other > 0 && `（略過 ${preview.skipped_other} 筆非 SSH）`}
                {preview.duplicate_count > 0 && `，其中 ${preview.duplicate_count} 台已存在`}
              </span>
            </div>

            {preview.duplicate_count > 0 && (
              <label className="checkbox-inline">
                <input
                  type="checkbox"
                  checked={skipDuplicates}
                  onChange={(e) => setSkipDuplicates(e.target.checked)}
                />
                略過已存在的重複主機（相同 IP / Port / 帳號）
              </label>
            )}

            {preview.hosts.length > 0 && (
              <div className="import-table-wrap">
                <table className="import-table">
                  <thead>
                    <tr>
                      <th>名稱</th>
                      <th>分組</th>
                      <th>連線目標</th>
                      <th>狀態</th>
                    </tr>
                  </thead>
                  <tbody>
                    {preview.hosts.map((h, i) => (
                      <tr key={`${h.hostname}-${h.port}-${h.username}-${i}`}>
                        <td>{h.name}</td>
                        <td>{h.group_name}</td>
                        <td className="mono">
                          {h.username}@{h.hostname}:{h.port}
                        </td>
                        <td>
                          {h.duplicate ? (
                            <span className="badge-dup">
                              {skipDuplicates ? '已存在（略過）' : '已存在（仍匯入）'}
                            </span>
                          ) : (
                            <span className="badge-new">可匯入</span>
                          )}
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
          disabled={loading || !preview || willImportCount <= 0}
          onClick={() => void handleConfirmImport()}
        >
          <Upload size={15} />
          {loading ? '處理中...' : `確認匯入 (${willImportCount} 台)`}
        </button>
      </div>
    </dialog>
  );
}
