import { describe, expect, it } from 'vitest';
import { combineGalaxies } from './trafficGalaxies';
import { classifyNetworkName } from './networkIdentity';
import type { GalaxyGroup } from './galaxyRules';

const host = (id: string, network = 'WAN') => ({ id, networkIdentity: classifyNetworkName(network) });
const aws = { asn: 'AS16509', asName: 'Amazon' };

describe('combineGalaxies', () => {
  it('groups observed WAN hosts without telemetry and preserves unresolved hosts when the selector is on', () => {
    const groups = combineGalaxies([], [
      host('52.95.110.1'), host('52.95.110.2'), host('8.8.8.8'),
      host('172.16.0.77'), host('52.95.110.3', 'team-7'),
    ], id => id.startsWith('52.') ? aws : null, { showObservedWan: true });
    expect(groups.map(({ label, addresses, color }) => ({ label, addresses, color }))).toEqual([
      { label: 'AWS', addresses: ['52.95.110.1', '52.95.110.2'], color: null },
      { label: 'WAN · Unknown network', addresses: ['8.8.8.8'], color: null },
    ]);
  });

  it('is gated by default: observed WAN with no measured galaxy is dropped', () => {
    const measured: GalaxyGroup = {
      id: '16509', label: 'AWS', networks: ['16509'], addresses: [],
      measurement: 42, color: '#3388ff', bgpPaths: [],
    };
    const groups = combineGalaxies([measured], [host('52.95.110.1'), host('8.8.8.8')],
      id => id.startsWith('52.') ? aws : null);
    // 52.95.110.1 (AS16509) joins the measured AWS galaxy; 8.8.8.8 (no measured
    // galaxy) is dropped because the selector is off.
    expect(groups.map(({ label, addresses }) => ({ label, addresses }))).toEqual([
      { label: 'AWS', addresses: ['52.95.110.1'] },
    ]);
  });

  it('enriches the measured group by claimed ASN and keeps the exact target unique', () => {
    const measured: GalaxyGroup = {
      id: '16509', label: 'AWS', networks: ['16509', '3356'], addresses: ['52.95.110.1'],
      measurement: 42, color: '#3388ff', bgpPaths: [],
    };
    const groups = combineGalaxies([measured], [host('52.95.110.1'), host('4.2.2.2')],
      id => id.startsWith('52.') ? aws : { asn: 'AS3356', asName: 'Lumen' });
    expect(groups).toEqual([{ ...measured, addresses: ['52.95.110.1', '4.2.2.2'] }]);
    expect(measured.addresses).toEqual(['52.95.110.1']);
  });
});

it('bounds resolved and unresolved host lists and keeps measured targets first', () => {
  const targets: GalaxyGroup = {
    id: '16509', label: 'AWS', networks: ['16509'], addresses: ['52.95.110.254'],
    measurement: 42, color: '#3388ff', bgpPaths: [],
  };
  const awsHosts = Array.from({ length: 100 }, (_, index) => host(`52.95.110.${index + 1}`));
  const unknownHosts = Array.from({ length: 100 }, (_, index) => host(`8.8.8.${index + 1}`));
  const groups = combineGalaxies([targets], [...awsHosts, ...unknownHosts],
    id => id.startsWith('52.') ? aws : null, { showObservedWan: true });
  expect(groups.map(group => group.addresses.length)).toEqual([64, 64]);
  expect(groups[0].addresses[0]).toBe(targets.addresses[0]);
  expect(combineGalaxies([], [], () => null)).toEqual([]);
});
