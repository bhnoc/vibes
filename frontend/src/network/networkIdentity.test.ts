import { describe, expect, it } from 'vitest';
import {
  buildNetworkLegend,
  classifyNetworkName,
  filterNetworkGraph,
  networkIdentityColor,
} from './networkIdentity';

describe('classifyNetworkName', () => {
  it.each([
    ['team-0', { kind: 'team', teamNumber: 0, role: undefined, rawName: 'team-0', groupKey: 'team-0' }],
    ['team-12-lan', { kind: 'team', teamNumber: 12, role: 'lan', rawName: 'team-12-lan', groupKey: 'team-12' }],
    ['unknown', { kind: 'other', rawName: 'unknown', groupKey: 'other:unknown' }],
    ['competition', { kind: 'infrastructure', category: 'competition', rawName: 'competition', groupKey: 'infrastructure:competition' }],
    ['competition-core', { kind: 'infrastructure', category: 'competition', role: 'core', rawName: 'competition-core', groupKey: 'infrastructure:competition' }],
    ['staff', { kind: 'infrastructure', category: 'staff', rawName: 'staff', groupKey: 'infrastructure:staff' }],
    ['staff-wireless', { kind: 'infrastructure', category: 'staff', role: 'wireless', rawName: 'staff-wireless', groupKey: 'infrastructure:staff' }],
    ['WAN', { kind: 'infrastructure', category: 'wan', role: undefined, rawName: 'WAN', groupKey: 'infrastructure:wan' }],
    ['wan-subnet', { kind: 'infrastructure', category: 'wan', role: 'subnet', rawName: 'wan-subnet', groupKey: 'infrastructure:wan' }],
  ])('classifies %s without dropping its raw name', (rawName, expected) => {
    expect(classifyNetworkName(rawName)).toEqual(expected);
  });

  it.each([undefined, '', '   ', '-'])('classifies %s as unmapped', rawName => {
    expect(classifyNetworkName(rawName)).toEqual({ kind: 'unmapped', groupKey: 'unmapped' });
  });

  it('parses only the exact team grammar', () => {
    expect(classifyNetworkName('x-team-12-lan').kind).toBe('other');
    expect(classifyNetworkName('team-x-lan').kind).toBe('other');
    expect(classifyNetworkName('team-12-').kind).toBe('other');
  });

  it('classifies future wan-prefixed names as other unless they are exactly wan-subnet', () => {
    expect(classifyNetworkName('wan-edge')).toEqual({
      kind: 'other',
      rawName: 'wan-edge',
      groupKey: 'other:wan-edge',
    });
  });

  it.each([
    [
      ' staff-wireless, team-12-lan, team-3-wan ',
      { kind: 'team', teamNumber: 12, role: 'lan', rawName: 'staff-wireless, team-12-lan, team-3-wan', groupKey: 'team-12' },
    ],
    [
      'mystery-segment, competition-core, staff-wireless',
      { kind: 'infrastructure', category: 'competition', role: 'core', rawName: 'mystery-segment, competition-core, staff-wireless', groupKey: 'infrastructure:competition' },
    ],
    [
      'mystery-first, mystery-second, -',
      { kind: 'other', rawName: 'mystery-first, mystery-second, -', groupKey: 'other:mystery-first' },
    ],
    [' -, , - ', { kind: 'unmapped', groupKey: 'unmapped' }],
  ])('classifies comma-delimited %s by specificity and first occurrence', (rawName, expected) => {
    expect(classifyNetworkName(rawName)).toEqual(expected);
  });
});

describe('network identity presentation', () => {
  const theme = { nodeSat: 85, nodeLightMin: 45, nodeLightMax: 65 };

  it('gives synthetic team 1 a stable distinct color without registration', () => {
    const team0 = classifyNetworkName('team-0');
    const team1 = classifyNetworkName('team-1-lan');

    expect(networkIdentityColor(team1, theme)).toBe(networkIdentityColor(classifyNetworkName('team-1-wan'), theme));
    expect(networkIdentityColor(team1, theme)).not.toBe(networkIdentityColor(team0, theme));
    expect(team1.groupKey).toBe('team-1');
  });

  it('uses distinct achromatic infrastructure colors', () => {
    const competition = networkIdentityColor(classifyNetworkName('competition-core'), theme);
    const staff = networkIdentityColor(classifyNetworkName('staff-lan'), theme);
    const wan = networkIdentityColor(classifyNetworkName('WAN'), theme);

    expect(new Set([competition, staff, wan]).size).toBe(3);
    expect([competition, staff, wan].every(color => color.startsWith('hsl(0, 0%,'))).toBe(true);
  });
});

