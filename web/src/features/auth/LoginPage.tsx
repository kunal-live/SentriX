import { FormEvent, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useAuth } from '../../hooks/useAuth';
import { ApiError } from '../../lib/api';
import {
  Shield,
  Lock,
  Mail,
  ArrowRight,
  AlertCircle,
  KeyRound,
} from 'lucide-react';

export function LoginPage() {
  const { login } = useAuth();
  const navigate = useNavigate();

  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [totpCode, setTotpCode] = useState('');
  const [flow, setFlow] = useState<{
    step: 'password' | 'two-factor';
    phase: 'editing' | 'submitting';
    error?: string;
  }>({ step: 'password', phase: 'editing' });
  const needsCode = flow.step === 'two-factor';
  const submitting = flow.phase === 'submitting';
  const error = flow.error;

  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (submitting) return;
    setFlow({ step: flow.step, phase: 'submitting' });

    try {
      await login(email, password, needsCode ? totpCode : undefined);
      navigate('/');
    } catch (err) {
      const apiErr = err instanceof ApiError ? err : null;
      if (apiErr?.code === 'two_factor_required') {
        setFlow({ step: 'two-factor', phase: 'editing' });
      } else if (apiErr?.code === 'invalid_two_factor_code') {
        setTotpCode('');
        setFlow({ step: 'two-factor', phase: 'editing', error: 'That code is not valid. Wait for the next code and try again.' });
      } else if (apiErr?.status === 429) {
        setFlow({ step: flow.step, phase: 'editing', error: apiErr.message });
      } else {
        setFlow({ step: 'password', phase: 'editing', error: 'Sign-in failed. Check your email and password.' });
      }
    }
  }

  return (
    <div className="min-h-screen bg-background ambient-mesh flex flex-col items-center justify-center p-6 relative overflow-hidden select-none">
      {/* Main Monochrome Telemetry Auth Card */}
      <div className="w-full max-w-md relative z-10 space-y-6">
        {/* Brand Header */}
        <div className="text-center space-y-2">
          <div className="w-14 h-14 border border-white/40 bg-black flex items-center justify-center mx-auto mb-3">
            <Shield className="text-white w-7 h-7" />
          </div>
          <div className="flex items-center justify-center gap-2">
            <h1 className="text-3xl font-extrabold text-white tracking-[0.16em] uppercase">SentriX</h1>
            <span className="text-[11px] font-mono uppercase px-2 py-0.5 bg-white text-black font-bold border border-white">
              v1.2
            </span>
          </div>
          <p className="text-xs text-muted font-mono uppercase tracking-[0.14em]">
            Infrastructure &amp; Telemetry Observatory
          </p>
        </div>

        {/* Login Form Box */}
        <div className="glass-card p-8 border border-border relative overflow-hidden">
          {error && (
            <div className="mb-6 p-3.5 rounded-xl bg-critical/15 border border-critical/30 text-critical text-xs flex items-center gap-2.5 animate-in fade-in duration-150">
              <AlertCircle size={16} className="shrink-0" />
              <span>{error}</span>
            </div>
          )}

          <form onSubmit={handleSubmit} className="space-y-5">
            {/* Email Field */}
            <div className="space-y-1.5">
              <label className="block text-xs font-mono font-medium text-muted">
                Operator Identity / Email
              </label>
              <div className="relative">
                <Mail
                  className="absolute left-3.5 top-1/2 -translate-y-1/2 text-muted"
                  size={16}
                />
                <input
                  type="email"
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  placeholder="admin@sentrix.local"
                  className="w-full bg-background/80 border border-border focus:border-primary rounded-xl pl-10 pr-4 py-2.5 text-sm text-white placeholder-muted focus:outline-none focus:ring-1 focus:ring-primary/40 transition-all font-sans"
                  required
                />
              </div>
            </div>

            {/* Password Field */}
            <div className="space-y-1.5">
              <div className="flex justify-between items-center text-xs">
                <label className="font-mono font-medium text-muted">Master Access Key</label>
                <span className="text-[10px] font-mono text-primary-light">Argon2id Hashed</span>
              </div>
              <div className="relative">
                <Lock
                  className="absolute left-3.5 top-1/2 -translate-y-1/2 text-muted"
                  size={16}
                />
                <input
                  type="password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder="••••••••••••"
                  className="w-full bg-background/80 border border-border focus:border-primary rounded-xl pl-10 pr-4 py-2.5 text-sm text-white placeholder-muted focus:outline-none focus:ring-1 focus:ring-primary/40 transition-all font-sans"
                  required
                />
              </div>
            </div>

            {/* Two-factor code (shown once the password is accepted) */}
            {needsCode && (
              <div className="space-y-1.5">
                <label className="block text-xs font-mono font-medium text-muted">
                  Two-factor code
                </label>
                <div className="relative">
                  <KeyRound
                    className="absolute left-3.5 top-1/2 -translate-y-1/2 text-muted"
                    size={16}
                  />
                  <input
                    type="text"
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    autoFocus
                    maxLength={6}
                    value={totpCode}
                    onChange={(e) => setTotpCode(e.target.value.replace(/\D/g, ''))}
                    placeholder="6-digit code from your authenticator app"
                    className="w-full bg-background/80 border border-border focus:border-primary rounded-xl pl-10 pr-4 py-2.5 text-sm text-white placeholder-muted focus:outline-none focus:ring-1 focus:ring-primary/40 transition-all font-mono tracking-[0.3em]"
                    required
                  />
                </div>
              </div>
            )}

            {/* Submit Button */}
            <button
              type="submit"
              disabled={submitting}
              className="w-full py-3 px-4 bg-white hover:bg-neutral-200 disabled:opacity-50 text-black font-bold text-xs uppercase tracking-[0.14em] transition-colors flex items-center justify-center gap-2 group mt-2"
            >
              <span>{submitting ? 'Authenticating Operator...' : 'Authorize & Connect'}</span>
              <ArrowRight
                size={16}
                className="group-hover:translate-x-1 transition-transform"
              />
            </button>
          </form>
        </div>

        <p className="text-center text-[11px] font-mono text-muted">
          {window.location.protocol === 'https:'
            ? 'Encrypted connection (HTTPS)'
            : 'Warning: this connection is not encrypted (HTTP)'}
        </p>
      </div>
    </div>
  );
}
