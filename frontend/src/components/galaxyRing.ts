const FULL_TURN = 2 * Math.PI;

/** Keep occupied angles stable. Place each new group in the widest available gap. */
export function syncGalaxyAngles(angles: Map<string, number>, ids: readonly string[]): void {
  const active = new Set(ids);
  for (const id of angles.keys()) {
    if (!active.has(id)) angles.delete(id);
  }

  if (angles.size === 0) {
    ids.forEach((id, index) => angles.set(id, FULL_TURN * index / ids.length));
    return;
  }

  for (const id of ids) {
    if (angles.has(id)) continue;
    const occupied = [...angles.values()].sort((a, b) => a - b);
    let widest = 0;
    let midpoint = 0;
    for (let index = 0; index < occupied.length; index += 1) {
      const start = occupied[index];
      const end = occupied[index + 1] ?? occupied[0] + FULL_TURN;
      if (end - start <= widest) continue;
      widest = end - start;
      midpoint = (start + widest / 2) % FULL_TURN;
    }
    angles.set(id, midpoint);
  }
}
