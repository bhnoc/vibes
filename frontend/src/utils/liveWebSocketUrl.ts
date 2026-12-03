export type LiveCaptureMode = 'simulated' | 'real' | 'zeek' | 'netflow' | 'syslog' | 'waiting';

export function buildLiveWebSocketUrl(wsBase: string, captureMode: LiveCaptureMode): string | null {
  if (captureMode === 'waiting') return null;
  return `${wsBase}/ws`;
}
