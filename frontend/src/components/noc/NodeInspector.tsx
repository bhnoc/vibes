import React, { memo, useEffect, useMemo, useRef, useState } from 'react';
import { useNetworkStore } from '../../stores/networkStore';
import { useInspectorStore } from '../../stores/inspectorStore';
import { usePinStore } from '../../stores/pinStore';
import { SeverityBadge } from './SeverityBadge';
import { ServiceHealth } from './ServiceHealth';
import { NetworkMetadata } from './NetworkMetadata';

const PANEL_W = 340;
const PANEL_MAX_H = 460;
const EDGE_PAD = 12;

/**
 * Field groups, in display order. Only the keys the backend actually forwards can
 * appear here; anything not allow-listed server-side simply never arrives.
 *
 * Grouped rather than alphabetical because the question this popup answers is
 * "why is this node on my screen", and the answer reads top-down: what happened,
 * which rule decided it, what application, where it physically was, how much data.
 */
const GROUPS: Array<{ title: string; keys: string[] }> = [
  { title: 'Verdict', keys: ['type', 'subtype', 'action', 'utmaction', 'level', 'eventtype'] },
  { title: 'Policy', keys: ['policyname', 'policyid', 'policytype', 'service', 'profile'] },
  { title: 'Application', keys: ['app', 'appcat', 'apprisk', 'appact', 'applist', 'cat', 'catdesc'] },
  { title: 'Path', keys: ['srcintf', 'srcintfrole', 'dstintf', 'dstintfrole', 'srccountry', 'dstcountry'] },
  { title: 'Translation', keys: ['trandisp', 'transip', 'transport'] },
  { title: 'Wireless', keys: ['ap', 'srcssid', 'channel', 'radioband', 'signal', 'snr'] },
  { title: 'Volume', keys: ['sentbyte', 'rcvdbyte', 'sentpkt', 'rcvdpkt', 'duration', 'sessionid'] },
  { title: 'Reputation', keys: ['crscore', 'craction'] },
  { title: 'Device', keys: ['devname', 'vd', 'date', 'time', 'tz', 'logid'] },
];

const LABELS: Record<string, string> = {
  type: 'Record type', subtype: 'Subtype', action: 'Action', utmaction: 'UTM action',
  level: 'Level', eventtype: 'Event type',
  policyname: 'Policy', policyid: 'Policy ID', policytype: 'Policy type',
  service: 'Service', profile: 'Profile',
  app: 'Application', appcat: 'Category', apprisk: 'Risk', appact: 'App action',
  applist: 'App list', cat: 'Web cat ID', catdesc: 'Web category',
  srcintf: 'Src interface', srcintfrole: 'Src role', dstintf: 'Dst interface',
  dstintfrole: 'Dst role', srccountry: 'Src country', dstcountry: 'Dst country',
  trandisp: 'NAT', transip: 'Translated IP', transport: 'Translated port',
  ap: 'Access point', srcssid: 'SSID', channel: 'Channel', radioband: 'Radio band',
  signal: 'Signal (dBm)', snr: 'SNR (dB)',
  sentbyte: 'Bytes sent', rcvdbyte: 'Bytes received', sentpkt: 'Packets sent',
  rcvdpkt: 'Packets received', duration: 'Duration (s)', sessionid: 'Session ID',
  crscore: 'Threat score', craction: 'Threat action',
  devname: 'Device', vd: 'VDOM', date: 'Date', time: 'Time', tz: 'TZ', logid: 'Log ID',
};

/** Colour the verdict so a deny/block is obvious at a glance. */
function actionLevel(action?: string): 'ok' | 'critical' | 'medium' | 'info' {
  if (!action) return 'info';
  const a = action.toLowerCase();
  if (a === 'accept' || a === 'allow' || a === 'passthrough') return 'ok';
  if (a === 'deny' || a === 'block' || a === 'blocked' || a === 'drop') return 'critical';
  return 'medium';
}

function riskLevel(risk?: string): 'ok' | 'critical' | 'high' | 'medium' | 'info' {
  switch ((risk || '').toLowerCase()) {
    case 'critical': return 'critical';
    case 'high': return 'high';
    case 'elevated': case 'medium': return 'medium';
    case 'low': return 'ok';
    default: return 'info';
  }
}

const fmtBytes = (v: string): string => {
  const n = Number(v);
  if (!Number.isFinite(n)) return v;
  if (n < 1024) return `${n} B`;
  if (n < 1024 ** 2) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 ** 3) return `${(n / 1024 ** 2).toFixed(1)} MB`;
  return `${(n / 1024 ** 3).toFixed(2)} GB`;
};

