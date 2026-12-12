import { describe, expect, it } from 'vitest';
import type { CloudTestRecord } from './galaxyRules';
import {
  DETAIL_FAR_DISTANCE,
  DETAIL_MIDDLE_DISTANCE,
  buildGalaxies,
  detailLevel,
  measurementColor,
} from './galaxyRules';

function cloudTest(
  overrides: Partial<CloudTestRecord> & Pick<CloudTestRecord, 'testId' | 'targetNetwork'>,
): CloudTestRecord {
  return {
    testId: overrides.testId,
    targetAddress: overrides.targetAddress ?? overrides.targetNetwork,
    targetNetwork: overrides.targetNetwork,
    targetLabel: overrides.targetLabel ?? '',
    path: overrides.path ?? [overrides.targetNetwork],
    delayMs: overrides.delayMs ?? null,
    jitterMs: overrides.jitterMs ?? null,
    lossPercent: overrides.lossPercent ?? null,
    bgpPath: overrides.bgpPath ?? null,
    bgpPrefix: overrides.bgpPrefix ?? null,
    bgpMonitor: overrides.bgpMonitor ?? null,
  };
}

describe('buildGalaxies', () => {
  it('puts tests that share a target network in one group', () => {
    const result = buildGalaxies([
      cloudTest({ testId: 'a', targetNetwork: '200', targetAddress: '1.1.1.1', targetLabel: 'Edge', path: ['10', '200'] }),
      cloudTest({ testId: 'b', targetNetwork: '200', targetAddress: '8.8.8.8', targetLabel: '', path: ['11', '200'] }),
      cloudTest({ testId: 'c', targetNetwork: '200', targetAddress: '1.1.1.1', path: ['10', '200'] }),
    ], 0, 'delay');

    expect(result.groups).toHaveLength(1);
    expect(result.groups[0].id).toBe('200');
    expect(result.groups[0].label).toBe('Edge');
    expect(result.groups[0].addresses).toEqual(['1.1.1.1', '8.8.8.8']);
    expect(result.groups[0].networks).toEqual(['200']);
  });

  it('includes only the target at distance 0', () => {
    const result = buildGalaxies([
      cloudTest({ testId: 't', targetNetwork: '30', path: ['10', '20', '30'] }),
    ], 0, 'delay');

    expect(result.groups[0].networks).toEqual(['30']);
    expect(result.claimed.get('30')).toBe('30');
    expect(result.claimed.has('20')).toBe(false);
    expect(result.claimed.has('10')).toBe(false);
    expect(result.local).toEqual([]);
  });

  it('adds the previous distinct networks to the same group at distance 1 and 2', () => {
    const records = [cloudTest({ testId: 't', targetNetwork: '30', path: ['10', '20', '30'] })];

    expect(buildGalaxies(records, 1, 'delay').groups[0].networks).toEqual(['30', '20']);
    expect(buildGalaxies(records, 2, 'delay').groups[0].networks).toEqual(['30', '20', '10']);
    expect(buildGalaxies(records, 2, 'delay').groups).toHaveLength(1);
  });

  it('releases networks when the distance is lowered', () => {
    const records = [cloudTest({ testId: 't', targetNetwork: '30', path: ['10', '20', '30'] })];
    const wide = buildGalaxies(records, 2, 'delay');
    const narrow = buildGalaxies(records, 1, 'delay');

    expect(wide.groups[0].networks).toEqual(['30', '20', '10']);
    expect(wide.claimed.get('10')).toBe('30');
    expect(narrow.groups[0].networks).toEqual(['30', '20']);
    expect(narrow.claimed.has('10')).toBe(false);
    expect(narrow.local).toEqual([]);
  });

  it('treats a negative distance as 0', () => {
    const records = [cloudTest({ testId: 't', targetNetwork: '30', path: ['10', '20', '30'] })];

    expect(buildGalaxies(records, -4, 'delay').groups[0].networks).toEqual(['30']);
  });

  it('collapses consecutive duplicate ASNs into one network', () => {
    const records = [cloudTest({ testId: 't', targetNetwork: '30', path: ['10', '20', '20', '30'] })];

    expect(buildGalaxies(records, 1, 'delay').groups[0].networks).toEqual(['30', '20']);
    expect(buildGalaxies(records, 2, 'delay').groups[0].networks).toEqual(['30', '20', '10']);
  });

  it('skips an AS that was already counted earlier on the path', () => {
    const records = [cloudTest({
      testId: 't',
      targetNetwork: '40',
      path: ['30', '10', '20', '10', '40'],
    })];

    expect(buildGalaxies(records, 3, 'delay').groups[0].networks).toEqual(['40', '10', '20', '30']);
  });

  it('gives a shared network to the target that reaches it in fewer hops', () => {
    const result = buildGalaxies([
      cloudTest({ testId: 'far', targetNetwork: '100', path: ['50', '40', '100'] }),
      cloudTest({ testId: 'near', targetNetwork: '200', path: ['50', '200'] }),
    ], 2, 'delay');

    expect(result.claimed.get('50')).toBe('200');
    expect(result.groups.map(group => [group.id, group.networks])).toEqual([
      ['100', ['100', '40']],
      ['200', ['200', '50']],
    ]);
    expect(result.local).toEqual([]);
  });

  it('uses a target\'s closest path when several tests share that target', () => {
    const result = buildGalaxies([
      cloudTest({ testId: 'far', targetNetwork: '100', path: ['50', '70', '60', '100'] }),
      cloudTest({ testId: 'near', targetNetwork: '100', path: ['50', '100'] }),
      cloudTest({ testId: 'other', targetNetwork: '200', path: ['50', '40', '200'] }),
    ], 5, 'delay');

    expect(result.claimed.get('50')).toBe('100');
    expect(result.groups).toHaveLength(2);
  });

  it('leaves a network local when two groups reach it at the same distance', () => {
    const result = buildGalaxies([
      cloudTest({ testId: 'a', targetNetwork: '100', path: ['20', '50', '100'] }),
      cloudTest({ testId: 'b', targetNetwork: '200', path: ['20', '50', '200'] }),
    ], 2, 'delay');

    expect(result.claimed.has('50')).toBe(false);
    expect(result.claimed.has('20')).toBe(false);
    expect(result.local).toEqual(['20', '50']);
    expect(result.groups.map(group => group.networks)).toEqual([['100'], ['200']]);
  });

  it('does not let another group take a target network', () => {
    const result = buildGalaxies([
      cloudTest({ testId: 'own', targetNetwork: '100', path: ['30', '100'] }),
      cloudTest({ testId: 'other', targetNetwork: '200', path: ['100', '40', '200'] }),
    ], 5, 'delay');

    expect(result.claimed.get('100')).toBe('100');
    expect(result.groups.find(group => group.id === '100')?.networks).toEqual(['100', '30']);
    expect(result.groups.find(group => group.id === '200')?.networks).toEqual(['200', '40']);
    expect(result.local).not.toContain('100');
  });

  it('does not claim a protected network', () => {
    const result = buildGalaxies([
      cloudTest({ testId: 't', targetNetwork: '100', path: ['team-3', '20', '100'] }),
      cloudTest({ testId: 'u', targetNetwork: '200', path: ['team-9', '200'] }),
    ], 2, 'delay', new Set(['team-3']));

    expect(result.claimed.has('team-3')).toBe(false);
    expect(result.local).toEqual(['team-3']);
    expect(result.groups.find(group => group.id === '100')?.networks).toEqual(['100', '20']);
    expect(result.claimed.get('team-9')).toBe('200');
    expect(result.groups.map(group => group.id)).not.toContain('team-3');
  });

  it('keeps a null measurement null and does not turn the group blue', () => {
    const result = buildGalaxies([
      cloudTest({ testId: 't', targetNetwork: '100', delayMs: null, jitterMs: 0, lossPercent: 0 }),
    ], 0, 'delay');

    expect(result.groups[0].measurement).toBeNull();
    expect(result.groups[0].color).toBeNull();
    expect(measurementColor('delay', null)).toBeNull();
  });

  it('uses the highest non-null delay in the group', () => {
    const result = buildGalaxies([
      cloudTest({ testId: 'low', targetNetwork: '100', delayMs: 12, jitterMs: 100 }),
      cloudTest({ testId: 'missing', targetNetwork: '100', delayMs: null, jitterMs: 1 }),
      cloudTest({ testId: 'high', targetNetwork: '100', delayMs: 40, jitterMs: 0 }),
    ], 0, 'delay');

    expect(result.groups[0].measurement).toBe(40);
    expect(result.groups[0].color).toBe(measurementColor('delay', 40));
    expect(result.groups[0].color).toBe('hsl(208, 85%, 52%)');
  });

  it('does not let distance change the group color', () => {
    const records = [cloudTest({ testId: 't', targetNetwork: '30', path: ['10', '20', '30'], delayMs: 40 })];

    expect(buildGalaxies(records, 0, 'delay').groups[0].color).toBe(buildGalaxies(records, 2, 'delay').groups[0].color);
  });

  it('labels AS 15169 Google Cloud when the target label is empty', () => {
    const unlabeled = buildGalaxies([
      cloudTest({ testId: 'g', targetNetwork: '15169', targetLabel: '' }),
    ], 0, 'delay');
    const named = buildGalaxies([
      cloudTest({ testId: 'blank', targetNetwork: '15169', targetLabel: '' }),
      cloudTest({ testId: 'named', targetNetwork: '15169', targetLabel: 'Custom edge' }),
    ], 0, 'delay');

    expect(unlabeled.groups[0].label).toBe('Google Cloud');
    expect(named.groups[0].label).toBe('Custom edge');
  });

  it('orders groups by label and then id', () => {
    const result = buildGalaxies([
      cloudTest({ testId: 'az', targetNetwork: '8075' }),
      cloudTest({ testId: 'gc', targetNetwork: '15169' }),
      cloudTest({ testId: 'aws-b', targetNetwork: '16509' }),
      cloudTest({ testId: 'aws-a', targetNetwork: '14618' }),
    ], 0, 'delay');

    expect(result.groups.map(group => [group.label, group.id])).toEqual([
      ['AWS', '14618'],
      ['AWS', '16509'],
      ['Azure', '8075'],
      ['Google Cloud', '15169'],
    ]);
  });

  it('keeps an empty path at distance 0', () => {
    const result = buildGalaxies([
      cloudTest({ testId: 't', targetNetwork: '30', path: [] }),
    ], 5, 'delay');

    expect(result.groups[0].networks).toEqual(['30']);
    expect([...result.claimed.keys()]).toEqual(['30']);
  });

  it('starts at the target when the path does not end there', () => {
    const result = buildGalaxies([
      cloudTest({ testId: 't', targetNetwork: '30', path: ['10', '20'] }),
    ], 2, 'delay');

    expect(result.groups[0].networks).toEqual(['30', '20', '10']);
  });

  it('does not make a network that is only a hop its own group', () => {
    const result = buildGalaxies([
      cloudTest({ testId: 't', targetNetwork: '100', path: ['30', '100'] }),
    ], 1, 'delay');

    expect(result.groups.map(group => group.id)).toEqual(['100']);
    expect(result.claimed.get('30')).toBe('100');
  });

  it('keeps distinct BGP paths with their prefix and monitor', () => {
    const result = buildGalaxies([
      cloudTest({
        testId: 'first',
        targetNetwork: '16509',
        bgpPath: '65001 16509',
        bgpPrefix: '203.0.113.0/24',
        bgpMonitor: 'mon-a',
      }),
      cloudTest({ testId: 'missing', targetNetwork: '16509', bgpPath: null, bgpPrefix: '198.51.100.0/24', bgpMonitor: 'ignored' }),
      cloudTest({
        testId: 'repeat',
        targetNetwork: '16509',
        bgpPath: '65001 16509',
        bgpPrefix: '203.0.113.0/25',
        bgpMonitor: 'mon-b',
      }),
      cloudTest({
        testId: 'other',
        targetNetwork: '16509',
        bgpPath: '65002 16509',
        bgpPrefix: '198.51.100.0/24',
        bgpMonitor: null,
      }),
    ], 0, 'delay');

    expect(result.groups[0].bgpPaths).toEqual([
      { path: '65001 16509', prefix: '203.0.113.0/24', monitor: 'mon-a' },
      { path: '65002 16509', prefix: '198.51.100.0/24', monitor: null },
    ]);
  });
});

