/**
 * Is the S3 sensor feed stalled? Normal display lag is one 5-minute window plus
 * the sensor's upload delay (~5.5 min), so anything past three windows means the
 * sensor stopped exporting, not that vibes is behind. When that happens the map
 * empties out and reads as "broken"; the banner says what is actually going on.
 */

export const FEED_STALE_AFTER_MS = 15 * 60 * 1000;

export interface FeedStaleness {
  readonly stale: boolean;
  /** Time of the newest data the sensor delivered (end of its last window). */
  readonly lastDataAt?: Date;
  readonly silentForMs?: number;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

/** Reads `/api/status`; only the S3 Zeek source reports a window end. */
export function feedStaleness(status: unknown, nowMs: number): FeedStaleness {
  if (!isRecord(status) || !isRecord(status.s3_zeek) || status.s3_zeek.enabled !== true) return { stale: false };
  const inner = status.s3_zeek.status;
  if (!isRecord(inner)) return { stale: false };
  // newestDataEnd is what the sensor last delivered, known even right after a
  // restart; windowEnd (last window played) is the fallback for older servers.
  const end = typeof inner.newestDataEnd === 'string' ? inner.newestDataEnd : inner.windowEnd;
  if (typeof end !== 'string') return { stale: false };
  const lastDataAt = new Date(end);
  const silentForMs = nowMs - lastDataAt.getTime();
  if (!Number.isFinite(silentForMs)) return { stale: false };
  return { stale: silentForMs > FEED_STALE_AFTER_MS, lastDataAt, silentForMs };
}

/** "1h 10m" / "42m". */
export function formatSilence(ms: number): string {
  const minutes = Math.floor(ms / 60000);
  const hours = Math.floor(minutes / 60);
  return hours > 0 ? `${hours}h ${minutes % 60}m` : `${minutes}m`;
}
