import { describe, expect, it } from 'vitest';
import { feedStaleness, formatSilence } from './feedStaleness';

const status = (windowEnd: string, enabled = true) => ({ s3_zeek: { enabled, status: { windowEnd } } });
const now = Date.parse('2026-11-14T03:04:04Z');

describe('feedStaleness', () => {
  it('flags the 2026-11-14 outage: last window 01:55, seen at 03:04', () => {
    const result = feedStaleness(status('2026-11-14T01:55:00Z'), now);
    expect(result.stale).toBe(true);
    expect(formatSilence(result.silentForMs!)).toBe('1h 9m');
  });

  it('uses newestDataEnd right after a restart, when nothing has played yet', () => {
    const restarted = { s3_zeek: { enabled: true, status: { state: 'polling', newestDataEnd: '2026-11-14T01:55:00Z' } } };
    expect(feedStaleness(restarted, now).stale).toBe(true);
  });

  it('treats normal ~5.5 minute lag as live', () => {
    expect(feedStaleness(status('2026-11-14T02:58:30Z'), now).stale).toBe(false);
  });

  it('stays quiet for other sources and malformed status', () => {
    expect(feedStaleness(status('2026-11-14T01:55:00Z', false), now).stale).toBe(false);
    expect(feedStaleness({}, now).stale).toBe(false);
    expect(feedStaleness(null, now).stale).toBe(false);
    expect(feedStaleness({ s3_zeek: { enabled: true, status: {} } }, now).stale).toBe(false);
  });
});
