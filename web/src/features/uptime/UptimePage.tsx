import { FormEvent, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Globe, Plus, Trash2, RefreshCw, Lock, Pause, Play, AlertCircle } from 'lucide-react';
import { fetchJSON, mutateJSON } from '../../lib/api';
import { ConfirmDialog } from '../../components/ui/Primitives';
import { useAuth } from '../../hooks/useAuth';

interface Monitor {
  id: string;
  name: string;
  url: string;
  interval_seconds: number;
  timeout_seconds: number;
  expected_status: number;
  failure_threshold: number;
  cert_warn_days: number;
  enabled: boolean;
  state: 'PENDING' | 'UP' | 'DOWN';
  last_checked_at: string | null;
  last_status_code: number | null;
  last_latency_ms: number | null;
  last_error: string | null;
  state_changed_at: string | null;
  cert_expires_at: string | null;
  cert_issuer: string | null;
  cert_days_left: number | null;
  uptime_24h: number | null;
  uptime_7d: number | null;
  avg_latency_24h: number | null;
  recent: { time: string; ok: boolean; latency_ms: number | null }[];
}

const inputCls =
  'w-full bg-background border border-border focus:border-white rounded-xl px-3 py-2 text-xs text-white placeholder-muted focus:outline-none';

function ago(iso: string | null): string {
  if (!iso) return 'never';
  const s = Math.max(0, Math.round((Date.now() - new Date(iso).getTime()) / 1000));
  if (s < 60) return `${s}s ago`;
  if (s < 3600) return `${Math.round(s / 60)}m ago`;
  if (s < 86400) return `${Math.round(s / 3600)}h ago`;
  return `${Math.round(s / 86400)}d ago`;
}

function pct(v: number | null) {
  return v === null ? '—' : `${v.toFixed(v >= 99.95 || v === 0 ? 0 : 2)}%`;
}

function StateBadge({ m }: { m: Monitor }) {
  if (!m.enabled) return <span className="px-2 py-0.5 text-[10px] font-mono border border-border text-muted">PAUSED</span>;
  const cls =
    m.state === 'UP'
      ? 'border-healthy/50 text-healthy bg-healthy/10'
      : m.state === 'DOWN'
        ? 'border-critical/50 text-critical bg-critical/10'
        : 'border-border text-muted';
  return <span className={`px-2 py-0.5 text-[10px] font-mono font-bold border ${cls}`}>{m.state}</span>;
}

function CertBadge({ m }: { m: Monitor }) {
  if (m.cert_days_left === null) {
    return <span className="text-muted">{m.url.startsWith('https') ? 'checking…' : 'no TLS (http)'}</span>;
  }
  const d = m.cert_days_left;
  const cls = d <= 3 ? 'text-critical' : d <= m.cert_warn_days ? 'text-warning' : 'text-healthy';
  return (
    <span className={cls} title={`Expires ${new Date(m.cert_expires_at!).toLocaleString()} · issuer ${m.cert_issuer ?? 'unknown'}`}>
      {d < 0 ? 'EXPIRED' : `${d} days left`}
    </span>
  );
}

