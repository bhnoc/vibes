import { Object3D, Vector3 } from 'three';
import { expect, it } from 'vitest';
import { positionTrafficLaser } from './trafficLaser';

it('aims a finite laser along a directed connection and keeps its tail on the link', () => {
  const beam = new Object3D();
  const source = new Vector3(10, 0, 0);
  const target = new Vector3(0, 0, 0);
  for (const progress of [0.01, 0.5, 1]) {
    positionTrafficLaser(beam, source, target, progress);
    const head = beam.localToWorld(new Vector3(0, 0.5, 0));
    const tail = beam.localToWorld(new Vector3(0, -0.5, 0));
    expect(head.x).toBeCloseTo(10 * (1 - progress));
    expect(tail.x).toBeGreaterThan(head.x);
    expect(tail.x).toBeLessThanOrEqual(10);
  }
  positionTrafficLaser(beam, source, source, 0.5);
  expect(beam.visible).toBe(false);
});
