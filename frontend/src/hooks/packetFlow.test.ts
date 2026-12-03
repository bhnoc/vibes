import { describe, expect, it } from 'vitest';
import { canonicalizePacketFlow, mergeEndpointNetwork } from './packetFlow';

describe('canonical packet flow metadata', () => {
  it('keeps each network name attached to its IP when canonical order reverses the packet', () => {
    const flow = canonicalizePacketFlow({
      src: '10.0.0.9',
      dst: '10.0.0.1',
      srcNetwork: 'team-9-lan',
      dstNetwork: 'competition-core',
    });

    expect(flow).toEqual({
      src: { ip: '10.0.0.1', networkName: 'competition-core' },
      dst: { ip: '10.0.0.9', networkName: 'team-9-lan' },
    });
  });

  it('preserves a mapped host identity when a later packet is missing enrichment', () => {
    expect(mergeEndpointNetwork('team-12-lan', undefined)).toBe('team-12-lan');
    expect(mergeEndpointNetwork('team-12-lan', ' - ')).toBe('team-12-lan');
  });

  it('adopts later nonblank enrichment', () => {
    expect(mergeEndpointNetwork(undefined, 'staff-wireless')).toBe('staff-wireless');
  });
});
