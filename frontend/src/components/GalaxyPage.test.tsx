/** @jsxRuntime classic */
/** @jsx jsx */
import React, { type ReactNode } from 'react';
import { renderToString } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { GalaxyPage } from './GalaxyPage';
import { clearCloudTests } from '../network/galaxyMembership';

function jsx(type: React.ElementType, props: Record<string, unknown> | null, ...children: ReactNode[]): JSX.Element {
  if (!props) return React.createElement(type, null, ...children);
  const next: Record<string, unknown> = {};
  for (const key of Object.keys(props)) {
    if (key === '__self' || key === '__source') continue;
    next[key] = props[key];
  }
  return React.createElement(type, next, ...children);
}

describe('GalaxyPage', () => {
  it('renders the view shell and the empty state', () => {
    clearCloudTests();
    const html = renderToString(<GalaxyPage />);
    expect(html).toContain('No WAN hosts or measurements yet.');
    expect(html).toContain('3D view unavailable');
    expect(html).toContain('Load example records');
  });
});
