import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { FileBarChart, Send, CheckCircle2, AlertCircle } from 'lucide-react';
import { fetchJSON, mutateJSON } from '../../lib/api';
import { useAuth } from '../../hooks/useAuth';

interface ServerSummary {
  server_id: string;
  name: string;
  status: string;
  uptime_pct: number | null;
  incidents: number;
  cpu_avg: number | null;
  cpu_peak: number | null;
  memory_avg: number | null;
  memory_peak: number | null;
  disk_latest: number | null;
  disk_peak: number | null;
  days_until_full: number | null;
}

interface MonitorSummary {
  name: string;
  url: string;
  state: string;
  uptime_pct: number | null;
  avg_latency_ms: number | null;
  cert_days_left: number | null;
}

interface Busiest {
  name: string;
  value: number;
}

interface WeeklyReport {
  period_start: string;
  period_end: string;
  fleet_uptime_pct: number | null;
  incidents_total: number;
  incidents_by_severity: Record<string, number>;
  incidents_open: number;
  busiest_cpu: Busiest | null;
  busiest_memory: Busiest | null;
  busiest_disk: Busiest | null;
  servers: ServerSummary[];
  monitors: MonitorSummary[];
  text: string;
}

const p = (v: number | null) => (v === null ? '—' : `${v.toFixed(1)}%`);

function uptimeCls(v: number | null) {
  if (v === null) return 'text-muted';
  if (v >= 99.5) return 'text-healthy';
  if (v >= 95) return 'text-warning';
  return 'text-critical';
}

function Stat({ label, value, sub, cls = 'text-white' }: { label: string; value: string; sub?: string; cls?: string }) {
  return (
    <div className="glass-card p-4 border border-border">
      <div className="text-[11px] font-mono text-muted uppercase">{label}</div>
      <div className={`text-2xl font-bold ${cls}`}>{value}</div>
      {sub && <div className="text-xs text-muted truncate">{sub}</div>}
    </div>
  );
}

