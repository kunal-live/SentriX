import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfirmDialog, LoadingState } from '../../components/ui/Primitives';
import { fetchJSON, mutateJSON } from '../../lib/api';

interface Session {
  id: string;
  user_email: string;
  role: string;
  last_seen: string;
}

export function SecurityCenterPage() {
  const queryClient = useQueryClient();
  const [selected, setSelected] = useState<Session | null>(null);
  const sessions = useQuery({
    queryKey: ['security-sessions'],
    queryFn: ({ signal }) => fetchJSON<Session[]>('/security/sessions', signal),
  });
  const revoke = useMutation({
    mutationFn: (id: string) => mutateJSON(`/security/sessions/${id}/revoke`, 'POST'),
    onSuccess: () => {
      setSelected(null);
      void queryClient.invalidateQueries({ queryKey: ['security-sessions'] });
    },
  });

  return (
    <section className="space-y-5">
      <h1 className="text-2xl font-bold text-white">Active Sessions</h1>
      <div className="flex flex-wrap gap-4 text-sm">
        <Link to="/account/security" className="text-primary-light hover:underline">Password and two-factor settings</Link>
      </div>
      {sessions.isPending && <LoadingState message="Loading sessions…" />}
      {sessions.isError && (
        <button type="button" onClick={() => void sessions.refetch()} className="text-critical">
          Could not load sessions. Retry
        </button>
      )}
      {sessions.data?.length === 0 && <p className="text-muted">No active sessions.</p>}
      {sessions.data && sessions.data.length > 0 && (
        <div className="overflow-x-auto rounded-xl border border-border">
          <table className="w-full text-left text-sm">
            <thead className="bg-surface text-muted">
              <tr>
                <th className="p-4">Account</th>
                <th className="p-4">Role</th>
                <th className="p-4">Token issued</th>
                <th className="p-4"><span className="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {sessions.data.map(session => (
                <tr key={session.id}>
                  <td className="p-4 text-white">{session.user_email}</td>
                  <td className="p-4 text-muted">{session.role}</td>
                  <td className="p-4 text-muted">{new Date(session.last_seen).toLocaleString()}</td>
                  <td className="p-4 text-right">
                    <button type="button" className="text-critical hover:underline" onClick={() => {
                      revoke.reset();
                      setSelected(session);
                    }}>Revoke</button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <ConfirmDialog
        isOpen={selected !== null}
        title="Revoke session?"
        message={revoke.error?.message ?? 'This session will no longer be able to refresh its access token.'}
        loading={revoke.isPending}
        confirmText="Revoke session"
        onCancel={() => setSelected(null)}
        onConfirm={() => {
          if (selected && !revoke.isPending) revoke.mutate(selected.id);
        }}
      />
    </section>
  );
}
