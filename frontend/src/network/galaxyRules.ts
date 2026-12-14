/**
 * Groups cloud tests into galaxies around each target network.
 * Distance counts distinct networks from the target back toward the agent.
 * The galaxy that reaches a network in the fewest hops claims it.
 */

export type Measurement = 'delay' | 'jitter' | 'loss';

export type DetailLevel = 'far' | 'middle' | 'close';

export type CloudTestRecord = {
  testId: string;
  targetAddress: string;
  targetNetwork: string;
  targetLabel: string;
  path: string[];
  delayMs: number | null;
  jitterMs: number | null;
  lossPercent: number | null;
  bgpPath: string | null;
  bgpPrefix: string | null;
  bgpMonitor: string | null;
};

export type GalaxyGroup = {
  id: string;
  label: string;
  networks: string[];
  addresses: string[];
  measurement: number | null;
  color: string | null;
  bgpPaths: { path: string; prefix: string | null; monitor: string | null }[];
};

/** Camera distance, in three.js units, at or beyond which detail is name and color only. */
export const DETAIL_FAR_DISTANCE = 40;

/** Camera distance at or beyond which detail is name plus measurement, until the far threshold. */
export const DETAIL_MIDDLE_DISTANCE = 18;

const AWS_ASNS = new Set(['7224', '8987', '9059', '10124', '14618', '16509', '19047', '38895']);
const AZURE_ASNS = new Set(['6584', '8068', '8069', '8070', '8071', '8075', '12076', '35106']);
const GOOGLE_CLOUD_ASNS = new Set(['15169', '19527', '36040', '36492', '43515', '45566', '139190', '396982']);

const MEASUREMENT_STOPS: Record<Measurement, { readonly mid: number; readonly high: number }> = {
  delay: { mid: 150, high: 300 },
  jitter: { mid: 30, high: 60 },
  loss: { mid: 1, high: 5 },
};

type GalaxyDraft = {
  id: string;
  records: CloudTestRecord[];
  distances: Map<string, number>;
  order: string[];
};

export function buildGalaxies(
  records: readonly CloudTestRecord[],
  distance: number,
  measurement: Measurement,
  protectedNetworks?: ReadonlySet<string>,
): { groups: GalaxyGroup[]; claimed: Map<string, string>; local: string[] } {
  const drafts = collectDrafts(records, reachableDistance(distance));
  const { claimed, local } = resolveClaims(drafts, protectedNetworks);
  const groups = [...drafts.values()].map(draft => toGroup(draft, claimed, measurement));
  groups.sort((left, right) => byText(left.label, right.label) || byText(left.id, right.id));
  return { groups, claimed, local };
}

export function measurementColor(measurement: Measurement, value: number | null): string | null {
  if (value === null || Number.isNaN(value)) return null;
  const hue = hueFor(value, MEASUREMENT_STOPS[measurement]);
  return `hsl(${Math.round(hue)}, 85%, 52%)`;
}

export function detailLevel(cameraDistance: number): DetailLevel {
  if (cameraDistance >= DETAIL_FAR_DISTANCE) return 'far';
  if (cameraDistance >= DETAIL_MIDDLE_DISTANCE) return 'middle';
  return 'close';
}

function collectDrafts(records: readonly CloudTestRecord[], radius: number): Map<string, GalaxyDraft> {
  const drafts = new Map<string, GalaxyDraft>();
  for (const record of records) {
    let draft = drafts.get(record.targetNetwork);
    if (!draft) {
      draft = { id: record.targetNetwork, records: [], distances: new Map(), order: [] };
      drafts.set(record.targetNetwork, draft);
    }
    draft.records.push(record);
    const expanded = distinctFromTarget(record.path, record.targetNetwork);
    for (let hop = 0; hop < expanded.length && hop <= radius; hop += 1) {
      const network = expanded[hop];
      const known = draft.distances.get(network);
      if (known === undefined) {
        draft.distances.set(network, hop);
        draft.order.push(network);
      } else if (hop < known) {
        draft.distances.set(network, hop);
      }
    }
  }
  return drafts;
}

/**
 * Networks from the target backward. The index is the distance from the target.
 * An AS already counted is skipped, including consecutive router hops in one AS.
 * An empty path, or a path that does not end at the target, still starts at the target.
 */
function distinctFromTarget(path: readonly string[], targetNetwork: string): string[] {
  const ordered: string[] = [];
  const seen = new Set<string>();
  const consider = (network: string) => {
    if (seen.has(network)) return;
    seen.add(network);
    ordered.push(network);
  };

  if (path.length === 0 || path[path.length - 1] !== targetNetwork) consider(targetNetwork);
  for (let index = path.length - 1; index >= 0; index -= 1) consider(path[index]);
  return ordered;
}

