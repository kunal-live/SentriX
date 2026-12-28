import { useQuery } from '@tanstack/react-query';
import { fetchJSON } from '../lib/api';

export interface FleetHost {
  id: string;
  name: string;
  hostname: string;
  platform: string;
  os: string;
  kernel: string;
  arch: string;
  status: 'ONLINE' | 'SUSPECT' | 'OFFLINE';
  cpu: number;
  memory: number;
  disk: number;
  agent_version: string;
  uptime_hours: number;
  last_seen: string;
}

export function useInfrastructure() {
  return useQuery<FleetHost[]>({
    queryKey: ['infrastructure'],
    queryFn: () => fetchJSON('/infrastructure'),
    refetchInterval: 5000,
  });
}
