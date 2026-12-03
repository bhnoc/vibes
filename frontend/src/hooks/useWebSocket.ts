import { useEffect, useState, useRef, useCallback } from 'react';
import { usePacketStore } from '../stores/packetStore';
import { useNetworkStore } from '../stores/networkStore';
import { getWebSocketUrl } from '../utils/websocketUtils';
import { logger } from '../utils/logger';
import { ReplayModeInfo, normalizeReplayModeInfo } from '../stores/replayStore';

type ConnectionStatus = 'connecting' | 'connected' | 'disconnected' | 'error' | 'waiting';
type CaptureMode = 'real' | 'simulated' | 'zeek_conn' | 'netflow_v9' | 'streamed_syslog' | 'syslog_replay' | 'unknown' | 'waiting';

interface WebSocketState {
  status: ConnectionStatus;
  error: string | null;
  captureMode: CaptureMode;
  deviceName: string;
  /**
   * The mode message's `replay` sub-object, or null when this is not a replay.
   *
   * Read the speed from HERE, not from the top-level `replaySpeed` field: that one
   * carries the unrelated PCAP `-speed` flag and reported 1x while the archive ran
   * at 200x. See replayDisplaySpeed().
   */
  replay: ReplayModeInfo | null;
  sendMessage: (message: string) => void;
}

export const RECONNECT_BASE_DELAY_MS = 500;
export const RECONNECT_MAX_DELAY_MS = 15_000;

/**
 * Reconnect delay for a given attempt number: exponential backoff, capped, then
 * jittered to 50-100% of the capped value so many viewers reconnecting after the
 * same blip don't arrive as a synchronized herd.
 *
 * Deliberately has no failure ceiling — see the reconnection-policy note in the
 * hook. `rand` is injectable so the jitter bounds are testable.
 */
export function reconnectDelayMs(attempt: number, rand: () => number = Math.random): number {
  const backoff = Math.min(
    RECONNECT_BASE_DELAY_MS * Math.pow(2, attempt),
    RECONNECT_MAX_DELAY_MS,
  );
  return backoff * (0.5 + rand() * 0.5);
}

