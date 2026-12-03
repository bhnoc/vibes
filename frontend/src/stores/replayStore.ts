import { create } from 'zustand';

/**
 * Archive-replay picker state: the curated preset menu from
 * GET /api/replay/patterns, plus the only two things a client is permitted to
 * choose — which preset, and how fast.
 *
 * SECURITY: the permitted client authority is deliberately narrow (docs/REPLAY.md).
 * `replay`, `pattern` and `replay_speed` are the ONLY query parameters this module
 * may ever put on /ws.
 *   - Archive paths (`replay_dir`, `replay_file`, `replay_path`, `replay_paths`,
 *     `archive`, `archive_dir`) are refused with 403 by the server on every host,
 *     lockdown or not, because a client-named path is arbitrary server-side file
 *     disclosure. They are never built here.
 *   - Capture-source selectors (`interface`, `dumpcap`, `netflow`, `pcap`) were
 *     removed from this bundle entirely rather than gated, so the strings are not
 *     in the JS for anyone to read out and hand-craft.
 * Do not add a parameter to buildReplayWsUrl. Caddy runs a default-deny query
 * allow-list on /ws so an unlisted one would be refused at the edge anyway, but the
 * app must be correct independently of the proxy.
 */

/** Severity ordering the picker groups by. Matches hot-patterns.json. */
export type ReplaySeverity = 'suspicious' | 'notable' | 'info';

/**
 * One curated preset, as served by GET /api/replay/patterns. Field names are the
 * Go json tags on capture.HotPattern — snake_case, not camelCase.
 *
 * `filter` is deliberately absent: the server includes it so a UI *could* show
 * what a preset selects, but it is only ever interpreted server-side and reading
 * it here would invite the mistake of trying to send one.
 */
export interface HotPattern {
  id: string;
  title: string;
  description?: string;
  category?: string;
  severity: ReplaySeverity | string;
  /** Record count measured when the preset was built from the archive. */
  expected_records?: number;
  expected_nodes?: number;
  evidence?: string;
  replay_hint?: string;
}

/** The /api/replay/patterns response. */
export interface ReplayCatalog {
  /** False on any host started without -replay-dir / -replay-file. */
  available: boolean;
  archive_files: number;
  default_speed: number;
  max_speed: number;
  patterns: HotPattern[];
}

/**
 * The `replay` sub-object of the WebSocket mode message.
 *
 * Present (non-empty) only when the capture mode is syslog_replay; the server
 * sends `{}` otherwise, which normalizeReplayModeInfo() flattens to null.
 */
export interface ReplayModeInfo {
  speed?: number;
  files?: number;
  filtered?: boolean;
  archive_start?: string;
  loop?: boolean;
  pattern_id?: string;
  pattern_title?: string;
  pattern_severity?: string;
}

/** Slow motion floor; mirrors replayMinSpeed in internal/capture/syslog_replay.go. */
export const REPLAY_MIN_SPEED = 0.01;

/**
 * Server flag defaults (-replay-speed / -replay-max-speed), used only if the API
 * response omits them. Client-side clamping is UX — it keeps the control honest
 * about what will happen — not security: the server clamps authoritatively, twice.
 */
export const REPLAY_DEFAULT_SPEED_FALLBACK = 60;
export const REPLAY_MAX_SPEED_FALLBACK = 500;

/**
 * Clamp a requested playback multiplier into [REPLAY_MIN_SPEED, maxSpeed].
 *
 * Returns null for anything unusable (blank input, NaN, zero, negative), meaning
 * "send no replay_speed and let the server's -replay-speed default apply". That is
 * better than substituting a guess, because the server default is the one number
 * the operator actually configured.
 */
export function clampReplaySpeed(
  value: number | null | undefined,
  maxSpeed: number,
): number | null {
  if (value === null || value === undefined || !Number.isFinite(value) || value <= 0) {
    return null;
  }
  // Mirrors the server: a non-positive max is treated as 1.0 rather than as
  // "unlimited", so a misconfigured ceiling can never widen what we request.
  const max = Number.isFinite(maxSpeed) && maxSpeed > 0 ? maxSpeed : 1.0;
  if (value > max) return max;
  if (value < REPLAY_MIN_SPEED) return REPLAY_MIN_SPEED;
  return value;
}

/**
 * Build the replay capture-selector URL.
 *
 * The full set of parameters this function may emit is {replay, pattern,
 * replay_speed} — see the security note at the top of this file. URLSearchParams
 * percent-encodes the preset id, so an id containing `&interface=eth0` becomes one
 * opaque `pattern` value rather than a second parameter.
 */
export function buildReplayWsUrl(
  wsBase: string,
  patternId: string | null,
  speed: number | null,
): string {
  const params = new URLSearchParams({ replay: '1' });
  // Omitted for a whole-archive replay. Never sent as an empty string: `pattern=`
  // with no id is not the same request as no pattern at all.
  if (patternId) params.set('pattern', patternId);
  if (speed !== null && speed !== undefined) params.set('replay_speed', String(speed));
  return `${wsBase}/ws?${params.toString()}`;
}

