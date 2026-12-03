import { useEffect, useState, memo, Suspense, lazy, useMemo, useRef } from 'react'
import { useWebSocket } from './hooks/useWebSocket'
import { usePacketProcessor } from './hooks/usePacketProcessor'
import { usePacketStore } from './stores/packetStore'
import { useNetworkStore } from './stores/networkStore'
import { useSizeStore } from './stores/sizeStore'
import { getApiBaseUrl } from './utils/websocketUtils'
import './index.css'
import { logger } from './utils/logger'
import { useWebSocketPinning } from './hooks/useWebSocketPinning'
import { useThemeStore } from './stores/themeStore'
import { useWindowStore } from './stores/windowStore'
import { DEFAULT_BRAND_NAME, resolveBrandName, useSettingsStore } from './stores/settingsStore'
import { buildLiveWebSocketUrl } from './utils/liveWebSocketUrl'
import type { LiveCaptureMode } from './utils/liveWebSocketUrl'

// Import critical components directly 
import { RendererSelector } from './components/RendererSelector'
import { CaptureContext } from './components/MinimalGraph'
import { SettingsPanel } from './components/SettingsPanel' // Direct import
import type { NetFlowHostAddress, NetFlowListenerStatus } from './components/SettingsPanel'
import { UnifiedDebugPanel } from './components/UnifiedDebugPanel'
import { PerformanceTestData } from './components/PerformanceTestData'
// import { IPDebugPage } from './components/IPDebugPage'  // Using lazy loading instead

// Only lazy load non-critical components
const StatsPanel = lazy(() => import('./components/StatsPanel').then(module => ({ default: module.StatsPanel })))
const IPDebugPage = lazy(() => import('./components/IPDebugPage').then(module => ({ default: module.IPDebugPage })))

import { CommandBar } from './components/CommandBar';
import { NocHeader, NocStatusBar, NodeInspector, PerformanceTestWindow, ReplayBanner, ReplayPicker } from './components/noc';
import { FeedStaleBanner } from './components/noc/FeedStaleBanner';
import { ThemeLegend } from './components/ThemeLegend';
import { useReplayStore, buildReplayWsUrl, clampReplaySpeed, replayDisplaySpeed } from './stores/replayStore';

// Loading fallback
const LoadingFallback = () => (
  <div style={{ 
    position: 'fixed', 
    top: '20px', 
    right: '20px', 
    background: 'rgba(0,0,0,0.8)',
    border: '1px solid #00ff00',
    padding: '10px',
    color: '#00ff00',
    zIndex: 1000
  }}>
    Loading stats...
  </div>
)

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null

