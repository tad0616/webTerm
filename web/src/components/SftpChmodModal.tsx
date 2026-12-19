import { useEffect, useId, useMemo, useRef, useState } from 'react';
import { Shield, X } from 'lucide-react';
import { api } from '../api';
import { SftpEntry } from '../types';

interface SftpChmodModalProps {
  hostId?: number;
  targets: SftpEntry[];
  onClose: () => void;
  onApplied: (message: string) => Promise<void>;
}

const PRESETS: Array<{ mode: string; label: string }> = [
  { mode: '755', label: '755 目錄常用' },
  { mode: '644', label: '644 檔案常用' },
  { mode: '777', label: '777 完全讀寫' },
  { mode: '700', label: '700 僅擁有者' },
  { mode: '600', label: '600 私密檔案' },
  { mode: '444', label: '444 唯讀保護' },
];

// 從 Go os.FileMode.String()（如 drwxr-xr-x、-rw-r--r--）解析為 0..0777 數值
function parseModeStringToBits(modeStr: string, fallbackIsDir: boolean): number {
  const s = (modeStr || '').trim();
  if (s.length >= 9) {
    const rwx = s.slice(-9);
    const bit = (ch: string, expected: string, val: number) =>
      ch === expected || ch === 's' || ch === 't' ? val : 0;
    const owner =
      bit(rwx[0], 'r', 4) + bit(rwx[1], 'w', 2) + bit(rwx[2], 'x', 1);
    const group =
      bit(rwx[3], 'r', 4) + bit(rwx[4], 'w', 2) + bit(rwx[5], 'x', 1);
    const other =
      bit(rwx[6], 'r', 4) + bit(rwx[7], 'w', 2) + bit(rwx[8], 'x', 1);
    return (owner << 6) | (group << 3) | other;
  }
  return fallbackIsDir ? 0o755 : 0o644;
}

function bitsToOctal(bits: number): string {
  const owner = (bits >> 6) & 7;
  const group = (bits >> 3) & 7;
  const other = bits & 7;
  return `${owner}${group}${other}`;
}

function bitsToSymbolic(bits: number): string {
  const part = (n: number) =>
    `${n & 4 ? 'r' : '-'}${n & 2 ? 'w' : '-'}${n & 1 ? 'x' : '-'}`;
  return part((bits >> 6) & 7) + part((bits >> 3) & 7) + part(bits & 7);
}

