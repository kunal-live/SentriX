import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { HardDrive, TrendingUp, TrendingDown, Minus } from 'lucide-react';
import { fetchJSON } from '../../lib/api';

interface DiskForecast {
  server_id: string;
  server_name: string;
  mount_point: string;
  current_pct: number;
  growth_pct_per_day: number;
  days_until_full: number | null;
  full_at: string | null;
  status: 'CRITICAL' | 'WARNING' | 'OK' | 'STABLE' | 'LEARNING';
  history_hours: number;
  points: number;
}

const statusStyle: Record<DiskForecast['status'], string> = {
  CRITICAL: 'border-critical/50 text-critical bg-critical/10',
  WARNING: 'border-warning/50 text-warning bg-warning/10',
  OK: 'border-healthy/50 text-healthy bg-healthy/10',
  STABLE: 'border-border text-muted',
  LEARNING: 'border-border text-muted',
};

function describe(f: DiskForecast): string {
  switch (f.status) {
    case 'LEARNING':
      return `Collecting history (${f.history_hours.toFixed(0)}h of the 24h needed)`;
    case 'STABLE':
      return f.growth_pct_per_day < 0 ? 'Usage is going down' : 'Usage is flat, not filling up';
    default: {
      const d = f.days_until_full ?? 0;
      const when = f.full_at ? new Date(f.full_at).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' }) : '';
      if (d < 1) return 'Full within a day';
      return `Full in about ${d >= 60 ? `${Math.round(d / 30)} months` : `${Math.round(d)} days`} (${when})`;
    }
  }
}

export function DiskForecastPage() {
  const { data, isLoading, error } = useQuery<{ forecasts: DiskForecast[]; alert_days: number }>({
    queryKey: ['disk-forecast'],
    queryFn: () => fetchJSON('/forecast/disk'),
    refetchInterval: 5 * 60 * 1000,
  });
  const list = data?.forecasts ?? [];
  const atRisk = list.filter((f) => f.status === 'CRITICAL' || f.status === 'WARNING').length;

  return (
    <div className="max-w-7xl mx-auto space-y-8">
      <div>
        <h1 className="text-2xl sm:text-3xl font-extrabold text-white tracking-tight flex items-center gap-3">
          Disk Full Forecast
          {atRisk > 0 && (
            <span className="text-xs font-mono font-bold px-2.5 py-1 border border-warning/50 text-warning">
              {atRisk} at risk
            </span>
          )}
        </h1>
        <p className="text-sm text-muted mt-1">
          Fits a trend line through the last 7 days of disk usage on each server and predicts when it reaches 100%.
          An incident and a notification are raised when a disk is predicted to fill within {data?.alert_days ?? 7} days.
        </p>
      </div>

      {isLoading && <div className="text-sm text-muted">Calculating forecasts…</div>}
      {error && <div className="text-sm text-critical">Could not load the forecast: {(error as Error).message}</div>}
      {!isLoading && !error && list.length === 0 && (
        <div className="glass-card p-10 border border-border text-center text-sm text-muted">
          No disk usage has been reported in the last 7 days.
        </div>
      )}

      <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
        {list.map((f) => {
          const barCls = f.current_pct >= 90 ? 'bg-critical' : f.current_pct >= 75 ? 'bg-warning' : 'bg-white';
          const TrendIcon = f.growth_pct_per_day > 0.05 ? TrendingUp : f.growth_pct_per_day < -0.05 ? TrendingDown : Minus;
          return (
            <div key={`${f.server_id}:${f.mount_point}`} className="glass-card p-5 border border-border space-y-4">
              <div className="flex items-start justify-between gap-3">
                <div className="min-w-0">
                  <Link to={`/servers/${f.server_id}`} className="text-white font-semibold hover:underline flex items-center gap-2">
                    <HardDrive size={15} className="shrink-0" />
                    <span className="truncate">{f.server_name}</span>
                  </Link>
                  <div className="text-xs font-mono text-muted mt-0.5">mount {f.mount_point}</div>
                </div>
                <span className={`px-2 py-0.5 text-[10px] font-mono font-bold border ${statusStyle[f.status]}`}>{f.status}</span>
              </div>

              <div>
                <div className="flex justify-between text-xs font-mono mb-1">
                  <span className="text-muted">Used now</span>
                  <span className="text-white">{f.current_pct.toFixed(1)}%</span>
                </div>
                <div className="h-2 bg-surface-highlight">
                  <div className={`h-2 ${barCls}`} style={{ width: `${Math.min(100, f.current_pct)}%` }} />
                </div>
              </div>

              <div className="grid grid-cols-2 gap-4 text-xs font-mono">
                <div>
                  <div className="text-muted text-[10px] uppercase">Growth</div>
                  <div className="text-white flex items-center gap-1">
                    <TrendIcon size={12} />
                    {f.status === 'LEARNING' ? '—' : `${f.growth_pct_per_day > 0 ? '+' : ''}${f.growth_pct_per_day.toFixed(2)} pts/day`}
                  </div>
                </div>
                <div>
                  <div className="text-muted text-[10px] uppercase">Prediction</div>
                  <div className={f.status === 'CRITICAL' ? 'text-critical' : f.status === 'WARNING' ? 'text-warning' : 'text-white'}>
                    {describe(f)}
                  </div>
                </div>
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}
