import React, { useCallback, useEffect, useState } from 'react';

/**
 * NetFlow v9 collector panel (from bhnoc/vibes#46), rebuilt for the
 * server-decides model: it reads /api/status itself, so the rest of the UI is
 * unchanged.
 *
 * - Locked-down server (a public host): read-only listener stats, shown only
 *   when NetFlow is the source. The operator starts it with -netflow-listen.
 * - Unlocked server (local / lab): #46's bind address, port and start/stop.
 *   The server makes NetFlow the default source while it listens, so the view
 *   reloads after start/stop to pick it up.
 */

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

type ServerView = { lockdown: boolean; netflow: NetFlowListenerStatus | null };

const POLL_MS = 3000;

const fieldStyle: React.CSSProperties = {
  width: '100%',
  padding: '8px 10px',
  marginBottom: '10px',
  background: 'var(--card, #141414)',
  border: 'var(--border-control, 1px solid rgba(255, 255, 255, 0.15))',
  borderRadius: 'var(--radius-sm, 6px)',
  color: 'var(--text-hi, #fff)',
  font: 'var(--type-mono)',
};

const buttonStyle = (disabled: boolean, active = false): React.CSSProperties => ({
  flex: 1,
  padding: '8px 10px',
  background: active ? 'var(--wash-ok, rgba(34,197,94,0.15))' : 'var(--card, #141414)',
  border: 'var(--border-control, 1px solid rgba(255, 255, 255, 0.15))',
  borderRadius: 'var(--radius-sm, 6px)',
  color: 'var(--text-hi, #fff)',
  cursor: disabled ? 'not-allowed' : 'pointer',
  opacity: disabled ? 0.6 : 1,
});

/** Whether the panel has anything to show for this server. */
export function showNetFlowPanel(serverCaptureMode: string | null, lockdown: boolean | null): boolean {
  if (lockdown === null) return false;
  return serverCaptureMode === 'netflow_v9' || !lockdown;
}

export const NetFlowPanel: React.FC<{ serverCaptureMode: string | null }> = ({ serverCaptureMode }) => {
  const [view, setView] = useState<ServerView | null>(null);
  const [addresses, setAddresses] = useState<NetFlowHostAddress[]>([]);
  const [bindIP, setBindIP] = useState('0.0.0.0');
  const [port, setPort] = useState(2055);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const refresh = useCallback(() => {
    fetch('/api/status')
      .then(response => (response.ok ? response.json() : null))
      .then(payload => {
        if (!payload) return;
        setView({ lockdown: payload.capture_lockdown === true, netflow: payload.netflow ?? null });
      })
      .catch(() => undefined);
  }, []);

  useEffect(() => {
    refresh();
    const timer = window.setInterval(refresh, POLL_MS);
    return () => window.clearInterval(timer);
  }, [refresh]);

  const unlocked = view !== null && !view.lockdown;
  useEffect(() => {
    if (!unlocked) return;
    fetch('/api/netflow/addresses')
      .then(response => (response.ok ? response.json() : []))
      .then((list: NetFlowHostAddress[]) => setAddresses(Array.isArray(list) ? list : []))
      .catch(() => undefined);
  }, [unlocked]);

  if (!view || !showNetFlowPanel(serverCaptureMode, view.lockdown)) return null;
  const status = view.netflow;
  const listening = status?.state === 'listening';

  const control = (path: 'start' | 'stop') => {
    setBusy(true);
    setError(null);
    fetch(`/api/netflow/${path}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: path === 'start' ? JSON.stringify({ ip: bindIP, port }) : undefined,
    })
      .then(async response => {
        if (!response.ok) throw new Error((await response.text()).trim() || `HTTP ${response.status}`);
        // The server's default source just changed; reconnect the view to it.
        window.location.reload();
      })
      .catch((err: Error) => {
        setError(err.message);
        setBusy(false);
        refresh();
      });
  };

  return (
    <div style={{ marginTop: '16px' }}>
      <h3>NetFlow v9 collector</h3>
      <p style={{ fontSize: '11px', opacity: 0.8, marginBottom: '10px', color: 'var(--text-muted)' }}>
        {unlocked
          ? 'Point a NetFlow v9 exporter at this host and start the listener; flows become the live source (slower than a span).'
          : 'Configured on the server with -netflow-listen.'}
      </p>

      {unlocked && (
        <>
          <label style={{ display: 'block', fontSize: '11px', color: 'var(--text-muted)', marginBottom: '4px' }}>Listen IP</label>
          <select value={bindIP} onChange={e => setBindIP(e.target.value)} disabled={listening || busy} style={fieldStyle}>
            {addresses.length === 0 && <option value={bindIP}>{bindIP}</option>}
            {addresses.map(a => (
              <option key={`${a.ip}-${a.interface}`} value={a.ip}>
                {a.ip === '0.0.0.0' ? '0.0.0.0 (all interfaces)' : `${a.ip} (${a.interface})`}
              </option>
            ))}
          </select>
          <label style={{ display: 'block', fontSize: '11px', color: 'var(--text-muted)', marginBottom: '4px' }}>UDP port</label>
          <input
            type="number"
            min={1024}
            max={65535}
            value={port}
            onChange={e => setPort(Number(e.target.value) || 2055)}
            disabled={listening || busy}
            style={{ ...fieldStyle, marginBottom: '12px' }}
          />
          <div style={{ display: 'flex', gap: '8px', marginBottom: '12px' }}>
            <button type="button" onClick={() => control('start')} disabled={busy || listening} style={buttonStyle(busy || listening, listening)}>
              Start listener
            </button>
            <button type="button" onClick={() => control('stop')} disabled={busy || !listening} style={buttonStyle(busy || !listening)}>
              Stop listener
            </button>
          </div>
        </>
      )}

      <div
        style={{
          padding: '10px 12px',
          background: 'var(--surface-card, rgba(255,255,255,0.03))',
          border: 'var(--border-card, 1px solid rgba(255, 255, 255, 0.1))',
          borderRadius: 'var(--radius-sm, 6px)',
          font: 'var(--type-mono)',
          fontSize: '11px',
          color: 'var(--text-muted)',
        }}
      >
        <div style={{ marginBottom: '4px' }}>
          Status:{' '}
          <span style={{
            color: listening ? 'var(--signal-teal, #2dd4bf)' : status?.state === 'error' ? 'var(--signal-red, #f87171)' : 'var(--text-hi, #fff)',
            textTransform: 'uppercase',
            letterSpacing: '0.04em',
          }}>
            {status?.state || 'stopped'}
          </span>
        </div>
        {status?.listen_addr && <div style={{ marginBottom: '4px' }}>Listening on: {status.listen_addr}</div>}
        {status && (
          <div style={{ marginBottom: '4px' }}>
            Templates {status.templates} · flows {status.flows_ok} · datagrams {status.datagrams_ok} ok / {status.datagrams_bad} bad
          </div>
        )}
        {status?.last_packet_at && <div style={{ marginBottom: '4px' }}>Last datagram: {new Date(status.last_packet_at).toLocaleTimeString()}</div>}
        {status?.last_error && <div style={{ color: 'var(--signal-red, #f87171)' }}>Last error: {status.last_error}</div>}
        {error && <div style={{ color: 'var(--signal-red, #f87171)' }}>{error}</div>}
      </div>
    </div>
  );
};
