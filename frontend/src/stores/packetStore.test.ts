import { describe, it, expect, beforeEach } from 'vitest';
import { usePacketStore } from './packetStore';

// The rolling history window is capped at 1000 (MAX_PACKET_HISTORY) with an
// aggressive-trim threshold at 1500. These tests exist because `packets.length`
// was being rendered as "PACKETS:" / "Total Packets", so both counters silently
// pegged at 1000 forever while data kept flowing. totalPacketsSeen must be a
// lifetime total that is immune to every trim path.

const mkBatch = (n: number, offset = 0) =>
  Array.from({ length: n }, (_, i) => ({
    src: `10.0.0.${(offset + i) % 255}`,
    dst: '10.0.1.1',
    size: 64,
    protocol: 'TCP',
    timestamp: 1786887507963 + offset + i,
    source: 'streamed_syslog',
  }));

describe('packetStore totalPacketsSeen', () => {
  beforeEach(() => {
    usePacketStore.getState().clearPackets();
  });

  it('starts at zero', () => {
    expect(usePacketStore.getState().totalPacketsSeen).toBe(0);
  });

  it('counts a batch that stays under the cap', () => {
    usePacketStore.getState().addPacketsBatch(mkBatch(120));
    const s = usePacketStore.getState();
    expect(s.totalPacketsSeen).toBe(120);
    expect(s.packets.length).toBe(120);
  });

  it('preserves camelCase endpoint network names from ingestion', () => {
    usePacketStore.getState().addPacketsBatch([{
      ...mkBatch(1)[0],
      srcNetwork: 'team-12-lan',
      dstNetwork: 'competition-core',
    }]);

    expect(usePacketStore.getState().packets[0]).toMatchObject({
      srcNetwork: 'team-12-lan',
      dstNetwork: 'competition-core',
    });
  });

  it('keeps counting past 1000 while the window stays capped', () => {
    // 30 batches of 100 = 3000 packets, well past both the cap and the
    // trim threshold, exercising the incremental-trim path repeatedly.
    for (let b = 0; b < 30; b++) {
      usePacketStore.getState().addPacketsBatch(mkBatch(100, b * 100));
    }
    const s = usePacketStore.getState();
    expect(s.totalPacketsSeen).toBe(3000);
    // The window itself must still be bounded — this is the regression guard
    // in the other direction (don't "fix" the counter by unbounding memory).
    expect(s.packets.length).toBeLessThanOrEqual(1000);
  });

  it('counts a single oversized batch that replaces the whole window', () => {
    // newPackets.length >= retainCount takes the early-return path that
    // discards state.packets entirely; the total must survive it.
    usePacketStore.getState().addPacketsBatch(mkBatch(2500));
    const s = usePacketStore.getState();
    expect(s.totalPacketsSeen).toBe(2500);
    expect(s.packets.length).toBeLessThanOrEqual(1000);
  });

  it('counts across the aggressive-trim threshold boundary', () => {
    usePacketStore.getState().addPacketsBatch(mkBatch(1400));
    expect(usePacketStore.getState().totalPacketsSeen).toBe(1400);
    usePacketStore.getState().addPacketsBatch(mkBatch(200, 1400));
    expect(usePacketStore.getState().totalPacketsSeen).toBe(1600);
  });

  it('resets on clearPackets', () => {
    usePacketStore.getState().addPacketsBatch(mkBatch(1500));
    expect(usePacketStore.getState().totalPacketsSeen).toBe(1500);
    usePacketStore.getState().clearPackets();
    const s = usePacketStore.getState();
    expect(s.totalPacketsSeen).toBe(0);
    expect(s.packets.length).toBe(0);
  });

  it('is not affected by trimPackets', () => {
    usePacketStore.getState().addPacketsBatch(mkBatch(800));
    usePacketStore.getState().trimPackets(100);
    const s = usePacketStore.getState();
    expect(s.packets.length).toBe(100);
    expect(s.totalPacketsSeen).toBe(800);
  });
});
