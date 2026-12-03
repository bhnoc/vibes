import { describe, it, expect, beforeEach, vi, afterEach } from 'vitest';
import {
  useReplayStore,
  buildReplayWsUrl,
  clampReplaySpeed,
  replayPickerVisible,
  normalizeReplayModeInfo,
  replayDisplaySpeed,
  sortPatternsBySeverity,
  REPLAY_MIN_SPEED,
  REPLAY_MAX_SPEED_FALLBACK,
  REPLAY_DEFAULT_SPEED_FALLBACK,
  HotPattern,
} from './replayStore';

// Guards the replay picker's two standing constraints (docs/REPLAY.md):
//
//   1. The picker must not exist on a host without an archive. `available:false`
//      is the NORMAL production case — noc.hope.net runs live syslog with no
//      -replay-dir — so a rendered-but-dead control there is a defect, and a
//      failed catalog fetch must not degrade the live dashboard either.
//   2. `replay`, `pattern`, `replay_speed` are the ONLY parameters the client may
//      put on /ws. Archive paths (replay_dir/replay_file/replay_path/replay_paths/
//      archive/archive_dir) are 403 server-side on every host because a
//      client-named path is arbitrary file disclosure; capture-source selectors
//      (interface/dumpcap/netflow/pcap) were removed from this bundle entirely.
//      Caddy runs a default-deny query allow-list on /ws, but the app has to be
//      correct without it.

/** Every parameter name that must never appear in a URL this module builds. */
const FORBIDDEN_PARAMS = [
  'interface',
  'dumpcap',
  'netflow',
  'pcap',
  'replay_dir',
  'replay_file',
  'replay_path',
  'replay_paths',
  'archive',
  'archive_dir',
  // The server 400s replay=1&syslog=1 rather than guessing which dataset was
  // meant, so the two selectors must never be combined.
  'syslog',
  'zeek_tcp',
  'speed', // the PCAP -speed flag; distinct from replay_speed
];

const PATTERNS: HotPattern[] = [
  { id: 'dns-baseline', title: 'DNS baseline', severity: 'info', expected_records: 198902 },
  { id: 'telnet-botnet-sweep', title: 'Telnet botnet sweep', severity: 'notable', expected_records: 4153 },
  { id: 'distributed-port-scan-85-217', title: 'Distributed port scan', severity: 'suspicious', expected_records: 4878 },
  { id: 'reverse-dns-24-sweep', title: 'Reverse DNS /24 sweep', severity: 'suspicious', expected_records: 237 },
  { id: 'adb-retry-storm', title: 'ADB retry storm', severity: 'notable', expected_records: 3561 },
];

const catalog = (over: Partial<Parameters<typeof replayPickerVisible>[0] & object> = {}) => ({
  available: true,
  archive_files: 4,
  default_speed: 60,
  max_speed: 500,
  patterns: PATTERNS,
  ...over,
});

const resetStore = () =>
  useReplayStore.setState({
    catalog: null,
    loading: false,
    loadError: null,
    active: false,
    patternId: null,
    speed: null,
  });

describe('replayPickerVisible', () => {
  beforeEach(resetStore);

  it('hides the picker when the server reports available:false', () => {
    // The production deployment. A dead control here is the defect being prevented.
    expect(replayPickerVisible(catalog({ available: false }))).toBe(false);
  });

  it('hides the picker when the catalog was never fetched', () => {
    expect(replayPickerVisible(null)).toBe(false);
  });

  it('shows the picker only on a host with an archive', () => {
    expect(replayPickerVisible(catalog())).toBe(true);
  });

  it('still shows the picker when the archive has no presets loaded', () => {
    // -replay-dir without -hot-patterns: replay works, only the menu is empty, and
    // the whole-archive option must stay reachable.
    expect(replayPickerVisible(catalog({ patterns: [] }))).toBe(true);
  });
});

