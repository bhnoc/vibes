import { describe, expect, it } from 'vitest';
import { cacheFilteredPosition, takeFilteredPosition } from './layoutPositionCache';

describe('filter-only layout position cache', () => {
  it('restores the exact graph coordinates and velocity after a node is hidden', () => {
    const cache = new Map();
    const position = {
      x: 412,
      y: 286,
      vx: 1.25,
      vy: -0.75,
      homeX: 400,
      homeY: 300,
    };

    cacheFilteredPosition(cache, '10.0.0.12', position);
    const restored = takeFilteredPosition(cache, '10.0.0.12');

    expect(restored).toEqual(position);
    expect(cache.has('10.0.0.12')).toBe(false);
  });

  it('does not invent a position for a node that was never filtered', () => {
    expect(takeFilteredPosition(new Map(), '10.0.0.13')).toBeUndefined();
  });
});