export function WeeklyReportPage() {
  const { user } = useAuth();
  const [sent, setSent] = useState<string | null>(null);
  const { data: r, isLoading, error } = useQuery<WeeklyReport>({
    queryKey: ['weekly-report'],
    queryFn: () => fetchJSON('/reports/weekly'),
    refetchInterval: 10 * 60 * 1000,
  });
  const send = useMutation({
    mutationFn: () => mutateJSON<{ channels: number }>('/reports/weekly/send', 'POST'),
    onSuccess: (res) => setSent(`Queued for ${res.channels} notification channel${res.channels === 1 ? '' : 's'}.`),
    onError: () => setSent(null),
  });

  const fmt = (iso: string) => new Date(iso).toLocaleDateString(undefined, { weekday: 'short', day: 'numeric', month: 'short' });

  return (
    <div className="max-w-7xl mx-auto space-y-8">
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl sm:text-3xl font-extrabold text-white tracking-tight flex items-center gap-3">
            <FileBarChart size={26} /> Weekly Health Digest
          </h1>
          <p className="text-sm text-muted mt-1">
            {r ? `Last 7 days: ${fmt(r.period_start)} to ${fmt(r.period_end)}. ` : ''}
            Sent automatically every Monday at 09:00 to your notification channels.
          </p>
        </div>
        {user?.role === 'ADMIN' && (
          <button
            onClick={() => send.mutate()}
            disabled={send.isPending}
            className="inline-flex items-center gap-2 px-4 py-2 bg-white hover:bg-neutral-200 text-black text-xs font-bold uppercase tracking-wider disabled:opacity-50"
          >
            <Send size={14} /> {send.isPending ? 'Sending…' : 'Send now'}
          </button>
        )}
      </div>

      {sent && (
        <div className="p-3 border border-healthy/40 bg-healthy/10 text-healthy text-xs flex items-center gap-2">
          <CheckCircle2 size={14} /> {sent}
        </div>
      )}
      {send.error && (
        <div className="p-3 border border-critical/40 bg-critical/10 text-critical text-xs flex items-center gap-2">
          <AlertCircle size={14} /> {(send.error as Error).message}{' '}
          <Link to="/notifications" className="underline">Notification channels</Link>
        </div>
      )}

      {isLoading && <div className="text-sm text-muted">Building report…</div>}
      {error && <div className="text-sm text-critical">Could not build the report: {(error as Error).message}</div>}

      {r && (
        <>
          <div className="grid grid-cols-2 lg:grid-cols-5 gap-4">
            <Stat label="Fleet uptime" value={p(r.fleet_uptime_pct)} sub={`${r.servers.length} servers`} cls={uptimeCls(r.fleet_uptime_pct)} />
            <Stat
              label="Incidents"
              value={String(r.incidents_total)}
              sub={`${r.incidents_by_severity.CRITICAL ?? 0} critical · ${r.incidents_open} open now`}
              cls={r.incidents_total ? 'text-warning' : 'text-white'}
            />
            <Stat label="Busiest CPU" value={r.busiest_cpu ? p(r.busiest_cpu.value) : '—'} sub={r.busiest_cpu?.name ?? 'peak hourly average'} />
            <Stat label="Busiest memory" value={r.busiest_memory ? p(r.busiest_memory.value) : '—'} sub={r.busiest_memory?.name ?? 'peak hourly average'} />
            <Stat label="Fullest disk" value={r.busiest_disk ? p(r.busiest_disk.value) : '—'} sub={r.busiest_disk?.name} />
          </div>

          <div className="glass-card border border-border overflow-x-auto">
            <table className="w-full text-xs font-mono">
              <thead className="text-muted text-[10px] uppercase border-b border-border">
                <tr>
                  <th className="text-left p-3">Server</th>
                  <th className="text-right p-3">Uptime</th>
                  <th className="text-right p-3">Incidents</th>
                  <th className="text-right p-3">CPU avg / peak</th>
                  <th className="text-right p-3">Memory avg / peak</th>
                  <th className="text-right p-3">Disk</th>
                  <th className="text-right p-3">Disk full in</th>
                </tr>
              </thead>
              <tbody>
                {r.servers.map((s) => (
                  <tr key={s.server_id} className="border-b border-border/50 last:border-0">
                    <td className="p-3">
                      <Link to={`/servers/${s.server_id}`} className="text-white hover:underline">{s.name}</Link>
                    </td>
                    <td className={`p-3 text-right ${uptimeCls(s.uptime_pct)}`}>{p(s.uptime_pct)}</td>
                    <td className="p-3 text-right text-white">{s.incidents}</td>
                    <td className="p-3 text-right text-white">{p(s.cpu_avg)} / {p(s.cpu_peak)}</td>
                    <td className="p-3 text-right text-white">{p(s.memory_avg)} / {p(s.memory_peak)}</td>
                    <td className="p-3 text-right text-white">{p(s.disk_latest)}</td>
                    <td className={`p-3 text-right ${s.days_until_full !== null && s.days_until_full <= 7 ? 'text-warning' : 'text-muted'}`}>
                      {s.days_until_full === null ? '—' : `${Math.round(s.days_until_full)} days`}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          {r.monitors.length > 0 && (
            <div className="glass-card border border-border overflow-x-auto">
              <table className="w-full text-xs font-mono">
                <thead className="text-muted text-[10px] uppercase border-b border-border">
                  <tr>
                    <th className="text-left p-3">Website</th>
                    <th className="text-right p-3">Uptime</th>
                    <th className="text-right p-3">Avg response</th>
                    <th className="text-right p-3">Certificate</th>
                  </tr>
                </thead>
                <tbody>
                  {r.monitors.map((m) => (
                    <tr key={m.url} className="border-b border-border/50 last:border-0">
                      <td className="p-3 text-white">{m.name}</td>
                      <td className={`p-3 text-right ${uptimeCls(m.uptime_pct)}`}>{p(m.uptime_pct)}</td>
                      <td className="p-3 text-right text-white">{m.avg_latency_ms === null ? '—' : `${m.avg_latency_ms} ms`}</td>
                      <td className="p-3 text-right text-white">{m.cert_days_left === null ? '—' : `${m.cert_days_left} days left`}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          <details className="glass-card border border-border p-4">
            <summary className="text-xs font-mono text-muted cursor-pointer">Plain-text version (what the notification contains)</summary>
            <pre className="mt-3 text-xs text-white whitespace-pre-wrap">{r.text}</pre>
          </details>
        </>
      )}
    </div>
  );
}
