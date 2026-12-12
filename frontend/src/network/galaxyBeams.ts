import type { DetailLevel } from './galaxyRules';

export type GalaxyBeam = {
  readonly id: string;
  readonly cloudId: string;
  /** Set when the beam aims at one ThousandEyes target address. Null is the single beam to the cloud. */
  readonly address: string | null;
};

/**
 * Beams are drawn only for clouds that already exist, and a cloud exists only
 * when a ThousandEyes test targets it. Far and middle zoom collapse every
 * target in that cloud into one beam. Close zoom draws one beam per target
 * address.
 */
export function beamsFor(
  groups: readonly { id: string; addresses: readonly string[] }[],
  detail: DetailLevel,
): GalaxyBeam[] {
  const beams: GalaxyBeam[] = [];
  for (const group of groups) {
    if (detail === 'close' && group.addresses.length > 0) {
      for (const address of group.addresses) {
        beams.push({ id: `${group.id}:${address}`, cloudId: group.id, address });
      }
      continue;
    }
    beams.push({ id: group.id, cloudId: group.id, address: null });
  }
  return beams;
}
