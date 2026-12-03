import { describe, expect, it } from 'vitest';
import { serviceToCoreShape, durationToTravelTime, computeProjectiles, projectilePalette, packetService } from '../components/projectiles';

describe('projectile physics and domain mappings', () => {
  it('maps services to expected core shapes', () => {
    expect(serviceToCoreShape('dns')).toBe('hexagon');
    expect(serviceToCoreShape('http')).toBe('square');
    expect(serviceToCoreShape('ssl')).toBe('diamond');
    expect(serviceToCoreShape('ssh')).toBe('triangle');
    expect(serviceToCoreShape('smtp')).toBe('inverted_triangle');
    expect(serviceToCoreShape('unknown')).toBe('dot');
    expect(serviceToCoreShape('foo')).toBe('star');
  });

  it('clamps and scales duration to travel time between 0.4s and 3s', () => {
    expect(durationToTravelTime(0)).toBeCloseTo(1.2);
    // Short connections (DNS) zip across; long sessions drift.
    expect(durationToTravelTime(0.005)).toBeCloseTo(0.4);
    expect(durationToTravelTime(60)).toBeCloseTo(3.0);
    expect(durationToTravelTime(0.05)).toBeLessThan(durationToTravelTime(5));
    expect(durationToTravelTime(1.5)).toBeGreaterThan(0.4);
    expect(durationToTravelTime(1.5)).toBeLessThan(3.0);
  });

  it('caps per-edge at 8 and global total at 400, dropping oldest', () => {
    const edgeKey = '10.0.0.1<->192.168.1.1';
    const existing = Array.from({ length: 10 }, (_, i) => ({
      id: `p-${i}`,
      edgeKey,
      sourceId: '10.0.0.1',
      targetId: '192.168.1.1',
      color: '#fff',
      shape: 'dot' as const,
      radius: 4,
      duration: 1,
      startTime: i * 100,
      origBytes: 100,
      respBytes: 100,
    }));

    const next = computeProjectiles(existing, [], 8, 400);
    expect(next.filter(p => p.edgeKey === edgeKey)).toHaveLength(8);
    // oldest (p-0, p-1) dropped, keeping p-2 through p-9
    expect(next[0].id).toBe('p-2');
  });
});

describe('projectilePalette', () => {
  it('lifts dark infrastructure greys so the glow is visible on black', () => {
    const palette = projectilePalette('hsl(0, 0%, 20%)');
    expect(palette.core).toBe('hsla(0, 0%, 72%, 0.95)');
    expect(palette.haloInner).toBe('hsla(0, 0%, 60%, 0.8)');
  });

  it('keeps a team hue and brightens it', () => {
    const palette = projectilePalette('hsl(138, 70%, 55%)');
    expect(palette.core).toBe('hsla(138, 78%, 83%, 0.95)');
    expect(palette.haloMid).toBe('hsla(138, 70%, 69%, 0.3)');
  });

  it('passes through colours it cannot parse', () => {
    expect(projectilePalette('#ff00ff').core).toBe('#ff00ff');
  });
});

describe('packetService', () => {
  it('prefers the Zeek service, then well-known ports, then the protocol', () => {
    expect(packetService('ssl', 50000, 9999, 'TCP')).toBe('ssl');
    expect(serviceToCoreShape(packetService(undefined, 50000, 443, 'TCP'))).toBe('diamond');
    expect(serviceToCoreShape(packetService(undefined, 53, 40000, 'UDP'))).toBe('hexagon'); // DNS reply
    expect(packetService(undefined, 50000, 31337, 'TCP')).toBe('TCP');
  });
});
