import React, { memo, useEffect, useState } from 'react';
import { feedStaleness, formatSilence, type FeedStaleness } from '../../utils/feedStaleness';

const POLL_MS = 30000;

/**
 * Full-width strip under the header when the sensor has stopped delivering
 * data, so an empty map reads as "sensor paused since HH:MM", not "vibes broke".
 * Polls /api/status; disappears on its own when data resumes.
 */
export const FeedStaleBanner = memo(() => {
  const [state, setState] = useState<FeedStaleness>({ stale: false });

  useEffect(() => {
    let cancelled = false;
    const poll = () => {
      fetch('/api/status')
        .then(response => (response.ok ? response.json() : null))
        .then(payload => {
          if (!cancelled) setState(feedStaleness(payload, Date.now()));
        })
        .catch(() => undefined);
    };
    poll();
    const timer = window.setInterval(poll, POLL_MS);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, []);

  if (!state.stale || !state.lastDataAt || state.silentForMs === undefined) return null;
  const since = state.lastDataAt.toISOString().slice(11, 16);

  return (
    <div
      className="feed-stale-banner"
      role="status"
      aria-live="polite"
      style={{
        position: 'fixed',
        top: '56px',
        left: 0,
        right: 0,
        zIndex: 40,
        padding: '6px 16px',
        background: 'rgba(120, 72, 0, 0.92)',
        borderBottom: '1px solid rgba(255, 176, 32, 0.7)',
        color: '#ffd58a',
        fontFamily: 'monospace',
        fontSize: '12px',
        letterSpacing: '0.04em',
        textAlign: 'center',
      }}
    >
      SENSOR FEED PAUSED: no new data since {since} UTC ({formatSilence(state.silentForMs)} ago).
      Vibes is waiting and resumes automatically when the sensor sends again.
    </div>
  );
});

FeedStaleBanner.displayName = 'FeedStaleBanner';
