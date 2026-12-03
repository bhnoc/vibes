/**
 * Edge geometry and ambient "flow" for the canvas renderer.
 *
 * Event-driven projectiles mark the moment a connection is seen. On their own
 * they leave a quiet network looking still between volleys, so every recently
 * active edge also carries a continuous loop of dots (the pewpewzeek look):
 * more recent connections mean more dots, and the loop fades as the edge goes
 * quiet. Edges bow slightly so parallel and crossing lines separate, and both
 * kinds of dot ride the same curve.
 */

/** Perpendicular bow as a fraction of edge length. */
export const EDGE_BEND = 0.12;
/** Seconds for an edge's recent-activity weight to fall to 1/e. */
export const FLOW_TAU_S = 45;
/** Ambient dots on one edge, at most. */
export const FLOW_MAX_DOTS = 10;
/** Below this ambient strength an edge stops carrying flow dots. */
const FLOW_MIN_STRENGTH = 0.04;

export interface Point {
  readonly x: number;
  readonly y: number;
}

/**
 * Control point for the edge between a and b. Computed from the endpoints in
 * id order so the bow is the same whichever way traffic flows.
 */
export function edgeControlPoint(aId: string, a: Point, bId: string, b: Point, bend: number = EDGE_BEND): Point {
  const [p, q] = aId <= bId ? [a, b] : [b, a];
  const dx = q.x - p.x;
  const dy = q.y - p.y;
  return { x: (p.x + q.x) / 2 - dy * bend, y: (p.y + q.y) / 2 + dx * bend };
}

/** Point at t (0 at `from`, 1 at `to`) on the quadratic curve through control. */
export function pointOnEdge(from: Point, to: Point, control: Point, t: number): Point {
  const u = 1 - t;
  return {
    x: u * u * from.x + 2 * u * t * control.x + t * t * to.x,
    y: u * u * from.y + 2 * u * t * control.y + t * t * to.y,
  };
}

export interface EdgeActivity {
  readonly edgeKey: string;
  sourceId: string;
  targetId: string;
  color: string;
  /** Exponentially decayed count of recent connections, as of lastAt. */
  weight: number;
  /** Mean projectile flight time of recent connections, seconds. */
  travel: number;
  lastAt: number;
}

/** Fold one connection into an edge's activity (times in seconds). */
export function recordEdgeActivity(
  current: EdgeActivity | undefined,
  edgeKey: string,
  sourceId: string,
  targetId: string,
  color: string,
  travel: number,
  nowS: number,
): EdgeActivity {
  if (!current) {
    return { edgeKey, sourceId, targetId, color, weight: 1, travel, lastAt: nowS };
  }
  const decayed = current.weight * Math.exp(-Math.max(0, nowS - current.lastAt) / FLOW_TAU_S);
  const weight = decayed + 1;
  return {
    ...current,
    // Ambient flow runs in the direction of the latest connection.
    sourceId,
    targetId,
    color,
    weight,
    travel: (current.travel * decayed + travel) / weight,
    lastAt: nowS,
  };
}

export interface AmbientFlow {
  /** Dots to draw on this edge now. */
  readonly dots: number;
  /** 0..1 brightness of the loop. */
  readonly strength: number;
  /** Seconds for one dot to cross the edge. */
  readonly cycle: number;
}

/** How much ambient flow an edge carries at nowS; dots 0 means none. */
export function ambientFlow(activity: EdgeActivity, nowS: number): AmbientFlow {
  const age = Math.max(0, nowS - activity.lastAt);
  const strength = Math.exp(-age / FLOW_TAU_S);
  const weight = activity.weight * strength;
  if (strength < FLOW_MIN_STRENGTH) return { dots: 0, strength: 0, cycle: 1 };
  const dots = Math.min(FLOW_MAX_DOTS, 1 + Math.floor(1.5 * Math.log2(1 + weight)));
  // Loops run a little slower than shots so the two read differently.
  const cycle = Math.max(0.8, activity.travel * 1.6);
  return { dots, strength, cycle };
}

/** Stable 0..1 phase offset per edge so loops don't jump between frames. */
export function edgePhase(edgeKey: string): number {
  let h = 2166136261;
  for (let i = 0; i < edgeKey.length; i++) h = Math.imul(h ^ edgeKey.charCodeAt(i), 16777619);
  return ((h >>> 0) % 10007) / 10007;
}
