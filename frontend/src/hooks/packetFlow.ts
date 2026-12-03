type PacketEndpoints = {
  readonly src: string;
  readonly dst: string;
  readonly srcNetwork?: string;
  readonly dstNetwork?: string;
};

type FlowEndpoint = {
  readonly ip: string;
  readonly networkName?: string;
};

export function canonicalizePacketFlow(packet: PacketEndpoints): {
  readonly src: FlowEndpoint;
  readonly dst: FlowEndpoint;
} {
  const sourceFirst = packet.src < packet.dst;
  return sourceFirst
    ? {
        src: endpoint(packet.src, packet.srcNetwork),
        dst: endpoint(packet.dst, packet.dstNetwork),
      }
    : {
        src: endpoint(packet.dst, packet.dstNetwork),
        dst: endpoint(packet.src, packet.srcNetwork),
      };
}

export function mergeEndpointNetwork(
  current: string | undefined,
  incoming: string | undefined,
): string | undefined {
  const normalized = incoming?.trim();
  return normalized && normalized !== '-' ? normalized : current;
}

function endpoint(ip: string, networkName: string | undefined): FlowEndpoint {
  const normalized = networkName?.trim();
  return normalized && normalized !== '-' ? { ip, networkName: normalized } : { ip };
}