/**
 * Whether the picker may render at all.
 *
 * False is the NORMAL case in production: that deployment runs live syslog with no
 * -replay-dir, so `available` is false and the control must not exist — not be
 * disabled, not be empty, not be there. A failed or missing catalog fetch lands
 * here too (catalog stays null), so a replay outage can never break the live UI.
 *
 * A host with an archive but no -hot-patterns is still visible: replay works, the
 * preset list is just empty, and the whole-archive option remains functional.
 */
export function replayPickerVisible(catalog: ReplayCatalog | null): boolean {
  return catalog?.available === true;
}

/**
 * Normalize the mode message's `replay` field. The server sends `{}` for every
 * non-replay capture, so an empty object means "not replaying" and must not be
 * mistaken for "replaying, details unknown".
 */
export function normalizeReplayModeInfo(raw: unknown): ReplayModeInfo | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const info = raw as ReplayModeInfo;
  if (Object.keys(info).length === 0) return null;
  return info;
}

/**
 * The playback multiplier to display.
 *
 * Read it from the `replay` sub-object, NEVER from the mode message's top-level
 * `replaySpeed`. That field carries the unrelated PCAP `-speed` flag (default 1.0),
 * so it reported "1x" while the archive actually ran at 200x and both the clock and
 * the progress readout were wrong. `replay.speed` was added to fix exactly that.
 */
export function replayDisplaySpeed(info: ReplayModeInfo | null): number | null {
  const s = info?.speed;
  return typeof s === 'number' && Number.isFinite(s) && s > 0 ? s : null;
}

const SEVERITY_RANK: Record<string, number> = { suspicious: 0, notable: 1, info: 2 };

/**
 * Presets in reading order: most suspicious first, then by measured record count
 * descending inside each severity. An operator scanning the menu should meet the
 * distributed port scan before the DNS baseline.
 */
export function sortPatternsBySeverity(patterns: HotPattern[]): HotPattern[] {
  return [...patterns].sort((a, b) => {
    const rank =
      (SEVERITY_RANK[a.severity] ?? 99) - (SEVERITY_RANK[b.severity] ?? 99);
    if (rank !== 0) return rank;
    return (b.expected_records ?? 0) - (a.expected_records ?? 0);
  });
}

export interface ReplayState {
  /** Null until a successful fetch; stays null if the menu is unreachable. */
  catalog: ReplayCatalog | null;
  loading: boolean;
  loadError: string | null;
  /** True once the viewer has chosen to watch history instead of the live source. */
  active: boolean;
  /** Chosen preset, or null for the whole archive. */
  patternId: string | null;
  /** Chosen multiplier, or null to use the server's -replay-speed default. */
  speed: number | null;
  loadCatalog: (apiBase?: string) => Promise<void>;
  selectPattern: (patternId: string | null) => void;
  setSpeed: (speed: number | null) => void;
  backToLive: () => void;
}

export const useReplayStore = create<ReplayState>((set, get) => ({
  catalog: null,
  loading: false,
  loadError: null,
  active: false,
  patternId: null,
  speed: null,

  loadCatalog: async (apiBase = '') => {
    set({ loading: true, loadError: null });
    try {
      // Relative by default so the menu is fetched from whichever host:port served
      // this page — same reasoning as the WebSocket URL in App.tsx, which
      // deliberately ignores VITE_BACKEND_HOST.
      const res = await fetch(`${apiBase}/api/replay/patterns`, {
        headers: { Accept: 'application/json' },
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const body: any = await res.json();
      set({
        catalog: {
          // Strict equality: a missing field must read as "no archive", never as
          // truthy-ish "maybe".
          available: body?.available === true,
          archive_files: typeof body?.archive_files === 'number' ? body.archive_files : 0,
          default_speed:
            typeof body?.default_speed === 'number' && body.default_speed > 0
              ? body.default_speed
              : REPLAY_DEFAULT_SPEED_FALLBACK,
          max_speed:
            typeof body?.max_speed === 'number' && body.max_speed > 0
              ? body.max_speed
              : REPLAY_MAX_SPEED_FALLBACK,
          // The server never sends null here, but a UI that crashes on one would
          // take the whole live dashboard down with it.
          patterns: Array.isArray(body?.patterns) ? body.patterns : [],
        },
        loading: false,
      });
    } catch (err) {
      // The live UI must be unaffected by a replay-menu failure: leave catalog
      // null so replayPickerVisible() is false and nothing renders.
      set({ catalog: null, loading: false, loadError: (err as Error).message });
    }
  },

  // No client-side id validation: only catalog ids are ever offered, and an
  // unknown id is a 404 server-side rather than a fall-through to an empty filter,
  // so a stale menu fails loudly instead of replaying the entire archive.
  selectPattern: (patternId) => set({ active: true, patternId }),

  setSpeed: (speed) => set({ speed: clampReplaySpeed(speed, get().catalog?.max_speed ?? REPLAY_MAX_SPEED_FALLBACK) }),

  // Back to the default source. Clears the preset too, so re-enabling replay does
  // not silently resume a pattern the viewer has forgotten they picked.
  backToLive: () => set({ active: false, patternId: null }),
}));
