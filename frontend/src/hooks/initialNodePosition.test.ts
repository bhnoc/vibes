import { describe, expect, it } from 'vitest';
import { getInitialNodePosition } from './initialNodePosition';

describe('initial node position', () => {
  it('uses the complete address without private or public range classification', () => {
    expect([
      '10.0.0.1',
      '172.16.0.1',
      '192.168.0.1',
      '8.8.8.8',
      '1.1.1.1',
    ].map(getInitialNodePosition)).toEqual([
      { x: 366, y: 400 },
      { x: 892, y: 334 },
      { x: 412, y: 263 },
      { x: 210, y: 422 },
      { x: 834, y: 352 },
    ]);
  });

  it('returns the same initial position for repeated input', () => {
    expect(getInitialNodePosition('203.0.113.42')).toEqual(getInitialNodePosition('203.0.113.42'));
  });

  it('keeps every initial position inside the existing canvas spawn envelope', () => {
    const addresses = ['0.0.0.0', '10.255.255.255', '172.31.255.255', '192.168.255.255', '255.255.255.255'];

    const positions = addresses.map(getInitialNodePosition);

    for (const { x, y } of positions) {
      expect(x).toBeGreaterThanOrEqual(50);
      expect(x).toBeLessThanOrEqual(1400);
      expect(y).toBeGreaterThanOrEqual(50);
      expect(y).toBeLessThanOrEqual(800);
    }
  });
});
