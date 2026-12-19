import { useState, type FormEvent } from 'react';
import { Terminal, ShieldCheck, LogIn, ArrowLeft, KeyRound } from 'lucide-react';
import { api } from '../api';
import type { User } from '../types';

interface LoginViewProps {
  initialized: boolean;
  onSuccess: (user: User) => void;
}

export function LoginView({ initialized, onSuccess }: LoginViewProps) {
  const [username, setUsername] = useState(initialized ? '' : 'admin');
  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [needTotp, setNeedTotp] = useState(false);
  const [totpCode, setTotpCode] = useState('');
  const [error, setError] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError('');

    if (!initialized && password !== confirmPassword) {
      setError('兩次輸入的密碼不一致');
      return;
    }

    setSubmitting(true);
    try {
      if (!initialized) {
        const res = await api.setup(username, password);
        onSuccess(res.user);
        return;
      }

      const res = await api.login(username, password, needTotp ? totpCode : undefined);
      if (res.require_totp) {
        setNeedTotp(true);
        setTotpCode('');
        return;
      }
      if (res.user) {
        onSuccess(res.user);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '操作失敗');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <main className="auth-page">
      <section className="auth-card">
        <div className="auth-brand">
          <div className="auth-brand-icon">
            <Terminal size={22} />
          </div>
          <div>
            <h1>WebTerm</h1>
          </div>
        </div>
        <p className="auth-subtitle">
          {!initialized
            ? '首次使用請建立管理員帳號，密碼至少 8 個字元。'
            : needTotp
              ? '請開啟手機 Authenticator 應用程式，輸入 6 位數動態驗證碼。'
              : '請登入以管理您的 SSH 主機並開啟終端機。'}
        </p>

        <form className="auth-form" onSubmit={handleSubmit}>
          {error && <div className="alert-error">{error}</div>}

          {needTotp ? (
            <>
              <div className="field">
                <label htmlFor="auth-totp">兩步驟驗證碼 (6 位數字)</label>
                <input
                  id="auth-totp"
                  type="text"
                  inputMode="numeric"
                  pattern="[0-9 ]*"
                  autoComplete="one-time-code"
                  maxLength={7}
                  placeholder="123456"
                  required
                  autoFocus
                  value={totpCode}
                  onChange={(e) => setTotpCode(e.target.value)}
                  style={{
                    fontSize: 22,
                    letterSpacing: '0.25em',
                    textAlign: 'center',
                    fontFamily: 'var(--font-mono)',
                  }}
                />
              </div>

              <button type="submit" className="btn btn-primary" disabled={submitting}>
                <KeyRound size={16} />
                {submitting ? '驗證中...' : '驗證並登入'}
              </button>

              <button
                type="button"
                className="btn"
                onClick={() => {
                  setNeedTotp(false);
                  setTotpCode('');
                  setError('');
                }}
              >
                <ArrowLeft size={15} />
                返回重新輸入帳密
              </button>
            </>
          ) : (
            <>
              <div className="field">
                <label htmlFor="auth-username">帳號</label>
                <input
                  id="auth-username"
                  type="text"
                  autoComplete="username"
                  required
                  minLength={3}
                  maxLength={40}
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  autoFocus
                />
              </div>

              <div className="field">
                <label htmlFor="auth-password">密碼</label>
                <input
                  id="auth-password"
                  type="password"
                  autoComplete={initialized ? 'current-password' : 'new-password'}
                  required
                  minLength={initialized ? 1 : 8}
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                />
              </div>

              {!initialized && (
                <div className="field">
                  <label htmlFor="auth-confirm">確認密碼</label>
                  <input
                    id="auth-confirm"
                    type="password"
                    autoComplete="new-password"
                    required
                    minLength={8}
                    value={confirmPassword}
                    onChange={(e) => setConfirmPassword(e.target.value)}
                  />
                </div>
              )}

              <button type="submit" className="btn btn-primary" disabled={submitting}>
                {initialized ? <LogIn size={16} /> : <ShieldCheck size={16} />}
                {submitting
                  ? '處理中...'
                  : initialized
                    ? '登入系統'
                    : '建立管理員並進入'}
              </button>
            </>
          )}
        </form>
      </section>
    </main>
  );
}
