import { useState, useMemo } from 'react';
import {
  Network as NetIcon,
  Radio,
  ArrowDownUp,
  Activity,
  Globe,
  RefreshCw,
  Zap,
  Layers,
  GitMerge,
  Flame,
  TrendingUp,
} from 'lucide-react';
import {
  AreaChart,
  Area,
  XAxis,
  YAxis,
  CartesianGrid,
  Tooltip,
  ResponsiveContainer,
} from 'recharts';
import { MetricCard } from '../../components/ui/Primitives';
import { useQuery } from '@tanstack/react-query';
import { fetchJSON } from '../../lib/api';

interface TopologyNode {
  id: string;
  label: string;
  type: string;
  ip: string;
  status: string;
  tier: number;
  rps: number;
  avg_latency_ms: number;
  in_mbps: number;
  out_mbps: number;
}

interface TopologyEdge {
  source: string;
  target: string;
  protocol: string;
  port: number;
  bandwidth_mbps: number;
  rps: number;
  p50_latency_ms: number;
  p95_latency_ms: number;
  error_rate_pct: number;
  auto_discovered: boolean;
}

interface LatencyHeatmapCell {
  source: string;
  target: string;
  p50_ms: number;
  p95_ms: number;
  p99_ms: number;
  error_rate_pct: number;
  bandwidth_mbps: number;
}

interface BandwidthTrendPoint {
  timestamp: string;
  rx_mbps: number;
  tx_mbps: number;
  mesh_mbps: number;
}

interface NetworkDiagnostics {
  interfaces: {
    name: string;
    ip: string;
    rx_mbps: number;
    tx_mbps: number;
    rx_packets_sec: number;
    tx_packets_sec: number;
    rx_drop_percent: number;
    tx_drop_percent: number;
    status: string;
  }[];
  tcp_metrics: {
    total_connections: number;
    retransmits_per_sec: number;
    retransmit_rate_percent: number;
    active_opens_sec: number;
    passive_opens_sec: number;
    reset_count: number;
  };
  dns_metrics: {
    mean_latency_ms: number;
    p99_latency_ms: number;
    queries_per_sec: number;
    failure_rate_percent: number;
    nameserver_target: string;
  };
  socket_states: Record<string, number>;
  top_flows: {
    src_ip: string;
    dst_ip: string;
    port: number;
    protocol: string;
    bandwidth_mbps: number;
    service: string;
    latency_ms?: number;
  }[];
  topology?: {
    nodes: TopologyNode[];
    edges: TopologyEdge[];
    auto_discovered_edges: number;
  };
  latency_services?: string[];
  latency_heatmap?: LatencyHeatmapCell[];
  bandwidth_trends?: BandwidthTrendPoint[];
}

