import { describe, it, expect, vi } from 'vitest';

// The store persists via zustand's `persist` middleware, which resolves its
// storage backend at import time — so a localStorage shim has to exist BEFORE
// physicsStore is imported. `vi.hoisted` runs ahead of the import graph; a plain
// beforeAll is too late and the setter tests then fail on `undefined.setItem`,
// which is an environment artifact rather than a real defect. This runner has no
// DOM (no jsdom/happy-dom installed), hence the in-memory stand-in.
vi.hoisted(() => {
  if (typeof globalThis.localStorage === 'undefined') {
    const mem = new Map<string, string>();
    Object.defineProperty(globalThis, 'localStorage', {
      configurable: true,
      value: {
        getItem: (k: string) => (mem.has(k) ? mem.get(k)! : null),
        setItem: (k: string, v: string) => void mem.set(k, String(v)),
        removeItem: (k: string) => void mem.delete(k),
        clear: () => mem.clear(),
        key: (i: number) => Array.from(mem.keys())[i] ?? null,
        get length() {
          return mem.size;
        },
      },
    });
  }
});

import { usePhysicsStore } from './physicsStore';

// Guards the lifetime-vs-cadence invariant.
//
// Confirmed live failure (2026-08-16): the graph drained to zero nodes between
// upstream bursts and NocStatusBar flipped to "WAITING", which read as a dead
// feed even though the WebSocket was healthy and delivering ~230 records/min.
//
// Mechanism: networkStore.addFlowBatch culls on every 50ms flush with
//   connections: now - lastActive > connectionLifetime + 2000
//   nodes:       now - lastActive > nodeLifetime + 2000
// Upstream (noc.hope.net FortiOS syslog) refreshes a given flow only once per
// burst, and bursts were measured at a 20-23s start-to-start period with 8-9s of
// total silence between them. Any lifetime shorter than that period evicts every
// element before its refresh can possibly arrive.
//
// These numbers are the measured upstream behaviour, not guesses. If the source
// cadence changes, update MEASURED_* and the lifetimes together.

const CULL_GRACE_MS = 2000; // the "+ 2000" inside addFlowBatch
const MEASURED_BURST_PERIOD_MS = 23_000; // worst observed start-to-start
const MEASURED_DEAD_GAP_MS = 9_000; // worst observed total-silence window

const lifetimes = () => {
  const { connectionLifetime, nodeLifetime } = usePhysicsStore.getState();
  return {
    connWindow: connectionLifetime + CULL_GRACE_MS,
    nodeWindow: nodeLifetime + CULL_GRACE_MS,
  };
};

describe('physics lifetimes vs upstream burst cadence', () => {
  it('keeps connections alive across the worst-case burst period', () => {
    // A connection refreshed in burst N must still exist when burst N+1 lands,
    // or every edge in the graph is guaranteed to blink out each cycle.
    expect(lifetimes().connWindow).toBeGreaterThan(MEASURED_BURST_PERIOD_MS);
  });

  it('keeps nodes alive across the worst-case burst period', () => {
    // The old 20000 gave a 22s window against a 23s period: a -1s margin, so the
    // node set drained and nodes.length hit 0.
    expect(lifetimes().nodeWindow).toBeGreaterThan(MEASURED_BURST_PERIOD_MS);
  });

  it('survives a dead gap with a wide margin, not a marginal one', () => {
    // Require >= 2 refresh periods of headroom so one dropped/late burst does not
    // empty the display. A margin of a second or two is not enough on a wall
    // display that nobody is watching closely enough to reload.
    expect(lifetimes().connWindow).toBeGreaterThanOrEqual(MEASURED_BURST_PERIOD_MS * 2);
    expect(lifetimes().nodeWindow).toBeGreaterThanOrEqual(MEASURED_BURST_PERIOD_MS * 2);
  });

  it('outlives the silent window by a comfortable factor', () => {
    expect(lifetimes().connWindow).toBeGreaterThan(MEASURED_DEAD_GAP_MS * 2);
  });

  it('keeps nodes at least as persistent as connections', () => {
    // Nodes must not expire before the edges that reference them, or the renderer
    // is handed connections whose endpoints no longer exist.
    const { connWindow, nodeWindow } = lifetimes();
    expect(nodeWindow).toBeGreaterThanOrEqual(connWindow);
  });

  it('restores safe lifetimes after resetPhysicsDefaults', () => {
    // The reset button must not reintroduce the starving values.
    usePhysicsStore.getState().setConnectionLifetime(1000);
    usePhysicsStore.getState().setNodeLifetime(1000);
    usePhysicsStore.getState().resetPhysicsDefaults();
    expect(lifetimes().connWindow).toBeGreaterThan(MEASURED_BURST_PERIOD_MS);
    expect(lifetimes().nodeWindow).toBeGreaterThan(MEASURED_BURST_PERIOD_MS);
  });
});
