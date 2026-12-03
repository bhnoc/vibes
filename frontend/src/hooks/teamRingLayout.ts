/**
 * Fixed territory plan for competition data (any `team-N` group present):
 * shared infrastructure in the centre, teams evenly around a ring in team-number
 * order, everything else (unmapped / internet / unknown names) on an outer ring.
 *
 * Unlike the importance-ordered hex field, positions do not depend on traffic,
 * so a team stays where viewers learned it was.
 */

export interface RingFrame {
  readonly centerX: number;
  readonly centerY: number;
  /** Radius of the outer ring, in world units (before aspect stretch). */
  readonly radius: number;
  /** Horizontal stretch for widescreen worlds (>= 1). */
  readonly aspect: number;
}

export const TEAM_RING = 0.58;
export const OUTER_RING = 0.95;
const INFRA_RING = 0.16;

const TEAM_KEY = /^team-(\d+)$/;

export function usesTeamRing(groupKeys: Iterable<string>): boolean {
  for (const key of groupKeys) if (TEAM_KEY.test(key)) return true;
  return false;
}

function at(frame: RingFrame, ring: number, angle: number): { x: number; y: number } {
  return {
    x: frame.centerX + Math.cos(angle) * frame.radius * ring * frame.aspect,
    y: frame.centerY + Math.sin(angle) * frame.radius * ring,
  };
}

/** Home position for every group key. */
export function teamRingHomes(groupKeys: Iterable<string>, frame: RingFrame): Map<string, { x: number; y: number }> {
  const teams: Array<{ key: string; n: number }> = [];
  const infra: string[] = [];
  const outer: string[] = [];
  for (const key of groupKeys) {
    const team = TEAM_KEY.exec(key);
    if (team) teams.push({ key, n: Number(team[1]) });
    else if (key.startsWith('infrastructure:')) infra.push(key);
    else outer.push(key);
  }
  teams.sort((a, b) => a.n - b.n);
  infra.sort();
  outer.sort();

  const homes = new Map<string, { x: number; y: number }>();
  const top = -Math.PI / 2;
  teams.forEach(({ key }, i) => homes.set(key, at(frame, TEAM_RING, top + (2 * Math.PI * i) / teams.length)));
  if (infra.length === 1) homes.set(infra[0], { x: frame.centerX, y: frame.centerY });
  else infra.forEach((key, i) => homes.set(key, at(frame, INFRA_RING, top + (2 * Math.PI * i) / infra.length)));
  // Offset half a team step so outer groups sit between teams, not behind one.
  const offset = teams.length > 0 ? Math.PI / teams.length : 0;
  outer.forEach((key, i) => homes.set(key, at(frame, OUTER_RING, top + offset + (2 * Math.PI * i) / outer.length)));
  return homes;
}

/**
 * Unmapped hosts are mostly internet peers of many teams. Rather than one clump,
 * each gets its own stable slot on the outer ring (angle from its id hash).
 */
export function outerRingSlot(idHash: number, frame: RingFrame): { x: number; y: number } {
  const angle = ((idHash % 3600) / 3600) * 2 * Math.PI;
  return at(frame, OUTER_RING, angle);
}
