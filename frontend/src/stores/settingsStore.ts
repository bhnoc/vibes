import { create } from 'zustand';
import { persist, createJSONStorage } from 'zustand/middleware';

export interface SettingsState {
  verboseLogging: boolean;
  toggleVerboseLogging: () => void;
  maxNodes: number;
  setMaxNodes: (n: number) => void;
  maxConnectionsPerNode: number;
  setMaxConnectionsPerNode: (n: number) => void;
  brandNameOverride: string;
  setBrandNameOverride: (name: string) => void;
  resetBrandNameOverride: () => void;
  pulsesEnabled: boolean;
  setPulsesEnabled: (enabled: boolean) => void;
  linesEnabled: boolean;
  setLinesEnabled: (enabled: boolean) => void;
}

export const DEFAULT_BRAND_NAME = 'vibes';
export const MAX_BRAND_NAME_LENGTH = 64;

const defaultSettings: Pick<SettingsState, 'verboseLogging' | 'maxNodes' | 'maxConnectionsPerNode' | 'brandNameOverride' | 'pulsesEnabled' | 'linesEnabled'> = {
  verboseLogging: false,
  maxNodes: 500,
  maxConnectionsPerNode: 10,
  brandNameOverride: '',
  pulsesEnabled: true,
  linesEnabled: true,
};

const SETTINGS_VERSION = 9;

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null;

const capBrandName = (name: string): string => Array.from(name).slice(0, MAX_BRAND_NAME_LENGTH).join('');

const readSettings = (persistedState: unknown): typeof defaultSettings => {
  const state = isRecord(persistedState) ? persistedState : {};
  const brandNameOverride = typeof state.brandNameOverride === 'string' ? capBrandName(state.brandNameOverride) : '';
  const maxConnectionsPerNode = typeof state.maxConnectionsPerNode === 'number' ? state.maxConnectionsPerNode : 10;

  return {
    verboseLogging: typeof state.verboseLogging === 'boolean' ? state.verboseLogging : defaultSettings.verboseLogging,
    maxNodes: typeof state.maxNodes === 'number' ? state.maxNodes : defaultSettings.maxNodes,
    maxConnectionsPerNode: Math.max(1, Math.min(150, maxConnectionsPerNode)),
    brandNameOverride,
    pulsesEnabled: typeof state.pulsesEnabled === 'boolean' ? state.pulsesEnabled : true,
    linesEnabled: typeof state.linesEnabled === 'boolean' ? state.linesEnabled : true,
  };
};

export const resolveBrandName = (override: string | null | undefined, serverBrand: string | null | undefined): string => {
  const cappedOverride = typeof override === 'string' ? capBrandName(override) : '';
  if (cappedOverride.trim() !== '') {
    return cappedOverride;
  }

  const cappedServerBrand = typeof serverBrand === 'string' ? capBrandName(serverBrand) : '';
  return cappedServerBrand.trim() === '' ? DEFAULT_BRAND_NAME : cappedServerBrand;
};

export const useSettingsStore = create<SettingsState>()(
  persist(
    (set) => ({
      ...defaultSettings,
      toggleVerboseLogging: () => set((state) => ({ verboseLogging: !state.verboseLogging })),
      setMaxNodes: (n) => set({ maxNodes: n }),
      setMaxConnectionsPerNode: (n) => set({ maxConnectionsPerNode: Math.max(1, Math.min(150, n)) }),
      setBrandNameOverride: (name) => set({ brandNameOverride: capBrandName(name) }),
      resetBrandNameOverride: () => set({ brandNameOverride: '' }),
      setPulsesEnabled: (enabled) => set({ pulsesEnabled: enabled }),
      setLinesEnabled: (enabled) => set({ linesEnabled: enabled }),
    }),
    {
      name: 'display-settings-storage',
      version: SETTINGS_VERSION,
      storage: createJSONStorage(() => localStorage),
      migrate: (persistedState: unknown) => readSettings(persistedState),
    }
  )
);
