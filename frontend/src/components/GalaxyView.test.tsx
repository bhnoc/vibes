/** @jsxRuntime classic */
/** @jsx jsx */
import React, { type ReactNode } from 'react';
import { readFileSync } from 'fs';
import { renderToString } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { EXAMPLE_CLOUD_TESTS } from '../network/exampleCloudTests';
import {
  dropOverlapping,
  GalaxyView,
  labelsFor,
  overlaps,
  sphereColor,
  type GalaxyViewGroup,
} from './GalaxyView';

// JSX factory for this file. Drops the dev transform's bookkeeping props.
function jsx(type: React.ElementType, props: Record<string, unknown> | null, ...children: ReactNode[]): JSX.Element {
  if (!props) return React.createElement(type, null, ...children);
  const next: Record<string, unknown> = {};
  for (const key of Object.keys(props)) {
    if (key === '__self' || key === '__source') continue;
    next[key] = props[key];
  }
  return React.createElement(type, next, ...children);
}

const [aws, azure, gcp, neutral] = EXAMPLE_CLOUD_TESTS;

describe('example cloud records', () => {
  it('starts with the example-data comment and does not build galaxies', () => {
    const source = readFileSync(new URL('../network/exampleCloudTests.ts', import.meta.url), 'utf8');
    expect(source.startsWith('// Example records for tests. This is not a live ThousandEyes stream.\n')).toBe(true);
    expect(source).not.toContain('buildGalaxies');
  });

  it('provides AWS, Azure, Google Cloud, and one unmeasured group', () => {
    expect(EXAMPLE_CLOUD_TESTS.map(group => group.label)).toEqual(['AWS', 'Azure', 'Google Cloud', 'Unmeasured']);
    expect(aws.addresses).toEqual(['52.95.110.1']);
    expect(azure.addresses).toHaveLength(1);
    expect(gcp.addresses).toHaveLength(1);
    expect(aws.measurementName).toBe('delay');
    expect(aws.bgpPaths.map(entry => entry.path)).toEqual(['16509 3356 15169']);
    expect(azure.bgpPaths).toEqual([]);
    expect(gcp.bgpPaths).toEqual([]);
    expect(neutral.measurement).toBeNull();
    expect(neutral.color).toBeNull();
    expect(sphereColor(neutral)).toBe('#8b93a7');
    expect(sphereColor(aws)).toBe('hsl(30, 90%, 55%)');
  });
});

describe('labelsFor', () => {
  it('shows only the group name when far', () => {
    expect(labelsFor(aws, 'far')).toEqual(['AWS']);
  });

  it('adds delay or jitter in milliseconds and loss as a percent', () => {
    expect(labelsFor(aws, 'middle')).toEqual(['AWS', '42 ms']);
    expect(labelsFor({ ...aws, measurement: 7, measurementName: 'jitter' }, 'middle')).toEqual(['AWS', '7 ms']);
    expect(labelsFor({ ...aws, measurement: 1, measurementName: 'loss' }, 'middle')).toEqual(['AWS', '1%']);
  });

  it('omits the measurement when it is null', () => {
    expect(labelsFor(neutral, 'middle')).toEqual(['Unmeasured']);
    expect(labelsFor(neutral, 'close')).toEqual(['Unmeasured', '1.1.1.1', 'AS13335']);
  });

  it('lists addresses, networks, and bgp paths up close', () => {
    expect(labelsFor(aws, 'close')).toEqual([
      'AWS',
      '42 ms',
      '52.95.110.1',
      'AS16509',
      'bgp 16509 3356 15169',
    ]);
  });
});

describe('label overlap', () => {
  it('keeps the group name when an address or network label overlaps it', () => {
    const group = { kind: 'group', text: 'AWS', x: 0, y: 0, width: 40, height: 16 };
    const address = { kind: 'address', text: '52.95.110.1', x: 8, y: 4, width: 80, height: 16 };
    const network = { kind: 'network', text: 'AS16509', x: 4, y: 2, width: 60, height: 16 };
    const clear = { kind: 'address', text: '1.1.1.1', x: 400, y: 400, width: 40, height: 16 };
    expect(overlaps(group, address)).toBe(true);
    expect(overlaps(group, { x: 40, y: 0, width: 10, height: 16 })).toBe(false);
    expect(dropOverlapping([address, group, network, clear])).toEqual([group, clear]);
  });
});

describe('GalaxyView fallback', () => {
  it('renders the fallback text, the detail panel, and the neutral color', () => {
    const html = renderToString(
      <GalaxyView groups={EXAMPLE_CLOUD_TESTS} detail="close" selectedId="aws" onSelect={() => undefined} />,
    );
    expect(html).toContain('3D view unavailable');
    expect(html).toContain('AWS');
    expect(html).toContain('42 ms');
    expect(html).toContain('52.95.110.1');
    expect(html).toContain('AS16509');
    expect(html).toContain('bgp 16509 3356 15169');
    expect(html).toContain('52.95.110.0/24');
    expect(html).toContain('sjc1');
    expect(html).toContain('#8b93a7');
    expect(html).toContain('16509 3356 15169');
  });

  it('omits a null measurement and escapes untrusted records', () => {
    const evil: GalaxyViewGroup = {
      id: 'evil',
      label: '<img src=x onerror=alert(1)>',
      networks: ['<script>alert(1)</script>'],
      addresses: ['<svg onload=alert(1)>'],
      measurement: null,
      measurementName: 'delay',
      color: 'red;background:url(https://evil.test)',
      bgpPaths: [{ path: '<iframe src=javascript:alert(1)>', prefix: '<b>no</b>', monitor: null }],
    };
    const html = renderToString(
      <GalaxyView groups={[evil, neutral]} detail="close" selectedId="unmeasured" onSelect={() => undefined} />,
    );
    expect(html).toContain('3D view unavailable');
    expect(html).toContain('#8b93a7');
    expect(html).not.toContain(' ms');
    expect(html).not.toContain('<img');
    expect(html).not.toContain('<script');
    expect(html).not.toContain('<svg');
    expect(html).not.toContain('<iframe');
    expect(html).not.toContain('<b>');
    expect(html).not.toContain('evil.test');
    expect(html).toContain('&lt;img');
    expect(html).toContain('&lt;iframe');
  });
});
