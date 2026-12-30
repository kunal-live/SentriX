import { useQuery } from '@tanstack/react-query';
import { fetchJSON } from '../../lib/api';

interface OpenAPISpec {
  info: { title: string; description: string };
  paths: Record<string, Record<string, { summary: string }>>;
}

export function DeveloperPlatformPage() {
  const query = useQuery({
    queryKey: ['openapi'],
    queryFn: ({ signal }) => fetchJSON<OpenAPISpec>('/openapi.json', signal),
  });

  return (
    <div className="space-y-6">
      <h1 className="text-2xl font-bold text-white">API Documentation</h1>
      {query.isPending && <p role="status">Loading API endpoints…</p>}
      {query.isError && (
        <button type="button" onClick={() => void query.refetch()} className="text-critical">
          Could not load API documentation. Retry
        </button>
      )}
      {query.data && (
        <section className="space-y-4">
          <p className="text-muted">{query.data.info.description}</p>
          <div className="divide-y divide-border rounded-xl border border-border">
            {Object.entries(query.data.paths).flatMap(([path, methods]) =>
              Object.entries(methods).map(([method, endpoint]) => (
                <article key={method + path} className="space-y-2 p-4">
                  <div className="flex flex-wrap items-center gap-3">
                    <span className="rounded border border-border px-2 py-1 text-xs font-bold text-primary-light">{method.toUpperCase()}</span>
                    <code className="break-all text-sm text-white">{path}</code>
                  </div>
                  <p className="text-sm text-muted">{endpoint.summary}</p>
                </article>
              ))
            )}
          </div>
        </section>
      )}
    </div>
  );
}