function resolveClaims(
  drafts: ReadonlyMap<string, GalaxyDraft>,
  protectedNetworks: ReadonlySet<string> | undefined,
): { claimed: Map<string, string>; local: string[] } {
  const contenders = new Map<string, { id: string; distance: number }[]>();
  for (const draft of drafts.values()) {
    for (const [network, hop] of draft.distances) {
      const entry = { id: draft.id, distance: hop };
      const existing = contenders.get(network);
      if (existing) existing.push(entry);
      else contenders.set(network, [entry]);
    }
  }

  const claimed = new Map<string, string>();
  const local: string[] = [];
  for (const [network, entries] of contenders) {
    if (protectedNetworks?.has(network)) {
      local.push(network);
      continue;
    }
    const best = entries.reduce((min, entry) => Math.min(min, entry.distance), entries[0].distance);
    const winners = entries.filter(entry => entry.distance === best);
    if (winners.length === 1) claimed.set(network, winners[0].id);
    else local.push(network);
  }
  local.sort();
  return { claimed, local };
}

function toGroup(draft: GalaxyDraft, claimed: ReadonlyMap<string, string>, measurement: Measurement): GalaxyGroup {
  const value = highestMeasurement(draft.records, measurement);
  return {
    id: draft.id,
    label: labelFor(draft.id, draft.records),
    networks: claimedNetworks(draft, claimed),
    addresses: distinctAddresses(draft.records),
    measurement: value,
    color: measurementColor(measurement, value),
    bgpPaths: distinctBgpPaths(draft.records),
  };
}

function claimedNetworks(draft: GalaxyDraft, claimed: ReadonlyMap<string, string>): string[] {
  const owned = draft.order.filter(network => claimed.get(network) === draft.id);
  owned.sort((left, right) => (draft.distances.get(left) ?? 0) - (draft.distances.get(right) ?? 0));
  return owned;
}

function labelFor(targetNetwork: string, records: readonly CloudTestRecord[]): string {
  for (const record of records) {
    if (record.targetLabel !== '') return record.targetLabel;
  }
  return networkLabel(targetNetwork, targetNetwork);
}

export function networkLabel(asn: string, fallback: string): string {
  if (AWS_ASNS.has(asn)) return 'AWS';
  if (AZURE_ASNS.has(asn)) return 'Azure';
  if (GOOGLE_CLOUD_ASNS.has(asn)) return 'Google Cloud';
  return fallback;
}

function distinctAddresses(records: readonly CloudTestRecord[]): string[] {
  const addresses: string[] = [];
  const seen = new Set<string>();
  for (const record of records) {
    if (seen.has(record.targetAddress)) continue;
    seen.add(record.targetAddress);
    addresses.push(record.targetAddress);
  }
  return addresses;
}

function distinctBgpPaths(records: readonly CloudTestRecord[]): GalaxyGroup['bgpPaths'] {
  const paths: GalaxyGroup['bgpPaths'] = [];
  const seen = new Set<string>();
  for (const record of records) {
    if (record.bgpPath === null || seen.has(record.bgpPath)) continue;
    seen.add(record.bgpPath);
    paths.push({ path: record.bgpPath, prefix: record.bgpPrefix, monitor: record.bgpMonitor });
  }
  return paths;
}

function highestMeasurement(records: readonly CloudTestRecord[], measurement: Measurement): number | null {
  let highest: number | null = null;
  for (const record of records) {
    const value = readMeasurement(record, measurement);
    if (value === null || !Number.isFinite(value)) continue;
    if (highest === null || value > highest) highest = value;
  }
  return highest;
}

function readMeasurement(record: CloudTestRecord, measurement: Measurement): number | null {
  switch (measurement) {
    case 'delay':
      return record.delayMs;
    case 'jitter':
      return record.jitterMs;
    case 'loss':
      return record.lossPercent;
    default:
      return assertNever(measurement);
  }
}

/** Hue 240 at or below 0, 120 at the halfway stop, 0 at or above the high stop. */
function hueFor(value: number, stops: { readonly mid: number; readonly high: number }): number {
  if (value <= 0) return 240;
  if (value >= stops.high) return 0;
  if (value <= stops.mid) return 240 - (120 * value) / stops.mid;
  return 120 - (120 * (value - stops.mid)) / (stops.high - stops.mid);
}

function reachableDistance(distance: number): number {
  if (!Number.isFinite(distance) || distance <= 0) return 0;
  return Math.floor(distance);
}

function byText(left: string, right: string): number {
  if (left < right) return -1;
  if (left > right) return 1;
  return 0;
}

function assertNever(value: never): never {
  throw new Error(`Unexpected measurement: ${String(value)}`);
}
