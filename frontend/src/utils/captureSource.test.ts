import { describe, expect, it } from 'vitest';
import { describeCaptureSource } from './captureSource';

describe('describeCaptureSource', () => {
  it('names the real server source instead of a fixed event', () => {
    expect(describeCaptureSource('s3_zeek_conn').label).toBe('Zeek sensor logs (S3)');
    expect(describeCaptureSource('real').label).toBe('Live capture');
    expect(describeCaptureSource('pcap_replay').label).toBe('Capture file replay');
  });

  it('marks history and simulation plainly', () => {
    expect(describeCaptureSource('syslog_replay').detail).toMatch(/not live/);
    expect(describeCaptureSource('simulated').detail).toMatch(/no real source/);
  });

  it('handles connecting and unknown future modes', () => {
    expect(describeCaptureSource(null).label).toBe('Connecting');
    expect(describeCaptureSource('unknown').label).toBe('Connecting');
    expect(describeCaptureSource('future_mode').label).toBe('future_mode');
  });
});
