import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { KeyRound, Lock, X } from 'lucide-react';
import type { AuthType, Host } from '../types';

interface CredentialPromptModalProps {
  host: Host | null;
  onClose: () => void;
  onSubmit: (
    host: Host,
    cred: {
      authType: AuthType;
      password: string;
      privateKey: string;
      passphrase: string;
      saveToHost: boolean;
    }
  ) => Promise<void>;
}

export function CredentialPromptModal({
  host,
  onClose,
  onSubmit,
}: CredentialPromptModalProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const titleId = useId();

  const [authType, setAuthType] = useState<AuthType>('password');
  const [password, setPassword] = useState('');
  const [privateKey, setPrivateKey] = useState('');
  const [passphrase, setPassphrase] = useState('');
  const [saveToHost, setSaveToHost] = useState(true);
  const [error, setError] = useState('');
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (host) {
      setAuthType(host.auth_type || 'password');
      setPassword('');
      setPrivateKey('');
      setPassphrase('');
      setSaveToHost(true);
      setError('');
      setSubmitting(false);
      if (!dialog.open) {
        dialog.showModal();
      }
    } else if (dialog.open) {
      dialog.close();
    }
  }, [host]);

  const handleClose = () => {
    if (dialogRef.current) {
      dialogRef.current.returnValue = '';
    }
    onClose();
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!host) return;
    setError('');
    if (authType === 'password' && !password) {
      setError('請輸入 SSH 登入密碼');
      return;
    }
    if (authType === 'key' && !privateKey.trim()) {
      setError('請貼上 SSH 私鑰內容');
      return;
    }
    setSubmitting(true);
    try {
      await onSubmit(host, {
        authType,
        password,
        privateKey,
        passphrase,
        saveToHost,
      });
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : '操作失敗');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <dialog
      ref={dialogRef}
      className="wt-dialog"
      style={{ width: 'min(460px, calc(100vw - 32px))' }}
      aria-labelledby={titleId}
      onClose={handleClose}
    >
      <div className="dialog-header">
        <h1 id={titleId}>輸入連線憑證</h1>
        <button
          type="button"
          className="btn-icon"
          aria-label="關閉視窗"
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </div>

      <form onSubmit={handleSubmit}>
        <div className="dialog-body">
          {host && (
            <div className="hint-text">
              主機 <strong>{host.name}</strong>（{host.username}@{host.hostname}:{host.port}）尚未儲存登入憑證，請輸入後即可連線：
            </div>
          )}

          {error && <div className="alert-error">{error}</div>}

          <div className="segmented" role="group" aria-label="驗證方式">
            <button
              type="button"
              className={authType === 'password' ? 'active' : ''}
              onClick={() => setAuthType('password')}
            >
              <Lock size={13} style={{ verticalAlign: '-2px', marginRight: 5 }} />
              密碼
            </button>
            <button
              type="button"
              className={authType === 'key' ? 'active' : ''}
              onClick={() => setAuthType('key')}
            >
              <KeyRound size={13} style={{ verticalAlign: '-2px', marginRight: 5 }} />
              SSH 私鑰
            </button>
          </div>

          {authType === 'password' ? (
            <div className="field">
              <label htmlFor="cred-password">SSH 密碼</label>
              <input
                id="cred-password"
                type="password"
                autoComplete="off"
                autoFocus
                value={password}
                onChange={(e) => setPassword(e.target.value)}
              />
            </div>
          ) : (
            <>
              <div className="field">
                <label htmlFor="cred-key">SSH 私鑰內容</label>
                <textarea
                  id="cred-key"
                  rows={5}
                  autoFocus
                  placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                  value={privateKey}
                  onChange={(e) => setPrivateKey(e.target.value)}
                />
              </div>
              <div className="field">
                <label htmlFor="cred-passphrase">私鑰密碼 Passphrase（選填）</label>
                <input
                  id="cred-passphrase"
                  type="password"
                  autoComplete="off"
                  value={passphrase}
                  onChange={(e) => setPassphrase(e.target.value)}
                />
              </div>
            </>
          )}

          <label className="checkbox-inline">
            <input
              type="checkbox"
              checked={saveToHost}
              onChange={(e) => setSaveToHost(e.target.checked)}
            />
            順便以 AES-256-GCM 加密儲存到此主機設定（下次免再輸入）
          </label>
        </div>

        <div className="dialog-footer">
          <button type="button" className="btn" onClick={onClose}>
            取消
          </button>
          <button type="submit" className="btn btn-primary" disabled={submitting}>
            {submitting ? '連線中...' : '立即連線'}
          </button>
        </div>
      </form>
    </dialog>
  );
}
