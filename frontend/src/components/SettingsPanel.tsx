import React, { useState, useRef, useEffect } from 'react';
import { useNetworkStore } from '../stores/networkStore';
import { MAX_BRAND_NAME_LENGTH, useSettingsStore } from '../stores/settingsStore';
import { useThemeStore, THEMES } from '../stores/themeStore';
import { FiWifi, FiSliders } from 'react-icons/fi';
import { PhysicsPanel } from './PhysicsPanel';

type Tab = 'network' | 'physics';

const WifiIcon = FiWifi as React.ElementType;
const SlidersIcon = FiSliders as React.ElementType;

export type NetFlowHostAddress = {
  ip: string;
  interface: string;
  family: string;
};

export type NetFlowListenerStatus = {
  state: string;
  bind_ip: string;
  port: number;
  listen_addr: string;
  templates: number;
  datagrams_ok: number;
  datagrams_bad: number;
  flows_ok: number;
  last_error?: string;
  last_packet_at?: string;
  subscribers: number;
};

export const SettingsPanel: React.FC<{
  brandName: string;
  serverBrandName: string;
  captureMode: 'simulated' | 'real' | 'zeek' | 'netflow' | 'syslog' | 'waiting';
  onCaptureModeChange: (mode: 'simulated' | 'real' | 'zeek' | 'netflow' | 'syslog') => void;
  interfaces: Array<{ name: string; description: string }>;
  selectedInterface: string;
  onInterfaceSelect: (iface: string) => void;
  zeekTcpAddr: string;
  onZeekTcpAddrChange: (addr: string) => void;
  netflowAddresses: NetFlowHostAddress[];
  netflowBindIP: string;
  onNetflowBindIPChange: (ip: string) => void;
  netflowPort: number;
  onNetflowPortChange: (port: number) => void;
  netflowStatus: NetFlowListenerStatus | null;
  netflowBusy: boolean;
  onNetflowStart: () => void;
  onNetflowStop: () => void;
  /** Current frontend WebSocket URL (updates when mode / Zeek address changes). */
  wsPreviewUrl: string | null;
  onMinimize: () => void;
}> = ({ 
  brandName,
  serverBrandName,
  captureMode, 
  onCaptureModeChange, 
  interfaces, 
  selectedInterface, 
  onInterfaceSelect,
  zeekTcpAddr,
  onZeekTcpAddrChange,
  netflowAddresses,
  netflowBindIP,
  onNetflowBindIPChange,
  netflowPort,
  onNetflowPortChange,
  netflowStatus,
  netflowBusy,
  onNetflowStart,
  onNetflowStop,
  wsPreviewUrl,
  onMinimize
}) => {
  const [activeTab, setActiveTab] = useState<Tab>('network');
  const [ifaceOpen, setIfaceOpen] = useState(false);
  const ifaceRef = useRef<HTMLDivElement>(null);
  const { clearNetwork } = useNetworkStore();
  const {
    maxNodes,
    setMaxNodes,
    maxConnectionsPerNode,
    setMaxConnectionsPerNode,
    brandNameOverride,
    setBrandNameOverride,
    resetBrandNameOverride,
    pulsesEnabled,
    setPulsesEnabled,
    linesEnabled,
    setLinesEnabled,
  } = useSettingsStore();
  const { themeKey, setTheme } = useThemeStore();

  // Close dropdown when clicking outside
  useEffect(() => {
    const handler = (e: MouseEvent) => {
      if (ifaceRef.current && !ifaceRef.current.contains(e.target as Node)) setIfaceOpen(false);
    };
    document.addEventListener('mousedown', handler);
    return () => document.removeEventListener('mousedown', handler);
  }, []);

  const [position, setPosition] = useState({ x: typeof window !== 'undefined' ? window.innerWidth - 380 : 800, y: 68 });
  const [isDragging, setIsDragging] = useState(false);
  const dragRef = useRef({ startX: 0, startY: 0, initialX: 0, initialY: 0 });

  useEffect(() => {
    if (!isDragging) return;
    const handleMouseMove = (e: MouseEvent) => {
      const dx = e.clientX - dragRef.current.startX;
      const dy = e.clientY - dragRef.current.startY;
      setPosition({
        x: Math.max(0, Math.min(window.innerWidth - 300, dragRef.current.initialX + dx)),
        y: Math.max(0, Math.min(window.innerHeight - 80, dragRef.current.initialY + dy)),
      });
    };
    const handleMouseUp = () => {
      setIsDragging(false);
    };
    window.addEventListener('mousemove', handleMouseMove);
    window.addEventListener('mouseup', handleMouseUp);
    return () => {
      window.removeEventListener('mousemove', handleMouseMove);
      window.removeEventListener('mouseup', handleMouseUp);
    };
  }, [isDragging]);

  const handleHeaderMouseDown = (e: React.MouseEvent) => {
    if ((e.target as HTMLElement).tagName === 'BUTTON') return;
    setIsDragging(true);
    dragRef.current = {
      startX: e.clientX,
      startY: e.clientY,
      initialX: position.x,
      initialY: position.y,
    };
  };

  const handlePanelMouseDown = (e: React.MouseEvent) => {
    e.stopPropagation();
  };

  const handlePanelWheel = (e: React.WheelEvent) => {
    // Keep scroll inside the panel; don't zoom/pan the canvas underneath.
    e.stopPropagation();
  };

  return (
    <div
      className="settings-panel"
      onMouseDown={handlePanelMouseDown}
      onWheel={handlePanelWheel}
      style={{ top: `${position.y}px`, left: `${position.x}px`, right: 'auto' }}
    >
      <div
        onMouseDown={handleHeaderMouseDown}
        style={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          cursor: 'move',
          paddingBottom: '12px',
          marginBottom: '12px',
          borderBottom: 'var(--border-inset, 1px solid rgba(255,255,255,0.1))',
        }}
      >
        <span
          style={{
            font: 'var(--type-label)',
            letterSpacing: '0.14em',
            color: 'var(--text-hi, #fff)',
            textTransform: 'uppercase',
          }}
        >
          SETTINGS
        </span>
        <button onClick={onMinimize} className="minimize-btn">Minimize</button>
      </div>
      
      {/* Tab Navigation */}
      <div className="button-group">
        <button 
          className={activeTab === 'network' ? 'active' : ''}
          onClick={() => setActiveTab('network')}
        >
          <WifiIcon style={{display: 'inline-block', marginRight: '5px', verticalAlign: 'middle'}} />
          Network
        </button>
        <button 
          className={activeTab === 'physics' ? 'active' : ''}
          onClick={() => setActiveTab('physics')}
        >
          <SlidersIcon style={{display: 'inline-block', marginRight: '5px', verticalAlign: 'middle'}} />
          Physics
        </button>
      </div>

      {/* Tab Content */}
      <div className="tab-content">
        {activeTab === 'network' && (
          <div style={{marginTop: '20px'}}>
            <h3>Theme</h3>
            <div className="button-group" style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '8px' }}>
              {Object.values(THEMES).map(t => (
                <button
                  key={t.key}
                  className={themeKey === t.key ? 'active' : ''}
                  onClick={() => setTheme(t.key)}
                  style={{ fontSize: '11px', padding: '8px 4px', textOverflow: 'ellipsis', overflow: 'hidden', whiteSpace: 'nowrap' }}
                  title={t.label}
                >
                  {t.label}
                </button>
              ))}
            </div>

            <div style={{ marginTop: 'var(--spacing-5)' }}>
              <h3>Branding</h3>
              <label htmlFor="site-name">Site name</label>
              <input
                id="site-name"
                type="text"
                value={brandNameOverride}
                placeholder={serverBrandName}
                maxLength={MAX_BRAND_NAME_LENGTH}
                onChange={event => setBrandNameOverride(event.target.value)}
                aria-describedby="site-name-context"
                style={{
                  width: '100%',
                  boxSizing: 'border-box',
                  marginTop: 'var(--spacing-2)',
                  padding: 'var(--spacing-2) var(--spacing-3)',
                  background: 'var(--card)',
                  border: 'var(--border-control)',
                  borderRadius: 'var(--radius-md)',
                  color: 'var(--text-hi)',
                  font: 'var(--type-data-sm)',
                }}
              />
              <div
                id="site-name-context"
                style={{
                  marginTop: 'var(--spacing-2)',
                  color: 'var(--text-faint)',
                  font: 'var(--type-data-sm)',
                  lineHeight: 1.5,
                }}
              >
                Effective: {brandName}. Server default: {serverBrandName}.
              </div>
              <button
                type="button"
                className="minimize-btn"
                disabled={brandNameOverride === ''}
                onClick={resetBrandNameOverride}
                style={{
                  marginTop: 'var(--spacing-2)',
                  opacity: brandNameOverride === '' ? 0.5 : 1,
                  cursor: brandNameOverride === '' ? 'default' : 'pointer',
                }}
              >
                Reset to server default
              </button>
            </div>

            {/* Capture-source selection is intentionally NOT exposed.
              *
              * This is a PUBLIC, unauthenticated deployment. Letting a viewer pick
              * `real` (live NIC capture) would stream this host's own traffic -
              * private IPs and internal VPC flows - to anonymous visitors, and
              * `zeek`/`netflow` would make the server bind listening ports. The
              * source is fixed server-side to streamed syslog.
              *
              * NOTE: removing these controls is a UX measure, not a security
              * control - it removes discoverability and prevents accidental
              * clicks, but anyone can craft a WebSocket URL by hand. The real
              * enforcement is the backend's -lockdown-capture-sources flag plus
              * the reverse-proxy allow-list.
              */}
            <h3>Capture Source</h3>
            <p style={{ fontSize: '11px', opacity: 0.8, color: 'var(--text-muted)' }}>
              Streamed FortiGate/FortiOS syslog (HOPE 26 NOC). Fixed for this
              deployment; source switching is disabled server-side.
            </p>


            <div style={{ marginTop: '20px' }}>
              <h3>Display</h3>
              <label>Max Nodes on Screen: {maxNodes}</label>
              <input
                type="range"
                min="50"
                max="1000"
                step="50"
                value={maxNodes}
                onChange={(e) => setMaxNodes(Number(e.target.value))}
                style={{ width: '100%', marginTop: '6px' }}
              />
              <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: '14px', opacity: 0.85 }}>
                <span>50</span><span>1000</span>
              </div>
            </div>

            <div style={{ marginTop: '16px' }}>
              <label>Max Connections per Node: {maxConnectionsPerNode}</label>
              <input
                type="range"
                min="1"
                max="150"
                step="1"
                value={maxConnectionsPerNode}
                onChange={(e) => setMaxConnectionsPerNode(Number(e.target.value))}
                style={{ width: '100%', marginTop: '6px' }}
              />
              <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: '14px', opacity: 0.85 }}>
                <span>1</span><span>150</span>
              </div>
            </div>

            <div style={{ marginTop: '16px', display: 'flex', flexDirection: 'column', gap: '8px' }}>
              <label style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', cursor: 'pointer' }}>
                <span style={{ fontSize: '12px' }}>Pulses (Projectiles)</span>
                <input
                  type="checkbox"
                  checked={pulsesEnabled}
                  onChange={(e) => setPulsesEnabled(e.target.checked)}
                />
              </label>
              <label style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', cursor: 'pointer' }}>
                <span style={{ fontSize: '12px' }}>Connection Lines</span>
                <input
                  type="checkbox"
                  checked={linesEnabled}
                  onChange={(e) => setLinesEnabled(e.target.checked)}
                />
              </label>
            </div>

            <button
              onClick={clearNetwork}
              style={{
                background: 'rgba(255, 0, 0, 0.7)',
                border: '1px solid #ff0000',
                color: 'white',
                width: '100%',
                marginTop: '20px'
              }}
            >
              Clear Network Data
            </button>
          </div>
        )}

        {activeTab === 'physics' && (
          <PhysicsPanel />
        )}
      </div>
    </div>
  );
}; 
