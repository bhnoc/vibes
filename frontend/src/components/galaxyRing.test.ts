import { expect, it } from 'vitest';
import { syncGalaxyAngles } from './galaxyRing';

it('keeps surviving galaxies in place across resorting, arrivals, and removals', () => {
  const angles = new Map<string, number>();
  syncGalaxyAngles(angles, ['aws', 'azure', 'gcp']);
  const aws = angles.get('aws');
  const gcp = angles.get('gcp');
  syncGalaxyAngles(angles, ['other', 'gcp', 'aws']);
  expect(angles.get('aws')).toBe(aws);
  expect(angles.get('gcp')).toBe(gcp);
  expect(angles.has('azure')).toBe(false);
  expect(new Set(angles.values()).size).toBe(3);
  syncGalaxyAngles(angles, []);
  expect(angles.size).toBe(0);
});