/**
 * Popup showing the latest syslog record that put a node on screen.
 *
 * Reads the live node from networkStore by id each render, so the contents track
 * new records for as long as the popup stays open (see inspectorStore for why an
 * id is stored rather than a node snapshot).
 */
export const NodeInspector = memo(({ showServiceHealth }: { showServiceHealth: boolean }) => {
  const { nodeId, x, y, close } = useInspectorStore();
  const nodes = useNetworkStore(s => s.nodes);
  const { isPined, addPinningRule, removePinningRule } = usePinStore();
  const ref = useRef<HTMLDivElement | null>(null);

  // Re-render on a timer so the "Xs ago" freshness readout keeps counting while
  // the popup is open; nothing else here depends on wall-clock time.
  const [, forceTick] = useState(0);
  useEffect(() => {
    if (!nodeId) return;
    const id = window.setInterval(() => forceTick(t => t + 1), 1000);
    return () => clearInterval(id);
  }, [nodeId]);

  const node = useMemo(() => nodes.find(n => n.id === nodeId), [nodes, nodeId]);

  // Escape closes. Registered at the document level so it works regardless of
  // whether the canvas or the popup has focus.
  useEffect(() => {
    if (!nodeId) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') close();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [nodeId, close]);

  if (!nodeId) return null;

  // The node can be evicted by lifetime expiry while its popup is open. Say so
  // plainly instead of vanishing, which would look like a UI glitch.
  if (!node) {
    return (
      <Shell x={x} y={y} onClose={close} title={nodeId} subtitle="no longer on screen">
        <div style={{ padding: '14px 12px', color: 'var(--text-muted)', fontSize: '11px', lineHeight: 1.6 }}>
          This node aged out of the graph — no records have refreshed it recently.
        </div>
      </Shell>
    );
  }

  const d = node.detail;
  const pinned = isPined(node.id);
  const ageS = node.detailAt ? Math.max(0, Math.round((Date.now() - node.detailAt) / 1000)) : null;

  return (
    <Shell
      x={x}
      y={y}
      onClose={close}
      title={node.id}
      subtitle={node.detailPeer ? `flow with ${node.detailPeer}` : undefined}
      innerRef={ref}
    >
      {showServiceHealth && <ServiceHealth key={node.id} nodeId={node.id} />}
      {/* Verdict + risk summary strip */}
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: '6px', padding: '9px 12px', borderBottom: 'var(--border-inset, 1px solid rgba(255,255,255,0.1))' }}>
        {d?.action && <SeverityBadge level={actionLevel(d.action)} label={d.action.toUpperCase()} compact />}
        {d?.apprisk && <SeverityBadge level={riskLevel(d.apprisk)} label={`RISK ${d.apprisk.toUpperCase()}`} compact />}
        {d?.app && <SeverityBadge level="info" label={d.app} compact />}
        {ageS !== null && (
          <span style={{ marginLeft: 'auto', color: 'var(--text-faint)', fontSize: '10px', fontFamily: 'var(--font-mono)', alignSelf: 'center' }}>
            {ageS}s ago
          </span>
        )}
      </div>

      <NetworkMetadata identity={node.networkIdentity} address={node.id} />

      <div style={{ overflowY: 'auto', flex: '1 1 auto', minHeight: 0 }}>
        {!d ? (
          <div style={{ padding: '14px 12px', color: 'var(--text-muted)', fontSize: '11px', lineHeight: 1.6 }}>
            No syslog detail for this node yet. Detail arrives with the next record
            that references it — nodes created before this feature shipped, or from
            a non-syslog source, won't have any.
          </div>
        ) : (
          GROUPS.map(g => {
            const rows = g.keys.filter(k => d[k] !== undefined);
            if (rows.length === 0) return null;
            return (
              <section key={g.title} style={{ padding: '8px 12px 4px' }}>
                <div style={{ fontSize: '9px', letterSpacing: '0.09em', color: 'var(--text-faint)', textTransform: 'uppercase', marginBottom: '5px', fontFamily: 'var(--font-mono)' }}>
                  {g.title}
                </div>
                {rows.map(k => {
                  const isBytes = k === 'sentbyte' || k === 'rcvdbyte';
                  return (
                    <div key={k} style={{ display: 'flex', gap: '8px', alignItems: 'baseline', padding: '1.5px 0', fontSize: '11px' }}>
                      <span style={{ color: 'var(--text-muted)', flex: '0 0 42%', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                        {LABELS[k] || k}
                      </span>
                      <span
                        title={d[k]}
                        style={{ color: 'var(--text-hi)', fontFamily: 'var(--font-mono)', fontVariantNumeric: 'tabular-nums', wordBreak: 'break-word', flex: '1 1 auto' }}
                      >
                        {isBytes ? fmtBytes(d[k]) : d[k]}
                      </span>
                    </div>
                  );
                })}
              </section>
            );
          })
        )}

        {/* Ports observed on this node, which is graph-derived rather than from the record. */}
        {node.ports && node.ports.size > 0 && (
          <section style={{ padding: '8px 12px 12px' }}>
            <div style={{ fontSize: '9px', letterSpacing: '0.09em', color: 'var(--text-faint)', textTransform: 'uppercase', marginBottom: '5px', fontFamily: 'var(--font-mono)' }}>
              Ports seen
            </div>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: '4px' }}>
              {Array.from(node.ports).slice(0, 24).sort((a, b) => a - b).map(p => (
                <span key={p} style={{ fontFamily: 'var(--font-mono)', fontSize: '10px', color: 'var(--signal-teal, #00d2aa)', border: 'var(--border-inset, 1px solid rgba(255,255,255,0.1))', borderRadius: '2px', padding: '0 4px' }}>
                  {p}
                </span>
              ))}
            </div>
          </section>
        )}
      </div>

      {/* Actions */}
      <div style={{ display: 'flex', gap: '8px', padding: '8px 12px', borderTop: 'var(--border-inset, 1px solid rgba(255,255,255,0.1))' }}>
        <button
          onClick={() => (pinned ? removePinningRule(node.id) : addPinningRule(node.id))}
          style={btnStyle}
        >
          {pinned ? 'Unpin' : 'Pin node'}
        </button>
        <button onClick={() => navigator.clipboard?.writeText(node.id)} style={btnStyle}>
          Copy IP
        </button>
      </div>
    </Shell>
  );
});

