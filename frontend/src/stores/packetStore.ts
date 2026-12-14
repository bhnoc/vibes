import { create } from 'zustand';

export interface Packet {
  id: string;
  /** Monotonic ingest order — used so we never skip packets that share the same timestamp (e.g. Zeek conn). */
  seq?: number;
  type?: string;
  src: string;
  dst: string;
  size: number;
  protocol: string;
  timestamp: number;
  source?: 'real' | 'simulated' | string;
  src_port?: number;
  dst_port?: number;
  srcNetwork?: string;
  dstNetwork?: string;
  /**
   * Allow-listed fields from the originating syslog record, for node inspection.
   * Only present on streamed_syslog packets; the backend omits it otherwise.
   * Never contains client MACs or DNS query names — see fortiOSDetailFields.
   */
  detail?: Record<string, string>;
}

export interface PacketState {
  packets: Packet[];
  /**
   * Cumulative count of every packet ever ingested this session.
   *
   * `packets` is a rolling window capped at MAX_PACKET_HISTORY, so its length
   * pegs at 1000 and stops moving — it must never be used as a packet counter
   * for display. Use this instead.
   */
  totalPacketsSeen: number;
  addPacket: (packet: any) => void;
  addPacketsBatch: (packets: any[]) => void;
  clearPackets: () => void;
  trimPackets: (maxCount: number) => void;
  connectionStatus: 'connected' | 'disconnected';
  setConnectionStatus: (status: 'connected' | 'disconnected') => void;
}

// Constants - REDUCED for minimal mode performance
const MAX_PACKET_HISTORY = 1000; // REDUCED: Maximum number of packets to keep in history
const PACKET_TRIM_THRESHOLD = 1500; // REDUCED: When to aggressively trim the packet history

let nextPacketSeq = 0;

// Batching system to prevent infinite updates
const packetBatchBuffer: any[] = [];
let batchTimeout: number | null = null;
let batchCallbackRef: ((packets: any[]) => void) | null = null;

const flushPacketBatch = () => {
  if (packetBatchBuffer.length > 0 && batchCallbackRef) {
    const packetsToProcess = [...packetBatchBuffer];
    packetBatchBuffer.length = 0; // Clear buffer
    batchCallbackRef(packetsToProcess);
  }
  batchTimeout = null;
};

export const usePacketStore = create<PacketState>((set, get) => ({
  packets: [],
  totalPacketsSeen: 0,
  connectionStatus: 'disconnected',

  addPacket: (packetData: any) => {
    // Add to batch buffer instead of processing immediately
    packetBatchBuffer.push(packetData);

    // Set up flush timeout if not already set
    if (!batchTimeout) {
      batchTimeout = window.setTimeout(flushPacketBatch, 50); // Batch every 50ms
    }
  },
  
  addPacketsBatch: (packetsData: any[]) => set((state) => {
    const newPackets: Packet[] = [];
    
    packetsData.forEach(packetData => {
      // Generate a unique ID if none exists
      const id = packetData.id || `${packetData.src}-${packetData.dst}-${packetData.timestamp}-${Math.random().toString(36).substring(2, 9)}`;
      
      // Create packet with ID - use minimal object creation
      const packet: Packet = {
        id,
        seq: ++nextPacketSeq,
        src: packetData.src,
        dst: packetData.dst,
        size: packetData.size || 0,
        protocol: packetData.protocol || 'unknown',
        timestamp: packetData.timestamp ?? Math.floor(Date.now() / 1000),
        source: packetData.source,
        src_port: packetData.src_port,
        dst_port: packetData.dst_port,
        srcNetwork: packetData.srcNetwork,
        dstNetwork: packetData.dstNetwork,
        detail: packetData.detail,
      };
      
      newPackets.push(packet);
    });
    
    // Counted before any trimming below discards rows: this is a lifetime total,
    // independent of how much history the rolling window happens to retain.
    const totalPacketsSeen = state.totalPacketsSeen + newPackets.length;

    // Optimize array allocation by pre-pruning before concatenation
    const targetCount = state.packets.length + newPackets.length;
    let basePackets = state.packets;

    if (targetCount > PACKET_TRIM_THRESHOLD) {
      const retainCount = Math.floor(MAX_PACKET_HISTORY / 2);
      if (newPackets.length >= retainCount) {
        return { packets: newPackets.slice(-retainCount), totalPacketsSeen };
      }
      basePackets = state.packets.slice(-(retainCount - newPackets.length));
    } else if (targetCount > MAX_PACKET_HISTORY) {
      if (newPackets.length >= MAX_PACKET_HISTORY) {
        return { packets: newPackets.slice(-MAX_PACKET_HISTORY), totalPacketsSeen };
      }
      basePackets = state.packets.slice(-(MAX_PACKET_HISTORY - newPackets.length));
    }

    return { packets: [...basePackets, ...newPackets], totalPacketsSeen };
  }),
  
  clearPackets: () => {
    nextPacketSeq = 0;
    set({ packets: [], totalPacketsSeen: 0 });
  },
  
  trimPackets: (maxCount: number) => set((state) => {
    if (state.packets.length <= maxCount) return state;
    return { packets: state.packets.slice(-maxCount) };
  }),
  
  setConnectionStatus: (status) => set({ connectionStatus: status }),
}));

// Set up the batch callback when store is created
const store = usePacketStore.getState();
batchCallbackRef = (packets: any[]) => {
  store.addPacketsBatch(packets);
};
