import React, { memo, useMemo, useState } from 'react';
import {
  useReplayStore,
  replayPickerVisible,
  sortPatternsBySeverity,
  clampReplaySpeed,
  REPLAY_MIN_SPEED,
  HotPattern,
} from '../../stores/replayStore';
import { SeverityBadge } from './SeverityBadge';

/**
 * Hot-pattern replay picker (docs/REPLAY.md, task #13).
 *
 * Renders NOTHING unless /api/replay/patterns reported available:true. That is the
 * normal case in production — noc.hope.net runs live syslog with no -replay-dir —
 * so this must be an absent control rather than a dead one.
 *
 * The only two things this component can express are the preset id and the speed;
 * see the security note at the top of stores/replayStore.ts for why that list is
 * closed. It never touches an archive path or a capture source.
 */

/** hot-patterns.json severities → NOC badge levels. */
const SEVERITY_LEVEL: Record<string, 'critical' | 'medium' | 'info'> = {
  suspicious: 'critical',
  notable: 'medium',
  info: 'info',
};

const SEVERITY_GROUPS: Array<{ severity: string; heading: string }> = [
  { severity: 'suspicious', heading: 'Suspicious' },
  { severity: 'notable', heading: 'Notable' },
  { severity: 'info', heading: 'Baseline / Informational' },
];

/** Record counts run to 198,902 — thousands separators, tabular numerals. */
const fmtRecords = (n?: number): string =>
  typeof n === 'number' && Number.isFinite(n) ? n.toLocaleString() : '—';

const PresetRow = memo(
  ({
    pattern,
    selected,
    onSelect,
  }: {
    pattern: HotPattern;
    selected: boolean;
    onSelect: (id: string) => void;
  }) => {
    const level = SEVERITY_LEVEL[pattern.severity] || 'info';
    return (
      <button
        onClick={() => onSelect(pattern.id)}
        // replay_hint is the analysis's own advice on what speed makes the pattern
        // legible (a 61-second burst versus a 22.8-hour drizzle).
        title={pattern.replay_hint ? `${pattern.title}\n\n${pattern.replay_hint}` : pattern.title}
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: '8px',
          width: '100%',
          textAlign: 'left',
          padding: '7px 9px',
          background: selected ? 'var(--sidebar-accent, rgba(255,255,255,0.15))' : 'var(--card, #141414)',
          border: selected
            ? '1px solid var(--signal-amber, #f59e0b)'
            : 'var(--border-control, 1px solid rgba(255,255,255,0.15))',
          borderRadius: 'var(--radius-md, 8px)',
          color: selected ? 'var(--text-hi, #fff)' : 'var(--text-muted, rgba(255,255,255,0.65))',
          font: 'var(--type-ui-sm)',
          cursor: 'pointer',
          transition: 'all 0.15s ease',
        }}
      >
        <SeverityBadge level={level} compact />
        <span
          style={{
            flex: '1 1 auto',
            minWidth: 0,
            overflow: 'hidden',
            textOverflow: 'ellipsis',
            whiteSpace: 'nowrap',
          }}
        >
          {pattern.title}
        </span>
        <span
          style={{
            flexShrink: 0,
            font: 'var(--type-data-sm)',
            fontVariantNumeric: 'tabular-nums',
            color: 'var(--text-faint, rgba(255,255,255,0.5))',
          }}
        >
          {fmtRecords(pattern.expected_records)}
        </span>
      </button>
    );
  },
);

