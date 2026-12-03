type InitialNodePosition = {
  readonly x: number;
  readonly y: number;
};

export function getInitialNodePosition(nodeId: string): InitialNodePosition {
  let hash = 0;
  for (let index = 0; index < nodeId.length; index += 1) {
    hash = ((hash << 5) - hash) + nodeId.charCodeAt(index);
    hash |= 0;
  }

  return {
    x: 200 + (Math.abs(hash) % 800),
    y: 150 + (Math.abs(hash >> 8) % 500),
  };
}
