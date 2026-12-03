import React, { memo } from 'react';
import { ReplayModeInfo, replayDisplaySpeed } from '../../stores/replayStore';
import { SeverityBadge } from './SeverityBadge';

export interface ReplayBannerProps {
  /** Server-confirmed replay: mode === 'syslog_replay' or a non-null `replay` object. */
  active: boolean;
  /** The mode message's `replay` sub-object. */
  info: ReplayModeInfo | null;
  onBackToLive: () => void;
}

/**
 * Full-width HISTORY banner.
 *
 * The whole point of replay reporting itself as `syslog_replay` everywhere is that
 * an operator can never mistake history for live traffic (docs/REPLAY.md), and the
 * UI has to carry its half of that: an amber strip that cannot be dismissed while
 * replay is on, only switched off. Deliberately louder than the header chip — a
 * conclusion drawn from the wrong dataset is the failure being prevented.
 */
export const ReplayBanner = memo(({ active, info, onBackToLive }: ReplayBannerProps) => {
  if (!active) return null;

  // From `replay.speed`, never the top-level `replaySpeed` — that one carries the
  // unrelated PCAP -speed flag and said 1x while the archive ran at 200x.
  const speed = replayDisplaySpeed(info);
  const title = info?.pattern_title;
  const severity = info?.pattern_severity;

  return (
    <div
      className="replay-banner"
      role="status"
      aria-live="polite"
      style={{
        position: 'fixed',
        top: '56px', // directly under NocHeader
        left: 0,
        right: 0,
        zIndex: 999,
        minHeight: '32px',
        display: 'flex',
        alignItems: 'center',
        gap: '12px',
        padding: '5px 18px',
        background: 'color-mix(in oklab, var(--signal-amber, #f59e0b) 18%, var(--surface-chrome, #0e0e0e))',
        borderBottom: '1px solid var(--signal-amber, #f59e0b)',
        color: 'var(--text-hi, #fff)',
        fontFamily: 'var(--font-mono)',
        overflowX: 'auto',
        whiteSpace: 'nowrap',
      }}
    >
      <span
        style={{
          font: 'var(--type-label)',
          letterSpacing: 'var(--tracking-wide, 0.14em)',
          textTransform: 'uppercase',
          fontWeight: 700,
          color: 'var(--signal-amber, #f59e0b)',
          flexShrink: 0,
        }}
      >
        ⏴ ARCHIVE REPLAY — HISTORY, NOT LIVE TRAFFIC
      </span>

      {title && (
        <span
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: '6px',
            font: 'var(--type-data-sm)',
            color: 'var(--text-muted, rgba(255,255,255,0.65))',
            minWidth: 0,
            overflow: 'hidden',
            textOverflow: 'ellipsis',
          }}
        >
          {severity && (
            <SeverityBadge
              level={severity === 'suspicious' ? 'critical' : severity === 'notable' ? 'medium' : 'info'}
              label={severity}
            />
          )}
          {title}
        </span>
      )}

      {speed !== null && (
        <span
          style={{
            font: 'var(--type-data-sm)',
            fontVariantNumeric: 'tabular-nums',
            color: 'var(--text-muted, rgba(255,255,255,0.65))',
            flexShrink: 0,
          }}
        >
          {speed}x
        </span>
      )}

      {/* Archive-relative wall clock. Labelled as archive time so it is not read as
        * "now" — the archive spans 08-13..08-16. */}
      {info?.archive_start && (
        <span
          style={{
            font: 'var(--type-data-sm)',
            fontVariantNumeric: 'tabular-nums',
            color: 'var(--text-faint, rgba(255,255,255,0.5))',
            flexShrink: 0,
          }}
        >
          archive from {info.archive_start}
        </span>
      )}

      {info?.loop && (
        <span style={{ font: 'var(--type-data-sm)', color: 'var(--text-faint)', flexShrink: 0 }}>
          looping
        </span>
      )}

      <button
        onClick={onBackToLive}
        style={{
          marginLeft: 'auto',
          flexShrink: 0,
          minHeight: '24px',
          padding: '0 10px',
          background: 'var(--card, #141414)',
          border: '1px solid var(--signal-teal, #00d2aa)',
          borderRadius: 'var(--radius-md, 8px)',
          color: 'var(--signal-teal, #00d2aa)',
          font: 'var(--type-ui-sm)',
          textTransform: 'uppercase',
          letterSpacing: '0.05em',
          cursor: 'pointer',
        }}
      >
        Back to live
      </button>
    </div>
  );
});
