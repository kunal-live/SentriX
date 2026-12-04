import { FormEvent, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { QRCodeSVG } from 'qrcode.react';
import { ShieldCheck, ShieldOff, KeyRound, AlertCircle, CheckCircle2, Lock } from 'lucide-react';
import { fetchJSON, mutateJSON } from '../../lib/api';
import { useAuth } from '../../hooks/useAuth';

const inputCls =
  'w-full bg-background border border-border focus:border-white rounded-xl px-3 py-2 text-sm text-white placeholder-muted focus:outline-none';

function digitsOnly(v: string) {
  return v.replace(/\D/g, '').slice(0, 6);
}

export function AccountSecurityPage() {
  const { user } = useAuth();
  const qc = useQueryClient();
  const { data, isLoading } = useQuery<{ enabled: boolean }>({
    queryKey: ['2fa-status'],
    queryFn: () => fetchJSON('/auth/2fa'),
  });
  const enabled = data?.enabled ?? false;

  const [setup, setSetup] = useState<{ secret: string; otpauth_url: string } | null>(null);
  const [code, setCode] = useState('');
  const [password, setPassword] = useState('');
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);

  const refresh = () => qc.invalidateQueries({ queryKey: ['2fa-status'] });

  const start = useMutation({
    mutationFn: () => mutateJSON<{ secret: string; otpauth_url: string }>('/auth/2fa/setup', 'POST'),
    onSuccess: (res) => {
      setSetup(res);
      setCode('');
      setMessage(null);
    },
    onError: (e: Error) => setMessage({ ok: false, text: e.message }),
  });
  const enable = useMutation({
    mutationFn: () => mutateJSON('/auth/2fa/enable', 'POST', { code }),
    onSuccess: () => {
      setSetup(null);
      setCode('');
      setMessage({ ok: true, text: 'Two-factor login is on. You will be asked for a code each time you sign in.' });
      refresh();
    },
    onError: (e: Error) => setMessage({ ok: false, text: e.message }),
  });
  const disable = useMutation({
    mutationFn: () => mutateJSON('/auth/2fa/disable', 'POST', { code, password }),
    onSuccess: () => {
      setCode('');
      setPassword('');
      setMessage({ ok: true, text: 'Two-factor login is off.' });
      refresh();
    },
    onError: (e: Error) => setMessage({ ok: false, text: e.message }),
  });

  function submitEnable(e: FormEvent) {
    e.preventDefault();
    enable.mutate();
  }
  function submitDisable(e: FormEvent) {
    e.preventDefault();
    disable.mutate();
  }

  const insecure = window.location.protocol !== 'https:';

  return (
    <div className="max-w-3xl mx-auto space-y-8">
      <div>
        <h1 className="text-2xl sm:text-3xl font-extrabold text-white tracking-tight">Account Security</h1>
        <p className="text-sm text-muted mt-1">Signed in as {user?.email}</p>
      </div>

      {insecure && (
        <div className="p-4 border border-warning/40 bg-warning/10 text-warning text-xs flex gap-3">
          <Lock size={16} className="shrink-0 mt-0.5" />
          <span>
            You are using SentriX over plain HTTP, so your password and codes cross the network unencrypted.
            Put SentriX behind HTTPS (see <code>docs/https.md</code> in the repository) before relying on it.
          </span>
        </div>
      )}

      {message && (
        <div
          className={`p-3 border text-xs flex items-center gap-2 ${
            message.ok ? 'border-healthy/40 bg-healthy/10 text-healthy' : 'border-critical/40 bg-critical/10 text-critical'
          }`}
        >
          {message.ok ? <CheckCircle2 size={14} /> : <AlertCircle size={14} />} {message.text}
        </div>
      )}

      <div className="glass-card p-6 border border-border space-y-5">
        <div className="flex items-start justify-between gap-4">
          <div>
            <h2 className="text-base font-semibold text-white flex items-center gap-2">
              <KeyRound size={16} /> Two-factor login
            </h2>
            <p className="text-xs text-muted mt-1">
              After your password, SentriX asks for a 6-digit code from an authenticator app (Google Authenticator,
              Microsoft Authenticator, Authy, 1Password…). A stolen password alone is then not enough to sign in.
            </p>
          </div>
          {!isLoading && (
            <span
              className={`shrink-0 px-2 py-0.5 text-[10px] font-mono font-bold border ${
                enabled ? 'border-healthy/50 text-healthy bg-healthy/10' : 'border-border text-muted'
              }`}
            >
              {enabled ? 'ON' : 'OFF'}
            </span>
          )}
        </div>

        {!enabled && !setup && (
          <button
            onClick={() => start.mutate()}
            disabled={start.isPending}
            className="inline-flex items-center gap-2 px-4 py-2 bg-white hover:bg-neutral-200 text-black text-xs font-bold uppercase tracking-wider disabled:opacity-50"
          >
            <ShieldCheck size={14} /> Turn on two-factor login
          </button>
        )}

        {!enabled && setup && (
          <form onSubmit={submitEnable} className="space-y-5">
            <ol className="text-xs text-muted space-y-1 list-decimal list-inside">
              <li>Open your authenticator app and add an account.</li>
              <li>Scan this QR code, or type the key below by hand.</li>
              <li>Enter the 6-digit code the app shows to confirm.</li>
            </ol>
            <div className="flex flex-col sm:flex-row gap-6 items-start">
              <div className="bg-white p-3">
                <QRCodeSVG value={setup.otpauth_url} size={176} level="M" />
              </div>
              <div className="space-y-4 flex-1 min-w-0">
                <div>
                  <div className="text-[11px] font-mono text-muted uppercase mb-1">Setup key</div>
                  <code className="block text-sm text-white break-all font-mono tracking-wider select-all">
                    {setup.secret.match(/.{1,4}/g)?.join(' ')}
                  </code>
                </div>
                <div>
                  <label className="block text-[11px] font-mono text-muted uppercase mb-1">Code from the app</label>
                  <input
                    className={`${inputCls} font-mono tracking-[0.3em]`}
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    value={code}
                    onChange={(e) => setCode(digitsOnly(e.target.value))}
                    placeholder="123456"
                    required
                  />
                </div>
                <div className="flex gap-2">
                  <button
                    type="submit"
                    disabled={code.length !== 6 || enable.isPending}
                    className="px-4 py-2 bg-white text-black text-xs font-bold disabled:opacity-50"
                  >
                    {enable.isPending ? 'Checking…' : 'Confirm and turn on'}
                  </button>
                  <button type="button" onClick={() => setSetup(null)} className="px-4 py-2 text-xs text-muted hover:text-white">
                    Cancel
                  </button>
                </div>
              </div>
            </div>
            <p className="text-[11px] text-muted">
              Keep the setup key somewhere safe (a password manager). If you lose your phone, an admin can turn two-factor
              off for you directly in the database.
            </p>
          </form>
        )}

        {enabled && (
          <form onSubmit={submitDisable} className="space-y-3 border-t border-border pt-5">
            <div className="text-xs text-muted">To turn two-factor login off, confirm your password and a current code.</div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <input
                type="password"
                className={inputCls}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="Current password"
                autoComplete="current-password"
                required
              />
              <input
                className={`${inputCls} font-mono tracking-[0.3em]`}
                inputMode="numeric"
                autoComplete="one-time-code"
                value={code}
                onChange={(e) => setCode(digitsOnly(e.target.value))}
                placeholder="6-digit code"
                required
              />
            </div>
            <button
              type="submit"
              disabled={code.length !== 6 || !password || disable.isPending}
              className="inline-flex items-center gap-2 px-4 py-2 border border-critical/50 text-critical text-xs font-bold hover:bg-critical/10 disabled:opacity-50"
            >
              <ShieldOff size={14} /> Turn off two-factor login
            </button>
          </form>
        )}
      </div>
    </div>
  );
}