export const App = memo(() => {
  // --- State Declarations ---
  const [captureMode, setCaptureMode] = useState<LiveCaptureMode>('syslog');
  const [zeekTcpAddr, setZeekTcpAddr] = useState<string>(':4777');
  const [netflowAddresses, setNetflowAddresses] = useState<NetFlowHostAddress[]>([]);
  const [netflowBindIP, setNetflowBindIP] = useState<string>('0.0.0.0');
  const [netflowPort, setNetflowPort] = useState<number>(2055);
  const [netflowStatus, setNetflowStatus] = useState<NetFlowListenerStatus | null>(null);
  const [netflowBusy, setNetflowBusy] = useState(false);
  const [interfaces, setInterfaces] = useState<{ name: string; description: string }[]>([]);
  const [selectedInterface, setSelectedInterface] = useState<string>('');
  const [currentRenderer, setCurrentRenderer] = useState('canvas');
  const [currentRoute, setCurrentRoute] = useState(window.location.hash.slice(1) || 'main');
  const [initialLoad, setInitialLoad] = useState(true);
  const [performanceTestData, setPerformanceTestData] = useState({ enabled: false, nodeCount: 0, connectionCount: 0 });
  const { showSettings, showDebug, showLegend, toggleSettings, toggleDebug, toggleLegend } = useWindowStore();
  const [showPerfTest, setShowPerfTest] = useState(false);
  const [serverBrandName, setServerBrandName] = useState(DEFAULT_BRAND_NAME);

  useEffect(() => {
    if (captureMode === 'waiting') {
      toggleSettings(true);
    }
  }, [captureMode, toggleSettings]);

  // --- Store Hooks ---
  const { packets, clearPackets } = usePacketStore()
  const { clearNetwork } = useNetworkStore()
  const { setSize } = useSizeStore()
  const { themeKey } = useThemeStore()
  const brandNameOverride = useSettingsStore(state => state.brandNameOverride)
  const brandName = resolveBrandName(brandNameOverride, serverBrandName)

  // Archive replay (docs/REPLAY.md). `replayActive` is false on every host without
  // -replay-dir, which is the production default, so the live path below is
  // untouched there and ReplayPicker renders nothing at all.
  const replayActive = useReplayStore(s => s.active)
  const replayPatternId = useReplayStore(s => s.patternId)
  const replaySpeedRequest = useReplayStore(s => s.speed)
  const replayMaxSpeed = useReplayStore(s => s.catalog?.max_speed)
  const loadReplayCatalog = useReplayStore(s => s.loadCatalog)

  // Fetch the preset menu once on load. A failure leaves catalog null, i.e. the
  // picker stays hidden — a replay-menu outage must not degrade the live UI.
  useEffect(() => {
    loadReplayCatalog()
  }, [loadReplayCatalog])

  useEffect(() => {
    void fetch('/api/status')
      .then(async response => {
        if (!response.ok) return;

        const payload: unknown = await response.json();
        if (isRecord(payload) && typeof payload.brand_name === 'string') {
          setServerBrandName(payload.brand_name);
        }
      })
      .catch(() => {
        logger.warn('Unable to load server branding; using the default site name.');
      });
  }, [])

  useEffect(() => {
    document.documentElement.setAttribute('data-theme', themeKey);
  }, [themeKey]);

  // WebSocket connection
  const wsUrl = useMemo(() => {
    // Only create a WebSocket URL if we're not in waiting mode
    if (captureMode === 'waiting') {
      logger.log('In waiting mode, not connecting to any WebSocket');
      return null;
    }

    const proto = window.location.protocol === 'https:' ? 'wss' : 'ws';
    // ALWAYS connect the WebSocket back to whichever host:port served this page.
    // This is correct behind the Vite dev proxy (localhost:5173 → /ws proxied to
    // :8080) AND when the Go backend serves the built app in production (a remote
    // client hitting 10.220.199.71:8080). We deliberately do NOT honor
    // VITE_BACKEND_HOST here: frontend/.env pins it to "localhost", which would
    // make every remote viewer try their OWN machine — the exact bug we hit.
    const wsBase = `${proto}://${window.location.host}`;

    // Archive replay, when the viewer has picked it. Checked before the live
    // selector so turning replay on actually switches the socket; turning it off
    // falls straight back through to the default source below.
    //
    // The emitted parameter set is exactly {replay, pattern, replay_speed} —
    // buildReplayWsUrl is the only place that constructs it, and adding to that
    // set is prohibited (see stores/replayStore.ts). Speed is clamped here so the
    // URL matches what the picker showed; the server clamps authoritatively.
    //
    // An unknown max_speed clamps to 1.0 rather than to the 500 default. This is
    // unreachable in practice — replayActive requires a catalog — but if it ever
    // happened, asking for slow is a visibly wrong readout, while asking for fast
    // would be a request we had no basis to make.
    if (replayActive) {
      return buildReplayWsUrl(wsBase, replayPatternId, clampReplaySpeed(replaySpeedRequest, replayMaxSpeed ?? 0))
    }

    // Plain /ws: the server decides. With -syslog-enable it yields streamed
    // syslog; otherwise simulated data. It can never yield live NIC capture on a
    // locked-down host.
    return buildLiveWebSocketUrl(wsBase, captureMode);
  }, [captureMode, replayActive, replayPatternId, replaySpeedRequest, replayMaxSpeed]);

  // Switching between live and history must not blend the two datasets in one
  // graph. Clearing on every wsUrl change also covers preset-to-preset switches.
  const lastWsUrlRef = useRef<string | null>(null);
  useEffect(() => {
    if (lastWsUrlRef.current !== null && lastWsUrlRef.current !== wsUrl) {
      clearPackets();
      clearNetwork();
    }
    lastWsUrlRef.current = wsUrl;
  }, [wsUrl, clearPackets, clearNetwork]);

  // Handle hash-based routing
  useEffect(() => {
    const handleHashChange = () => {
      setCurrentRoute(window.location.hash.slice(1) || 'main')
    }
    
    window.addEventListener('hashchange', handleHashChange)
    return () => window.removeEventListener('hashchange', handleHashChange)
  }, [])
  
  // Set initial size and update on resize
  useEffect(() => {
    // Set initial size
    setSize(window.innerWidth, window.innerHeight)
    
    // Update size on window resize
    const handleResize = () => {
      setSize(window.innerWidth, window.innerHeight)
    }
    
    window.addEventListener('resize', handleResize)
    return () => window.removeEventListener('resize', handleResize)
  }, [setSize])
  
  // Process packets into nodes and connections
  usePacketProcessor()

  // Periodically remove expired nodes and connections from the store
  useEffect(() => {
    const { removeInactiveElements } = useNetworkStore.getState();
    const id = setInterval(removeInactiveElements, 5000);
    return () => clearInterval(id);
  }, [])
  
  // NOTE: this used to read a `?ws=...interface=<nic>` parameter off the page URL
  // and switch itself into live NIC capture on load. That is removed: on a public
  // host it let anyone hand out a link that made the server capture and broadcast
  // its own traffic. The capture source is fixed server-side now.
  useEffect(() => {
    if (initialLoad) {
      setInitialLoad(false);
    }
  }, [initialLoad]);
  
  // The capture-source control plane is NOT contacted by this build.
  //
  // These effects used to GET /api/interfaces and /api/netflow/addresses (which
  // enumerate this host's NIC names and internal IPs) and poll
  // /api/netflow/status. They are removed because the source is fixed to streamed
  // syslog: there is no interface to choose and no listener to manage, and a
  // public viewer should never be able to trigger host enumeration. The backend
  // refuses these routes outright under -lockdown-capture-sources.

  
  logger.log(`🌐 WebSocket URL updated: ${wsUrl || 'none - waiting for settings'} (mode: ${captureMode}, interface: ${selectedInterface})`);

  const { status, error, captureMode: actualCaptureMode, replay: replayInfo, sendMessage } = useWebSocket(wsUrl);
  useWebSocketPinning(sendMessage);

  // Server-confirmed replay. Preferred over the local `replayActive` flag for
  // labelling: it means the server actually started the archive source, so the
  // HISTORY banner can never appear over live traffic (or vice versa) because of a
  // pending reconnect.
  const isReplaying = actualCaptureMode === 'syslog_replay' || replayInfo !== null;

  // Auto-enable fallback simulation if WebSocket is unavailable / blocked while in simulated mode
  useEffect(() => {
    if (captureMode === 'simulated' && (status === 'error' || status === 'disconnected' || status === 'waiting') && !performanceTestData.enabled) {
      logger.log('🎮 Enabling automatic browser simulation fallback for Black Hat NOC Console');
      setPerformanceTestData({ enabled: true, nodeCount: 150, connectionCount: 250 });
    } else if (status === 'connected' && performanceTestData.enabled) {
      setPerformanceTestData({ enabled: false, nodeCount: 0, connectionCount: 0 });
    }
  }, [captureMode, status, performanceTestData.enabled]);
  
  // Update local state if the server reports a different mode
  // Add a ref to track user-initiated changes to prevent conflicts
  const userInitiatedChangeRef = useRef(false);
  
  useEffect(() => {
    const serverUiMode =
      actualCaptureMode === 'zeek_conn'
        ? 'zeek'
        : actualCaptureMode === 'netflow_v9'
          ? 'netflow'
          : actualCaptureMode === 'streamed_syslog'
            ? 'syslog'
            // syslog_replay maps to null deliberately: it is not one of the UI
            // capture-source values (there is no such selector to switch to), and
            // letting it reach the 'simulated' | 'real' cast below would label
            // history as one of those. The replay banner and the header chip are
            // driven by `isReplaying` instead.
            : actualCaptureMode === 'syslog_replay' ||
                actualCaptureMode === 'unknown' ||
                actualCaptureMode === 'waiting'
              ? null
              : (actualCaptureMode as 'simulated' | 'real');
    // Only update if this is not a user-initiated change and there's a meaningful difference
    if (
      serverUiMode !== null &&
      serverUiMode !== captureMode &&
      !userInitiatedChangeRef.current
    ) {
      // Don't let hook "simulated" (reconnect/error) stomp an explicit Zeek/NetFlow selection before server mode arrives
      if ((captureMode === 'zeek' || captureMode === 'netflow' || captureMode === 'syslog') && serverUiMode === 'simulated') {
        return;
      }
      logger.log(`📡 Server reported capture mode: ${actualCaptureMode}, updating local state`);
      setCaptureMode(serverUiMode);
    }
  }, [actualCaptureMode, captureMode]);
  
  // Store error in hidden div for reference by other components
  useEffect(() => {
    const errorDiv = document.getElementById('ws-error');
    if (errorDiv && error) {
      errorDiv.textContent = error;
    }
  }, [error]);
  
  // Display permission error alert
  useEffect(() => {
    if (error && error.includes('Permission denied')) {
      // Show a more visible error message for permission issues
      alert(`🔒 Administrator Privileges Required\n\nTo capture real network traffic, this application needs to be run with administrator/root privileges.\n\nPlease restart the backend server with the appropriate permissions.`);
    }
  }, [error]);
  
  // Update title to show capture mode
  useEffect(() => {
    if (actualCaptureMode === 'real') {
      document.title = `${brandName} - REAL CAPTURE`;
    } else if (actualCaptureMode === 'simulated') {
      document.title = `${brandName} - SIMULATION`;
    } else if (actualCaptureMode === 'zeek_conn') {
      document.title = `${brandName} - ZEEK CONN`;
    } else if (actualCaptureMode === 'netflow_v9') {
      document.title = `${brandName} - NETFLOW V9`;
    } else if (actualCaptureMode === 'syslog_replay') {
      // The browser tab is often the only visible label on a wall display with the
      // window behind something else, so it says HISTORY too.
      document.title = `${brandName} - ARCHIVE REPLAY (HISTORY)`;
    } else {
      document.title = brandName;
    }
  }, [actualCaptureMode, brandName]);
  
  const handleCaptureModeChange = (mode: 'simulated' | 'real' | 'zeek' | 'netflow' | 'syslog') => {
    logger.log("🔄 User switching mode to:", mode);
    
    // Prevent multiple rapid calls
    if (userInitiatedChangeRef.current) {
      logger.log("⏳ Mode change already in progress, ignoring duplicate call");
      return;
    }
    
    // Set flag to prevent server state from overriding user choice
    userInitiatedChangeRef.current = true;
    
    // Batch all state updates together
    setCaptureMode(mode);
    clearPackets();
    clearNetwork();
    
    // Reset the flag after state has had time to propagate
    setTimeout(() => {
      userInitiatedChangeRef.current = false;
    }, 2000);
  }

  // NetFlow listener control is removed from this build. It used to POST
  // /api/netflow/start, which makes the server net.ListenUDP() on a
  // caller-supplied bind IP and port - i.e. a public viewer could open a UDP
  // socket on this host. The backend refuses these routes under
  // -lockdown-capture-sources; these stubs exist only to satisfy the
  // SettingsPanel props contract and intentionally do nothing.
  const handleNetflowStart = async () => { /* disabled: capture control locked down */ };
  const handleNetflowStop = async () => { /* disabled: capture control locked down */ };

  const handleInterfaceSelect = (iface: string) => {
    logger.log("🔌 Interface selected:", iface);
    
    // Prevent multiple rapid calls
    if (userInitiatedChangeRef.current) {
      logger.log("⏳ Interface change already in progress, ignoring duplicate call");
      return;
    }
    
    // Set flag to prevent server state from overriding user choice
    userInitiatedChangeRef.current = true;
    
    // Batch all state updates together
    setSelectedInterface(iface);
    
    // If user selects an interface, automatically switch to real mode
    if (iface && captureMode !== 'real') {
      logger.log("Switching to real mode because interface was selected");
      setCaptureMode('real');
    }
    
    clearPackets();
    clearNetwork();
    
    // Reset the flag after state has had time to propagate
    setTimeout(() => {
      userInitiatedChangeRef.current = false;
    }, 2000);
  }

  // Off / back to live. Only turns replay off — it does NOT pick a capture source,
  // so the socket falls back to whatever this deployment's default is and the
  // server stays the authority on what that means.
  const handleBackToLive = () => {
    logger.log('🔴 Leaving archive replay, returning to the default live source');
    useReplayStore.getState().backToLive();
  };

  // Handler for unified debug panel test mode changes
  const handleTestModeChange = (enabled: boolean, nodeCount: number, connectionCount: number) => {
    setPerformanceTestData({ enabled, nodeCount, connectionCount });
  }

  // Handler for renderer changes
  const handleRendererChange = (renderer: string) => {
    setCurrentRenderer(renderer);
  }
  
  // Simplified error handling - fall back to simulation only if not user-initiated
  useEffect(() => {
    if (status === 'error' && 
        (captureMode === 'real' || captureMode === 'zeek' || captureMode === 'netflow') && 
        !userInitiatedChangeRef.current) {
      logger.log('🔄 Capture failed, falling back to simulation mode');
      setCaptureMode('simulated');
      clearPackets();
      clearNetwork();
    }
  }, [status, captureMode]);

  // Memory optimization - use memo for expensive renders
  const memoizedRenderer = useMemo(() => (
    <RendererSelector 
      defaultRenderer={currentRenderer as 'canvas' | 'minimal'} 
      onChange={handleRendererChange}
      hideUI={true} // Hide built-in UI since we use the unified debug panel
    />
  ), [currentRenderer, actualCaptureMode, captureMode]); // Include capture modes to ensure re-render when mode changes

  return (
    <div className="app">
      <CaptureContext.Provider value={{ 
        captureMode:
          actualCaptureMode === 'zeek_conn'
            ? 'zeek'
            : actualCaptureMode === 'netflow_v9'
              ? 'netflow'
              : actualCaptureMode === 'real' || actualCaptureMode === 'simulated'
                ? actualCaptureMode
                : captureMode,
        captureInterface: selectedInterface 
      }}>
        {/* Black Hat NOC Header */}
        <NocHeader
          brandName={brandName}
          currentRoute={currentRoute}
          status={status}
          error={error}
          captureMode={captureMode}
          replayActive={isReplaying}
          replaySpeed={replayDisplaySpeed(replayInfo)}
          showSettings={showSettings}
          onToggleSettings={() => toggleSettings()}
          showDebug={showDebug}
          onToggleDebug={() => toggleDebug()}
          showLegend={showLegend}
          onToggleLegend={() => toggleLegend()}
        />

        {/* HISTORY banner. Renders nothing unless the server confirmed replay. */}
        <ReplayBanner active={isReplaying} info={replayInfo} onBackToLive={handleBackToLive} />
        {!isReplaying && <FeedStaleBanner />}

        {/* Hot-pattern menu. Renders nothing unless /api/replay/patterns said
          * available:true, which is false on the live production host. */}
        <ReplayPicker />

        {/* Conditionally render content based on route */}
        {currentRoute === 'debug' ? (
          <IPDebugPage />
        ) : (
          <div className="canvas-container">
            {/* Use the fully memoized renderer component for maximum stability */}
            {memoizedRenderer}
          </div>
        )}

        {showSettings && (
          <div className="sidebar">
            <div className="sidebar-section">
              <SettingsPanel 
                brandName={brandName}
                serverBrandName={serverBrandName}
                captureMode={captureMode}
                onCaptureModeChange={handleCaptureModeChange} 
                interfaces={interfaces}
                selectedInterface={selectedInterface}
                onInterfaceSelect={handleInterfaceSelect}
                zeekTcpAddr={zeekTcpAddr}
                onZeekTcpAddrChange={setZeekTcpAddr}
                netflowAddresses={netflowAddresses}
                netflowBindIP={netflowBindIP}
                onNetflowBindIPChange={setNetflowBindIP}
                netflowPort={netflowPort}
                onNetflowPortChange={setNetflowPort}
                netflowStatus={netflowStatus}
                netflowBusy={netflowBusy}
                onNetflowStart={handleNetflowStart}
                onNetflowStop={handleNetflowStop}
                wsPreviewUrl={wsUrl}
                onMinimize={() => toggleSettings(false)}
              />
            </div>
          </div>
        )}
        
        {/* Performance Test Data Generator */}
        <PerformanceTestData 
          enabled={performanceTestData.enabled}
          nodeCount={performanceTestData.nodeCount}
          connectionCount={performanceTestData.connectionCount}
        />

        {/* Unified Debug Panel */}
        <UnifiedDebugPanel 
          isOpen={showDebug}
          onMinimize={() => toggleDebug(false)}
          onTestModeChange={handleTestModeChange}
          onRendererChange={handleRendererChange}
          currentRenderer={currentRenderer}
          rendererOptions={[
            {
              key: 'canvas',
              name: '🎨 Canvas (High Performance)',
              description: 'New Canvas-based renderer - handles 1000s of objects at 60fps',
              performance: '⭐⭐⭐⭐⭐',
              status: '✅ Recommended'
            },
            {
              key: 'minimal',
              name: '⚡ Minimal DOM',
              description: 'Lightweight DOM renderer - good for < 100 objects',
              performance: '⭐⭐⭐',
              status: '⚠️ Limited scale'
            }
          ]}
        />
        <ThemeLegend isOpen={showLegend} onMinimize={() => toggleLegend(false)} />
        
        <NocStatusBar status={status} error={error} />

        {/* Node detail popup. Renders nothing until a node is clicked. */}
        <NodeInspector />
      </CaptureContext.Provider>
    </div>
  )
})