export const ReplayPicker = memo(() => {
  const { catalog, active, patternId, speed, selectPattern, setSpeed, backToLive } = useReplayStore();
  const [open, setOpen] = useState(false);
  // Kept as text so a half-typed "1." doesn't get clamped out from under the
  // cursor; committed through clampReplaySpeed on change.
  const [speedText, setSpeedText] = useState('');

  const grouped = useMemo(() => {
    const sorted = sortPatternsBySeverity(catalog?.patterns ?? []);
    return SEVERITY_GROUPS.map(g => ({
      ...g,
      patterns: sorted.filter(p => p.severity === g.severity),
    })).filter(g => g.patterns.length > 0);
  }, [catalog]);

  // Presets with a severity the UI doesn't know about must still be reachable —
  // dropping them silently would hide part of the menu after a hot-patterns.json
  // edit, and an unreachable preset is indistinguishable from a missing one.
  const ungrouped = useMemo(
    () =>
      sortPatternsBySeverity(catalog?.patterns ?? []).filter(
        p => !SEVERITY_GROUPS.some(g => g.severity === p.severity),
      ),
    [catalog],
  );

  // The whole gate: no archive on this host means no control at all.
  if (!replayPickerVisible(catalog)) return null;

  const maxSpeed = catalog!.max_speed;
  const defaultSpeed = catalog!.default_speed;

  const commitSpeed = (text: string) => {
    setSpeedText(text);
    if (text.trim() === '') {
      // Blank means "use the server's -replay-speed default" rather than a guess.
      setSpeed(null);
      return;
    }
    setSpeed(Number(text));
  };

  // What will actually be requested, so the readout can't disagree with the URL.
  const effectiveSpeed = clampReplaySpeed(speed, maxSpeed);

  // Sit below the HISTORY banner rather than under it. ReplayBanner is 32px tall
  // and only mounts while replay is on, which is the same condition as `active`.
  const top = active ? '106px' : '68px';

  if (!open) {
    return (
      <button
        onClick={() => setOpen(true)}
        style={{
          position: 'fixed',
          top,
          left: '18px',
          zIndex: 999,
          display: 'inline-flex',
          alignItems: 'center',
          gap: '8px',
          minHeight: '34px',
          padding: '0 12px',
          borderRadius: 'var(--radius-md, 8px)',
          border: active
            ? '1px solid var(--signal-amber, #f59e0b)'
            : 'var(--border-control, 1px solid rgba(255,255,255,0.15))',
          background: active ? 'color-mix(in oklab, var(--signal-amber) 15%, transparent)' : 'var(--card, #141414)',
          color: active ? 'var(--signal-amber, #f59e0b)' : 'var(--text-hi, #fff)',
          font: 'var(--type-ui-sm)',
          textTransform: 'uppercase',
          letterSpacing: '0.05em',
          cursor: 'pointer',
        }}
      >
        {active ? 'Archive Replay ▾' : 'Replay Archive ▾'}
      </button>
    );
  }

  return (
    <div
      className="replay-picker"
      // Stop wheel/drag from panning the graph underneath, as the settings panel does.
      onWheel={e => e.stopPropagation()}
      onMouseDown={e => e.stopPropagation()}
      style={{
        position: 'fixed',
        top,
        left: '18px',
        zIndex: 999,
        width: '380px',
        maxWidth: 'calc(100vw - 36px)',
        maxHeight: active ? 'calc(100vh - 160px)' : 'calc(100vh - 120px)',
        display: 'flex',
        flexDirection: 'column',
        background: 'var(--surface-card, #141414)',
        border: 'var(--border-card, 1px solid rgba(255,255,255,0.1))',
        borderRadius: 'var(--radius-xl, 14px)',
        padding: '14px',
        color: 'var(--text-hi, #fff)',
        fontFamily: 'var(--font-sans)',
        boxShadow: '0 10px 30px rgba(0,0,0,0.6)',
      }}
    >
      <div
        style={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          gap: '8px',
          paddingBottom: '10px',
          marginBottom: '10px',
          borderBottom: 'var(--border-inset, 1px solid rgba(255,255,255,0.1))',
          flexShrink: 0,
        }}
      >
        <span
          style={{
            font: 'var(--type-label)',
            letterSpacing: 'var(--tracking-wide, 0.14em)',
            textTransform: 'uppercase',
          }}
        >
          Archive Replay
        </span>
        <button onClick={() => setOpen(false)} className="minimize-btn">
          Minimize
        </button>
      </div>

      <div style={{ overflowY: 'auto', minHeight: 0, flex: '1 1 auto', paddingRight: '4px' }}>
        <p
          style={{
            font: 'var(--type-data-sm)',
            color: 'var(--text-muted, rgba(255,255,255,0.65))',
            lineHeight: 1.5,
            marginBottom: '10px',
          }}
        >
          Replays recorded FortiOS syslog from the HOPE 26 archive
          {catalog!.archive_files > 0 ? ` (${catalog!.archive_files} file${catalog!.archive_files === 1 ? '' : 's'})` : ''}.
          Selecting a preset shows HISTORY, not live traffic.
        </p>

        {/* Speed. Clamped here for honesty about what will be requested; the
          * server clamps authoritatively, so this is UX and not a control. */}
        <h3
          style={{
            margin: '0 0 8px 0',
            font: 'var(--type-label)',
            letterSpacing: 'var(--tracking-wide, 0.14em)',
            textTransform: 'uppercase',
            color: 'var(--text-faint, rgba(255,255,255,0.5))',
          }}
        >
          Speed
        </h3>
        <div style={{ display: 'flex', alignItems: 'center', gap: '8px', marginBottom: '14px' }}>
          <input
            type="number"
            min={REPLAY_MIN_SPEED}
            max={maxSpeed}
            step="1"
            value={speedText}
            placeholder={`server default ${defaultSpeed}x`}
            onChange={e => commitSpeed(e.target.value)}
            aria-label="Replay speed multiplier"
            style={{
              flex: '1 1 auto',
              minWidth: 0,
              background: 'var(--card, #141414)',
              border: 'var(--border-control, 1px solid rgba(255,255,255,0.15))',
              borderRadius: 'var(--radius-md, 8px)',
              color: 'var(--text-hi, #fff)',
              font: 'var(--type-data-sm)',
              fontVariantNumeric: 'tabular-nums',
              padding: '7px 9px',
              outline: 'none',
            }}
          />
          <span
            style={{
              font: 'var(--type-data-sm)',
              color: 'var(--text-faint, rgba(255,255,255,0.5))',
              whiteSpace: 'nowrap',
            }}
          >
            {effectiveSpeed !== null ? `${effectiveSpeed}x` : `${defaultSpeed}x`} · max {maxSpeed}x
          </span>
        </div>

        {/* Whole-archive option. Distinct from "no pattern selected": the server
          * treats an unknown id as 404 rather than as an empty filter, so the
          * unfiltered replay has to be asked for explicitly. */}
        <button
          onClick={() => selectPattern(null)}
          style={{
            display: 'block',
            width: '100%',
            textAlign: 'left',
            padding: '7px 9px',
            marginBottom: '12px',
            background: active && patternId === null ? 'var(--sidebar-accent, rgba(255,255,255,0.15))' : 'var(--card, #141414)',
            border:
              active && patternId === null
                ? '1px solid var(--signal-amber, #f59e0b)'
                : 'var(--border-control, 1px solid rgba(255,255,255,0.15))',
            borderRadius: 'var(--radius-md, 8px)',
            color: 'var(--text-hi, #fff)',
            font: 'var(--type-ui-sm)',
            cursor: 'pointer',
          }}
        >
          Entire archive (no filter)
        </button>

        {catalog!.patterns.length === 0 && (
          // Replay works without -hot-patterns; only the menu is empty. Say which
          // it is, so an empty list doesn't read as a broken fetch.
          <p style={{ font: 'var(--type-data-sm)', color: 'var(--text-faint)', lineHeight: 1.5 }}>
            No presets loaded on this server (-hot-patterns not set). The
            whole-archive replay above still works.
          </p>
        )}

        {grouped.map(group => (
          <div key={group.severity} style={{ marginBottom: '12px' }}>
            <h3
              style={{
                margin: '0 0 6px 0',
                display: 'flex',
                alignItems: 'center',
                gap: '6px',
                font: 'var(--type-label)',
                letterSpacing: 'var(--tracking-wide, 0.14em)',
                textTransform: 'uppercase',
                color: 'var(--text-faint, rgba(255,255,255,0.5))',
              }}
            >
              <SeverityBadge level={SEVERITY_LEVEL[group.severity] || 'info'} compact />
              {group.heading}
              <span style={{ fontVariantNumeric: 'tabular-nums' }}>({group.patterns.length})</span>
            </h3>
            <div style={{ display: 'flex', flexDirection: 'column', gap: '5px' }}>
              {group.patterns.map(p => (
                <PresetRow
                  key={p.id}
                  pattern={p}
                  selected={active && patternId === p.id}
                  onSelect={selectPattern}
                />
              ))}
            </div>
          </div>
        ))}

        {ungrouped.length > 0 && (
          <div style={{ marginBottom: '12px' }}>
            <h3
              style={{
                margin: '0 0 6px 0',
                font: 'var(--type-label)',
                letterSpacing: 'var(--tracking-wide, 0.14em)',
                textTransform: 'uppercase',
                color: 'var(--text-faint, rgba(255,255,255,0.5))',
              }}
            >
              Other
            </h3>
            <div style={{ display: 'flex', flexDirection: 'column', gap: '5px' }}>
              {ungrouped.map(p => (
                <PresetRow
                  key={p.id}
                  pattern={p}
                  selected={active && patternId === p.id}
                  onSelect={selectPattern}
                />
              ))}
            </div>
          </div>
        )}
      </div>

      {active && (
        <button
          onClick={backToLive}
          style={{
            flexShrink: 0,
            marginTop: '10px',
            width: '100%',
            padding: '8px 12px',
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
          Replay off — back to live
        </button>
      )}
    </div>
  );
});
