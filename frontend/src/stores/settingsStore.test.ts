import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.hoisted(() => {
  if (typeof globalThis.localStorage === 'undefined') {
    const values = new Map<string, string>();
    Object.defineProperty(globalThis, 'localStorage', {
      configurable: true,
      value: {
        getItem: (key: string) => values.get(key) ?? null,
        setItem: (key: string, value: string) => {
          values.set(key, String(value));
        },
        removeItem: (key: string) => {
          values.delete(key);
        },
        clear: () => {
          values.clear();
        },
        key: (index: number) => Array.from(values.keys())[index] ?? null,
        get length() {
          return values.size;
        },
      },
    });
  }
});

import { resolveBrandName, useSettingsStore } from './settingsStore';

const storageKey = 'display-settings-storage';

describe('settingsStore branding persistence', () => {
  beforeEach(async () => {
    localStorage.clear();
    useSettingsStore.setState({
      verboseLogging: false,
      maxNodes: 500,
      maxConnectionsPerNode: 10,
      brandNameOverride: '',
    });
    await useSettingsStore.persist.rehydrate();
  });

  it('preserves distinct v7 settings while adding no override during migration', async () => {
    localStorage.setItem(
      storageKey,
      JSON.stringify({
        state: {
          verboseLogging: true,
          maxNodes: 123,
          maxConnectionsPerNode: 37,
        },
        version: 7,
      }),
    );

    await useSettingsStore.persist.rehydrate();

    expect(useSettingsStore.getState()).toMatchObject({
      verboseLogging: true,
      maxNodes: 123,
      maxConnectionsPerNode: 37,
      brandNameOverride: '',
    });
    // Current store version (v9 added the pulse/line toggles).
    expect(JSON.parse(localStorage.getItem(storageKey) ?? '').version).toBe(9);
  });

  it('caps overrides by Unicode characters and resolves override precedence', () => {
    const override = '界'.repeat(70);
    useSettingsStore.getState().setBrandNameOverride(override);

    expect(useSettingsStore.getState().brandNameOverride).toBe('界'.repeat(64));
    expect(resolveBrandName(useSettingsStore.getState().brandNameOverride, 'server.example')).toBe('界'.repeat(64));
  });

  it('uses the server brand, then the hard fallback, for blank overrides', () => {
    expect(resolveBrandName('', 'server.example')).toBe('server.example');
    expect(resolveBrandName('   ', 'server.example')).toBe('server.example');
    expect(resolveBrandName('', '')).toBe('vibes');
  });

  it('resets only the override', () => {
    useSettingsStore.setState({ verboseLogging: true, maxNodes: 321, maxConnectionsPerNode: 44 });
    useSettingsStore.getState().setBrandNameOverride('custom.example');
    useSettingsStore.getState().resetBrandNameOverride();

    expect(useSettingsStore.getState()).toMatchObject({
      verboseLogging: true,
      maxNodes: 321,
      maxConnectionsPerNode: 44,
      brandNameOverride: '',
    });
  });
});