export function SftpChmodModal({
  hostId,
  targets,
  onClose,
  onApplied,
}: SftpChmodModalProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const titleId = useId();

  const [bits, setBits] = useState(0o644);
  const [octalText, setOctalText] = useState('644');
  const [recursive, setRecursive] = useState(false);
  const [recursiveScope, setRecursiveScope] = useState<'all' | 'files' | 'dirs'>('all');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const open = Boolean(hostId && targets.length > 0);
  const hasDir = useMemo(() => targets.some((t) => t.is_dir), [targets]);
  const dirCount = useMemo(() => targets.filter((t) => t.is_dir).length, [targets]);
  const fileCount = targets.length - dirCount;

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;

    if (open) {
      const first = targets[0];
      const initialBits = parseModeStringToBits(first.mode, first.is_dir);
      setBits(initialBits);
      setOctalText(bitsToOctal(initialBits));
      setRecursive(false);
      setRecursiveScope('all');
      setError('');
      setSubmitting(false);
      if (!dialog.open) {
        dialog.showModal();
      }
    } else if (dialog.open) {
      dialog.close();
    }
  }, [open, targets]);

  const handleDialogClose = (e: React.SyntheticEvent<HTMLDialogElement>) => {
    if (e.target !== dialogRef.current) return;
    if (dialogRef.current) {
      dialogRef.current.returnValue = '';
    }
    onClose();
  };

  const toggleBit = (mask: number) => {
    setBits((prev) => {
      const next = prev ^ mask;
      setOctalText(bitsToOctal(next));
      return next;
    });
  };

  const handleOctalInput = (raw: string) => {
    const cleaned = raw.replace(/[^0-7]/g, '').slice(0, 4);
    setOctalText(cleaned);
    if (cleaned.length === 3 || cleaned.length === 4) {
      const parsed = parseInt(cleaned, 8);
      if (!Number.isNaN(parsed)) {
        setBits(parsed & 0o777);
      }
    }
  };

  const applyPreset = (mode: string) => {
    setOctalText(mode);
    const parsed = parseInt(mode, 8);
    if (!Number.isNaN(parsed)) {
      setBits(parsed & 0o777);
    }
  };

  const isOctalValid = /^[0-7]{3,4}$/.test(octalText);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!hostId || targets.length === 0 || !isOctalValid || submitting) return;
    setError('');
    setSubmitting(true);
    try {
      const res = await api.sftpChmod(hostId, {
        paths: targets.map((t) => t.path),
        mode: octalText,
        recursive: hasDir && recursive,
        recursive_scope: recursiveScope,
      });
      await onApplied(res.message || `已將權限更新為 ${octalText}`);
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : '修改權限失敗');
    } finally {
      setSubmitting(false);
    }
  };

  const rows: Array<{
    label: string;
    shift: number;
  }> = [
    { label: '擁有者 (Owner)', shift: 6 },
    { label: '群組 (Group)', shift: 3 },
    { label: '公開 (Other)', shift: 0 },
  ];

  return (
    <dialog
      ref={dialogRef}
      className="wt-dialog wt-dialog-sm chmod-dialog"
      aria-labelledby={titleId}
      onClose={handleDialogClose}
    >
      <div className="dialog-header">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <Shield size={18} style={{ color: 'var(--accent)' }} />
          <h1 id={titleId}>變更檔案權限 (chmod)</h1>
        </div>
        <button
          type="button"
          className="btn-icon"
          aria-label="關閉"
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </div>

      <form onSubmit={handleSubmit}>
        <div className="dialog-body" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          <div className="chmod-target-box">
            {targets.length === 1 ? (
              <>
                <div className="chmod-target-title">
                  {targets[0].is_dir ? '遠端資料夾' : '遠端檔案'}
                </div>
                <div className="chmod-target-path mono" title={targets[0].path}>
                  {targets[0].path}
                </div>
                <div className="hint-text mono" style={{ marginTop: 4 }}>
                  目前權限：{targets[0].mode || '-'}
                </div>
              </>
            ) : (
              <>
                <div className="chmod-target-title">
                  批次變更 {targets.length} 個遠端項目
                </div>
                <div className="hint-text" style={{ marginTop: 2 }}>
                  包含 {dirCount} 個資料夾、{fileCount} 個檔案
                </div>
              </>
            )}
          </div>

          {error && <div className="sftp-banner sftp-banner-error">{error}</div>}

          <div className="chmod-matrix">
            <div className="chmod-matrix-head">
              <span>權限角色</span>
              <span>讀取 (4)</span>
              <span>寫入 (2)</span>
              <span>執行 (1)</span>
            </div>
            {rows.map((row) => {
              const rMask = 4 << row.shift;
              const wMask = 2 << row.shift;
              const xMask = 1 << row.shift;
              return (
                <div key={row.label} className="chmod-matrix-row">
                  <span className="chmod-role-label">{row.label}</span>
                  <label className="chmod-check-cell">
                    <input
                      type="checkbox"
                      checked={Boolean(bits & rMask)}
                      onChange={() => toggleBit(rMask)}
                    />
                  </label>
                  <label className="chmod-check-cell">
                    <input
                      type="checkbox"
                      checked={Boolean(bits & wMask)}
                      onChange={() => toggleBit(wMask)}
                    />
                  </label>
                  <label className="chmod-check-cell">
                    <input
                      type="checkbox"
                      checked={Boolean(bits & xMask)}
                      onChange={() => toggleBit(xMask)}
                    />
                  </label>
                </div>
              );
            })}
          </div>

          <div className="chmod-numeric-row">
            <label htmlFor="chmod-octal-input" style={{ fontWeight: 600 }}>
              數值（八進位）
            </label>
            <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
              <input
                id="chmod-octal-input"
                type="text"
                inputMode="numeric"
                className="mono chmod-octal-input"
                value={octalText}
                onChange={(e) => handleOctalInput(e.target.value)}
                placeholder="755"
                maxLength={4}
              />
              <span className="chmod-symbolic-badge mono">
                {bitsToSymbolic(bits)}
              </span>
            </div>
          </div>

          <div className="chmod-presets">
            {PRESETS.map((p) => (
              <button
                key={p.mode}
                type="button"
                className={`btn btn-sm${octalText === p.mode ? ' btn-active-outline' : ''}`}
                onClick={() => applyPreset(p.mode)}
              >
                {p.label}
              </button>
            ))}
          </div>

          {hasDir && (
            <div className="chmod-recursive-box">
              <label className="chmod-recursive-toggle">
                <input
                  type="checkbox"
                  checked={recursive}
                  onChange={(e) => setRecursive(e.target.checked)}
                />
                <span>套用至子目錄與檔案（遞迴 chmod）</span>
              </label>

              {recursive && (
                <div className="chmod-scope-options">
                  <label>
                    <input
                      type="radio"
                      name="chmod-scope"
                      value="all"
                      checked={recursiveScope === 'all'}
                      onChange={() => setRecursiveScope('all')}
                    />
                    <span>套用到所有檔案與目錄</span>
                  </label>
                  <label>
                    <input
                      type="radio"
                      name="chmod-scope"
                      value="files"
                      checked={recursiveScope === 'files'}
                      onChange={() => setRecursiveScope('files')}
                    />
                    <span>只套用到檔案</span>
                  </label>
                  <label>
                    <input
                      type="radio"
                      name="chmod-scope"
                      value="dirs"
                      checked={recursiveScope === 'dirs'}
                      onChange={() => setRecursiveScope('dirs')}
                    />
                    <span>只套用到目錄</span>
                  </label>
                </div>
              )}
            </div>
          )}
        </div>

        <div className="dialog-footer">
          <button type="button" className="btn" onClick={onClose}>
            取消
          </button>
          <button
            type="submit"
            className="btn btn-primary"
            disabled={!isOctalValid || submitting}
          >
            {submitting ? '套用中...' : '套用權限'}
          </button>
        </div>
      </form>
    </dialog>
  );
}