describe('buildReplayWsUrl', () => {
  it('always marks the request as replay', () => {
    const url = new URL(buildReplayWsUrl('ws://noc.hope.net', null, null));
    expect(url.pathname).toBe('/ws');
    expect(url.searchParams.get('replay')).toBe('1');
  });

  it('sends the selected preset id as pattern', () => {
    const url = new URL(buildReplayWsUrl('ws://noc.hope.net', 'telnet-botnet-sweep', null));
    expect(url.searchParams.get('pattern')).toBe('telnet-botnet-sweep');
    expect(url.search).toBe('?replay=1&pattern=telnet-botnet-sweep');
  });

  it('sends replay_speed only when a speed was picked', () => {
    expect(buildReplayWsUrl('ws://h', 'dns-baseline', null)).toBe('ws://h/ws?replay=1&pattern=dns-baseline');
    expect(buildReplayWsUrl('ws://h', 'dns-baseline', 300)).toBe(
      'ws://h/ws?replay=1&pattern=dns-baseline&replay_speed=300',
    );
  });

  it('omits pattern entirely for a whole-archive replay', () => {
    // `pattern=` with an empty value is not the same request as no pattern; the
    // server would treat it as no filter, which is only correct if asked for.
    const url = buildReplayWsUrl('ws://h', null, 60);
    expect(url).toBe('ws://h/ws?replay=1&replay_speed=60');
    expect(url).not.toContain('pattern=');
  });

  it('emits nothing but replay, pattern and replay_speed', () => {
    const url = new URL(buildReplayWsUrl('ws://noc.hope.net', 'dns-baseline', 300));
    expect([...url.searchParams.keys()].sort()).toEqual(['pattern', 'replay', 'replay_speed']);
  });

  it('never emits a capture-source or archive-path parameter', () => {
    for (const patternId of [null, 'dns-baseline', 'distributed-port-scan-85-217']) {
      for (const speed of [null, 1, 500]) {
        const url = new URL(buildReplayWsUrl('ws://noc.hope.net', patternId, speed));
        for (const forbidden of FORBIDDEN_PARAMS) {
          expect(url.searchParams.has(forbidden)).toBe(false);
        }
      }
    }
  });

  it('refuses to let a malicious preset id smuggle in a second parameter', () => {
    // A pattern id is server-supplied today, but it reaches a URL, so it is encoded
    // rather than interpolated. This asserts the encoding, not the trust.
    const url = new URL(
      buildReplayWsUrl('ws://noc.hope.net', 'dns-baseline&interface=eth0&replay_file=/etc/passwd', null),
    );
    expect([...url.searchParams.keys()].sort()).toEqual(['pattern', 'replay']);
    expect(url.searchParams.has('interface')).toBe(false);
    expect(url.searchParams.has('replay_file')).toBe(false);
    // The whole thing arrives as one opaque id, which the server 404s.
    expect(url.searchParams.get('pattern')).toBe('dns-baseline&interface=eth0&replay_file=/etc/passwd');
  });
});