describe('NCAE live names (2026-11-12)', () => {
  it('maps red team, scoring and the CA to infrastructure', () => {
    expect(classifyNetworkName('red-team-host')).toMatchObject({ kind: 'infrastructure', category: 'red-team', role: 'host', groupKey: 'infrastructure:red-team' });
    expect(classifyNetworkName('red-team-wan')).toMatchObject({ category: 'red-team', role: 'wan' });
    expect(classifyNetworkName('scoring-wan')).toMatchObject({ kind: 'infrastructure', category: 'scoring', groupKey: 'infrastructure:scoring' });
    expect(classifyNetworkName('certificate-authority')).toMatchObject({ kind: 'infrastructure', category: 'competition' });
  });

  it('keeps red for the red team and starts team colours at blue', () => {
    const theme = { nodeSat: 85, nodeLightMin: 45, nodeLightMax: 65 };
    expect(networkIdentityColor(classifyNetworkName('red-team-host'), theme)).toMatch(/^hsl\(2, /);
    expect(networkIdentityColor(classifyNetworkName('team-0-lan'), theme)).toMatch(/^hsl\(217, /);
  });
});

describe('network graph filtering and legend', () => {
  const nodes = [
    { id: '10.0.0.1', networkIdentity: classifyNetworkName('team-0-lan') },
    { id: '10.0.0.2', networkIdentity: classifyNetworkName('team-0-wan') },
    { id: '10.1.0.1', networkIdentity: classifyNetworkName('team-1-lan') },
    { id: '172.16.0.1', networkIdentity: classifyNetworkName('competition-core') },
    { id: '172.16.0.2', networkIdentity: classifyNetworkName('staff-wireless') },
    { id: '172.16.0.3', networkIdentity: classifyNetworkName('WAN') },
    { id: '192.0.2.1', networkIdentity: classifyNetworkName('mystery-segment') },
    { id: '192.0.2.2', networkIdentity: classifyNetworkName(undefined) },
    { id: '192.0.2.3', networkIdentity: classifyNetworkName('mystery-segment') },
    { id: '192.0.2.4', networkIdentity: classifyNetworkName('future-fabric') },
  ];
  const edges = [
    { id: 'a', source: '10.0.0.1', target: '10.0.0.2' },
    { id: 'b', source: '10.0.0.1', target: '10.1.0.1' },
    { id: 'c', source: '172.16.0.1', target: '172.16.0.2' },
    { id: 'd', source: '172.16.0.3', target: '192.0.2.1' },
  ];

  it('shows all data for an empty selection', () => {
    expect(filterNetworkGraph(nodes, edges, { teamNumbers: [], infrastructureOnly: false })).toEqual({ nodes, edges });
  });

  it('unions selected teams and keeps only edges with two visible endpoints', () => {
    const filtered = filterNetworkGraph(nodes, edges, { teamNumbers: [0, 1], infrastructureOnly: false });
    expect(filtered.nodes.map(node => node.id)).toEqual(['10.0.0.1', '10.0.0.2', '10.1.0.1']);
    expect(filtered.edges.map(edge => edge.id)).toEqual(['a', 'b']);
  });

  it('makes infrastructure-only exclusive and includes competition, staff, and WAN', () => {
    const filtered = filterNetworkGraph(nodes, edges, { teamNumbers: [0], infrastructureOnly: true });
    expect(filtered.nodes.map(node => node.id)).toEqual(['172.16.0.1', '172.16.0.2', '172.16.0.3']);
    expect(filtered.edges.map(edge => edge.id)).toEqual(['c']);
  });

  it('builds pre-filter unique host counts including synthetic team 1 and informational rows', () => {
    const legend = buildNetworkLegend(nodes);
    expect(legend.teams).toEqual([
      { teamNumber: 0, label: 'Team 0', count: 2 },
      { teamNumber: 1, label: 'Team 1', count: 1 },
    ]);
    expect(legend.infrastructure).toEqual([
      { category: 'red-team', label: 'Red team', count: 0 },
      { category: 'competition', label: 'Competition', count: 1 },
      { category: 'scoring', label: 'Scoring', count: 0 },
      { category: 'staff', label: 'Staff', count: 1 },
      { category: 'wan', label: 'WAN', count: 1 },
    ]);
    expect(legend.others).toEqual([
      { rawName: 'future-fabric', count: 1 },
      { rawName: 'mystery-segment', count: 2 },
    ]);
    expect(legend.unmappedCount).toBe(1);
  });
});