export const useWebSocket = (url: string | null): WebSocketState => {
  const wsRef = useRef<WebSocket | null>(null);
  const isMounted = useRef<boolean>(true);

  const [state, setState] = useState<Omit<WebSocketState, 'sendMessage'>>({
    status: url ? 'connecting' : 'waiting',
    error: null,
    captureMode: 'unknown',
    deviceName: '',
    replay: null
  });
  
  const retryCount = useRef<number>(0);
  const timeoutRef = useRef<number | null>(null);
  const simulationFallbackRef = useRef<boolean>(false);

  // Reconnection policy: see reconnectDelayMs above. This is a public,
  // unattended wall-display dashboard, so it must NEVER permanently stop trying.
  // The previous MAX_RETRIES=3 ceiling set status='error' and returned without
  // scheduling another attempt, so a viewer whose connection dropped three times
  // sat on "WAITING FOR STREAM / NO SOURCE DATA" forever until they manually
  // reloaded. That was the confirmed live failure on 2026-08-16.

  // Stall watchdog. The server pings every 54s (pongWait 60s) and browsers answer
  // pings at the protocol level, so the *server* notices a dead peer — but
  // ping/pong frames are invisible to JS, so the client cannot use them to detect
  // a half-open socket that will never deliver another byte. Instead, force a
  // reconnect if no application message arrives for this long.
  //
  // The threshold must clear the upstream burst cadence by a wide margin:
  // noc.hope.net delivers ~300 records every ~18-21s with measured data gaps up
  // to 12.8s, so anything under ~30s would reconnect healthy sockets mid-quiet-
  // period. 120s is ~6x the worst observed gap; a genuinely idle upstream costs
  // one cheap reconnect every two minutes, which is the right tradeoff versus
  // silently showing a frozen graph.
  const STALL_TIMEOUT_MS = 120_000;
  const lastMessageAtRef = useRef<number>(0);
  const watchdogRef = useRef<number | null>(null);

  const PERMISSION_ERRORS = [
    'permission denied',
    'requires root',
    'requires administrator',
    'access denied',
    'no such device'
  ];
  
  const { addPacket } = usePacketStore();

  const sendMessage = useCallback((message: string) => {
    if (wsRef.current && wsRef.current.readyState === WebSocket.OPEN) {
      wsRef.current.send(message);
    } else {
      logger.warn('WebSocket not connected. Message not sent:', message);
    }
  }, []);

  useEffect(() => {
    isMounted.current = true;
    setState({
      status: url ? 'connecting' : 'waiting',
      error: null,
      captureMode: 'unknown',
      deviceName: '',
      replay: null
    });
    
    if (timeoutRef.current) {
      clearTimeout(timeoutRef.current);
    }
    if (watchdogRef.current) {
      clearInterval(watchdogRef.current);
      watchdogRef.current = null;
    }

    if (wsRef.current) {
      wsRef.current.close();
    }

    if (!url) {
      return;
    }

    retryCount.current = 0;

    // Single place that schedules the next attempt, so no close/error path can
    // leave the client with nothing pending. Backoff is capped and jittered.
    const scheduleReconnect = () => {
      if (!isMounted.current) return;
      const delay = reconnectDelayMs(retryCount.current);
      logger.log(`Reconnecting in ${Math.round(delay)}ms (attempt ${retryCount.current + 1})`);
      if (timeoutRef.current) clearTimeout(timeoutRef.current);
      timeoutRef.current = window.setTimeout(() => {
        if (!isMounted.current) return;
        retryCount.current += 1;
        connectWebSocket();
      }, delay);
    };

    const connectWebSocket = () => {
      if (!isMounted.current) return;

      logger.log(`Connecting to WebSocket at ${url} (attempt ${retryCount.current + 1})...`);

      try {
        const ws = new WebSocket(url);
        wsRef.current = ws;
        
        ws.onopen = () => {
          logger.log('WebSocket connected successfully!');
          let guess: CaptureMode = 'simulated';
          // Checked before the others so a replay socket is never briefly labelled
          // as live: the mode message confirms it a moment later, but the gap is
          // long enough to render, and mislabelling history as live is the one
          // mistake this whole feature exists to prevent.
          if (url.includes('replay=1')) {
            guess = 'syslog_replay';
          } else if (url.includes('zeek_tcp')) {
            guess = 'zeek_conn';
          } else if (url.includes('netflow')) {
            guess = 'netflow_v9';
          } else if (url.includes('syslog=')) {
            guess = 'streamed_syslog';
          }
          setState({
            status: 'connected',
            error: null,
            captureMode: guess,
            deviceName: getDeviceFromUrl(url),
            // Speed and preset are unknown until the mode message arrives; the
            // captureMode guess above is what labels the view in the meantime.
            replay: null
          });
          retryCount.current = 0;

          // Arm the stall watchdog only once connected. Treat the open itself as
          // activity so a connection established during a quiet upstream window
          // gets a full STALL_TIMEOUT_MS before being judged dead.
          lastMessageAtRef.current = Date.now();
          if (watchdogRef.current) clearInterval(watchdogRef.current);
          watchdogRef.current = window.setInterval(() => {
            if (!isMounted.current) return;
            const silent = Date.now() - lastMessageAtRef.current;
            if (silent >= STALL_TIMEOUT_MS && wsRef.current === ws) {
              logger.warn(`No data for ${Math.round(silent / 1000)}s — forcing reconnect`);
              // close() fires onclose, which schedules the reconnect; don't
              // schedule here too or two attempts race.
              ws.close();
            }
          }, 10_000);
        };

        ws.onclose = () => {
          logger.log('WebSocket connection closed');
          if (wsRef.current === ws) {
            wsRef.current = null;
            if (watchdogRef.current) {
              clearInterval(watchdogRef.current);
              watchdogRef.current = null;
            }
            if (!isMounted.current) {
              return;
            }
            setState(prev => ({ ...prev, status: 'disconnected' }));
            scheduleReconnect();
          }
        };

        ws.onerror = (error) => {
          // Do NOT schedule a reconnect here: onerror is always followed by
          // onclose, which owns retry scheduling. Also keep status as-is rather
          // than 'error' if we're already connected — a transient error on a
          // live socket shouldn't flip the UI to a failure state.
          logger.error('WebSocket error:', error);
          setState(prev => (prev.status === 'connected' ? prev : { ...prev, status: 'error', error: 'Connection error' }));
        };

        ws.onmessage = (event) => {
          // Any inbound frame counts as liveness, including control/mode messages
          // and frames that fail to parse — the socket is demonstrably alive.
          lastMessageAtRef.current = Date.now();
          try {
            const data = JSON.parse(event.data);
            if (data.type === 'mode') {
              // data.replay is `{}` for every non-replay source, which normalizes
              // to null so an empty object is never read as "replaying, details
              // unknown".
              setState(prev => ({
                ...prev,
                captureMode: data.mode || 'unknown',
                deviceName: data.interface || prev.deviceName,
                replay: normalizeReplayModeInfo(data.replay)
              }));
              if (data.error) {
                setState(prev => ({ ...prev, error: data.errorMsg }));
              }
            } else if (data.src && data.dst) {
              addPacket(data);
            }
          } catch (err) {
            logger.error('Error parsing WebSocket message:', err, event.data);
          }
        };
      } catch (err) {
        // Constructor threw, so there is no socket and no onclose will fire.
        // This path previously dead-ended too; it must schedule its own retry.
        logger.error('Error creating WebSocket:', err);
        setState({ status: 'error', error: `Failed to create WebSocket: ${(err as Error).message}`, captureMode: 'unknown', deviceName: '', replay: null });
        scheduleReconnect();
      }
    };

    connectWebSocket();

    return () => {
      isMounted.current = false;
      if (wsRef.current) {
        const ws = wsRef.current;
        wsRef.current = null;
        ws.close();
      }
      if (timeoutRef.current) {
        clearTimeout(timeoutRef.current);
      }
      if (watchdogRef.current) {
        clearInterval(watchdogRef.current);
        watchdogRef.current = null;
      }
    };
  }, [url, addPacket]);
  
  return { ...state, sendMessage };
};

// The interface= selector is no longer built or accepted by this deployment, so
// there is no per-device name to extract from the URL any more.
function getDeviceFromUrl(_url: string): string {
  return '';
}
