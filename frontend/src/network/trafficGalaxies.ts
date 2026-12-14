import { isExternalIPv4, type GeoInfo } from '../utils/geoLookup';
import type { Node } from '../stores/networkStore';
import { networkLabel, type GalaxyGroup } from './galaxyRules';

export const HOSTS_PER_GALAXY = 64;
export const UNKNOWN_WAN_GROUP = 'wan:unknown';

export function geoAsn(geo: Pick<GeoInfo, 'asn'> | null): string | undefined {
  return /^AS(\d+)$/i.exec(geo?.asn ?? '')?.[1];
}

export function isWanHost({ id, networkIdentity }: Pick<Node, 'id' | 'networkIdentity'>): boolean {
  if (networkIdentity.kind === 'team') return false;
  if (networkIdentity.kind === 'infrastructure' && networkIdentity.category !== 'wan') return false;
  return isExternalIPv4(id);
}

/** Enrich measured groups with observed endpoints and include unmeasured WAN networks. */
export function combineGalaxies(
  measured: readonly GalaxyGroup[],
  nodes: readonly Pick<Node, 'id' | 'networkIdentity'>[],
  geoFor: (id: string) => Pick<GeoInfo, 'asn' | 'asName'> | null,
): GalaxyGroup[] {
  const groups = new Map(measured.map(group => [group.id, { ...group, addresses: group.addresses.slice(0, HOSTS_PER_GALAXY) }]));
  const knownAddresses = new Set(measured.flatMap(group => group.addresses));
  const ownerByAsn = new Map(measured.flatMap(group => group.networks.map(asn => [asn, group.id] as const)));

  for (const node of nodes) {
    const { id } = node;
    if (knownAddresses.has(id) || !isWanHost(node)) continue;

    const geo = geoFor(id);
    const asn = geoAsn(geo);
    const groupId = asn ? ownerByAsn.get(asn) ?? asn : UNKNOWN_WAN_GROUP;
    let group = groups.get(groupId);
    if (!group) {
      group = {
        id: groupId,
        label: asn ? networkLabel(asn, geo?.asName || `AS${asn}`) : 'WAN · Unknown network',
        networks: asn ? [asn] : [],
        addresses: [],
        measurement: null,
        color: null,
        bgpPaths: [],
      };
      groups.set(groupId, group);
    }
    if (group.addresses.length >= HOSTS_PER_GALAXY) continue;
    group.addresses.push(id);
    knownAddresses.add(id);
  }

  return [...groups.values()].sort((a, b) => a.label.localeCompare(b.label) || a.id.localeCompare(b.id));
}