describe('clampReplaySpeed', () => {
  // Client-side clamping is UX — it keeps the readout honest about what will
  // happen. The server clamps authoritatively (twice), so this is not a control.
  it('passes an in-range speed through unchanged', () => {
    expect(clampReplaySpeed(200, 500)).toBe(200);
    expect(clampReplaySpeed(1, 500)).toBe(1);
  });

  it('clamps down to the API-reported max_speed', () => {
    expect(clampReplaySpeed(5000, 500)).toBe(500);
    expect(clampReplaySpeed(501, 500)).toBe(500);
  });

  it('honours a lower max_speed from a differently-configured server', () => {
    expect(clampReplaySpeed(400, 60)).toBe(60);
  });

  it('clamps up to the slow-motion floor', () => {
    // One preset is a one-second reverse-DNS sweep that needs 0.1x to be visible,
    // so sub-1x is legitimate — but 0 would stall playback.
    expect(clampReplaySpeed(0.001, 500)).toBe(REPLAY_MIN_SPEED);
    expect(clampReplaySpeed(0.1, 500)).toBe(0.1);
  });

  it('returns null for unusable input so the server default applies', () => {
    // Substituting a guess here would override the number the operator actually
    // configured with -replay-speed.
    expect(clampReplaySpeed(null, 500)).toBeNull();
    expect(clampReplaySpeed(undefined, 500)).toBeNull();
    expect(clampReplaySpeed(NaN, 500)).toBeNull();
    expect(clampReplaySpeed(0, 500)).toBeNull();
    expect(clampReplaySpeed(-5, 500)).toBeNull();
    expect(clampReplaySpeed(Infinity, 500)).toBeNull();
  });

  it('treats a non-positive max as 1.0 rather than as unlimited', () => {
    // A misconfigured ceiling must never widen what the client asks for.
    expect(clampReplaySpeed(300, 0)).toBe(1.0);
    expect(clampReplaySpeed(300, -1)).toBe(1.0);
    expect(clampReplaySpeed(300, NaN)).toBe(1.0);
  });

  it('never produces a speed the URL builder would send above the max', () => {
    for (const requested of [-1, 0, 0.001, 1, 59, 60, 499, 500, 501, 1e9]) {
      const clamped = clampReplaySpeed(requested, 500);
      if (clamped === null) continue;
      expect(clamped).toBeLessThanOrEqual(500);
      expect(clamped).toBeGreaterThanOrEqual(REPLAY_MIN_SPEED);
      const url = new URL(buildReplayWsUrl('ws://h', 'dns-baseline', clamped));
      expect(Number(url.searchParams.get('replay_speed'))).toBeLessThanOrEqual(500);
    }
  });
});

describe('normalizeReplayModeInfo', () => {
  it('treats the empty object the server sends for live sources as not replaying', () => {
    // The mode message always carries a `replay` key; `{}` means "not a replay",
    // not "replaying, details unknown".
    expect(normalizeReplayModeInfo({})).toBeNull();
    expect(normalizeReplayModeInfo(undefined)).toBeNull();
    expect(normalizeReplayModeInfo(null)).toBeNull();
    expect(normalizeReplayModeInfo('syslog_replay')).toBeNull();
  });

  it('keeps a populated replay sub-object', () => {
    const info = normalizeReplayModeInfo({ speed: 200, pattern_id: 'telnet-botnet-sweep' });
    expect(info?.speed).toBe(200);
    expect(info?.pattern_id).toBe('telnet-botnet-sweep');
  });
});

describe('replayDisplaySpeed', () => {
  it('reads the speed from the replay sub-object', () => {
    expect(replayDisplaySpeed({ speed: 200 })).toBe(200);
  });

  it('ignores the top-level replaySpeed field entirely', () => {
    // The bug this replaces: `replaySpeed` carries the unrelated PCAP -speed flag
    // (default 1.0), so the UI said 1x while the archive ran at 200x and both the
    // clock and the progress readout were wrong.
    const modeMessage = { type: 'mode', mode: 'syslog_replay', replaySpeed: 1.0, replay: { speed: 200 } };
    const info = normalizeReplayModeInfo(modeMessage.replay);
    expect(replayDisplaySpeed(info)).toBe(200);
    expect(replayDisplaySpeed(info)).not.toBe(modeMessage.replaySpeed);
  });

  it('returns null rather than a wrong number when the speed is missing', () => {
    expect(replayDisplaySpeed(null)).toBeNull();
    expect(replayDisplaySpeed({})).toBeNull();
    expect(replayDisplaySpeed({ speed: 0 })).toBeNull();
  });
});

