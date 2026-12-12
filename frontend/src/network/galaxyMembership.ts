import type { NetworkIdentity } from './networkIdentity';
import {
  buildGalaxies,
  type CloudTestRecord,
  type GalaxyGroup,
  type Measurement,
} from './galaxyRules';
import { getGeo } from '../utils/geoLookup';

export type GalaxyMembership = {
  readonly claimed: ReadonlyMap<string, string>;
  readonly addressGroup: ReadonlyMap<string, string>;
  readonly labels: ReadonlyMap<string, string>;
};

const empty: GalaxyMembership = {
  claimed: new Map(),
  addressGroup: new Map(),
  labels: new Map(),
};

let current: GalaxyMembership = empty;
let liveRecords: readonly CloudTestRecord[] = [];
let liveDistance = 0;
let liveMeasurement: Measurement = 'delay';
let liveGroups: readonly GalaxyGroup[] = [];
const listeners = new Set<() => void>();

function apply(records: readonly CloudTestRecord[], distance: number, measurement: Measurement): void {
  liveRecords = records;
  liveDistance = distance;
  liveMeasurement = measurement;
  const built = buildGalaxies(records, distance, measurement);
  liveGroups = built.groups;
  const addressGroup = new Map<string, string>();
  const labels = new Map<string, string>();
  for (const group of built.groups) {
    labels.set(group.id, group.label);
    for (const address of group.addresses) {
      if (!addressGroup.has(address)) addressGroup.set(address, group.id);
    }
  }
  current = { claimed: built.claimed, addressGroup, labels };
  listeners.forEach(listener => listener());
}

export type GalaxySnapshot = {
  readonly records: readonly CloudTestRecord[];
  readonly groups: readonly GalaxyGroup[];
  readonly distance: number;
  readonly measurement: Measurement;
};

export function galaxySnapshot(): GalaxySnapshot {
  return { records: liveRecords, groups: liveGroups, distance: liveDistance, measurement: liveMeasurement };
}

export function subscribeGalaxyMembership(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function membershipFrom(
  records: readonly CloudTestRecord[],
  distance: number,
  measurement: Measurement,
): GalaxyMembership {
  const built = buildGalaxies(records, distance, measurement);
  const addressGroup = new Map<string, string>();
  const labels = new Map<string, string>();
  for (const group of built.groups) {
    labels.set(group.id, group.label);
    for (const address of group.addresses) {
      if (!addressGroup.has(address)) addressGroup.set(address, group.id);
    }
  }
  return { claimed: built.claimed, addressGroup, labels };
}

/** Replace the tests the map groups by. An empty list groups nothing. */
export function publishCloudTests(
  records: readonly CloudTestRecord[],
  distance: number,
  measurement: Measurement = 'delay',
): void {
  apply(records, distance, measurement);
}

export function setGalaxyDistance(distance: number): void {
  apply(liveRecords, distance, liveMeasurement);
}

export function setGalaxyMeasurement(measurement: Measurement): void {
  apply(liveRecords, liveDistance, measurement);
}

export function clearCloudTests(): void {
  apply([], 0, 'delay');
}

export function groupIdFor(
  node: { id: string; networkIdentity: NetworkIdentity },
  membership: GalaxyMembership,
  asnOf: (id: string) => string | null,
): string | null {
  if (node.networkIdentity.kind === 'team' || node.networkIdentity.kind === 'infrastructure') {
    return null;
  }
  const byAddress = membership.addressGroup.get(node.id);
  if (byAddress) return byAddress;
  const asn = normalizeAsn(asnOf(node.id));
  if (!asn) return null;
  return membership.claimed.get(asn) ?? null;
}

export function clusterKeyForMembership(
  node: { id: string; networkIdentity: NetworkIdentity },
  membership: GalaxyMembership,
  asnOf: (id: string) => string | null,
): string {
  const group = groupIdFor(node, membership, asnOf);
  if (!group) return node.networkIdentity.groupKey;
  return `galaxy:${group}`;
}

export function liveClusterKey(node: { id: string; networkIdentity: NetworkIdentity }): string {
  return clusterKeyForMembership(node, current, asnFromGeo);
}

export function liveGalaxyLabel(node: { id: string; networkIdentity: NetworkIdentity }): string | null {
  const group = groupIdFor(node, current, asnFromGeo);
  if (!group) return null;
  return current.labels.get(group) ?? group;
}

function asnFromGeo(id: string): string | null {
  return getGeo(id)?.asn ?? null;
}

function normalizeAsn(value: string | null): string | null {
  if (!value) return null;
  const digits = value.replace(/\D/g, '');
  return digits.length > 0 ? digits : null;
}
