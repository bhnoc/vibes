export type InfrastructureCategory = 'red-team' | 'competition' | 'scoring' | 'staff' | 'wan';

const INFRASTRUCTURE_ORDER = ['red-team', 'competition', 'scoring', 'staff', 'wan'] as const;
const INFRASTRUCTURE_LABEL: Record<InfrastructureCategory, string> = {
  'red-team': 'Red team',
  competition: 'Competition',
  scoring: 'Scoring',
  staff: 'Staff',
  wan: 'WAN',
};

export type NetworkIdentity =
  | {
      readonly kind: 'team';
      readonly teamNumber: number;
      readonly role?: string;
      readonly rawName: string;
      readonly groupKey: string;
    }
  | {
      readonly kind: 'infrastructure';
      readonly category: InfrastructureCategory;
      readonly role?: string;
      readonly rawName: string;
      readonly groupKey: string;
    }
  | {
      readonly kind: 'other';
      readonly rawName: string;
      readonly groupKey: string;
    }
  | {
      readonly kind: 'unmapped';
      readonly groupKey: 'unmapped';
    };

export type NetworkFilter = {
  readonly teamNumbers: readonly number[];
  readonly infrastructureOnly: boolean;
};

type IdentityNode = {
  readonly id: string;
  readonly networkIdentity: NetworkIdentity;
};

type NetworkEdge = {
  readonly source: string;
  readonly target: string;
};

type NodeTheme = {
  readonly nodeSat: number;
  readonly nodeLightMin: number;
  readonly nodeLightMax: number;
};

const TEAM_PATTERN = /^team-(\d+)(?:-(.+))?$/;
// NCAE names seen live: competition-*, staff-*, scoring-*, red-team-*.
const INFRASTRUCTURE_PATTERN = /^(competition|staff|scoring|red-team)(?:-(.+))?$/i;

export function classifyNetworkName(value: string | undefined): NetworkIdentity {
  const rawName = value?.trim();
  if (!rawName || rawName === '-') return { kind: 'unmapped', groupKey: 'unmapped' };

  let firstInfrastructure: Extract<NetworkIdentity, { kind: 'infrastructure' }> | undefined;
  let firstOther: Extract<NetworkIdentity, { kind: 'other' }> | undefined;
  for (const token of rawName.split(',')) {
    const identity = classifyNetworkToken(token.trim());
    switch (identity.kind) {
      case 'team':
        return { ...identity, rawName };
      case 'infrastructure':
        firstInfrastructure ??= identity;
        break;
      case 'other':
        firstOther ??= identity;
        break;
      case 'unmapped':
        break;
      default:
        assertNever(identity);
    }
  }

  if (firstInfrastructure) return { ...firstInfrastructure, rawName };
  if (firstOther) return { ...firstOther, rawName };
  return { kind: 'unmapped', groupKey: 'unmapped' };
}

function classifyNetworkToken(rawName: string): NetworkIdentity {
  if (!rawName || rawName === '-') return { kind: 'unmapped', groupKey: 'unmapped' };

  const team = TEAM_PATTERN.exec(rawName);
  if (team) {
    const teamNumber = Number(team[1]);
    const role = team[2];
    return role
      ? { kind: 'team', teamNumber, role, rawName, groupKey: `team-${teamNumber}` }
      : { kind: 'team', teamNumber, rawName, groupKey: `team-${teamNumber}` };
  }

  const infrastructure = INFRASTRUCTURE_PATTERN.exec(rawName);
  if (infrastructure) {
    const category = infrastructure[1].toLowerCase() as InfrastructureCategory;
    const role = infrastructure[2];
    return role
      ? { kind: 'infrastructure', category, role, rawName, groupKey: `infrastructure:${category}` }
      : { kind: 'infrastructure', category, rawName, groupKey: `infrastructure:${category}` };
  }

  if (rawName === 'certificate-authority') {
    return { kind: 'infrastructure', category: 'competition', role: rawName, rawName, groupKey: 'infrastructure:competition' };
  }
  if (rawName === 'WAN') {
    return { kind: 'infrastructure', category: 'wan', rawName, groupKey: 'infrastructure:wan' };
  }
  if (rawName === 'wan-subnet') {
    return { kind: 'infrastructure', category: 'wan', role: 'subnet', rawName, groupKey: 'infrastructure:wan' };
  }

  return { kind: 'other', rawName, groupKey: `other:${rawName.toLowerCase()}` };
}