describe('sortPatternsBySeverity', () => {
  it('puts suspicious presets first and info last', () => {
    const order = sortPatternsBySeverity(PATTERNS).map(p => p.severity);
    expect(order).toEqual(['suspicious', 'suspicious', 'notable', 'notable', 'info']);
  });

  it('orders by measured record count within a severity', () => {
    const ids = sortPatternsBySeverity(PATTERNS)
      .filter(p => p.severity === 'suspicious')
      .map(p => p.id);
    expect(ids).toEqual(['distributed-port-scan-85-217', 'reverse-dns-24-sweep']);
  });

  it('does not mutate the caller\'s array', () => {
    const input = [...PATTERNS];
    sortPatternsBySeverity(input);
    expect(input.map(p => p.id)).toEqual(PATTERNS.map(p => p.id));
  });

  it('keeps a preset with an unrecognised severity in the list', () => {
    // Dropping one would hide part of the menu after a hot-patterns.json edit, and
    // an unreachable preset is indistinguishable from a missing one.
    const withOdd = [...PATTERNS, { id: 'x', title: 'X', severity: 'catastrophic' }];
    expect(sortPatternsBySeverity(withOdd).map(p => p.id)).toContain('x');
  });
});

describe('useReplayStore.loadCatalog', () => {
  const originalFetch = globalThis.fetch;

  beforeEach(resetStore);
  afterEach(() => {
    globalThis.fetch = originalFetch;
    vi.restoreAllMocks();
  });

  const mockFetch = (body: unknown, ok = true, status = 200) => {
    const fn = vi.fn(async () => ({ ok, status, json: async () => body })) as unknown as typeof fetch;
    globalThis.fetch = fn;
    return fn as unknown as ReturnType<typeof vi.fn>;
  };

  it('fetches /api/replay/patterns relative to the serving host', async () => {
    const fn = mockFetch(catalog());
    await useReplayStore.getState().loadCatalog();
    expect(fn).toHaveBeenCalledWith('/api/replay/patterns', expect.anything());
    expect(useReplayStore.getState().catalog?.available).toBe(true);
    expect(useReplayStore.getState().catalog?.patterns).toHaveLength(PATTERNS.length);
  });

  it('records available:false without hiding the failure as an error', async () => {
    mockFetch(catalog({ available: false, archive_files: 0, patterns: [] }));
    await useReplayStore.getState().loadCatalog();
    const s = useReplayStore.getState();
    expect(s.loadError).toBeNull();
    expect(replayPickerVisible(s.catalog)).toBe(false);
  });

  it('treats a missing available field as no archive', async () => {
    mockFetch({ patterns: [] });
    await useReplayStore.getState().loadCatalog();
    expect(replayPickerVisible(useReplayStore.getState().catalog)).toBe(false);
  });

  it('leaves the picker hidden when the menu is unreachable', async () => {
    // A replay-menu outage must not degrade the live dashboard.
    globalThis.fetch = vi.fn(async () => {
      throw new Error('network down');
    }) as unknown as typeof fetch;
    await useReplayStore.getState().loadCatalog();
    const s = useReplayStore.getState();
    expect(s.catalog).toBeNull();
    expect(replayPickerVisible(s.catalog)).toBe(false);
    expect(s.loadError).toBe('network down');
  });

  it('leaves the picker hidden on a non-200 response', async () => {
    mockFetch({}, false, 500);
    await useReplayStore.getState().loadCatalog();
    expect(useReplayStore.getState().catalog).toBeNull();
  });

  it('survives a null patterns list rather than taking the dashboard down', async () => {
    mockFetch({ available: true, archive_files: 1, patterns: null });
    await useReplayStore.getState().loadCatalog();
    expect(useReplayStore.getState().catalog?.patterns).toEqual([]);
  });

  it('falls back to the documented flag defaults for missing speeds', async () => {
    mockFetch({ available: true, archive_files: 1, patterns: [] });
    await useReplayStore.getState().loadCatalog();
    const c = useReplayStore.getState().catalog!;
    expect(c.default_speed).toBe(REPLAY_DEFAULT_SPEED_FALLBACK);
    expect(c.max_speed).toBe(REPLAY_MAX_SPEED_FALLBACK);
  });
});

