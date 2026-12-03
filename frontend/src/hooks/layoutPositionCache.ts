export type FilteredLayoutPosition = {
  readonly x: number;
  readonly y: number;
  readonly vx: number;
  readonly vy: number;
  readonly homeX: number;
  readonly homeY: number;
};

export function cacheFilteredPosition(
  cache: Map<string, FilteredLayoutPosition>,
  nodeId: string,
  position: FilteredLayoutPosition,
): void {
  cache.set(nodeId, {
    x: position.x,
    y: position.y,
    vx: position.vx,
    vy: position.vy,
    homeX: position.homeX,
    homeY: position.homeY,
  });
}

export function takeFilteredPosition(
  cache: Map<string, FilteredLayoutPosition>,
  nodeId: string,
): FilteredLayoutPosition | undefined {
  const position = cache.get(nodeId);
  cache.delete(nodeId);
  return position;
}