const btnStyle: React.CSSProperties = {
  flex: 1,
  background: 'transparent',
  border: 'var(--border-control, 1px solid rgba(255,255,255,0.18))',
  borderRadius: '3px',
  color: 'var(--text-hi)',
  font: 'inherit',
  fontFamily: 'var(--font-mono)',
  fontSize: '10.5px',
  padding: '5px 6px',
  cursor: 'pointer',
};

/** Chrome + positioning, shared by the loaded and evicted states. */
const Shell: React.FC<{
  x: number; y: number; onClose: () => void;
  title: string; subtitle?: string;
  innerRef?: React.RefObject<HTMLDivElement>;
  children: React.ReactNode;
}> = ({ x, y, onClose, title, subtitle, innerRef, children }) => {
  // Clamp into the viewport so a node near an edge doesn't open a popup offscreen.
  const left = Math.min(Math.max(EDGE_PAD, x + 14), window.innerWidth - PANEL_W - EDGE_PAD);
  const top = Math.min(Math.max(EDGE_PAD, y - 40), Math.max(EDGE_PAD, window.innerHeight - PANEL_MAX_H - EDGE_PAD));

  return (
    <div
      ref={innerRef}
      // Stop canvas pan/zoom from reacting to interaction inside the popup.
      onMouseDown={e => e.stopPropagation()}
      onWheel={e => e.stopPropagation()}
      style={{
        position: 'fixed',
        left, top,
        width: PANEL_W,
        maxHeight: PANEL_MAX_H,
        zIndex: 1400,
        display: 'flex',
        flexDirection: 'column',
        background: 'var(--surface-card, #141414)',
        border: 'var(--border-card, 1px solid rgba(255,255,255,0.14))',
        borderRadius: '4px',
        boxShadow: '0 10px 34px rgba(0,0,0,0.55)',
        fontFamily: 'var(--font-sans)',
        color: 'var(--text-hi)',
      }}
    >
      <header style={{ display: 'flex', alignItems: 'center', gap: '8px', padding: '9px 12px', borderBottom: 'var(--border-inset, 1px solid rgba(255,255,255,0.1))' }}>
        <div style={{ minWidth: 0 }}>
          <div style={{ fontFamily: 'var(--font-mono)', fontSize: '13px', fontWeight: 700, letterSpacing: '0.02em', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
            {title}
          </div>
          {subtitle && (
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '10px', color: 'var(--text-faint)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
              {subtitle}
            </div>
          )}
        </div>
        <button
          onClick={onClose}
          aria-label="Close inspector"
          style={{ marginLeft: 'auto', background: 'transparent', border: 'none', color: 'var(--text-muted)', cursor: 'pointer', fontSize: '16px', lineHeight: 1, padding: '0 2px' }}
        >
          ×
        </button>
      </header>
      {children}
    </div>
  );
};