export function preferMappedIdentity(
  current: NetworkIdentity | undefined,
  incoming: NetworkIdentity,
): NetworkIdentity {
  return incoming.kind === 'unmapped' && current ? current : incoming;
}

export function networkIdentityColor(identity: NetworkIdentity, theme: NodeTheme): string {
  const lightRange = theme.nodeLightMax - theme.nodeLightMin;
  const lightMid = theme.nodeLightMin + lightRange / 2;
  switch (identity.kind) {
    case 'team': {
      // Start at blue (217): red is reserved for the red team.
      const hue = (217 + identity.teamNumber * 137.508) % 360;
      return `hsl(${hue.toFixed(0)}, ${theme.nodeSat}%, ${lightMid.toFixed(0)}%)`;
    }
    case 'infrastructure': {
      if (identity.category === 'red-team') return `hsl(2, 85%, ${lightMid.toFixed(0)}%)`;
      if (identity.category === 'scoring') return `hsl(278, 70%, ${lightMid.toFixed(0)}%)`;
      const offset = identity.category === 'competition' ? 0.8 : identity.category === 'staff' ? 0.55 : 0.3;
      const light = theme.nodeLightMin + lightRange * offset;
      return `hsl(0, 0%, ${light.toFixed(0)}%)`;
    }
    case 'other':
      return `hsl(0, 0%, ${theme.nodeLightMin.toFixed(0)}%)`;
    case 'unmapped':
      return `hsl(0, 0%, ${Math.max(20, theme.nodeLightMin - 12).toFixed(0)}%)`;
    default:
      return assertNever(identity);
  }
}

export function filterNetworkGraph<N extends IdentityNode, E extends NetworkEdge>(
  nodes: readonly N[],
  edges: readonly E[],
  filter: NetworkFilter,
): { readonly nodes: readonly N[]; readonly edges: readonly E[] } {
  if (!filter.infrastructureOnly && filter.teamNumbers.length === 0) return { nodes, edges };

  const selectedTeams = new Set(filter.teamNumbers);
  const visibleNodes = nodes.filter(node => filter.infrastructureOnly
    ? node.networkIdentity.kind === 'infrastructure'
    : node.networkIdentity.kind === 'team' && selectedTeams.has(node.networkIdentity.teamNumber));
  const visibleIds = new Set(visibleNodes.map(node => node.id));
  return {
    nodes: visibleNodes,
    edges: edges.filter(edge => visibleIds.has(edge.source) && visibleIds.has(edge.target)),
  };
}

export function buildNetworkLegend(nodes: readonly IdentityNode[]) {
  const hostIdsByTeam = new Map<number, Set<string>>();
  const infrastructureIds = new Map<InfrastructureCategory, Set<string>>(
    INFRASTRUCTURE_ORDER.map(category => [category, new Set<string>()]),
  );
  const otherIdsByName = new Map<string, Set<string>>();
  const unmappedIds = new Set<string>();

  nodes.forEach(node => {
    const identity = node.networkIdentity;
    switch (identity.kind) {
      case 'team': {
        const ids = hostIdsByTeam.get(identity.teamNumber) ?? new Set<string>();
        ids.add(node.id);
        hostIdsByTeam.set(identity.teamNumber, ids);
        break;
      }
      case 'infrastructure':
        infrastructureIds.get(identity.category)?.add(node.id);
        break;
      case 'other': {
        const ids = otherIdsByName.get(identity.rawName) ?? new Set<string>();
        ids.add(node.id);
        otherIdsByName.set(identity.rawName, ids);
        break;
      }
      case 'unmapped':
        unmappedIds.add(node.id);
        break;
      default:
        assertNever(identity);
    }
  });

  return {
    teams: Array.from(hostIdsByTeam.entries())
      .sort(([left], [right]) => left - right)
      .map(([teamNumber, ids]) => ({ teamNumber, label: `Team ${teamNumber}`, count: ids.size })),
    infrastructure: INFRASTRUCTURE_ORDER.map(category => ({
      category,
      label: INFRASTRUCTURE_LABEL[category],
      count: infrastructureIds.get(category)?.size ?? 0,
    })),
    others: Array.from(otherIdsByName.entries())
      .sort(([left], [right]) => left.localeCompare(right))
      .map(([rawName, ids]) => ({ rawName, count: ids.size })),
    unmappedCount: unmappedIds.size,
  };
}

function assertNever(value: never): never {
  throw new Error(`Unhandled network identity: ${JSON.stringify(value)}`);
}
