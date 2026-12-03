import { describe, it, expect } from 'vitest';
import {
  reconnectDelayMs,
  RECONNECT_BASE_DELAY_MS,
  RECONNECT_MAX_DELAY_MS,
} from './useWebSocket';

// Guards the reconnection policy. The bug this replaces: MAX_RETRIES=3 with no
// further scheduling, which left public viewers frozen on "WAITING FOR STREAM"
// until they manually reloaded (confirmed live 2026-08-16). The policy must stay
// unbounded in attempts and bounded in delay.

describe('reconnectDelayMs', () => {
  const noJitter = () => 1;   // jitter factor -> 1.0 (upper bound)
  const fullJitter = () => 0; // jitter factor -> 0.5 (lower bound)

  it('grows exponentially from the base delay', () => {
    expect(reconnectDelayMs(0, noJitter)).toBe(RECONNECT_BASE_DELAY_MS);
    expect(reconnectDelayMs(1, noJitter)).toBe(RECONNECT_BASE_DELAY_MS * 2);
    expect(reconnectDelayMs(2, noJitter)).toBe(RECONNECT_BASE_DELAY_MS * 4);
    expect(reconnectDelayMs(3, noJitter)).toBe(RECONNECT_BASE_DELAY_MS * 8);
  });

  it('caps the delay no matter how many attempts have failed', () => {
    for (const attempt of [10, 50, 500, 100_000]) {
      expect(reconnectDelayMs(attempt, noJitter)).toBe(RECONNECT_MAX_DELAY_MS);
    }
  });

  it('never returns a delay that would stall a viewer for minutes', () => {
    // The regression to prevent is an ever-growing backoff on a wall display.
    for (let attempt = 0; attempt < 200; attempt++) {
      expect(reconnectDelayMs(attempt)).toBeLessThanOrEqual(RECONNECT_MAX_DELAY_MS);
    }
  });

  it('always returns a positive, promptly-retrying delay', () => {
    // A zero/negative delay would busy-loop; too large would look like a hang.
    for (let attempt = 0; attempt < 200; attempt++) {
      const d = reconnectDelayMs(attempt);
      expect(d).toBeGreaterThan(0);
    }
    // First retry is sub-second so a transient blip is nearly invisible.
    expect(reconnectDelayMs(0)).toBeLessThanOrEqual(RECONNECT_BASE_DELAY_MS);
  });

  it('applies jitter within 50-100% of the capped backoff', () => {
    expect(reconnectDelayMs(0, fullJitter)).toBe(RECONNECT_BASE_DELAY_MS * 0.5);
    expect(reconnectDelayMs(0, noJitter)).toBe(RECONNECT_BASE_DELAY_MS);
    expect(reconnectDelayMs(99, fullJitter)).toBe(RECONNECT_MAX_DELAY_MS * 0.5);
    expect(reconnectDelayMs(99, noJitter)).toBe(RECONNECT_MAX_DELAY_MS);
  });

  it('spreads concurrent reconnects rather than synchronizing them', () => {
    // Many viewers reconnecting after one blip must not all fire together.
    const delays = new Set(
      Array.from({ length: 200 }, () => reconnectDelayMs(5).toFixed(4)),
    );
    expect(delays.size).toBeGreaterThan(50);
  });
});
