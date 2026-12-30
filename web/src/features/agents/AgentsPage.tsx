import React, { useState } from 'react';
import { api } from '../../api/client';
import { useMutation, useQuery } from '@tanstack/react-query';
import { fetchJSON } from '../../lib/api';
import { EnrollServerModal } from '../overview/EnrollServerModal';
import { 
  Server, Shield, RefreshCw, Activity, Terminal, CheckCircle2, 
  AlertTriangle, XCircle, Clock, Zap, Cpu, HardDrive, Key, Play
} from 'lucide-react';
import { Badge, MetricCard, EmptyState, LoadingState, ConfirmDialog } from '../../components/ui/Primitives';

interface AgentItem {
  id: string;
  name: string;
  status: string;
  created_at: string;
  credential_rotated_at?: string;
  revoked_at?: string;
  server_id?: string;
  server_name?: string;
  last_seen_at?: string;
  connection_state: string;
}

interface DiagnosticCheck {
  name: string;
  category: string;
  status: string;
  latency_ms: number;
  message: string;
}

export const AgentsPage: React.FC = () => {
  const query = useQuery({
    queryKey: ['agents'],
    queryFn: ({ signal }) => fetchJSON<AgentItem[]>('/agents', signal),
  });
  const agents = query.data ?? [];
  const loading = query.isPending;
  const fetchAgents = () => query.refetch({ cancelRefetch: false });
  const [enrollModal, setEnrollModal] = useState(false);
  const [actionSuccess, setActionSuccess] = useState<string | null>(null);
  const [confirmAction, setConfirmAction] = useState<{
    kind: 'rotate-credential' | 'revoke';
    agentId: string;
  } | null>(null);

  const changeCredential = useMutation({
    mutationFn: ({ kind, agentId }: NonNullable<typeof confirmAction>) =>
      api.post<{ credential?: string }>(`/agents/${agentId}/${kind}`),
    onSuccess: ({ data }, action) => {
      setActionSuccess(action.kind === 'revoke'
        ? `Agent ${action.agentId} revoked.`
        : `New credential for ${action.agentId}: ${data.credential}. Install it on the agent to resume telemetry.`);
      setConfirmAction(null);
      void fetchAgents();
    },
  });
  const error = changeCredential.error?.message ?? query.error?.message;
  const handleRotateCredential = (agentId: string) => {
    changeCredential.reset();
    setConfirmAction({ kind: 'rotate-credential', agentId });
  };
  const handleRevokeAgent = (agentId: string) => {
    changeCredential.reset();
    setConfirmAction({ kind: 'revoke', agentId });
  };

  const onlineCount = agents.filter(a => a.connection_state === 'ONLINE').length;
  const degradedCount = agents.filter(a => a.connection_state === 'DEGRADED').length;

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex flex-col md:flex-row md:items-center justify-between gap-4">
        <div>
          <div className="flex items-center gap-2">
            <h1 className="text-2xl font-bold tracking-tight text-white">Agent Fleet Management</h1>
            <span className="px-2 py-0.5 text-xs font-mono rounded bg-blue-500/20 text-blue-400 border border-blue-500/30">
              Agent v2 Platform
            </span>
          </div>
          <p className="text-sm text-gray-400 mt-1">
            Enroll agents, review their heartbeats, and manage credentials.
          </p>
        </div>
        <div className="flex items-center gap-3">
          <button
            onClick={() => setEnrollModal(true)}
            className="flex items-center gap-2 px-4 py-2 bg-blue-600 hover:bg-blue-500 text-white text-sm font-medium rounded-lg shadow-lg shadow-blue-500/20 transition-colors"
          >
            <Key className="w-4 h-4" />
            Enroll New Agent
          </button>
          <button
            onClick={fetchAgents}
            className="flex items-center gap-2 px-3 py-2 bg-[#1b1e24] hover:bg-[#252932] border border-[#2e3440] text-gray-300 text-sm font-medium rounded-lg transition-colors"
          >
            <RefreshCw className="w-4 h-4" />
            Refresh
          </button>
        </div>
      </div>

      {actionSuccess && (
        <div className="p-4 rounded-xl bg-emerald-500/10 border border-emerald-500/30 text-emerald-400 text-sm flex items-center justify-between">
          <div className="flex items-center gap-2">
            <CheckCircle2 className="w-4 h-4 flex-shrink-0" />
            <span>{actionSuccess}</span>
          </div>
          <button onClick={() => setActionSuccess(null)} className="text-xs hover:underline">Dismiss</button>
        </div>
      )}

      {/* KPI Cards */}
      <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-4">
        <MetricCard
          title="Total Registered Agents"
          value={agents.length}
          subtitle="Fleet Managed Nodes"
          icon={<Server className="w-5 h-5 text-blue-400" />}
        />
        <MetricCard
          title="Online"
          value={onlineCount}
          subtitle="Realtime Streaming"
          icon={<CheckCircle2 className="w-5 h-5 text-emerald-400" />}
        />
        <MetricCard
          title="Delayed Heartbeat"
          value={degradedCount}
          subtitle="Heartbeat delayed"
          icon={<AlertTriangle className="w-5 h-5 text-amber-400" />}
        />
      </div>

      {/* Agent Fleet Table */}
      <div className="bg-[#13161b] border border-[#232730] rounded-xl overflow-hidden shadow-xl">
        <div className="px-6 py-4 border-b border-[#232730] flex items-center justify-between bg-[#171a21]/50">
          <div className="flex items-center gap-2">
            <Terminal className="w-4 h-4 text-blue-400" />
            <h2 className="font-semibold text-white text-sm">Active Agent Fleet</h2>
          </div>
        </div>

        {loading ? (
          <div className="p-8">
            <LoadingState message="Loading agents…" />
          </div>
        ) : error ? (
          <div className="p-8 text-center text-red-400">{error}</div>
        ) : agents.length === 0 ? (
          <div className="p-8">
            <EmptyState
              title="No Agents Connected"
              description="Deploy the SentriX C telemetry collector onto your hosts using the enrollment wizard."
              actionLabel="Enroll First Agent"
              onAction={() => setEnrollModal(true)}
            />
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm text-gray-300">
              <thead className="bg-[#171a21] text-xs uppercase tracking-wider text-gray-400 border-b border-[#232730]">
                <tr>
                  <th className="px-6 py-3 font-medium">Agent ID & Host</th>
                  <th className="px-6 py-3 font-medium">Status</th>
                  <th className="px-6 py-3 font-medium">Last Heartbeat</th>
                  <th className="px-6 py-3 font-medium text-right">Fleet Actions</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[#1e222a]">
                {agents.map((agt) => (
                  <tr key={agt.id} className="hover:bg-[#181c23] transition-colors">
                    <td className="px-6 py-4">
                      <div className="font-mono text-sm font-medium text-white">{agt.name}</div>
                      <div className="text-xs text-gray-400 flex items-center gap-1.5 mt-0.5">
                        <Server className="w-3 h-3 text-gray-500" />
                        <span>{agt.server_name || agt.server_id || 'Unbound Node'}</span>
                      </div>
                    </td>
                    <td className="px-6 py-4">
                      <span className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-xs font-semibold ${
                        agt.connection_state === 'ONLINE'
                          ? 'bg-emerald-500/10 text-emerald-400 border border-emerald-500/20'
                          : agt.connection_state === 'DEGRADED'
                          ? 'bg-amber-500/10 text-amber-400 border border-amber-500/20'
                          : 'bg-rose-500/10 text-rose-400 border border-rose-500/20'
                      }`}>
                        <span className={`w-1.5 h-1.5 rounded-full ${
                          agt.connection_state === 'ONLINE' ? 'bg-emerald-400 animate-pulse' : 'bg-amber-400'
                        }`} />
                        {agt.connection_state}
                      </span>
                    </td>
                    <td className="px-6 py-4 text-xs text-gray-500">
                      {agt.last_seen_at ? new Date(agt.last_seen_at).toLocaleTimeString() : 'â€”'}
                    </td>
                    <td className="px-6 py-4 text-right">
                      <div className="flex items-center justify-end gap-2">
                        <button
                          onClick={() => handleRotateCredential(agt.id)}
                          className="p-1.5 text-gray-400 hover:text-amber-400 hover:bg-[#252932] rounded transition-colors"
                          title="Rotate agent credential"
                        >
                          <RefreshCw className="w-3.5 h-3.5" />
                        </button>
                        <button
                          onClick={() => handleRevokeAgent(agt.id)}
                          className="p-1.5 text-gray-400 hover:text-rose-400 hover:bg-[#252932] rounded transition-colors"
                          title="Revoke Agent Access"
                        >
                          <XCircle className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <EnrollServerModal isOpen={enrollModal} onClose={() => setEnrollModal(false)} />
      <ConfirmDialog
        isOpen={confirmAction !== null}
        title={confirmAction?.kind === 'revoke' ? 'Revoke agent access?' : 'Rotate agent credential?'}
        message={changeCredential.error?.message ?? (confirmAction?.kind === 'revoke'
          ? 'This agent will stop submitting telemetry.'
          : 'Install the new credential on the agent to resume telemetry.')}
        confirmText={confirmAction?.kind === 'revoke' ? 'Revoke Agent' : 'Rotate Credential'}
        confirmVariant={confirmAction?.kind === 'revoke' ? 'critical' : 'warning'}
        loading={changeCredential.isPending}
        onConfirm={() => {
          if (confirmAction && !changeCredential.isPending) changeCredential.mutate(confirmAction);
        }}
        onCancel={() => {
          changeCredential.reset();
          setConfirmAction(null);
        }}
      />
    </div>
  );
};
