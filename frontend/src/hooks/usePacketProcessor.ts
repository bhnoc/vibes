import { useEffect, useRef } from 'react';
import { usePacketStore } from '../stores/packetStore';
import { useNetworkStore, Node } from '../stores/networkStore';
import { logger } from '../utils/logger';
import { classifyNetworkName, networkIdentityColor } from '../network/networkIdentity';
import { canonicalizePacketFlow, mergeEndpointNetwork } from './packetFlow';
import { getInitialNodePosition } from './initialNodePosition';
import { spawnProjectile } from '../components/CanvasNetworkRenderer';
import { serviceToCoreShape, durationToTravelTime, packetService } from '../components/projectiles';
import { displayProfile } from '../utils/calmMode';
import { useThemeStore } from '../stores/themeStore';

// A real dotted-quad IPv4 address (each octet 0-255). Rejects "<nil>", "",
// IPv6, and any Layer-2 / malformed identifier so no blank nodes are created.
const isIPv4 = (s: string | undefined): boolean => {
  if (!s) return false;
  const p = s.split('.');
  return p.length === 4 && p.every(o => {
    if (!/^\d{1,3}$/.test(o)) return false;
    const n = Number(o);
    return n >= 0 && n <= 255;
  });
};

function getPacketColor(src: string, dst: string, protocol?: string): string {
  const id = `${src}-${dst}`;
  let hash = 0;
  for (let i = 0; i < id.length; i++) {
    hash = ((hash << 5) - hash) + id.charCodeAt(i);
    hash = hash & hash;
  }
  const r = Math.max(100, Math.abs(hash) % 256);
  const g = Math.max(100, Math.abs(hash >> 8) % 256);
  const b = Math.max(100, Math.abs(hash >> 16) % 256);
  const max = Math.max(r, g, b), min = Math.min(r, g, b), diff = max - min;
  let h = 0;
  if (diff !== 0) {
    if (max === r) h = ((g - b) / diff) % 6;
    else if (max === g) h = (b - r) / diff + 2;
    else h = (r - g) / diff + 4;
  }
  h = Math.round(60 * h);
  if (h < 0) h += 360;
  const shift: Record<string, number> = { tcp: 30, udp: 60, icmp: 90, http: 120, https: 150 };
  h = (h + (shift[protocol?.toLowerCase() ?? ''] ?? 0)) % 360;
  return `hsl(${h}, 85%, 60%)`;
}

interface FlowEntry {
  src: string;
  dst: string;
  protocol?: string;
  srcPort?: number;
  dstPort?: number;
  lastActive: number;
  packetSource?: string;
  packetCount: number;
  byteCount: number;
  /** Allow-listed syslog fields from the newest packet in this flow window. */
  detail?: Record<string, string>;
  /** Timestamp of the packet `detail` came from. */
  detailAt?: number;
  srcNetwork?: string;
  dstNetwork?: string;
}

function getConversationKey(src: string, dst: string): string {
  return src < dst ? `${src}<->${dst}` : `${dst}<->${src}`;
}

// Flow-window aggregation: drain packets into a per-flow map, flush to store
// every FLUSH_INTERVAL ms. This decouples packet rate from store update rate,
// making the frontend safe at 10G/100G where individual packet processing would
// overwhelm the GC.
const FLUSH_INTERVAL = 50; // ms between store flushes
const MAX_NEW_FLOWS_PER_FLUSH = 200; // cap on new node/connection pairs per flush

