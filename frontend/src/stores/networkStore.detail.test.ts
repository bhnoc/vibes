import { describe, it, expect, beforeEach, vi } from 'vitest';
import { useNetworkStore, Node, Connection } from './networkStore';
import { classifyNetworkName } from '../network/networkIdentity';

// Guards the node-inspector data path. The popup is only as good as the `detail`
// that reaches the node, and the subtle failure mode is staleness: addFlowBatch
// updates existing nodes in place, so a node refreshed by a *newer* record must
// adopt that record's detail rather than keeping the one that created it.

// addFlowBatch applies lifetime expiry against Date.now() on every call, so
// fixtures must carry realistic wall-clock timestamps or every node is evicted
// the instant it is added. `at` is an offset in ms from a base captured at module
// load: 0 means "now", larger means "more recent".
const BASE = Date.now();
const stamp = (at: number) => BASE + at;

const mkNode = (id: string, detail?: Record<string, string>, detailAt?: number, peer?: string, networkName?: string): Node => ({
  id,
  label: id,
  lastActive: detailAt ?? stamp(0),
  ports: new Set<number>(),
  detail,
  detailAt,
  detailPeer: peer,
  networkIdentity: classifyNetworkName(networkName),
});

const mkConn = (src: string, dst: string, at: number): Connection => ({
  id: `${src}<->${dst}`,
  source: src,
  target: dst,
  lastActive: at,
  protocol: 'UDP',
});

const flow = (
  a: string, b: string,
  detail?: Record<string, string>,
  atOffset = 0,
) => {
  const at = stamp(atOffset);
  return {
    src: mkNode(a, detail, detail ? at : undefined, b),
    dst: mkNode(b, detail, detail ? at : undefined, a),
    conn: mkConn(a, b, at),
  };
};

const nodeById = (id: string) => useNetworkStore.getState().nodes.find(n => n.id === id);

describe('node detail plumbing', () => {
  beforeEach(() => {
    useNetworkStore.getState().clearNetwork();
    vi.useRealTimers();
  });

  it('attaches detail to both endpoints of a flow', () => {
    useNetworkStore.getState().addFlowBatch([
      flow('192.168.68.218', '96.45.45.45', { action: 'accept', app: 'DNS' }),
    ]);
    expect(nodeById('192.168.68.218')?.detail).toEqual({ action: 'accept', app: 'DNS' });
    expect(nodeById('96.45.45.45')?.detail).toEqual({ action: 'accept', app: 'DNS' });
  });

  it('records each endpoint\'s peer, not itself', () => {
    useNetworkStore.getState().addFlowBatch([
      flow('10.0.0.1', '10.0.0.2', { action: 'accept' }),
    ]);
    expect(nodeById('10.0.0.1')?.detailPeer).toBe('10.0.0.2');
    expect(nodeById('10.0.0.2')?.detailPeer).toBe('10.0.0.1');
  });

  it('REPLACES detail on an existing node when a newer record arrives', () => {
    // The staleness regression: without this, a long-lived node would show the
    // record that first created it forever, which is exactly the wrong answer to
    // "what is the latest info that put this node on screen".
    useNetworkStore.getState().addFlowBatch([
      flow('10.0.0.1', '10.0.0.2', { action: 'accept', app: 'DNS' }, 1_000),
    ]);
    useNetworkStore.getState().addFlowBatch([
      flow('10.0.0.1', '10.0.0.2', { action: 'deny', app: 'HTTPS' }, 2_000),
    ]);
    const n = nodeById('10.0.0.1');
    expect(n?.detail).toEqual({ action: 'deny', app: 'HTTPS' });
    expect(n?.detailAt).toBe(stamp(2_000));
  });

  it('does not merge old and new detail keys', () => {
    // Replacement, not a merge: a key absent from the newer record must disappear,
    // or the popup would show fields from two different log records at once.
    useNetworkStore.getState().addFlowBatch([
      flow('10.0.0.1', '10.0.0.2', { action: 'accept', apprisk: 'elevated' }, 1_000),
    ]);
    useNetworkStore.getState().addFlowBatch([
      flow('10.0.0.1', '10.0.0.2', { action: 'accept' }, 2_000),
    ]);
    expect(nodeById('10.0.0.1')?.detail).toEqual({ action: 'accept' });
    expect(nodeById('10.0.0.1')?.detail?.apprisk).toBeUndefined();
  });

  it('keeps existing detail when a later flow carries none', () => {
    // Non-syslog sources send no detail. Such a flow must not blank a node that
    // already has detail, or the popup would flicker to "no detail" and back.
    useNetworkStore.getState().addFlowBatch([
      flow('10.0.0.1', '10.0.0.2', { action: 'accept' }, 1_000),
    ]);
    useNetworkStore.getState().addFlowBatch([
      flow('10.0.0.1', '10.0.0.2', undefined, 2_000),
    ]);
    expect(nodeById('10.0.0.1')?.detail).toEqual({ action: 'accept' });
  });

  it('updates a node whose newer record came from a different peer', () => {
    useNetworkStore.getState().addFlowBatch([
      flow('10.0.0.1', '10.0.0.2', { action: 'accept' }, 1_000),
    ]);
    useNetworkStore.getState().addFlowBatch([
      flow('10.0.0.1', '8.8.8.8', { action: 'deny' }, 2_000),
    ]);
    const n = nodeById('10.0.0.1');
    expect(n?.detail).toEqual({ action: 'deny' });
    expect(n?.detailPeer).toBe('8.8.8.8');
  });

  it('leaves nodes without detail undefined rather than empty', () => {
    useNetworkStore.getState().addFlowBatch([flow('10.0.0.1', '10.0.0.2')]);
    expect(nodeById('10.0.0.1')?.detail).toBeUndefined();
  });

  it('keeps mapped network identity when a later flow is unmapped', () => {
    const at = stamp(1_000);
    useNetworkStore.getState().addFlowBatch([{
      src: mkNode('10.0.0.1', undefined, at, '10.0.0.2', 'team-12-lan'),
      dst: mkNode('10.0.0.2', undefined, at, '10.0.0.1', 'competition'),
      conn: mkConn('10.0.0.1', '10.0.0.2', at),
    }]);
    useNetworkStore.getState().addFlowBatch([flow('10.0.0.1', '10.0.0.2', undefined, 2_000)]);

    expect(nodeById('10.0.0.1')?.networkIdentity).toEqual(classifyNetworkName('team-12-lan'));
    expect(nodeById('10.0.0.2')?.networkIdentity).toEqual(classifyNetworkName('competition'));
  });
});
