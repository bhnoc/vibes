import { isExternalIPv4, type GeoInfo } from '../utils/geoLookup';
import type { Node } from '../stores/networkStore';
import { networkLabel, type GalaxyGroup } from './galaxyRules';

/** Enrich measured groups with observed endpoints and include unmeasured WAN networks. */
export function combineGalaxies(
  measured: readonly GalaxyGroup[],
  nodes: readonly Pick<Node, 'id' | 'networkIdentity'>[],
  geoFor: (id: string) => Pick<GeoInfo, 'asn' | 'asName'> | null,
): GalaxyGroup[] {
  const groups = new Map(measured.map(group => [group.id, { ...group, addresses: [...group.addresses] }]));
  const knownAddresses = new Set(measured.flatMap(group => group.addresses));
  const ownerByAsn = new Map(measured.flatMap(group => group.networks.map(asn => [asn, group.id] as const)));

  for (const { id, networkIdentity } of nodes) {
    if (knownAddresses.has(id) || !isExternalIPv4(id)) continue;
    if (networkIdentity.kind === 'team') continue;
    if (networkIdentity.kind === 'infrastructure' && networkIdentity.category !== 'wan') continue;

    const geo = geoFor(id);
    const asn = /^AS(\d+)$/i.exec(geo?.asn ?? '')?.[1];
    const groupId = asn ? ownerByAsn.get(asn) ?? asn : 'wan:unknown';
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
    group.addresses.push(id);
    knownAddresses.add(id);
  }

  return [...groups.values()].sort((a, b) => a.label.localeCompare(b.label) || a.id.localeCompare(b.id));
}