export const usePacketProcessor = () => {
  const { packets } = usePacketStore();
  const lastProcessedSeqRef = useRef<number>(0);
  const flowBuffer = useRef<Map<string, FlowEntry>>(new Map());
  const lastAutocleanTimeRef = useRef<number>(Date.now());

  // Reset cursor when packet history is cleared
  useEffect(() => {
    if (packets.length === 0) {
      lastProcessedSeqRef.current = 0;
      flowBuffer.current.clear();
    }
  }, [packets.length]);

  // Stage 1: drain new packets into flowBuffer (cheap — no store writes)
  useEffect(() => {
    const newPackets = packets.filter(p => (p.seq ?? 0) > lastProcessedSeqRef.current);
    if (newPackets.length === 0) return;

    let maxSeq = lastProcessedSeqRef.current;
    const now = Date.now();

    newPackets.forEach(packet => {
      const seq = packet.seq ?? 0;
      if (seq > maxSeq) maxSeq = seq;
      // Defensive: drop anything without a real IPv4 src+dst (Layer-2 / malformed
      // frames that slipped through as "<nil>" or blank never become nodes).
      if (!isIPv4(packet.src) || !isIPv4(packet.dst)) return;

      const endpoints = canonicalizePacketFlow(packet);
      const key = getConversationKey(endpoints.src.ip, endpoints.dst.ip);
      const existing = flowBuffer.current.get(key);
      if (existing) {
        existing.lastActive = now;
        existing.packetCount += 1;
        existing.byteCount += packet.size || 0;
        if (packet.protocol) existing.protocol = packet.protocol;
        if (packet.src_port) existing.srcPort = packet.src_port;
        if (packet.dst_port) existing.dstPort = packet.dst_port;
        existing.srcNetwork = mergeEndpointNetwork(existing.srcNetwork, endpoints.src.networkName);
        existing.dstNetwork = mergeEndpointNetwork(existing.dstNetwork, endpoints.dst.networkName);
        // Keep the newest record's detail. Packets are drained in seq order, so a
        // later packet in the same flush window is the more recent log record.
        if (packet.detail) {
          existing.detail = packet.detail;
          existing.detailAt = packet.timestamp;
        }
      } else {
        flowBuffer.current.set(key, {
          src: endpoints.src.ip,
          dst: endpoints.dst.ip,
          protocol: packet.protocol,
          srcPort: packet.src_port,
          dstPort: packet.dst_port,
          lastActive: now,
          packetSource: packet.source,
          packetCount: 1,
          byteCount: packet.size || 0,
          detail: packet.detail,
          detailAt: packet.detail ? packet.timestamp : undefined,
          srcNetwork: endpoints.src.networkName,
          dstNetwork: endpoints.dst.networkName,
        });
      }

      // Event-driven projectile spawn: one projectile per received connection record,
      // flying from raw source (orig) to raw destination (resp).
      const rawSrc = packet.src;
      const rawDst = packet.dst;
      if (rawSrc && rawDst) {
        const edgeKey = rawSrc < rawDst ? `${rawSrc}<->${rawDst}` : `${rawDst}<->${rawSrc}`;
        const service = packetService(packet.detail?.service, packet.src_port, packet.dst_port, packet.protocol);
        const shape = serviceToCoreShape(service);
        const durationSec = packet.detail?.duration ? Number(packet.detail.duration) : undefined;
        const travelTime = durationToTravelTime(durationSec) * displayProfile().travelScale;

        // Hue from the originating network classifier
        const srcNet = classifyNetworkName(packet.srcNetwork);
        const theme = useThemeStore.getState().theme;
        const color = networkIdentityColor(srcNet, theme);

        const origBytes = packet.detail?.sentbyte ? Number(packet.detail.sentbyte) : (packet.size ? packet.size / 2 : 50);
        const respBytes = packet.detail?.rcvdbyte ? Number(packet.detail.rcvdbyte) : (packet.size ? packet.size / 2 : 50);

        spawnProjectile({
          id: `${packet.id ?? Math.random()}-proj`,
          edgeKey,
          sourceId: rawSrc,
          targetId: rawDst,
          color,
          shape,
          radius: 4,
          duration: travelTime,
          startTime: performance.now(),
          origBytes: isNaN(origBytes) ? 50 : origBytes,
          respBytes: isNaN(respBytes) ? 50 : respBytes,
        });
      }
    });

    lastProcessedSeqRef.current = maxSeq;
  }, [packets]);

  // Stage 2: flush flowBuffer to store every FLUSH_INTERVAL ms.
  // Uses addFlowBatch so every node lands in the same set() call as its connection —
  // eliminating the orphan-node window caused by throttled individual adds.
  useEffect(() => {
    const interval = setInterval(() => {
      if (flowBuffer.current.size === 0) return;

      const { nodes: currentNodes, addFlowBatch, limitNetworkSize } = useNetworkStore.getState();
      const existingIds = new Set(currentNodes.map(n => n.id));
      let newFlowCount = 0;
      const now = Date.now();

      const batch: Array<{ src: Node; dst: Node; conn: import('../stores/networkStore').Connection }> = [];

      flowBuffer.current.forEach((flow) => {
        const isNewSrc = !existingIds.has(flow.src);
        const isNewDst = !existingIds.has(flow.dst);

        if ((isNewSrc || isNewDst) && newFlowCount >= MAX_NEW_FLOWS_PER_FLUSH) return;

        const srcPos = getInitialNodePosition(flow.src);
        const dstPos = getInitialNodePosition(flow.dst);

        batch.push({
          src: {
            id: flow.src, label: flow.src,
            x: srcPos.x, y: srcPos.y,
            size: 10, lastActive: flow.lastActive,
            packetSource: flow.packetSource,
            ports: new Set(flow.srcPort ? [flow.srcPort] : []),
            // Each endpoint records the other as its peer, so the inspector can
            // say "this node is here because of a flow with <peer>".
            detail: flow.detail,
            detailAt: flow.detailAt,
            detailPeer: flow.dst,
            networkIdentity: classifyNetworkName(flow.srcNetwork),
          } as Node,
          dst: {
            id: flow.dst, label: flow.dst,
            x: dstPos.x, y: dstPos.y,
            size: 10, lastActive: flow.lastActive,
            packetSource: flow.packetSource,
            ports: new Set(flow.dstPort ? [flow.dstPort] : []),
            detail: flow.detail,
            detailAt: flow.detailAt,
            detailPeer: flow.src,
            networkIdentity: classifyNetworkName(flow.dstNetwork),
          } as Node,
          conn: {
            id: getConversationKey(flow.src, flow.dst),
            source: flow.src,
            target: flow.dst,
            protocol: flow.protocol,
            size: flow.byteCount,
            lastActive: now,
            packetColor: getPacketColor(flow.src, flow.dst, flow.protocol),
            srcPort: flow.srcPort,
            dstPort: flow.dstPort,
            packetCount: flow.packetCount,
            byteCount: flow.byteCount,
          },
        });

        if (isNewSrc) existingIds.add(flow.src);
        if (isNewDst) existingIds.add(flow.dst);
        if (isNewSrc || isNewDst) newFlowCount++;
      });

      flowBuffer.current.clear();

      if (batch.length > 0) addFlowBatch(batch);

      // Emergency backstop only. Routine cleanup is lifetime-based inside
      // addFlowBatch; cutting into the lifetime working set here mass-evicts
      // visible connections and flashes the render.
      if (Date.now() - lastAutocleanTimeRef.current > 15000) {
        limitNetworkSize(3000, 30000);
        lastAutocleanTimeRef.current = Date.now();
      }
    }, FLUSH_INTERVAL);

    return () => clearInterval(interval);
  }, []);
};