export function UptimePage() {
  const qc = useQueryClient();
  const { user } = useAuth();
  const canEdit = user?.role === 'ADMIN' || user?.role === 'OPERATOR';

  const { data, isLoading, error } = useQuery<{ monitors: Monitor[] }>({
    queryKey: ['uptime-monitors'],
    queryFn: () => fetchJSON('/uptime/monitors'),
    refetchInterval: 15000,
  });
  const monitors = data?.monitors ?? [];

  const [showForm, setShowForm] = useState(false);
  const [name, setName] = useState('');
  const [url, setUrl] = useState('https://');
  const [interval, setIntervalSec] = useState(60);
  const [expected, setExpected] = useState(0);
  const [warnDays, setWarnDays] = useState(14);
  const [formError, setFormError] = useState<string | null>(null);
  const [toDelete, setToDelete] = useState<Monitor | null>(null);

  const invalidate = () => qc.invalidateQueries({ queryKey: ['uptime-monitors'] });

  const create = useMutation({
    mutationFn: () =>
      mutateJSON('/uptime/monitors', 'POST', {
        name: name.trim() || undefined,
        url: url.trim(),
        interval_seconds: interval,
        expected_status: expected,
        cert_warn_days: warnDays,
      }),
    onSuccess: () => {
      setShowForm(false);
      setName('');
      setUrl('https://');
      invalidate();
    },
    onError: (e: Error) => setFormError(e.message),
  });
  const toggle = useMutation({
    mutationFn: (m: Monitor) => mutateJSON(`/uptime/monitors/${m.id}`, 'PATCH', { enabled: !m.enabled }),
    onSuccess: invalidate,
  });
  const checkNow = useMutation({
    mutationFn: (id: string) => mutateJSON(`/uptime/monitors/${id}/check`, 'POST'),
    onSuccess: invalidate,
  });
  const remove = useMutation({
    mutationFn: (id: string) => mutateJSON(`/uptime/monitors/${id}`, 'DELETE'),
    onSuccess: () => {
      setToDelete(null);
      invalidate();
    },
  });

  function submit(e: FormEvent) {
    e.preventDefault();
    setFormError(null);
    create.mutate();
  }

  const down = monitors.filter((m) => m.enabled && m.state === 'DOWN').length;
  const expiring = monitors.filter((m) => m.cert_days_left !== null && m.cert_days_left <= m.cert_warn_days).length;

  return (
    <div className="max-w-7xl mx-auto space-y-8">
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl sm:text-3xl font-extrabold text-white tracking-tight flex items-center gap-3">
            Website &amp; SSL Uptime
            <span className="text-xs font-mono font-bold px-2.5 py-1 border border-border text-muted">
              {monitors.length} monitors
            </span>
          </h1>
          <p className="text-sm text-muted mt-1">
            SentriX requests each URL on a schedule, alerts when it stops answering, and warns before its TLS certificate expires.
          </p>
        </div>
        {canEdit && (
          <button
            onClick={() => setShowForm(!showForm)}
            className="inline-flex items-center gap-2 px-4 py-2 bg-white hover:bg-neutral-200 text-black text-xs font-bold uppercase tracking-wider"
          >
            <Plus size={15} /> Add website
          </button>
        )}
      </div>

      <div className="grid grid-cols-1 sm:grid-cols-3 gap-4">
        <div className="glass-card p-4 border border-border">
          <div className="text-[11px] font-mono text-muted uppercase">Down now</div>
          <div className={`text-2xl font-bold ${down ? 'text-critical' : 'text-white'}`}>{down}</div>
        </div>
        <div className="glass-card p-4 border border-border">
          <div className="text-[11px] font-mono text-muted uppercase">Certificates expiring soon</div>
          <div className={`text-2xl font-bold ${expiring ? 'text-warning' : 'text-white'}`}>{expiring}</div>
        </div>
        <div className="glass-card p-4 border border-border">
          <div className="text-[11px] font-mono text-muted uppercase">Average uptime (7 days)</div>
          <div className="text-2xl font-bold text-white">
            {pct(
              monitors.filter((m) => m.uptime_7d !== null).length
                ? monitors.reduce((a, m) => a + (m.uptime_7d ?? 0), 0) / monitors.filter((m) => m.uptime_7d !== null).length
                : null,
            )}
          </div>
        </div>
      </div>

      {showForm && (
        <form onSubmit={submit} className="glass-card p-6 border border-border-strong space-y-4">
          <h2 className="text-sm font-semibold text-white flex items-center gap-2">
            <Globe size={15} /> New website monitor
          </h2>
          {formError && (
            <div className="p-3 bg-critical/15 border border-critical/30 text-critical text-xs flex gap-2 items-center">
              <AlertCircle size={14} /> {formError}
            </div>
          )}
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div>
              <label className="block text-xs font-mono text-muted mb-1">URL</label>
              <input className={inputCls} value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://code.example.com" required />
            </div>
            <div>
              <label className="block text-xs font-mono text-muted mb-1">Name (optional)</label>
              <input className={inputCls} value={name} onChange={(e) => setName(e.target.value)} placeholder="defaults to the host name" />
            </div>
            <div>
              <label className="block text-xs font-mono text-muted mb-1">Check every</label>
              <select className={inputCls} value={interval} onChange={(e) => setIntervalSec(Number(e.target.value))}>
                <option value={30}>30 seconds</option>
                <option value={60}>1 minute</option>
                <option value={300}>5 minutes</option>
                <option value={900}>15 minutes</option>
              </select>
            </div>
            <div>
              <label className="block text-xs font-mono text-muted mb-1">Healthy response</label>
              <select className={inputCls} value={expected} onChange={(e) => setExpected(Number(e.target.value))}>
                <option value={0}>Any 2xx or 3xx</option>
                <option value={200}>Exactly 200</option>
                <option value={401}>401 (login-protected app)</option>
                <option value={403}>403</option>
              </select>
            </div>
            <div>
              <label className="block text-xs font-mono text-muted mb-1">Warn before certificate expiry</label>
              <select className={inputCls} value={warnDays} onChange={(e) => setWarnDays(Number(e.target.value))}>
                <option value={7}>7 days</option>
                <option value={14}>14 days</option>
                <option value={21}>21 days</option>
                <option value={30}>30 days</option>
              </select>
            </div>
          </div>
          <p className="text-[11px] text-muted">
            A site is marked down after 2 failed checks in a row. Down, recovered and certificate-expiry alerts go to your notification channels.
          </p>
          <div className="flex justify-end gap-2">
            <button type="button" onClick={() => setShowForm(false)} className="px-4 py-2 text-xs text-muted hover:text-white">
              Cancel
            </button>
            <button type="submit" disabled={create.isPending} className="px-4 py-2 bg-white text-black text-xs font-bold disabled:opacity-50">
              {create.isPending ? 'Checking…' : 'Add monitor'}
            </button>
          </div>
        </form>
      )}

      {isLoading && <div className="text-sm text-muted">Loading monitors…</div>}
      {error && <div className="text-sm text-critical">Could not load monitors: {(error as Error).message}</div>}
      {!isLoading && monitors.length === 0 && (
        <div className="glass-card p-10 border border-border text-center text-sm text-muted">
          No websites monitored yet. Add your sites (for example your T3 Code URL) to get alerts when they go down or their certificate is about to expire.
        </div>
      )}

      <div className="space-y-3">
        {monitors.map((m) => (
          <div key={m.id} className="glass-card p-5 border border-border space-y-3">
            <div className="flex flex-col lg:flex-row lg:items-center justify-between gap-3">
              <div className="min-w-0">
                <div className="flex items-center gap-2">
                  <StateBadge m={m} />
                  <span className="text-white font-semibold truncate">{m.name}</span>
                </div>
                <a href={m.url} target="_blank" rel="noreferrer" className="text-xs font-mono text-muted hover:text-white break-all">
                  {m.url}
                </a>
              </div>
              <div className="grid grid-cols-2 sm:grid-cols-5 gap-x-6 gap-y-2 text-xs font-mono">
                <div>
                  <div className="text-muted text-[10px] uppercase">Uptime 24h</div>
                  <div className="text-white">{pct(m.uptime_24h)}</div>
                </div>
                <div>
                  <div className="text-muted text-[10px] uppercase">Uptime 7d</div>
                  <div className="text-white">{pct(m.uptime_7d)}</div>
                </div>
                <div>
                  <div className="text-muted text-[10px] uppercase">Response</div>
                  <div className="text-white">{m.last_latency_ms !== null ? `${m.last_latency_ms} ms` : '—'}</div>
                </div>
                <div>
                  <div className="text-muted text-[10px] uppercase flex items-center gap-1">
                    <Lock size={10} /> Certificate
                  </div>
                  <CertBadge m={m} />
                </div>
                <div>
                  <div className="text-muted text-[10px] uppercase">Checked</div>
                  <div className="text-white">{ago(m.last_checked_at)}</div>
                </div>
              </div>
            </div>

            {/* last 40 checks */}
            <div className="flex gap-[2px] h-5" title="Last 40 checks, oldest first">
              {m.recent.map((r, i) => (
                <div
                  key={i}
                  className={`flex-1 max-w-[10px] ${r.ok ? 'bg-healthy/70' : 'bg-critical'}`}
                  title={`${new Date(r.time).toLocaleString()} · ${r.ok ? 'OK' : 'FAILED'}${r.latency_ms !== null ? ` · ${r.latency_ms} ms` : ''}`}
                />
              ))}
            </div>

            <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2">
              <div className="text-xs">
                {m.last_error ? (
                  <span className="text-critical">Last error: {m.last_error}</span>
                ) : m.last_status_code ? (
                  <span className="text-muted">Last response: HTTP {m.last_status_code}</span>
                ) : null}
              </div>
              {canEdit && (
                <div className="flex gap-2">
                  <button
                    onClick={() => checkNow.mutate(m.id)}
                    disabled={checkNow.isPending}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 border border-border text-xs text-muted hover:text-white"
                  >
                    <RefreshCw size={12} className={checkNow.isPending && checkNow.variables === m.id ? 'animate-spin' : ''} />
                    Check now
                  </button>
                  <button
                    onClick={() => toggle.mutate(m)}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 border border-border text-xs text-muted hover:text-white"
                  >
                    {m.enabled ? <Pause size={12} /> : <Play size={12} />}
                    {m.enabled ? 'Pause' : 'Resume'}
                  </button>
                  <button
                    onClick={() => setToDelete(m)}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 border border-critical/40 text-xs text-critical hover:bg-critical/10"
                  >
                    <Trash2 size={12} /> Delete
                  </button>
                </div>
              )}
            </div>
          </div>
        ))}
      </div>

      <ConfirmDialog
        isOpen={!!toDelete}
        title="Delete website monitor"
        message={`Stop monitoring ${toDelete?.url ?? ''} and delete its history?`}
        confirmText="Delete"
        onConfirm={() => toDelete && remove.mutate(toDelete.id)}
        onCancel={() => setToDelete(null)}
        loading={remove.isPending}
      />
    </div>
  );
}
