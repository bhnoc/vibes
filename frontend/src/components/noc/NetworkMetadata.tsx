import React from 'react';
import { liveGalaxyLabel } from '../../network/galaxyMembership';
import type { NetworkIdentity } from '../../network/networkIdentity';

export const NetworkMetadata = ({ identity, address }: { readonly identity: NetworkIdentity; readonly address?: string }) => {
  const galaxy = address ? liveGalaxyLabel({ id: address, networkIdentity: identity }) : null;
  const rows = [
    ['Network group', groupLabel(identity)],
    ['Galaxy', galaxy ?? undefined],
    ['Raw network', identity.kind === 'unmapped' ? 'Unmapped' : identity.rawName],
    ['Role', identity.kind === 'team' || identity.kind === 'infrastructure' ? identity.role : undefined],
  ].filter((row): row is [string, string] => row[1] !== undefined);

  return (
    <section style={{ padding: 'var(--spacing-2) var(--spacing-3)', borderBottom: 'var(--border-inset)' }}>
      <div style={{ font: 'var(--type-label)', letterSpacing: 'var(--tracking-label)', color: 'var(--text-faint)', textTransform: 'uppercase', marginBottom: 'var(--spacing-1)' }}>
        Network identity
      </div>
      {rows.map(([label, value]) => (
        <div key={label} style={{ display: 'flex', gap: 'var(--spacing-2)', alignItems: 'baseline', padding: 'var(--spacing-0-5) 0', font: 'var(--type-data-sm)' }}>
          <span style={{ color: 'var(--text-muted)', flex: '0 0 42%' }}>{label}</span>
          <span style={{ color: 'var(--text-hi)', wordBreak: 'break-word' }}>{value}</span>
        </div>
      ))}
    </section>
  );
};

function groupLabel(identity: NetworkIdentity): string {
  switch (identity.kind) {
    case 'team': return `Team ${identity.teamNumber}`;
    case 'infrastructure': return identity.category === 'wan' ? 'WAN' : `${identity.category[0].toUpperCase()}${identity.category.slice(1)}`;
    case 'other': return 'Other';
    case 'unmapped': return 'Unmapped';
  }
}
