import { describe, expect, it } from 'vitest';
import { clusterKeyFor, galaxyForTarget } from './galaxies';

describe('target galaxies', () => {
  it('puts resolved cloud targets in one galaxy per cloud', () => {
    expect(galaxyForTarget({ asn: 'AS16509', asName: 'Amazon.com, Inc.' })).toMatchObject({
      groupKey: 'galaxy:aws', label: 'AWS', cloud: 'aws',
    });
    expect(galaxyForTarget({ asn: '8075', asName: 'Microsoft Corporation' })).toMatchObject({
      groupKey: 'galaxy:azure', label: 'Azure', cloud: 'azure',
    });
    expect(galaxyForTarget({ host: 'storage.googleapis.com' })).toMatchObject({
      groupKey: 'galaxy:gcp', label: 'GCP', cloud: 'gcp',
    });
  });

  it('prefers the cloud named by the test target over a different AS', () => {
    expect(galaxyForTarget({ asn: 'AS13335', host: 'bucket.s3.amazonaws.com' })?.cloud).toBe('aws');
  });

  it('makes every other target AS an outer galaxy', () => {
    expect(galaxyForTarget({ asn: 'AS13335', asName: 'Cloudflare, Inc.' })).toEqual({
      groupKey: 'galaxy:as:AS13335',
      label: 'AS13335 Cloudflare, Inc.',
      cloud: null,
    });
  });

  it('leaves a target with no AS and no cloud ungrouped', () => {
    expect(galaxyForTarget({ asName: '' })).toBeNull();
    expect(galaxyForTarget({})).toBeNull();
  });

  it('keeps venue groups and only moves unmapped public targets', () => {
    const team = { id: '10.1.1.1', networkIdentity: { kind: 'team' as const, teamNumber: 3, rawName: 'team-3', groupKey: 'team-3' } };
    const unmapped = { id: '192.168.1.10', networkIdentity: { kind: 'unmapped' as const, groupKey: 'unmapped' as const } };
    expect(clusterKeyFor(team)).toBe('team-3');
    expect(clusterKeyFor(unmapped)).toBe('unmapped');
  });
});
