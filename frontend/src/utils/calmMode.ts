/**
 * Calm mode: a slower, sparser display for small screens. At conference volume
 * (Black Hat Europe 2026: ~600 connections/s) the full display is unreadable
 * on a phone, so small viewports show fewer hosts and labels, fewer dots, and
 * slower flights. On by default at <= 768px wide; `?calm=1` / `?calm=0`
 * forces it on or off on any screen.
 */

export interface DisplayProfile {
  readonly calm: boolean;
  /** Hosts on screen at most (the Settings value still applies if lower). */
  readonly maxNodes: number;
  /** Host labels drawn per frame at most. */
  readonly labelBudget: number;
  /** Multiplier on projectile flight time (2 = half speed). */
  readonly travelScale: number;
  readonly shotsPerEdge: number;
  readonly shotsGlobal: number;
  /** Ambient flow dots per edge at most. */
  readonly flowMaxDots: number;
  /** Multiplier on the ambient loop period. */
  readonly flowCycleScale: number;
}

export const NORMAL_PROFILE: DisplayProfile = {
  calm: false,
  maxNodes: Number.POSITIVE_INFINITY,
  labelBudget: 140,
  travelScale: 1,
  shotsPerEdge: 24,
  shotsGlobal: 800,
  flowMaxDots: 10,
  flowCycleScale: 1,
};

export const CALM_PROFILE: DisplayProfile = {
  calm: true,
  maxNodes: 120,
  labelBudget: 30,
  travelScale: 2.2,
  shotsPerEdge: 6,
  shotsGlobal: 160,
  flowMaxDots: 4,
  flowCycleScale: 2,
};

export const CALM_MAX_WIDTH = 768;

/** Whether calm mode applies for this URL query and viewport width. */
export function calmFor(search: string, viewportWidth: number): boolean {
  const flag = new URLSearchParams(search).get('calm');
  if (flag === '1' || flag === 'true') return true;
  if (flag === '0' || flag === 'false') return false;
  // 0 means no real viewport (tests, headless pre-layout): use the normal display.
  return viewportWidth > 0 && viewportWidth <= CALM_MAX_WIDTH;
}

export function profileFor(search: string, viewportWidth: number): DisplayProfile {
  return calmFor(search, viewportWidth) ? CALM_PROFILE : NORMAL_PROFILE;
}

/** The profile for the current page; re-evaluated on resize / rotation. */
export function displayProfile(): DisplayProfile {
  if (typeof window === 'undefined') return NORMAL_PROFILE;
  return profileFor(window.location?.search ?? '', window.innerWidth ?? 0);
}
