import React, { useState, useEffect, useRef } from 'react';
import { api } from '../../api/client';
import { 
  Box, Cpu, HardDrive, RefreshCw, ArrowDownLeft, ArrowUpRight,
  RotateCw, AlertTriangle, Search, Server,
  Terminal, Copy, Check, X
} from 'lucide-react';
import { MetricCard, EmptyState, LoadingState } from '../../components/ui/Primitives';

interface DockerContainer {
  id: string;
  name: string;
  image: string;
  status: string;
  server_id: string;
  server_name: string;
  cpu_usage_pct: float64;
  memory_usage_bytes: number;
  memory_limit_bytes: number;
  net_rx_bytes: number;
  net_tx_bytes: number;
  restart_count: number;
  oom_killed: boolean;
  created_at: string;
}

type float64 = number;

export const ContainersPage: React.FC = () => {
  const [containers, setContainers] = useState<DockerContainer[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [lastUpdated, setLastUpdated] = useState<Date | null>(null);
  const [search, setSearch] = useState('');
  const [statusFilter, setStatusFilter] = useState('ALL');
  const [showGuideModal, setShowGuideModal] = useState(false);
  const [copiedDockerCmd, setCopiedDockerCmd] = useState(false);
  const [copyError, setCopyError] = useState(false);
  const guideButtonRef = useRef<HTMLButtonElement>(null);
  const guideDialogRef = useRef<HTMLDivElement>(null);

  const fetchContainers = async () => {
    setLoadError(null);
    setRefreshing(true);
    try {
      const res = await api.get('/containers');
      setContainers(Array.isArray(res.data) ? res.data : []);
      setLastUpdated(new Date());
    } catch {
      setLoadError('SentriX could not load container data. Check the server connection and retry.');
    } finally {
      setLoading(false);
      setRefreshing(false);
    }
  };

  useEffect(() => {
    fetchContainers();
  }, []);

  useEffect(() => {
    if (!showGuideModal) return;
    const previousFocus = document.activeElement as HTMLElement | null;
    const originalOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    guideDialogRef.current?.querySelector<HTMLElement>('button')?.focus();

    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setShowGuideModal(false);
        return;
      }
      if (event.key !== 'Tab' || !guideDialogRef.current) return;

      const focusable = Array.from(guideDialogRef.current.querySelectorAll<HTMLElement>(
        'button:not([disabled]), a[href], input:not([disabled]), [tabindex]:not([tabindex="-1"])'
      ));
      if (focusable.length === 0) return;
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      if (event.shiftKey && document.activeElement === first) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
      }
    };

    window.addEventListener('keydown', handleKeyDown);
    return () => {
      window.removeEventListener('keydown', handleKeyDown);
      document.body.style.overflow = originalOverflow;
      previousFocus?.focus();
    };
  }, [showGuideModal]);

  const copyInstallCommand = async () => {
    try {
      await navigator.clipboard.writeText(`curl -sSL ${window.location.origin}/install.sh | sudo bash -s -- --token YOUR_TOKEN --enable-docker`);
      setCopyError(false);
      setCopiedDockerCmd(true);
      window.setTimeout(() => setCopiedDockerCmd(false), 2000);
    } catch {
      setCopyError(true);
    }
  };

  const formatBytes = (bytes: number) => {
    if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    const unitIndex = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
    const value = bytes / (1024 ** unitIndex);
    return `${value >= 100 || unitIndex === 0 ? Math.round(value) : value.toFixed(1)} ${units[unitIndex]}`;
  };

  const filtered = containers.filter(c => {
    const matchesSearch = c.name.toLowerCase().includes(search.toLowerCase()) ||
                          c.image.toLowerCase().includes(search.toLowerCase()) ||
                          c.server_name.toLowerCase().includes(search.toLowerCase());
    const matchesStatus = statusFilter === 'ALL' || c.status === statusFilter;
    return matchesSearch && matchesStatus;
  }).sort((a, b) => {
    const priority = (container: DockerContainer) =>
      (container.oom_killed ? 3 : 0) +
      (container.status === 'RUNNING' ? 0 : 2) +
      (container.restart_count > 0 ? 1 : 0);
    return priority(b) - priority(a) || b.cpu_usage_pct - a.cpu_usage_pct;
  });

  const totalCPU = containers.reduce((acc, c) => acc + c.cpu_usage_pct, 0);
  const totalMem = containers.reduce((acc, c) => acc + c.memory_usage_bytes, 0);
  const runningCount = containers.filter(c => c.status === 'RUNNING').length;
  const restartEvents = containers.reduce((total, container) => total + container.restart_count, 0);
  const oomKilledCount = containers.filter(container => container.oom_killed).length;
  const statusOptions = ['ALL', ...Array.from(new Set(containers.map(container => container.status).filter(Boolean))).sort()];

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex flex-col xl:flex-row xl:items-center justify-between gap-4">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h1 className="text-2xl font-bold tracking-tight text-white">Container Observability</h1>
            <span className="px-2 py-0.5 text-xs font-mono rounded bg-cyan-500/20 text-cyan-400 border border-cyan-500/30">
              Docker Engine & OCI
            </span>
          </div>
          <p className="text-sm text-gray-400 mt-1 max-w-4xl leading-6">
            Inspect container resource usage, lifecycle state, and restart history across infrastructure hosts.
          </p>
        </div>
        <div className="flex w-full xl:w-auto flex-wrap items-center gap-3">
          <button
            ref={guideButtonRef}
            onClick={() => setShowGuideModal(true)}
            className="inline-flex min-h-10 items-center justify-center gap-2 whitespace-nowrap px-3.5 py-2 bg-primary hover:bg-primary-hover text-white text-xs font-semibold rounded-xl shadow-glow-primary transition-all"
          >
            <Terminal className="w-4 h-4" />
            <span>Docker Ingestion Guide</span>
          </button>
          <button
            onClick={() => void fetchContainers()}
            disabled={refreshing}
            aria-busy={refreshing}
            className="inline-flex min-h-10 items-center justify-center gap-2 whitespace-nowrap px-3 py-2 bg-[#1b1e24] hover:bg-[#252932] border border-[#2e3440] text-gray-300 text-sm font-medium rounded-lg transition-colors"
          >
            <RefreshCw className={`w-4 h-4 ${refreshing ? 'animate-spin' : ''}`} />
            {refreshing ? 'Refreshing' : 'Refresh'}
          </button>
        </div>
      </div>

      {/* KPI Cards */}
      <div className="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-4 items-stretch">
        <MetricCard
          title="Active Containers"
          value={runningCount}
          subtitle={`Out of ${containers.length} provisioned`}
          icon={<Box className="w-5 h-5 text-cyan-400" />}
        />
        <MetricCard
          title="Summed Container CPU"
          value={`${totalCPU.toFixed(1)}%`}
          subtitle="Sum of reported container percentages"
          icon={<Cpu className="w-5 h-5 text-white" />}
        />
        <MetricCard
          title="Allocated Container RAM"
          value={formatBytes(totalMem)}
          subtitle="Total Working Set RSS"
          icon={<HardDrive className="w-5 h-5 text-emerald-400" />}
        />
        <MetricCard
          title="Restart Events"
          value={restartEvents}
          subtitle={`${oomKilledCount} containers OOM-killed`}
          icon={<AlertTriangle className="w-5 h-5 text-amber-400" />}
        />
      </div>

      {lastUpdated && (
        <p className="-mt-3 text-right text-[11px] font-mono text-muted" aria-live="polite">
          {refreshing ? 'Refreshing container data…' : `Updated ${lastUpdated.toLocaleTimeString()}`}
        </p>
      )}

      {loadError && lastUpdated && (
        <div role="alert" className="flex flex-col gap-2 border border-warning/40 bg-warning/10 px-4 py-3 text-sm text-warning sm:flex-row sm:items-center sm:justify-between">
          <span>{loadError} Showing the last successful snapshot.</span>
          <button type="button" onClick={() => void fetchContainers()} className="min-h-10 shrink-0 border border-warning/50 px-3 text-xs font-semibold text-warning hover:bg-warning/10">
            Retry refresh
          </button>
        </div>
      )}

      {/* Search & Filter Bar */}
      <div className="flex flex-col sm:flex-row gap-3 items-stretch sm:items-center justify-between bg-[#13161b] p-3 rounded-xl border border-[#232730]">
        <div className="relative w-full sm:flex-1 sm:max-w-md">
          <Search className="w-4 h-4 text-gray-500 absolute left-3 top-1/2 -translate-y-1/2" />
          <input
            type="search"
            aria-label="Search containers by name, image, or host"
            placeholder="Search by container name, image, or host..."
            value={search}
            onChange={e => setSearch(e.target.value)}
            className="min-h-11 w-full bg-[#181c23] border border-[#2e3440] pl-9 pr-3 py-1.5 text-xs text-white focus-visible:outline focus-visible:outline-2 focus-visible:outline-cyan-500 transition-colors"
          />
        </div>
        <div role="group" aria-label="Filter containers by status" className="flex flex-wrap items-center gap-2 sm:justify-end">
          {statusOptions.map(st => (
            <button
              key={st}
              onClick={() => setStatusFilter(st)}
              aria-pressed={statusFilter === st}
              className={`min-h-10 px-3 py-1 rounded-md text-xs font-medium transition-colors ${
                statusFilter === st
                  ? 'bg-cyan-500 text-black'
                  : 'bg-[#181c23] text-gray-400 hover:text-white border border-[#2e3440]'
              }`}
            >
              {st}
            </button>
          ))}
        </div>
      </div>

      {/* Container Cards Grid */}
      {loading ? (
        <LoadingState message="Loading container inventory and resource data…" />
      ) : loadError && !lastUpdated ? (
        <EmptyState
          title="Container data unavailable"
          description={loadError}
          actionLabel="Try again"
          onAction={() => void fetchContainers()}
        />
      ) : filtered.length === 0 ? (
        <EmptyState
          title={containers.length === 0 ? 'No container data received' : 'No containers match'}
          description={containers.length === 0
            ? 'No container telemetry has reached this SentriX server yet. Connect an agent or open the ingestion guide to get started.'
            : 'Try another status or search term, or clear the filters to see the full inventory.'}
          actionLabel={containers.length === 0 ? 'Open ingestion guide' : 'Clear filters'}
          onAction={() => {
            if (containers.length === 0) setShowGuideModal(true);
            else { setSearch(''); setStatusFilter('ALL'); }
          }}
        />
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
          {filtered.map(c => {
            const memPct = Math.round((c.memory_usage_bytes / c.memory_limit_bytes) * 100) || 0;
            return (
              <div key={c.id} className="flex h-full flex-col bg-[#13161b] border border-[#232730] hover:border-[#2e3440] p-5 space-y-4 transition-colors">
                <div className="flex items-start justify-between gap-2">
                  <div className="space-y-1">
                    <div className="flex items-center gap-2">
                      <Box className="w-4 h-4 text-cyan-400" />
                      <h3 className="font-semibold text-white text-sm truncate max-w-[200px]" title={c.name}>
                        {c.name}
                      </h3>
                    </div>
                    <div className="font-mono text-[11px] text-gray-400 truncate max-w-[240px]" title={c.image}>
                      {c.image}
                    </div>
                  </div>
                  <span className={`px-2 py-0.5 text-[10px] font-bold tracking-wider uppercase ${
                    c.status === 'RUNNING'
                      ? 'bg-emerald-500/10 text-emerald-400 border border-emerald-500/20'
                      : c.status === 'EXITED'
                        ? 'bg-rose-500/10 text-rose-400 border border-rose-500/20'
                        : 'bg-white/5 text-gray-300 border border-white/15'
                  }`}>
                    {c.status}
                  </span>
                </div>

                {/* Host */}
                <div className="flex items-center gap-1.5 text-xs text-gray-400 bg-[#171a21] p-2 rounded-lg border border-[#232730]">
                  <Server className="w-3.5 h-3.5 text-gray-500" />
                  <span className="font-mono text-gray-300">{c.server_name}</span>
                </div>

                {/* Utilization Bars */}
                <div className="space-y-2.5">
                  <div>
                    <div className="flex justify-between text-xs mb-1">
                      <span className="text-gray-400 flex items-center gap-1">
                        <Cpu className="w-3 h-3 text-white" /> CPU
                      </span>
                      <span className="font-mono text-white font-medium">{c.cpu_usage_pct.toFixed(1)}%</span>
                    </div>
                    <div className="w-full bg-[#1e222a] rounded-full h-1.5 overflow-hidden">
                      <div
                        className={`h-full rounded-full transition-all duration-500 ${
                          c.cpu_usage_pct > 80 ? 'bg-rose-500' : c.cpu_usage_pct > 50 ? 'bg-amber-500' : 'bg-white'
                        }`}
                        style={{ width: `${Math.min(100, c.cpu_usage_pct)}%` }}
                      />
                    </div>
                  </div>

                  <div>
                    <div className="flex justify-between text-xs mb-1">
                      <span className="text-gray-400 flex items-center gap-1">
                        <HardDrive className="w-3 h-3 text-emerald-400" /> Memory
                      </span>
                      <span className="font-mono text-white font-medium">
                        {formatBytes(c.memory_usage_bytes)} / {formatBytes(c.memory_limit_bytes)} ({memPct}%)
                      </span>
                    </div>
                    <div className="w-full bg-[#1e222a] rounded-full h-1.5 overflow-hidden">
                      <div
                        className={`h-full rounded-full transition-all duration-500 ${
                          memPct > 85 ? 'bg-rose-500' : memPct > 65 ? 'bg-amber-500' : 'bg-emerald-500'
                        }`}
                        style={{ width: `${Math.min(100, memPct)}%` }}
                      />
                    </div>
                  </div>
                </div>

                {/* Network & Restarts */}
                <div className="grid grid-cols-2 gap-2 pt-2 border-t border-[#1e222a] text-xs">
                  <div className="flex items-center gap-1 text-gray-400" aria-label={`Received ${formatBytes(c.net_rx_bytes)} total`}>
                    <ArrowDownLeft className="w-3 h-3 text-cyan-400" />
                    <span className="font-mono text-gray-300">RX total {formatBytes(c.net_rx_bytes)}</span>
                  </div>
                  <div className="flex items-center gap-1 text-gray-400" aria-label={`Sent ${formatBytes(c.net_tx_bytes)} total`}>
                    <ArrowUpRight className="w-3 h-3 text-blue-400" />
                    <span className="font-mono text-gray-300">TX total {formatBytes(c.net_tx_bytes)}</span>
                  </div>
                </div>

                <div className="flex items-center justify-between text-[11px] text-gray-500 pt-1">
                  <div className="flex items-center gap-1.5">
                    <RotateCw className="w-3 h-3 text-gray-400" />
                    <span>Restarts: {c.restart_count}</span>
                  </div>
                  {c.oom_killed && (
                    <span className="text-rose-400 font-bold bg-rose-500/10 px-1.5 py-0.5 rounded border border-rose-500/20">
                      OOM KILLED
                    </span>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}

      {/* Docker / Container Ingestion Modal */}
      {showGuideModal && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4 animate-in fade-in duration-150"
          onMouseDown={(event) => {
            if (event.target === event.currentTarget) setShowGuideModal(false);
          }}
        >
          <div ref={guideDialogRef} role="dialog" aria-modal="true" aria-labelledby="docker-guide-title" className="glass-card p-4 sm:p-6 border border-cyan-500/40 max-w-xl w-full max-h-[90vh] overflow-y-auto space-y-5">
            <div className="flex items-center justify-between">
              <h2 id="docker-guide-title" className="min-w-0 text-base sm:text-lg font-bold text-white flex items-center gap-2">
                <Terminal className="w-5 h-5 text-cyan-400" />
                <span>Docker Container Telemetry Ingestion</span>
              </h2>
              <button
                type="button"
                aria-label="Close ingestion guide"
                onClick={() => setShowGuideModal(false)}
                className="inline-flex h-11 w-11 shrink-0 items-center justify-center text-gray-400 hover:text-white focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary"
              >
                <X size={18} />
              </button>
            </div>

            <p className="text-xs text-muted leading-relaxed">
              SentriX ingests container statistics directly from Docker engine socket (<code className="text-cyan-300">/var/run/docker.sock</code>) via the SentriX Agent or via standalone cAdvisor.
            </p>

            {window.location.protocol !== 'https:' && (
              <p className="border border-warning/40 bg-warning/10 px-3 py-2 text-xs leading-relaxed text-warning" role="note">
                This server is using HTTP. Keep installation traffic on a trusted private network, or enable HTTPS before exposing the server publicly.
              </p>
            )}

            <div className="space-y-3">
              <div>
                <p className="text-xs font-mono text-gray-400">Agent install (from this SentriX server)</p>
                <div className="flex items-center justify-between p-3 rounded-xl bg-[#0e1116] border border-[#232730] font-mono text-xs text-gray-200 mt-1">
                  <code className="min-w-0 flex-1 mr-2 break-all">{`curl -sSL ${window.location.origin}/install.sh | sudo bash -s -- --token YOUR_TOKEN --enable-docker`}</code>
                  <button
                    type="button"
                    onClick={() => void copyInstallCommand()}
                    aria-label={copiedDockerCmd ? 'Install command copied' : 'Copy install command'}
                    className="flex min-h-10 shrink-0 items-center gap-1 px-3 bg-cyan-600 hover:bg-cyan-500 text-black text-xs font-semibold"
                  >
                    {copiedDockerCmd ? <Check size={13} /> : <Copy size={13} />}
                    <span>{copiedDockerCmd ? 'Copied' : 'Copy'}</span>
                  </button>
                </div>
                {copyError && <p role="alert" className="mt-1 text-xs text-warning">Clipboard access was blocked. Select and copy the command above.</p>}
              </div>

              <div>
                <p className="text-xs font-mono text-gray-400">Direct container ingestion API</p>
                <pre className="p-3 rounded-xl bg-[#0e1116] border border-[#232730] font-mono text-[11px] text-gray-300 overflow-x-auto mt-1">
{`curl -X POST ${window.location.origin}/api/v1/containers/ingest \\
  -H "Content-Type: application/json" \\
  -d '[{"name":"my-app","image":"node:20","cpu_usage_pct":12.5,"memory_usage_bytes":134217728,"status":"RUNNING"}]'`}
                </pre>
              </div>
            </div>

            <div className="flex justify-end pt-2">
              <button
                type="button"
                onClick={() => setShowGuideModal(false)}
                className="min-h-11 px-4 py-2 bg-surface hover:bg-[#20242c] text-white text-xs font-semibold border border-border"
              >
                Done
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
