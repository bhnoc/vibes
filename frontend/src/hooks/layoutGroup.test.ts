import { describe, expect, it } from 'vitest';
import { classifyNetworkName } from '../network/networkIdentity';
import { layoutGroupKey, subnetGroup } from './layoutGroup';

describe('layoutGroupKey', () => {
  it('keeps named groups (teams, infrastructure) unchanged', () => {
    expect(layoutGroupKey(classifyNetworkName('team-3-lan'), '10.3.0.5')).toBe('team-3');
    expect(layoutGroupKey(classifyNetworkName('competition-dns-server'), '172.18.0.12')).toBe('infrastructure:competition');
  });

  it('falls back to subnets when the sensor names nothing (Black Hat Europe 2026)', () => {
    const unnamed = classifyNetworkName(undefined);
    expect(layoutGroupKey(unnamed, '10.220.251.11')).toBe('subnet:10.220');
    expect(layoutGroupKey(unnamed, '172.16.16.16')).toBe('subnet:172.16');
    expect(layoutGroupKey(unnamed, '192.168.4.20')).toBe('subnet:192.168.4');
    expect(layoutGroupKey(unnamed, '208.67.222.222')).toBe('subnet:208');
  });

  it('copes with non-IPv4 ids', () => {
    expect(subnetGroup('fe80::1')).toBe('fe8');
  });
});
