import { useEffect, useId, useMemo, useRef } from 'react';
import { BookOpen, Download, X } from 'lucide-react';
import installMd from '../docs/INSTALL.md?raw';
import guideMd from '../docs/USER-GUIDE.md?raw';
import { renderMarkdown } from '../markdown';

export type HelpTab = 'guide' | 'install';

interface HelpModalProps {
  open: boolean;
  tab: HelpTab;
  onChangeTab: (tab: HelpTab) => void;
  onClose: () => void;
}

export function HelpModal({ open, tab, onChangeTab, onClose }: HelpModalProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const bodyRef = useRef<HTMLDivElement>(null);
  const titleId = useId();

  const guideNodes = useMemo(() => renderMarkdown(guideMd), []);
  const installNodes = useMemo(() => renderMarkdown(installMd), []);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (open) {
      if (!dialog.open) dialog.showModal();
    } else if (dialog.open) {
      dialog.close();
    }
  }, [open]);

  useEffect(() => {
    bodyRef.current?.scrollTo({ top: 0 });
  }, [tab, open]);

  const handleDialogClose = (e: React.SyntheticEvent<HTMLDialogElement>) => {
    if (e.target !== dialogRef.current) return;
    if (dialogRef.current) dialogRef.current.returnValue = '';
    onClose();
  };

  return (
    <dialog
      ref={dialogRef}
      className="wt-dialog help-dialog"
      aria-labelledby={titleId}
      onClose={handleDialogClose}
    >
      <div className="dialog-header">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <BookOpen size={18} style={{ color: 'var(--accent)' }} />
          <h1 id={titleId}>說明中心</h1>
        </div>
        <button type="button" className="btn-icon" aria-label="關閉說明" onClick={onClose}>
          <X size={18} />
        </button>
      </div>

      <div className="pref-tabs" role="tablist" aria-label="說明分類">
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'guide'}
          className={`pref-tab-btn${tab === 'guide' ? ' active' : ''}`}
          onClick={() => onChangeTab('guide')}
        >
          <BookOpen size={15} />
          使用教學
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'install'}
          className={`pref-tab-btn${tab === 'install' ? ' active' : ''}`}
          onClick={() => onChangeTab('install')}
        >
          <Download size={15} />
          安裝說明
        </button>
      </div>

      <div ref={bodyRef} className="dialog-body help-body" role="tabpanel">
        {tab === 'guide' ? guideNodes : installNodes}
      </div>

      <div className="dialog-footer">
        <button type="button" className="btn btn-primary" onClick={onClose}>
          關閉
        </button>
      </div>
    </dialog>
  );
}
