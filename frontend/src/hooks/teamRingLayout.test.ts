import { describe, expect, it } from 'vitest';
import { OUTER_RING, outerRingSlot, TEAM_RING, teamRingHomes, usesTeamRing } from './teamRingLayout';

const frame = { centerX: 0, centerY: 0, radius: 1000, aspect: 1 };
const dist = (p: { x: number; y: number }) => Math.hypot(p.x, p.y);

describe('team ring layout', () => {
  it('applies only when team groups are present', () => {
    expect(usesTeamRing(['unmapped', 'infrastructure:competition'])).toBe(false);
    expect(usesTeamRing(['unmapped', 'team-12'])).toBe(true);
  });

  it('puts infrastructure in the centre, teams on the ring, others outside', () => {
    const homes = teamRingHomes(['team-12', 'unmapped', 'infrastructure:competition', 'team-0'], frame);
    expect(homes.get('infrastructure:competition')).toEqual({ x: 0, y: 0 });
    expect(dist(homes.get('team-0')!)).toBeCloseTo(1000 * TEAM_RING);
    expect(dist(homes.get('team-12')!)).toBeCloseTo(1000 * TEAM_RING);
    expect(dist(homes.get('unmapped')!)).toBeCloseTo(1000 * OUTER_RING);
  });

  it('orders teams by number regardless of input order, team 0 at the top', () => {
    const a = teamRingHomes(['team-2', 'team-0', 'team-10'], frame);
    const b = teamRingHomes(['team-10', 'team-2', 'team-0'], frame);
    expect(a).toEqual(b);
    expect(a.get('team-0')!.y).toBeCloseTo(-1000 * TEAM_RING);
  });

  it('puts each cloud and each other AS on the outer ring as its own galaxy', () => {
    const homes = teamRingHomes(['team-0', 'galaxy:aws', 'galaxy:azure', 'galaxy:gcp', 'galaxy:as:AS13335'], frame);
    for (const key of ['galaxy:aws', 'galaxy:azure', 'galaxy:gcp', 'galaxy:as:AS13335']) {
      expect(dist(homes.get(key)!)).toBeCloseTo(1000 * OUTER_RING);
    }
    const aws = homes.get('galaxy:aws')!;
    const azure = homes.get('galaxy:azure')!;
    expect(Math.hypot(aws.x - azure.x, aws.y - azure.y)).toBeGreaterThan(100);
  });

  it('spreads unmapped hosts around the outer ring by id', () => {
    const p = outerRingSlot(900, frame);
    const q = outerRingSlot(2700, frame);
    expect(dist(p)).toBeCloseTo(1000 * OUTER_RING);
    expect(Math.hypot(p.x - q.x, p.y - q.y)).toBeGreaterThan(1000);
  });
});
