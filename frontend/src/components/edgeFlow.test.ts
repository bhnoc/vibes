import { describe, expect, it } from 'vitest';
import {
  ambientFlow,
  edgeControlPoint,
  edgePhase,
  FLOW_MAX_DOTS,
  FLOW_TAU_S,
  pointOnEdge,
  recordEdgeActivity,
} from './edgeFlow';

describe('edge geometry', () => {
  const a = { x: 0, y: 0 };
  const b = { x: 100, y: 0 };

  it('bows the same way whichever endpoint is passed first', () => {
    expect(edgeControlPoint('10.0.0.1', a, '10.0.0.2', b)).toEqual(edgeControlPoint('10.0.0.2', b, '10.0.0.1', a));
  });

  it('starts and ends on the nodes and bows off the straight line', () => {
    const c = edgeControlPoint('10.0.0.1', a, '10.0.0.2', b);
    expect(pointOnEdge(a, b, c, 0)).toEqual(a);
    expect(pointOnEdge(a, b, c, 1)).toEqual(b);
    expect(Math.abs(pointOnEdge(a, b, c, 0.5).y)).toBeGreaterThan(5);
  });
});

describe('ambient flow', () => {
  it('grows dots with recent volume, capped', () => {
    let activity = recordEdgeActivity(undefined, 'k', 's', 't', 'hsl(0, 0%, 50%)', 1, 0);
    expect(ambientFlow(activity, 0).dots).toBe(2); // 1 + floor(1.5 * log2(2))
    for (let i = 0; i < 97; i++) activity = recordEdgeActivity(activity, 'k', 's', 't', 'hsl(0, 0%, 50%)', 1, 0);
    expect(ambientFlow(activity, 0).dots).toBe(FLOW_MAX_DOTS);
  });

  it('fades out once the edge goes quiet', () => {
    const activity = recordEdgeActivity(undefined, 'k', 's', 't', 'hsl(0, 0%, 50%)', 1, 0);
    expect(ambientFlow(activity, FLOW_TAU_S).strength).toBeCloseTo(Math.exp(-1));
    expect(ambientFlow(activity, FLOW_TAU_S * 4).dots).toBe(0);
  });

  it('follows the latest connection direction and averages flight time', () => {
    const first = recordEdgeActivity(undefined, 'k', 'a', 'b', 'red', 0.4, 0);
    const second = recordEdgeActivity(first, 'k', 'b', 'a', 'blue', 3, 0);
    expect([second.sourceId, second.targetId, second.color]).toEqual(['b', 'a', 'blue']);
    expect(second.travel).toBeCloseTo(1.7);
  });

  it('gives each edge a stable phase in [0, 1)', () => {
    expect(edgePhase('10.0.0.1<->10.0.0.2')).toBe(edgePhase('10.0.0.1<->10.0.0.2'));
    expect(edgePhase('x')).toBeGreaterThanOrEqual(0);
    expect(edgePhase('x')).toBeLessThan(1);
  });
});