// A source-level guard, because buildReplayWsUrl being clean is necessary but not
// sufficient: the constraint is that NOTHING in the bundle constructs one of these
// selectors. The capture-source control plane was deleted rather than gated for
// exactly that reason — a bundled code path is still a URL an attacker can read out
// of the JS and hand-craft — and this test is what keeps it deleted.
describe('bundle contains no capture-source or archive-path selector', () => {
  // Sources read through Vite's glob rather than node:fs — this project has no
  // @types/node, and the glob is resolved at transform time so it needs no runtime
  // filesystem access either.
  const SOURCES = import.meta.glob('../**/*.{ts,tsx}', { query: '?raw', import: 'default', eager: true }) as Record<
    string,
    string
  >;

  // Query-string forms only. Bare words like "interface" are unavoidable in TS and
  // "netflow"/"pcap" appear in legitimate mode labels and comments; what must never
  // exist is code assembling one of these as a parameter.
  const FORBIDDEN_SELECTORS = [
    'interface=',
    'dumpcap=',
    'netflow=',
    'pcap=',
    'replay_dir',
    'replay_file',
    'replay_path',
    'replay_paths',
    'archive=',
    'archive_dir',
  ];

  it('globbed the source tree at all', () => {
    // A glob that silently matched nothing would make every check below vacuous.
    expect(Object.keys(SOURCES).length).toBeGreaterThan(20);
  });

  it.each(FORBIDDEN_SELECTORS)('never builds a %s parameter', selector => {
    const offenders = Object.entries(SOURCES)
      .filter(([path]) => !path.endsWith('replayStore.test.ts')) // this file names them on purpose
      .filter(([, body]) =>
        // Comment lines are excluded: the removal of these selectors is documented
        // at length in App.tsx and SettingsPanel.tsx, and that prose is the point.
        body
          .split('\n')
          .filter(line => !/^\s*(\/\/|\*|\/\*)/.test(line))
          .some(line => line.includes(selector)),
      )
      .map(([path]) => path);
    expect(offenders).toEqual([]);
  });
});

describe('useReplayStore selection', () => {
  beforeEach(() => {
    resetStore();
    useReplayStore.setState({ catalog: catalog() });
  });

  it('activates replay and produces the preset URL when a preset is picked', () => {
    useReplayStore.getState().selectPattern('telnet-botnet-sweep');
    const s = useReplayStore.getState();
    expect(s.active).toBe(true);
    expect(buildReplayWsUrl('ws://noc.hope.net', s.patternId, clampReplaySpeed(s.speed, s.catalog!.max_speed))).toBe(
      'ws://noc.hope.net/ws?replay=1&pattern=telnet-botnet-sweep',
    );
  });

  it('carries the picked speed into the URL', () => {
    useReplayStore.getState().selectPattern('dns-baseline');
    useReplayStore.getState().setSpeed(300);
    const s = useReplayStore.getState();
    expect(buildReplayWsUrl('ws://h', s.patternId, clampReplaySpeed(s.speed, s.catalog!.max_speed))).toBe(
      'ws://h/ws?replay=1&pattern=dns-baseline&replay_speed=300',
    );
  });

  it('clamps a speed typed above the API max as it is stored', () => {
    useReplayStore.getState().setSpeed(99999);
    expect(useReplayStore.getState().speed).toBe(500);
  });

  it('activates a whole-archive replay for a null preset', () => {
    useReplayStore.getState().selectPattern(null);
    const s = useReplayStore.getState();
    expect(s.active).toBe(true);
    expect(s.patternId).toBeNull();
  });

  it('backToLive turns replay off and forgets the preset', () => {
    // Clearing the preset matters: re-enabling replay must not silently resume a
    // pattern the viewer has forgotten they picked.
    useReplayStore.getState().selectPattern('adb-retry-storm');
    useReplayStore.getState().backToLive();
    const s = useReplayStore.getState();
    expect(s.active).toBe(false);
    expect(s.patternId).toBeNull();
  });
});
