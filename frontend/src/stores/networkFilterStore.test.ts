import { beforeEach, describe, expect, it } from 'vitest';
import { useNetworkFilterStore } from './networkFilterStore';

describe('networkFilterStore', () => {
  beforeEach(() => useNetworkFilterStore.getState().showAll());

  it('forms a union when multiple teams are toggled', () => {
    useNetworkFilterStore.getState().toggleTeam(12);
    useNetworkFilterStore.getState().toggleTeam(1);

    expect(useNetworkFilterStore.getState()).toMatchObject({
      teamNumbers: [1, 12],
      infrastructureOnly: false,
    });
  });

  it('makes infrastructure-only exclusive', () => {
    useNetworkFilterStore.getState().toggleTeam(12);
    useNetworkFilterStore.getState().showInfrastructure();

    expect(useNetworkFilterStore.getState()).toMatchObject({
      teamNumbers: [],
      infrastructureOnly: true,
    });
  });

  it('clears every selection when All is chosen', () => {
    useNetworkFilterStore.getState().showInfrastructure();
    useNetworkFilterStore.getState().showAll();

    expect(useNetworkFilterStore.getState()).toMatchObject({
      teamNumbers: [],
      infrastructureOnly: false,
    });
  });
});