describe('measurementColor', () => {
  it('colors loss 1 at hue 120 and loss 5 at hue 0', () => {
    expect(measurementColor('loss', 1)).toBe('hsl(120, 85%, 52%)');
    expect(measurementColor('loss', 5)).toBe('hsl(0, 85%, 52%)');
  });

  it('colors delay 0, 150, 300, and 400 across blue, the halfway stop, and red', () => {
    expect(measurementColor('delay', 0)).toBe('hsl(240, 85%, 52%)');
    expect(measurementColor('delay', 150)).toBe('hsl(120, 85%, 52%)');
    expect(measurementColor('delay', 300)).toBe('hsl(0, 85%, 52%)');
    expect(measurementColor('delay', 400)).toBe('hsl(0, 85%, 52%)');
  });

  it('colors jitter at 0, 30, and 60', () => {
    expect(measurementColor('jitter', 0)).toBe('hsl(240, 85%, 52%)');
    expect(measurementColor('jitter', 30)).toBe('hsl(120, 85%, 52%)');
    expect(measurementColor('jitter', 60)).toBe('hsl(0, 85%, 52%)');
  });

  it('paints a loss of 1 on the group', () => {
    const result = buildGalaxies([
      cloudTest({ testId: 't', targetNetwork: '100', lossPercent: 1, delayMs: 300 }),
    ], 0, 'loss');

    expect(result.groups[0].measurement).toBe(1);
    expect(result.groups[0].color).toBe('hsl(120, 85%, 52%)');
  });
});

describe('detailLevel', () => {
  it('uses the far and middle camera-distance boundaries', () => {
    expect(DETAIL_FAR_DISTANCE).toBe(40);
    expect(DETAIL_MIDDLE_DISTANCE).toBe(18);
    expect(detailLevel(40)).toBe('far');
    expect(detailLevel(41)).toBe('far');
    expect(detailLevel(18)).toBe('middle');
    expect(detailLevel(39)).toBe('middle');
    expect(detailLevel(17)).toBe('close');
    expect(detailLevel(0)).toBe('close');
  });
});
