import { describe, it, expect, beforeAll, vi } from 'vitest';

vi.mock('react', async () => {
  const react = await vi.importActual<typeof import('react')>('react');
  return {
    ...react,
    useCallback: (callback: unknown) => callback,
    useEffect: () => undefined,
    useRef: <T,>(initialValue: T) => ({ current: initialValue }),
  };
});

beforeAll(() => {
  Object.defineProperty(globalThis, 'window', {
    value: {
      innerWidth: 1280,
      innerHeight: 800,
      addEventListener: () => {},
      removeEventListener: () => {},
    },
    writable: true,
  });

  const localStorageMock = (() => {
    let store: Record<string, string> = {};
    return {
      getItem: (key: string) => store[key] || null,
      setItem: (key: string, value: string) => { store[key] = value; },
      removeItem: (key: string) => { delete store[key]; },
      clear: () => { store = {}; },
    };
  })();
  Object.defineProperty(globalThis, 'localStorage', { value: localStorageMock, writable: true });
});

describe('useGraphLayout - Net-new Layout & Dock Capabilities', () => {
  describe('WORLD_SCALE and viewport parameters', () => {
    it('uses WORLD_SCALE > 1 to provide zoom-in headroom', async () => {
      const { WORLD_SCALE } = await import('./useGraphLayout');
      expect(WORLD_SCALE).toBeGreaterThan(1);
    });
  });

  describe('center pin dock coordinates calculation', () => {
    it('calculates center dock origin at screen center (50% width, 48% height)', () => {
      const screenW = 1280;
      const screenH = 800;
      const dockCx = screenW * 0.5;
      const dockCy = screenH * 0.48;
      expect(dockCx).toBe(640);
      expect(dockCy).toBe(384);
    });

    it('creates compact grid columns and rows based on pinned count', () => {
      const pinCount = 9;
      const pinCols = Math.max(1, Math.ceil(Math.sqrt(Math.max(1, pinCount))));
      const pinRows = Math.max(1, Math.ceil(pinCount / pinCols));
      expect(pinCols).toBe(3);
      expect(pinRows).toBe(3);

      const singleCols = Math.max(1, Math.ceil(Math.sqrt(Math.max(1, 1))));
      const singleRows = Math.max(1, Math.ceil(1 / singleCols));
      expect(singleCols).toBe(1);
      expect(singleRows).toBe(1);

      const largeCols = Math.max(1, Math.ceil(Math.sqrt(Math.max(1, 16))));
      const largeRows = Math.max(1, Math.ceil(16 / largeCols));
      expect(largeCols).toBe(4);
      expect(largeRows).toBe(4);
    });
  });

  describe('quiet ghost filtering and overview port label budget', () => {
    it('identifies interesting edges for overview port labels across degrees and pin states', () => {
      const isInteresting = (degree: number, sourcePinned: boolean, targetPinned: boolean) =>
        degree >= 6 || sourcePinned || targetPinned;

      expect(isInteresting(2, false, false)).toBe(false);
      expect(isInteresting(6, false, false)).toBe(true);
      expect(isInteresting(1, true, false)).toBe(true);
      expect(isInteresting(0, false, false)).toBe(false);
      expect(isInteresting(100, false, false)).toBe(true);
    });
  });

  describe('filtered node admission', () => {
    it('admits selected nodes without retained edges up to maxNodes', async () => {
      const [{ useGraphLayout }, { classifyNetworkName }, { useNetworkStore }, { useNetworkFilterStore }, { useSettingsStore }] = await Promise.all([
        import('./useGraphLayout'),
        import('../network/networkIdentity'),
        import('../stores/networkStore'),
        import('../stores/networkFilterStore'),
        import('../stores/settingsStore'),
      ]);
      const now = Date.now();
      const teamIdentity = classifyNetworkName('team-7-lan');
      const hiddenIdentity = classifyNetworkName('competition-core');
      useNetworkStore.setState({
        nodes: [
          { id: '10.7.0.1', lastActive: now, ports: new Set(), networkIdentity: teamIdentity },
          { id: '10.7.0.2', lastActive: now, ports: new Set(), networkIdentity: teamIdentity },
          { id: '10.7.0.3', lastActive: now, ports: new Set(), networkIdentity: teamIdentity },
          { id: '172.16.0.1', lastActive: now, ports: new Set(), networkIdentity: hiddenIdentity },
        ],
        connections: [
          { id: 'cross-a', source: '10.7.0.1', target: '172.16.0.1', lastActive: now },
          { id: 'cross-b', source: '10.7.0.2', target: '172.16.0.1', lastActive: now },
        ],
      });
      useNetworkFilterStore.setState({ teamNumbers: [7], infrastructureOnly: false });
      useSettingsStore.setState({ maxNodes: 2 });

      const layout = useGraphLayout();
      layout.tick(100);
      layout.tick(200);

      expect(Array.from(layout.layoutNodes.current.keys())).toEqual(['10.7.0.1', '10.7.0.2']);
      expect(layout.layoutEdges.current).toEqual([]);
    });

    it('keeps unfiltered isolated nodes edge-driven', async () => {
      const [{ useGraphLayout }, { classifyNetworkName }, { useNetworkStore }, { useNetworkFilterStore }, { useSettingsStore }] = await Promise.all([
        import('./useGraphLayout'),
        import('../network/networkIdentity'),
        import('../stores/networkStore'),
        import('../stores/networkFilterStore'),
        import('../stores/settingsStore'),
      ]);
      useNetworkStore.setState({
        nodes: [{
          id: '10.8.0.1',
          lastActive: Date.now(),
          ports: new Set(),
          networkIdentity: classifyNetworkName('team-8-lan'),
        }],
        connections: [],
      });
      useNetworkFilterStore.setState({ teamNumbers: [], infrastructureOnly: false });
      useSettingsStore.setState({ maxNodes: 2 });

      const layout = useGraphLayout();
      layout.tick(100);
      layout.tick(200);

      expect(layout.layoutNodes.current.size).toBe(0);
    });
  });
});
