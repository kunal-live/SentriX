import { useState, useEffect, useRef } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { X, Copy, Check, Terminal, Shield, RefreshCw, Server, ArrowRight } from 'lucide-react';
import { API_BASE, mutateJSON } from '../../lib/api';

interface EnrollTokenResponse {
  id: string;
  token: string;
  expires_at: string;
}

interface EnrollServerModalProps {
  isOpen: boolean;
  onClose: () => void;
}

export function EnrollServerModal({ isOpen, onClose }: EnrollServerModalProps) {
  const [copyStatus, setCopyStatus] = useState<'idle' | 'copied' | 'failed'>('idle');
  const automaticRequest = useRef(false);
  const token = useMutation({
    mutationFn: () => mutateJSON<EnrollTokenResponse>(
      '/agents/enrollment-tokens',
      'POST',
      { description: 'Manual Fleet Enrollment', expires_in_seconds: 86400 }
    ),
  });
  const { data: tokenData, isPending: loading, error, mutate: generateToken } = token;
  const copied = copyStatus === 'copied';
  const validToken = tokenData && Date.parse(tokenData.expires_at) > Date.now() ? tokenData : null;

  const serverOrigin = `${window.location.protocol}//${window.location.host}`;
  const loopback = ['localhost', '127.0.0.1', '[::1]'].includes(window.location.hostname);
  const installer = useQuery({
    queryKey: ['agent-installer'],
    queryFn: async ({ signal }) => {
      const response = await fetch(`${API_BASE}/downloads/agent`, { method: 'HEAD', signal });
      return response.ok;
    },
    enabled: isOpen,
  });

  useEffect(() => {
    if (!isOpen) {
      automaticRequest.current = false;
      setCopyStatus('idle');
      return;
    }
    if (automaticRequest.current) return;
    automaticRequest.current = true;
    if (!validToken && !loading) generateToken();
  }, [isOpen, validToken, loading, generateToken]);

  useEffect(() => {
    if (copyStatus === 'idle') return;
    const timer = window.setTimeout(() => setCopyStatus('idle'), 2000);
    return () => window.clearTimeout(timer);
  }, [copyStatus]);

  if (!isOpen) return null;

  const installCommand = validToken && installer.data && (location.protocol === 'https:' || loopback)
    ? `curl -fsSL ${serverOrigin}/install.sh -o sentrix-install.sh\nless sentrix-install.sh\nsudo bash sentrix-install.sh --token ${validToken.token}`
    : '';

  async function handleCopy() {
    if (!installCommand) return;
    try {
      await navigator.clipboard.writeText(installCommand);
      setCopyStatus('copied');
    } catch {
      setCopyStatus('failed');
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 backdrop-blur-sm p-4 animate-in fade-in duration-200">
      <div className="bg-surface border border-border rounded-2xl w-full max-w-2xl shadow-2xl overflow-hidden flex flex-col max-h-[90vh]">
        {/* Header */}
        <div className="flex items-center justify-between px-6 py-5 border-b border-border bg-surface-highlight/30">
          <div className="flex items-center gap-3">
            <div className="p-2.5 rounded-xl bg-primary/15 border border-primary/30 text-primary-light">
              <Server size={20} />
            </div>
            <div>
              <h2 className="text-lg font-bold text-white tracking-tight">Enroll Infrastructure Node</h2>
              <p className="text-xs text-muted">Add a new server to the SentriX observability network</p>
            </div>
          </div>
          <button
            onClick={onClose}
            className="p-2 rounded-xl text-muted hover:text-white hover:bg-surface-highlight transition-colors"
          >
            <X size={18} />
          </button>
        </div>

        {/* Content */}
        <div className="p-6 overflow-y-auto space-y-6">
          {/* Step 1: Token info */}
          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <span className="text-xs font-mono uppercase tracking-wider text-text-dim">
                1. Single-Use Enrollment Credential
              </span>
              <button
                onClick={() => {
                  setCopyStatus('idle');
                  generateToken();
                }}
                disabled={loading}
                className="text-xs text-primary-light hover:underline flex items-center gap-1.5 font-mono"
              >
                <RefreshCw size={12} className={loading ? 'animate-spin' : ''} />
                Regenerate Token
              </button>
            </div>

            {error && (
              <div className="p-3 rounded-xl bg-critical/10 border border-critical/30 text-critical text-xs">
                {error.message}
              </div>
            )}

            <div className="p-3.5 rounded-xl bg-background border border-border flex items-center justify-between font-mono text-xs">
              <div className="flex items-center gap-2 truncate">
                <Shield size={14} className="text-healthy shrink-0" />
                <span className="text-white truncate">
                  {loading ? 'Generating secure token...' : validToken?.token || '—'}
                </span>
              </div>
              {validToken && <span className="text-[10px] text-muted shrink-0 ml-2">Expires {new Date(validToken.expires_at).toLocaleString()}</span>}
            </div>
          </div>

          {/* Step 2: One-click installation script */}
          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <span className="text-xs font-mono uppercase tracking-wider text-text-dim">
                2. Run On Target Linux Server
              </span>
              <div className="flex items-center gap-3">
                <span className="text-[11px] text-muted flex items-center gap-1 font-mono">
                  <Terminal size={12} /> root / sudo
                </span>
                {/* Kept outside the command box so it never covers the command text. */}
                <button
                  onClick={handleCopy}
                  disabled={!installCommand}
                  className="flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-surface border border-border-strong hover:border-primary text-xs font-mono text-white transition-all shadow-md active:scale-95 disabled:opacity-50"
                >
                {copied ? (
                  <>
                    <Check size={13} className="text-healthy" />
                    <span className="text-healthy">Copied!</span>
                  </>
                ) : (
                  <>
                    <Copy size={13} className="text-muted" />
                    <span>Copy Command</span>
                  </>
                )}
                </button>
              </div>
            </div>

            {/* break-all: the token has no spaces, so it must be allowed to wrap anywhere. */}
            <pre className="p-4 rounded-xl bg-background border border-border font-mono text-xs text-emerald-400 whitespace-pre-wrap break-all leading-relaxed selection:bg-primary/30">
              {installCommand || (installer.isPending
                ? 'Checking if this server has an agent binary…'
                : !installer.data
                  ? 'This server has no downloadable agent binary. Use a configured agent distribution before enrolling a host.'
                  : location.protocol !== 'https:' && !loopback
                    ? 'Open SentriX over HTTPS to get the installation commands.'
                    : 'Generate an enrollment token to get the installation commands.')}
            </pre>
            {loopback && <p className="text-xs text-muted">A localhost address only works from the machine running SentriX. Use the server’s HTTPS address when enrolling a different host.</p>}
            {copyStatus === 'failed' && <p role="alert" className="text-xs text-critical">Could not copy the command. Select and copy it manually.</p>}
          </div>

          {/* Instructions checklist */}
          <div className="rounded-xl p-4 bg-primary/5 border border-primary/20 space-y-2.5 text-xs text-text-muted">
            <div className="font-semibold text-white flex items-center gap-1.5">
              <span>What happens next?</span>
              <ArrowRight size={13} className="text-primary-light" />
            </div>
            <ul className="space-y-1.5 list-disc list-inside text-muted">
              <li>The agent downloads and registers as a background systemd service (<code className="text-white">sentrix-agent</code>).</li>
              <li>Exchanges the enrollment token for unique node credentials.</li>
              <li>Begins streaming CPU, memory, disk, and network stats every 10 seconds.</li>
              <li>The server will appear automatically on your Fleet Overview within 30 seconds.</li>
            </ul>
          </div>
        </div>

        {/* Footer */}
        <div className="px-6 py-4 border-t border-border bg-surface-highlight/20 flex justify-end">
          <button
            onClick={onClose}
            className="px-5 py-2 rounded-xl bg-surface border border-border hover:border-border-strong text-xs font-medium text-white transition-colors"
          >
            Done
          </button>
        </div>
      </div>
    </div>
  );
}
