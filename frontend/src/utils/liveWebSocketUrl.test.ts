import { describe, expect, it } from 'vitest';
import { buildLiveWebSocketUrl } from './liveWebSocketUrl';

describe('buildLiveWebSocketUrl', () => {
  it('uses the server-configured default source for the syslog-labelled live view', () => {
    expect(buildLiveWebSocketUrl('ws://noc.example', 'syslog')).toBe('ws://noc.example/ws');
  });

  it('uses the server-configured default source for other live views', () => {
    expect(buildLiveWebSocketUrl('wss://noc.example', 'real')).toBe('wss://noc.example/ws');
  });

  it('does not connect while the view is waiting for a source', () => {
    expect(buildLiveWebSocketUrl('ws://noc.example', 'waiting')).toBeNull();
  });
});
