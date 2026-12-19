import { useEffect, useId, useRef } from 'react';

interface ConfirmDialogProps {
  open: boolean;
  title: string;
  message: string;
  confirmLabel?: string;
  onCancel: () => void;
  onConfirm: () => void;
}

export function ConfirmDialog({
  open,
  title,
  message,
  confirmLabel = '確定刪除',
  onCancel,
  onConfirm,
}: ConfirmDialogProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const titleId = useId();

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (open && !dialog.open) {
      dialog.showModal();
    } else if (!open && dialog.open) {
      dialog.close();
    }
  }, [open]);

  const handleClose = (e: React.SyntheticEvent<HTMLDialogElement>) => {
    e.stopPropagation();
    if (dialogRef.current) {
      dialogRef.current.returnValue = '';
    }
    onCancel();
  };

  return (
    <dialog
      ref={dialogRef}
      className="wt-dialog"
      style={{ width: 'min(420px, calc(100vw - 32px))' }}
      aria-labelledby={titleId}
      onClose={handleClose}
    >
      <div className="dialog-header">
        <h1 id={titleId}>{title}</h1>
      </div>
      <div className="dialog-body">
        <p style={{ margin: 0, color: 'var(--text-secondary)' }}>{message}</p>
      </div>
      <div className="dialog-footer">
        <button type="button" className="btn" autoFocus onClick={onCancel}>
          取消
        </button>
        <button type="button" className="btn btn-danger" onClick={onConfirm}>
          {confirmLabel}
        </button>
      </div>
    </dialog>
  );
}
