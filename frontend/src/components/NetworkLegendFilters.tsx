import React, { memo, useMemo } from 'react';
import { buildNetworkLegend, classifyNetworkName, networkIdentityColor } from '../network/networkIdentity';
import { useNetworkFilterStore } from '../stores/networkFilterStore';
import { useNetworkStore } from '../stores/networkStore';
import type { Theme } from '../stores/themeStore';

type NetworkLegendFiltersProps = {
  readonly theme: Theme;
};

export const NetworkLegendFilters = memo(({ theme }: NetworkLegendFiltersProps) => {
  const nodes = useNetworkStore(state => state.nodes);
  const { teamNumbers, infrastructureOnly, toggleTeam, showInfrastructure, showAll } = useNetworkFilterStore();
  const legend = useMemo(() => buildNetworkLegend(nodes), [nodes]);
  const allActive = teamNumbers.length === 0 && !infrastructureOnly;

  return (
    <section style={{ display: 'grid', gap: 'var(--spacing-2)', paddingBottom: 'var(--spacing-3)', borderBottom: 'var(--border-inset)' }}>
      <div style={{ display: 'flex', gap: 'var(--spacing-2)' }}>
        <FilterButton active={allActive} label="All" onClick={showAll} />
        <FilterButton active={infrastructureOnly} label="Infrastructure only" onClick={showInfrastructure} />
      </div>
      <div style={{ display: 'grid', gap: 'var(--spacing-1)' }}>
        {legend.teams.map(team => {
          const active = teamNumbers.includes(team.teamNumber);
          const color = networkIdentityColor(classifyNetworkName(`team-${team.teamNumber}`), theme);
          return (
            <button
              key={team.teamNumber}
              type="button"
              aria-pressed={active}
              onClick={() => toggleTeam(team.teamNumber)}
              style={rowButtonStyle(active)}
            >
              <Swatch color={color} />
              <span>{team.label}</span>
              <Count value={team.count} />
            </button>
          );
        })}
      </div>
      <div style={{ display: 'grid', gap: 'var(--spacing-1)' }}>
        {legend.infrastructure.map(row => (
          <div key={row.category} style={infoRowStyle}>
            <Swatch color={networkIdentityColor(classifyNetworkName(row.category === 'wan' ? 'WAN' : row.category), theme)} />
            <span>{row.label}</span>
            <Count value={row.count} />
          </div>
        ))}
        {legend.others.map(row => (
          <div key={row.rawName} style={infoRowStyle}>
            <span>{row.rawName}</span>
            <Count value={row.count} />
          </div>
        ))}
        <div style={infoRowStyle}><span>Unmapped</span><Count value={legend.unmappedCount} /></div>
      </div>
    </section>
  );
});

const FilterButton = ({ active, label, onClick }: { readonly active: boolean; readonly label: string; readonly onClick: () => void }) => (
  <button type="button" aria-pressed={active} onClick={onClick} style={{ ...filterButtonStyle, ...(active ? activeButtonStyle : {}) }}>
    {label}
  </button>
);

const Swatch = ({ color }: { readonly color: string }) => (
  <span aria-hidden="true" style={{ width: 'var(--spacing-2)', height: 'var(--spacing-2)', borderRadius: 'var(--radius-full)', background: color, flexShrink: 0 }} />
);

const Count = ({ value }: { readonly value: number }) => (
  <span style={{ marginLeft: 'auto', color: 'var(--text-faint)', fontVariantNumeric: 'tabular-nums' }}>{value}</span>
);

const filterButtonStyle: React.CSSProperties = {
  flex: 1,
  minHeight: 'var(--control-h-xs)',
  padding: '0 var(--spacing-2)',
  border: 'var(--border-control)',
  borderRadius: 'var(--radius-sm)',
  background: 'transparent',
  color: 'var(--text-muted)',
  font: 'var(--type-ui-sm)',
  cursor: 'pointer',
  transition: 'var(--transition-control)',
};

const activeButtonStyle: React.CSSProperties = {
  background: 'var(--wash-ok)',
  color: 'var(--signal-teal)',
  borderColor: 'var(--signal-teal)',
};

const rowButtonStyle = (active: boolean): React.CSSProperties => ({
  ...infoRowStyle,
  width: '100%',
  border: 'var(--border-control)',
  borderColor: active ? 'var(--signal-teal)' : undefined,
  borderRadius: 'var(--radius-sm)',
  background: active ? 'var(--wash-ok)' : 'transparent',
  color: active ? 'var(--text-hi)' : 'var(--text-muted)',
  cursor: 'pointer',
  transition: 'var(--transition-control)',
});

const infoRowStyle: React.CSSProperties = {
  display: 'flex',
  alignItems: 'center',
  gap: 'var(--spacing-2)',
  minHeight: 'var(--control-h-xs)',
  padding: '0 var(--spacing-2)',
  color: 'var(--text-muted)',
  font: 'var(--type-data-sm)',
};
