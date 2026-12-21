import { useState, type FormEvent } from 'react';
import { ApiError } from '../../api/client';
import { useAuth } from './AuthContext';

interface AuthPanelProps {
  onSuccess?: () => void;
}

export function AuthPanel({ onSuccess }: AuthPanelProps) {
  const { login, register } = useAuth();
  const [mode, setMode] = useState<'login' | 'register'>('login');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setSubmitting(true);
    try {
      if (mode === 'login') {
        await login(email, password);
      } else {
        await register(email, password);
      }
      onSuccess?.();
    } catch (err) {
      if (err instanceof ApiError) {
        setError(`${err.code}: ${err.message}`);
      } else {
        setError('Unable to reach authentication server.');
      }
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="bg-[#FFFFFF] border border-[#E5E5E5] shadow-[0_1px_2px_rgba(17,17,17,0.03)] p-7 sm:p-10 max-w-md w-full mx-auto space-y-6">
      <div className="space-y-1.5">
        <h2 className="text-2xl font-bold tracking-[-0.03em] text-[#111111]">
          {mode === 'login' ? 'Sign in to relay.' : 'Create your workspace.'}
        </h2>
        <p className="text-xs text-[#858585]">
          {mode === 'login'
            ? 'Access permanent links, branded domains, click analytics, and scoped API keys.'
            : 'Permanent links, custom domains, analytics, and API keys — no 90-day expiry.'}
        </p>
      </div>

      <div className="grid grid-cols-2 border border-[#E5E5E5] bg-[#FAFAFA] text-xs font-medium">
        <button
          type="button"
          onClick={() => {
            setMode('login');
            setError(null);
          }}
          className={`h-10 transition-colors ${
            mode === 'login'
              ? 'bg-[#111111] text-[#FFFFFF]'
              : 'text-[#858585] hover:text-[#111111]'
          }`}
        >
          Sign in
        </button>
        <button
          type="button"
          onClick={() => {
            setMode('register');
            setError(null);
          }}
          className={`h-10 transition-colors ${
            mode === 'register'
              ? 'bg-[#111111] text-[#FFFFFF]'
              : 'text-[#858585] hover:text-[#111111]'
          }`}
        >
          Sign up
        </button>
      </div>

      <form onSubmit={handleSubmit} className="space-y-4">
        <div className="space-y-1.5">
          <label
            htmlFor="auth-email"
            className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]"
          >
            Email
          </label>
          <input
            id="auth-email"
            type="email"
            required
            autoComplete="email"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            placeholder="you@company.com"
            className="editorial-input h-11 px-3.5 text-sm"
          />
        </div>

        <div className="space-y-1.5">
          <label
            htmlFor="auth-password"
            className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]"
          >
            Password {mode === 'register' && <span className="normal-case tracking-normal">(min 10 chars)</span>}
          </label>
          <input
            id="auth-password"
            type="password"
            required
            minLength={mode === 'register' ? 10 : 1}
            autoComplete={mode === 'login' ? 'current-password' : 'new-password'}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            placeholder="••••••••••"
            className="editorial-input h-11 px-3.5 text-sm"
          />
        </div>

        {error && (
          <div
            role="alert"
            className="border border-[#B91C1C] bg-[#FEF2F2] px-3.5 py-2.5 text-xs text-[#991B1B]"
          >
            {error}
          </div>
        )}

        <button
          type="submit"
          disabled={submitting}
          className="editorial-btn-primary w-full h-11 text-sm font-medium disabled:opacity-50"
        >
          {submitting
            ? 'Please wait…'
            : mode === 'login'
              ? 'Sign in'
              : 'Create account'}
        </button>
      </form>
    </div>
  );
}
