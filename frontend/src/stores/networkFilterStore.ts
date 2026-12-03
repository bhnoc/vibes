import { create } from 'zustand';
import type { NetworkFilter } from '../network/networkIdentity';

type NetworkFilterState = NetworkFilter & {
  toggleTeam(...[]: [number]): void;
  showInfrastructure(): void;
  showAll(): void;
};

export const useNetworkFilterStore = create<NetworkFilterState>(set => ({
  teamNumbers: [],
  infrastructureOnly: false,
  toggleTeam: teamNumber => set(state => ({
    infrastructureOnly: false,
    teamNumbers: state.teamNumbers.includes(teamNumber)
      ? state.teamNumbers.filter(value => value !== teamNumber)
      : [...state.teamNumbers, teamNumber].sort((left, right) => left - right),
  })),
  showInfrastructure: () => set({ infrastructureOnly: true, teamNumbers: [] }),
  showAll: () => set({ infrastructureOnly: false, teamNumbers: [] }),
}));
