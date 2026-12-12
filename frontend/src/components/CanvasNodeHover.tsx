import React, { forwardRef, useImperativeHandle, useRef } from 'react';
import { liveGalaxyLabel } from '../network/galaxyMembership';
import type { NetworkIdentity } from '../network/networkIdentity';

export type CanvasNodeHoverHandle = {
  show(...[]: [string, NetworkIdentity, number, number]): void;
  move(...[]: [number, number]): void;
  hide(): void;
};

export const CanvasNodeHover = forwardRef<CanvasNodeHoverHandle>((_, handleRef) => {
  const rootRef = useRef<HTMLDivElement>(null);
  const ipRef = useRef<HTMLDivElement>(null);
  const groupRef = useRef<HTMLDivElement>(null);
  const rawRef = useRef<HTMLDivElement>(null);
  const roleRef = useRef<HTMLDivElement>(null);
  const identityRef = useRef<string | null>(null);

  useImperativeHandle(handleRef, () => ({
    show: (ip, identity, clientX, clientY) => {
      const root = rootRef.current;
      if (!root) return;
      const rawName = identity.kind === 'unmapped' ? '' : identity.rawName;
      const role = identity.kind === 'team' || identity.kind === 'infrastructure' ? identity.role ?? '' : '';
      const galaxyLabel = liveGalaxyLabel({ id: ip, networkIdentity: identity });
      const identityKey = `${ip}:${identity.groupKey}:${rawName}:${role}:${galaxyLabel ?? ''}`;
      if (identityRef.current !== identityKey) {
        identityRef.current = identityKey;
        if (ipRef.current) ipRef.current.textContent = ip;
        if (groupRef.current) groupRef.current.textContent = galaxyLabel ?? identityLabel(identity);
        if (rawRef.current) rawRef.current.textContent = identity.kind === 'unmapped' ? 'Unmapped' : identity.rawName;
        if (roleRef.current) {
          roleRef.current.textContent = identity.kind === 'team' || identity.kind === 'infrastructure' ? identity.role ?? '' : '';
          roleRef.current.hidden = roleRef.current.textContent === '';
        }
      }
      root.hidden = false;
      root.style.transform = `translate3d(${clientX + 12}px, ${clientY + 12}px, 0)`;
    },
    move: (clientX, clientY) => {
      const root = rootRef.current;
      if (root && !root.hidden) root.style.transform = `translate3d(${clientX + 12}px, ${clientY + 12}px, 0)`;
    },
    hide: () => {
      identityRef.current = null;
      if (rootRef.current) rootRef.current.hidden = true;
    },
  }), []);

  return (
    <div ref={rootRef} hidden style={hoverStyle}>
      <div ref={ipRef} style={{ color: 'var(--text-hi)', font: 'var(--type-data)' }} />
      <MetadataRow label="Group" valueRef={groupRef} />
      <MetadataRow label="Network" valueRef={rawRef} />
      <MetadataRow label="Role" valueRef={roleRef} />
    </div>
  );
});

CanvasNodeHover.displayName = 'CanvasNodeHover';

const MetadataRow = ({ label, valueRef }: { readonly label: string; readonly valueRef: React.RefObject<HTMLDivElement> }) => (
  <div style={{ display: 'flex', gap: 'var(--spacing-2)', alignItems: 'baseline' }}>
    <span style={{ color: 'var(--text-faint)' }}>{label}</span>
    <div ref={valueRef} style={{ marginLeft: 'auto', color: 'var(--text-body)', textAlign: 'right' }} />
  </div>
);

function identityLabel(identity: NetworkIdentity): string {
  switch (identity.kind) {
    case 'team': return `Team ${identity.teamNumber}`;
    case 'infrastructure': return identity.category === 'wan' ? 'WAN' : `${identity.category[0].toUpperCase()}${identity.category.slice(1)}`;
    case 'other': return 'Other';
    case 'unmapped': return 'Unmapped';
  }
}

const hoverStyle: React.CSSProperties = {
  position: 'fixed',
  top: 0,
  left: 0,
  zIndex: 1300,
  minWidth: 'calc(var(--spacing-20) * 2)',
  padding: 'var(--spacing-2) var(--spacing-3)',
  border: 'var(--border-card)',
  borderRadius: 'var(--radius-md)',
  background: 'var(--surface-overlay)',
  boxShadow: 'var(--shadow-lg)',
  backdropFilter: 'var(--blur-overlay)',
  color: 'var(--text-muted)',
  font: 'var(--type-data-sm)',
  pointerEvents: 'none',
  willChange: 'transform',
};
