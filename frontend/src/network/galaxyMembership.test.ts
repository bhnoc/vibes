import { describe, expect, it } from 'vitest';
import type { CloudTestRecord } from './galaxyRules';
import {
  clearCloudTests,
  clusterKeyForMembership,
  liveClusterKey,
  liveGalaxyLabel,
  membershipFrom,
  publishCloudTests,
  setGalaxyDistance,
  galaxySnapshot,
} from './galaxyMembership';
import type { NetworkIdentity } from './networkIdentity';

const team: NetworkIdentity = { kind: 'team', teamNumber: 3, rawName: 'team-3', groupKey: 'team-3' };
const infra: NetworkIdentity = { kind: 'infrastructure', category: 'wan', rawName: 'wan', groupKey: 'infrastructure:wan' };
const unmapped: NetworkIdentity = { kind: 'unmapped', groupKey: 'unmapped' };

function record(overrides: Partial<CloudTestRecord> = {}): CloudTestRecord {
  return {
    testId: 't1',
    targetAddress: '3.5.1.1',
    targetNetwork: '16509',
    targetLabel: 'AWS',
    path: ['64512', '16509'],
    delayMs: 40,
    jitterMs: null,
    lossPercent: null,
    bgpPath: null,
    bgpPrefix: null,
    bgpMonitor: null,
    ...overrides,
  };
}

describe('galaxy membership', () => {
  it('keeps team and infrastructure machines in their own groups', () => {
    const membership = membershipFrom([record()], 1, 'delay');
    const asn = () => '16509';
    expect(clusterKeyForMembership({ id: '10.1.1.1', networkIdentity: team }, membership, asn)).toBe('team-3');
    expect(clusterKeyForMembership({ id: '3.5.1.1', networkIdentity: infra }, membership, asn)).toBe('infrastructure:wan');
  });

  it('moves a target address and a claimed network into that galaxy', () => {
    const membership = membershipFrom([record()], 1, 'delay');
    expect(clusterKeyForMembership({ id: '3.5.1.1', networkIdentity: unmapped }, membership, () => null)).toBe('galaxy:16509');
    expect(clusterKeyForMembership({ id: '1.2.3.4', networkIdentity: unmapped }, membership, () => 'AS64512')).toBe('galaxy:16509');
  });

  it('does not invent a galaxy when no test claims the network', () => {
    const membership = membershipFrom([], 5, 'delay');
    expect(clusterKeyForMembership({ id: '8.8.8.8', networkIdentity: unmapped }, membership, () => 'AS15169')).toBe('unmapped');
  });

  it('publishes a label for the live map and clears it', () => {
    publishCloudTests([record()], 0, 'delay');
    const node = { id: '3.5.1.1', networkIdentity: unmapped };
    expect(liveClusterKey(node)).toBe('galaxy:16509');
    expect(liveGalaxyLabel(node)).toBe('AWS');
    clearCloudTests();
    expect(liveClusterKey(node)).toBe('unmapped');
    expect(liveGalaxyLabel(node)).toBeNull();
  });

  it('rebuilds the live groups when the distance changes', () => {
    publishCloudTests([record()], 0, 'delay');
    expect(galaxySnapshot().groups[0]?.networks).toEqual(['16509']);
    setGalaxyDistance(1);
    expect(galaxySnapshot().groups[0]?.networks).toEqual(['16509', '64512']);
    clearCloudTests();
  });
});