export function NetworkPage() {
  const [tab, setTab] = useState<'topology' | 'heatmap' | 'sockets'>('topology');
  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null);
  const query = useQuery({
    queryKey: ['network-diagnostics'],
    queryFn: ({ signal }) => fetchJSON<NetworkDiagnostics>('/network/diagnostics', signal),
    refetchInterval: 5000,
  });
  const data = query.data;
  const loading = query.isFetching;
  const loadData = () => query.refetch({ cancelRefetch: false });

  // Compute SVG coordinates for auto-discovered topology nodes grouped by Tier (0=Ingress, 1=Service, 2=Data/Ext)
  const positionedNodes = useMemo(() => {
    const nodes = data?.topology?.nodes || [];
    const byTier: Record<number, TopologyNode[]> = { 0: [], 1: [], 2: [] };
    nodes.forEach((n) => {
      const t = n.tier >= 0 && n.tier <= 2 ? n.tier : 1;
      byTier[t].push(n);
    });

    const positions: Record<string, { x: number; y: number; node: TopologyNode }> = {};
    const tierX: Record<number, number> = { 0: 120, 1: 450, 2: 780 };
    const svgHeight = 420;

    [0, 1, 2].forEach((tier) => {
      const list = byTier[tier];
      const stepY = svgHeight / (list.length + 1);
      list.forEach((node, idx) => {
        positions[node.id] = {
          x: tierX[tier],
          y: stepY * (idx + 1),
          node,
        };
      });
    });

    return positions;
  }, [data?.topology?.nodes]);

  const selectedNode = useMemo(() => {
    if (!selectedNodeId || !data?.topology?.nodes) return null;
    return data.topology.nodes.find((n) => n.id === selectedNodeId) || null;
  }, [selectedNodeId, data?.topology?.nodes]);

  const heatmapLookup = useMemo(() => {
    const map: Record<string, LatencyHeatmapCell> = {};
    (data?.latency_heatmap || []).forEach((c) => {
      map[`${c.source}::${c.target}`] = c;
    });
    return map;
  }, [data?.latency_heatmap]);


  return (
    <div className="space-y-6">
      {query.isError && (
        <p role="alert" className="border border-critical/30 p-3 text-sm text-critical">
          Could not load diagnostics. Use Refresh to try again.
        </p>
      )}
      {/* Header */}
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-4">
        <div>
          <div className="flex items-center gap-2.5">
            <h1 className="text-2xl font-bold tracking-tight text-white flex items-center gap-2.5">
              <NetIcon className="text-primary-light" size={26} />
              Network Topology Mapper & Diagnostics
            </h1>
            <span className="px-2.5 py-0.5 rounded-full text-xs font-mono bg-primary/20 text-primary-light border border-primary/30">
              {data?.topology?.auto_discovered_edges || 0} Auto-Discovered Flows
            </span>
          </div>
          <p className="text-xs text-muted mt-1">
            Service relationships and latency from traces, plus flows reported by collectors.
          </p>
        </div>

        <div className="flex items-center gap-2">
          <button
            onClick={loadData}
            className="p-2 rounded-xl bg-surface border border-border hover:border-primary/50 text-muted hover:text-white transition-colors"
            title="Refresh network topology"
          >
            <RefreshCw size={14} className={loading ? 'animate-spin' : ''} />
          </button>
        </div>
      </div>

      {/* Tabs */}
      <div className="flex flex-wrap items-center gap-2 border-b border-border pb-2">
        <button
          onClick={() => setTab('topology')}
          className={`px-3 py-1.5 rounded-xl text-xs font-semibold transition-colors flex items-center gap-1.5 ${
            tab === 'topology'
              ? 'bg-primary text-white shadow-glow-primary'
              : 'text-muted hover:text-white bg-surface/50 border border-border'
          }`}
        >
          <GitMerge size={13} />
          <span>Traffic Flow Topology ({data?.topology?.nodes?.length || 0})</span>
        </button>
        <button
          onClick={() => setTab('heatmap')}
          className={`px-3 py-1.5 rounded-xl text-xs font-semibold transition-colors flex items-center gap-1.5 ${
            tab === 'heatmap'
              ? 'bg-primary text-white shadow-glow-primary'
              : 'text-muted hover:text-white bg-surface/50 border border-border'
          }`}
        >
          <Flame size={13} />
          <span>Service Latency Heatmap</span>
        </button>
        <button
          onClick={() => setTab('sockets')}
          className={`px-3 py-1.5 rounded-xl text-xs font-semibold transition-colors flex items-center gap-1.5 ${
            tab === 'sockets'
              ? 'bg-primary text-white shadow-glow-primary'
              : 'text-muted hover:text-white bg-surface/50 border border-border'
          }`}
        >
          <Activity size={13} />
          <span>Ingested Traffic Flows</span>
        </button>
      </div>

      {/* TAB 1: Interactive SVG Network Topology Mapper */}
      {tab === 'topology' && (
        <div className="grid grid-cols-1 lg:grid-cols-3 gap-6">
          <div className="lg:col-span-2 glass-panel p-5 rounded-2xl border border-border space-y-4">
            <div className="flex items-center justify-between">
              <div>
                <h2 className="text-sm font-semibold text-white">Live Traffic Flow Visualization</h2>
                <p className="text-xs text-muted">
                  Derived from OpenTelemetry spans in the last minute. Click a node to inspect traffic.
                </p>
              </div>
              <div className="flex items-center gap-3 text-[11px] font-mono text-muted">
                <span className="flex items-center gap-1">
                  <span className="w-2 h-2 rounded-full bg-emerald-400" /> Healthy
                </span>
                <span className="flex items-center gap-1">
                  <span className="w-2 h-2 rounded-full bg-amber-400" /> Degraded
                </span>
                <span className="flex items-center gap-1">
                  <span className="w-2 h-2 rounded-full bg-rose-400" /> Critical
                </span>
              </div>
            </div>

            <div className="w-full overflow-x-auto bg-[#0c0f15] rounded-xl border border-border/70 p-2">
              <svg viewBox="0 0 900 420" className="w-full min-w-[680px] h-[420px]">
                <defs>
                  <marker id="flow-arrow" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                    <path d="M 0 1 L 10 5 L 0 9 z" fill="#ffffff" />
                  </marker>
                  <marker id="flow-arrow-warn" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                    <path d="M 0 1 L 10 5 L 0 9 z" fill="#f59e0b" />
                  </marker>
                </defs>

                {/* Tier Column Headers */}
                <text x="120" y="22" textAnchor="middle" fill="#64748b" fontSize="11" fontFamily="monospace">INGRESS / EDGE</text>
                <text x="450" y="22" textAnchor="middle" fill="#64748b" fontSize="11" fontFamily="monospace">COMPUTE SERVICES</text>
                <text x="780" y="22" textAnchor="middle" fill="#64748b" fontSize="11" fontFamily="monospace">DATA & EXTERNAL</text>

                {/* Edges */}
                {(data?.topology?.edges || []).map((edge, idx) => {
                  const src = positionedNodes[edge.source];
                  const dst = positionedNodes[edge.target];
                  if (!src || !dst) return null;

                  const isHighlighted = !selectedNodeId || edge.source === selectedNodeId || edge.target === selectedNodeId;
                  const isWarn = edge.p95_latency_ms > 80 || edge.error_rate_pct > 0.5;
                  const strokeColor = isWarn ? '#f59e0b' : '#ffffff';
                  const midX = (src.x + dst.x) / 2;
                  const midY = (src.y + dst.y) / 2 - 10;
                  const pathD = `M ${src.x + 62} ${src.y} C ${midX} ${src.y}, ${midX} ${dst.y}, ${dst.x - 62} ${dst.y}`;

                  return (
                    <g key={`${edge.source}-${edge.target}-${idx}`} opacity={isHighlighted ? 0.95 : 0.18}>
                      <path
                        d={pathD}
                        fill="none"
                        stroke={strokeColor}
                        strokeWidth={Math.min(4, Math.max(1.5, edge.bandwidth_mbps / 5))}
                        strokeDasharray="6 4"
                        markerEnd={isWarn ? 'url(#flow-arrow-warn)' : 'url(#flow-arrow)'}
                      >
                        <animate attributeName="stroke-dashoffset" from="20" to="0" dur="1.4s" repeatCount="indefinite" />
                      </path>
                      <rect x={midX - 38} y={midY - 9} width="76" height="16" rx="4" fill="#131722" stroke="#252c3d" />
                      <text x={midX} y={midY + 2} textAnchor="middle" fill="#cbd5e1" fontSize="9" fontFamily="monospace">
                        {edge.bandwidth_mbps.toFixed(1)}M • {edge.p95_latency_ms.toFixed(0)}ms
                      </text>
                    </g>
                  );
                })}

                {/* Nodes */}
                {Object.values(positionedNodes).map(({ x, y, node }) => {
                  const isSelected = selectedNodeId === node.id;
                  const ringColor =
                    node.status === 'CRITICAL' ? '#f43f5e' : node.status === 'DEGRADED' ? '#f59e0b' : '#10b981';

                  return (
                    <g
                      key={node.id}
                      transform={`translate(${x - 62}, ${y - 24})`}
                      onClick={() => setSelectedNodeId(isSelected ? null : node.id)}
                      className="cursor-pointer"
                    >
                      <rect
                        width="124"
                        height="48"
                        rx="10"
                        fill={isSelected ? '#1e2436' : '#151923'}
                        stroke={isSelected ? '#818cf8' : ringColor}
                        strokeWidth={isSelected ? 2.5 : 1.5}
                      />
                      <circle cx="12" cy="15" r="4" fill={ringColor} />
                      <text x="22" y="18" fill="#ffffff" fontSize="11" fontWeight="bold" fontFamily="monospace">
                        {node.label.length > 14 ? node.label.slice(0, 14) + '…' : node.label}
                      </text>
                      <text x="12" y="34" fill="#94a3b8" fontSize="9" fontFamily="monospace">
                        {node.type} • {node.rps.toFixed(0)} rps
                      </text>
                    </g>
                  );
                })}
              </svg>
            </div>
          </div>

          {/* Node Inspector Sidebar */}
          <div className="glass-panel p-5 rounded-2xl border border-border space-y-4">
            <h2 className="text-sm font-semibold text-white">
              {selectedNode ? `Node Inspector: ${selectedNode.label}` : 'Auto-Discovered Peer Summary'}
            </h2>

            {selectedNode ? (
              <div className="space-y-4 text-xs font-mono">
                <div className="p-3 rounded-xl bg-surface/60 border border-border space-y-2">
                  <div className="flex justify-between">
                    <span className="text-muted">Type / IP</span>
                    <span className="text-white">{selectedNode.type} ({selectedNode.ip})</span>
                  </div>
                  <div className="flex justify-between">
                    <span className="text-muted">Status</span>
                    <span className={selectedNode.status === 'HEALTHY' ? 'text-healthy' : 'text-warning'}>
                      {selectedNode.status}
                    </span>
                  </div>
                  <div className="flex justify-between">
                    <span className="text-muted">Median Span Latency</span>
                    <span className="text-white">{selectedNode.avg_latency_ms} ms</span>
                  </div>
                </div>

                <div className="space-y-2">
                  <div className="text-[11px] text-muted uppercase">Connected Flows</div>
                  {(data?.topology?.edges || [])
                    .filter((e) => e.source === selectedNode.id || e.target === selectedNode.id)
                    .map((e, i) => (
                      <div key={i} className="p-2.5 rounded-lg bg-[#10131a] border border-border flex justify-between">
                        <span className="text-gray-300">
                          {e.source} → {e.target}
                        </span>
                        <span className="text-cyan">{e.p95_latency_ms.toFixed(1)}ms</span>
                      </div>
                    ))}
                </div>
              </div>
            ) : (
              <div className="space-y-2 text-xs font-mono">
                <p className="text-muted font-sans text-xs">
                  Click any node in the topology canvas to filter its incoming and outgoing network edges.
                </p>
                {(data?.topology?.edges || []).slice(0, 6).map((e, i) => (
                  <div key={i} className="p-2.5 rounded-lg bg-surface/50 border border-border flex items-center justify-between">
                    <span className="text-white truncate max-w-[160px]">
                      {e.source} → {e.target}
                    </span>
                    <span className="text-cyan">{e.p95_latency_ms.toFixed(1)} ms P95</span>
                  </div>
                ))}
              </div>
            )}
          </div>
        </div>
      )}

      {/* TAB 2: Service-to-Service Latency Heatmap */}
      {tab === 'heatmap' && (
        <div className="glass-panel p-5 rounded-2xl border border-border space-y-4">
          <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2">
            <div>
              <h2 className="text-sm font-semibold text-white">Inter-Service P95 Latency Heatmap</h2>
              <p className="text-xs text-muted">
                Pairwise service-to-service network latency matrix (Source Row → Target Column)
              </p>
            </div>
            <div className="flex items-center gap-3 text-[11px] font-mono">
              <span className="px-2 py-0.5 rounded bg-emerald-500/20 text-emerald-400">&lt; 10ms</span>
              <span className="px-2 py-0.5 rounded bg-cyan-500/20 text-cyan-400">10–50ms</span>
              <span className="px-2 py-0.5 rounded bg-amber-500/20 text-amber-400">50–150ms</span>
              <span className="px-2 py-0.5 rounded bg-rose-500/20 text-rose-400">&gt; 150ms</span>
            </div>
          </div>

          <div className="overflow-x-auto">
            <table className="w-full text-center text-xs font-mono border-collapse">
              <thead>
                <tr>
                  <th className="p-2 text-left text-muted border-b border-border">Source \ Target</th>
                  {(data?.latency_services || []).map((svc) => (
                    <th key={svc} className="p-2 text-gray-300 border-b border-border whitespace-nowrap">
                      {svc}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {(data?.latency_services || []).map((src) => (
                  <tr key={src} className="border-b border-border/50">
                    <td className="p-2 text-left font-bold text-white whitespace-nowrap">{src}</td>
                    {(data?.latency_services || []).map((dst) => {
                      if (src === dst) {
                        return (
                          <td key={dst} className="p-2 bg-[#0d1016] text-gray-600">
                            self
                          </td>
                        );
                      }
                      const cell = heatmapLookup[`${src}::${dst}`];
                      if (!cell) {
                        return (
                          <td key={dst} className="p-2 text-gray-600">
                            —
                          </td>
                        );
                      }
                      const colorClass =
                        cell.p95_ms >= 150
                          ? 'bg-rose-500/25 text-rose-300 border border-rose-500/30'
                          : cell.p95_ms >= 50
                          ? 'bg-amber-500/25 text-amber-300 border border-amber-500/30'
                          : cell.p95_ms >= 10
                          ? 'bg-cyan-500/20 text-cyan-300 border border-cyan-500/30'
                          : 'bg-emerald-500/20 text-emerald-300 border border-emerald-500/30';

                      return (
                        <td
                          key={dst}
                          className={`p-2 rounded ${colorClass}`}
                          title={`P50: ${cell.p50_ms.toFixed(1)}ms | P95: ${cell.p95_ms.toFixed(1)}ms | Err: ${cell.error_rate_pct}%`}
                        >
                          <div className="font-bold">{cell.p95_ms.toFixed(1)}ms</div>
                          <div className="text-[9px] opacity-80">{cell.bandwidth_mbps.toFixed(1)} MB/s</div>
                        </td>
                      );
                    })}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {/* TAB 4: TCP Sockets & Top Active Flows */}
      {tab === 'sockets' && (
        <div>
          <div className="glass-panel p-5 rounded-2xl border border-border space-y-4">
            <h2 className="text-sm font-semibold text-white">Ingested Network Flows</h2>
            {data && !data.top_flows?.length && <p className="text-sm text-muted">No flows received from collectors.</p>}
            <div className="overflow-x-auto">
              <table className="w-full text-left text-xs">
                <thead className="text-[11px] font-mono text-muted uppercase border-b border-border bg-surface/50">
                  <tr>
                    <th className="py-2 px-2.5">Flow</th>
                    <th className="py-2 px-2.5">Protocol</th>
                    <th className="py-2 px-2.5">Bandwidth</th>
                    <th className="py-2 px-2.5">Service</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border font-mono">
                  {data?.top_flows?.map((flow, idx) => (
                    <tr key={idx} className="hover:bg-surface/40 transition-colors">
                      <td className="py-2.5 px-2.5 text-white">
                        {flow.src_ip} → {flow.dst_ip}:{flow.port}
                      </td>
                      <td className="py-2.5 px-2.5 text-cyan">{flow.protocol}</td>
                      <td className="py-2.5 px-2.5 text-warning font-bold">{flow.bandwidth_mbps} MB/s</td>
                      <td className="py-2.5 px-2.5 text-muted font-sans">{flow.service}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
