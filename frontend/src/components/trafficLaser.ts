import { Object3D, Vector3 } from 'three';

const beamAxis = new Vector3(0, 1, 0);
const direction = new Vector3();

// The leading edge follows the VIBES projectile clock; the tail stays on the link.
export function positionTrafficLaser(beam: Object3D, source: Vector3, target: Vector3, progress: number) {
  direction.subVectors(target, source);
  const distance = direction.length();
  const head = distance * Math.max(0, Math.min(1, progress));
  const length = Math.min(2.4, distance * 0.3, head);
  beam.visible = length > 0;
  if (!beam.visible) return;
  direction.divideScalar(distance);
  beam.position.copy(source).addScaledVector(direction, head - length / 2);
  beam.quaternion.setFromUnitVectors(beamAxis, direction);
  beam.scale.set(1, length, 1);
}
