import { useEffect, useState } from 'react';
import { SeverityBadge } from './SeverityBadge';

interface Result {
  example: boolean;
  testName: string;
  agentName: string;
  zone: string;
  state: 'healthy' | 'degraded' | 'stale' | 'no sample';
  samples: { at: string; latencyMs: number | null }[] | null;
}

export function ServiceHealth({ nodeId }: { nodeId: string }) {
  const [result, setResult] = useState<Result | null>(null);
  const [asOf, setAsOf] = useState('');
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    const params = new URLSearchParams({ node: nodeId });
    if (asOf) {
      const date = new Date(asOf);
      if (!Number.isFinite(date.getTime())) return;
      params.set('at', date.toISOString());
    }

    async function refresh() {
      try {
        const response = await fetch('/api/service-health?' + params, { signal: controller.signal });
        if (controller.signal.aborted) return;
        if (response.status === 404 || response.headers.get('content-type')?.includes('text/html')) {
          setResult(null);
          return;
        }
        if (!response.ok) throw new Error('Service health request failed');
        const next: Result = await response.json();
        if (controller.signal.aborted) return;
        setResult(next);
        setFailed(false);
      } catch {
        if (!controller.signal.aborted) setFailed(true);
      }
    }

    void refresh();
    const timer = asOf ? undefined : window.setInterval(refresh, 30000);
    return () => {
      controller.abort();
      window.clearInterval(timer);
    };
  }, [nodeId, asOf]);

  if (!result && !failed) return null;
  const samples = result?.samples ?? [];
  const latest = samples.at(-1);
  const ceiling = Math.max(1, ...samples.map(sample => sample.latencyMs ?? 0));

  return (
    <section aria-label="Service health" style={{ padding: '9px 12px', borderBottom: 'var(--border-inset, 1px solid rgba(255,255,255,0.1))' }}>
      <div>Service health{result?.example && ' · Example data'}</div>
      {failed && <div role="status">Service health data unavailable</div>}
      {result && !failed && (
        <>
          <div>{result.testName} · {result.zone}</div>
          <div>Measured from {result.agentName}</div>
          <SeverityBadge level={result.state === 'healthy' ? 'ok' : result.state === 'degraded' ? 'high' : 'info'} label={result.state} compact />
          {latest && <div>{latest.latencyMs === null ? 'Latency unavailable' : latest.latencyMs + ' ms'} · <time dateTime={latest.at}>{new Date(latest.at).toLocaleString()}</time></div>}
          {samples.length > 1 && (
            <svg viewBox="0 0 120 24" width="120" height="24" role="img" aria-label="Recent latency trend" style={{ display: 'block' }}>
              {samples.map((sample, index) => {
                if (sample.latencyMs === null) return null;
                const height = Math.max(1, 23 * sample.latencyMs / ceiling);
                return <rect key={sample.at} x={index * 120 / samples.length} y={24 - height}
                  width={Math.max(1, 120 / samples.length - 2)} height={height} fill="currentColor" />;
              })}
            </svg>
          )}
        </>
      )}
      {result && (
        <>
          <label>
            Service health as of (local time)
            <input type="datetime-local" value={asOf} onChange={event => {
              setFailed(false);
              setAsOf(event.target.value);
            }} />
          </label>
          {asOf && <button type="button" onClick={() => setAsOf('')}>Latest sample</button>}
        </>
      )}
    </section>
  );
}
