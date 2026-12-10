import { create } from 'zustand';
import { displayProfile } from '../utils/calmMode';
import { throttle } from 'lodash';
import { useSettingsStore } from './settingsStore';
import { usePhysicsStore } from './physicsStore';
import { usePinStore } from './pinStore';
import { logger } from '../utils/logger';
import { classifyNetworkName, preferMappedIdentity, type NetworkIdentity } from '../network/networkIdentity';

// Types
export interface Node {
  id: string;
  label?: string;
  size?: number;
  color?: number;
  highlighted?: boolean;
  lastActive: number;
  type?: string;
  packetSource?: 'real' | 'simulated' | string;
  packetColor?: string;
  ports: Set<number>;
  /**
   * Allow-listed syslog fields from the most recent flow that refreshed this node
   * — i.e. the record that is keeping it on screen. Shown in the inspector popup.
   * Replaced, not merged, on each refresh so it always reflects the latest record.
   */
  detail?: Record<string, string>;
  /** Timestamp of the record `detail` came from, so the popup can show its age. */
  detailAt?: number;
  /** The peer address of that most recent flow, for popup context. */
  detailPeer?: string;
  networkIdentity: NetworkIdentity;
}

export interface Connection {
  id: string;
  source: string;
  target: string;
  protocol?: string;
  size?: number;
  timestamp?: number;
  lastActive: number; // Timestamp of last activity
  packetSource?: 'real' | 'simulated' | string // For identifying real vs simulated packets
  packetColor?: string; // Color based on the packet that created this connection
  srcPort?: number;
  dstPort?: number;
  packetCount?: number;
  byteCount?: number;
  weight?: number;
}

interface NetworkState {
  nodes: Node[];
  connections: Connection[];
  updateNodeActivity: (nodeId: string, port?: number) => void;
  addOrUpdateNode: (node: Node) => void;
  addOrUpdateConnection: (connection: Connection) => void;
  addFlowBatch: (flows: Array<{ src: Node; dst: Node; conn: Connection }>) => void;
  // Legacy/compatibility API methods
  addNode: (id: string, data?: Partial<Node>) => void;
  addConnection: (connection: Partial<Connection>) => void;
  removeNode: (id: string) => void;
  removeConnection: (id: string) => void;
  clearNetwork: () => void;
  removeInactiveElements: () => void;
  repositionOverlappingNodes: () => void;
  getEfficiencyStats: () => {
    nodeCount: number;
    connectionCount: number;
    pruneCount: number;
    avgAge: number;
  };
  limitNetworkSize: (maxNodes: number, maxConnections: number) => void;
}

// Constants for node expiration - per user requirement: 30 seconds of no packets
const NODE_EXPIRATION_TIME = 30000; // 30 seconds of inactivity before node starts fading
const CONNECTION_EXPIRATION_TIME = 5000; // 5 seconds of inactivity before connection removal as requested

// Hard cap on node count to prevent slowdown
const MAX_NODES = 1000;

// Emergency capacity stop for connections. Normal cleanup is lifetime-based
// (see addFlowBatch) — this only exists to bound memory if lifetimes are set
// absurdly long. Must stay far above the lifetime-window working set (~5-25k
// at firehose rates) or it mass-evicts visible connections and causes flashes.
const EMERGENCY_MAX_CONNECTIONS = 30000;

// Reuse positions for nodes with same IDs to prevent constant repositioning
const nodePositionCache = new Map<string, {x: number, y: number}>();

const FLOW_WEIGHT_DECAY_SECONDS = 3;

const getConnectionWeight = (packetCount = 1, byteCount = 0): number => {
  const packetScore = Math.log1p(packetCount) / Math.log(16);
  const byteScore = Math.log1p(byteCount / 512) / Math.log(16);
  return Math.max(0.25, Math.min(10, 0.5 + packetScore + byteScore));
};

// Helper function to generate random positions within the window bounds
const generateRandomPosition = () => {
  const margin = 100; // Keep nodes away from the edges
  const maxWidth = Math.max(window.innerWidth || 1200, 800);
  const maxHeight = Math.max(window.innerHeight || 800, 600);
  
  // Make sure we have valid dimensions
  if (isNaN(maxWidth) || isNaN(maxHeight)) {
    return { x: 400, y: 300 }; // Fallback
  }
  
  // Generate position with margin
  const x = margin + Math.random() * (maxWidth - margin * 2);
  const y = margin + Math.random() * (maxHeight - margin * 2);
  
  return { x, y };
};

// Add a reference to monitor packet processing to diagnose rendering issues
let lastNodeAddTime = Date.now();
let totalNodesProcessed = 0;
let totalNodesAdded = 0;
let totalNodesRemoved = 0;

// Memory usage limits
const MEMORY_CHECK_INTERVAL = 3000; // Check memory every 5 seconds
let lastMemoryCheck = 0;
let isHighMemory = false;

// Function to check memory usage and adjust limits
const checkMemoryUsage = (): boolean => {
  const now = Date.now();
  
  // Only check periodically to avoid overhead
  if (now - lastMemoryCheck < MEMORY_CHECK_INTERVAL) {
    return isHighMemory;
  }
  
  lastMemoryCheck = now;
  
  // Check if memory API is available
  if (window.performance && (window.performance as any).memory) {
    const memInfo = (window.performance as any).memory;
    const usedMB = Math.round(memInfo.usedJSHeapSize / 1024 / 1024);
    const totalMB = Math.round(memInfo.jsHeapSizeLimit / 1024 / 1024);
    const memoryPercentage = (usedMB / totalMB * 100).toFixed(1);
    
    // Get total node and connection counts for reporting
    const { nodes, connections } = useNetworkStore.getState();
    
    // Consider high memory if using more than 70% of available memory
    const prevMemoryState = isHighMemory;
    isHighMemory = usedMB > totalMB * 0.7;
    
    // Log memory state changes or periodically log usage
    const shouldLog = prevMemoryState !== isHighMemory || 
                      (nodes.length > 2000) || 
                      (usedMB > totalMB * 0.5);
    
    if (shouldLog) {
      logger.log(`Memory: ${usedMB}MB/${totalMB}MB (${memoryPercentage}%) - ` +
                  `Nodes: ${nodes.length}, Connections: ${connections.length}`);
      
      if (isHighMemory) {
        logger.warn(`High memory usage detected (${memoryPercentage}%) - reducing network size limits`);
      } else if (prevMemoryState && !isHighMemory) {
        logger.log('Memory usage returned to normal levels');
      }
    }
    
    // If memory is critically high (>85%), force emergency cleanup
    if (usedMB > totalMB * 0.85) {
      logger.error(`CRITICAL MEMORY USAGE: ${memoryPercentage}% - emergency cleanup disabled to maintain 500+ nodes`);
      
      // DISABLED: Emergency cleanup was too aggressive for user requirement of 500+ nodes
      // Users should use system memory management instead of aggressive node pruning
      /*
      setTimeout(() => {
        const { nodes, connections } = useNetworkStore.getState();
        if (nodes.length > 1000) {
          useNetworkStore.getState().limitNetworkSize(1000, 2000);
          logger.log('Emergency cleanup completed');
        }
      }, 0);
      */
    }
  }
  
  // Add diagnostics info for counters
  const diagnosticsInterval = 5000; // 5 seconds
  if (now - lastMemoryCheck > diagnosticsInterval) {
    logger.log(`Node processing stats: Total processed=${totalNodesProcessed}, Added=${totalNodesAdded}, Removed=${totalNodesRemoved}`);
    logger.log(`Last node added ${now - lastNodeAddTime}ms ago`);
  }
  
  return isHighMemory;
};

// Helper function to prune oldest nodes when approaching limits.
// Trims to just below the cap — cutting deep (1000 -> 400) removes nodes that
// are still on screen and causes visible flashes.
const pruneOldestNodes = (nodes: Node[], targetCount: number = Math.floor(MAX_NODES * 0.9)): Node[] => {
  if (nodes.length <= targetCount) return nodes;

  logger.log(`Pruning nodes from ${nodes.length} to ${targetCount}`);

  // Sort nodes by last active time (oldest first)
  const sortedNodes = [...nodes].sort((a, b) => a.lastActive - b.lastActive);

  // Keep only the most recently active nodes
  return sortedNodes.slice(nodes.length - targetCount);
};

// Helper function to prune oldest connections. Trims gently to just below the
// cap — mass cliffs (e.g. 5000 -> 1200) evict connections that are still on
// screen and show up as render flashes.
const pruneOldestConnections = (connections: Connection[], targetCount: number): Connection[] => {
  if (connections.length <= targetCount) return connections;

  // Sort by last active time (oldest first)
  const sortedConnections = [...connections].sort((a, b) => a.lastActive - b.lastActive);

  // Keep only the most recently active connections
  return sortedConnections.slice(connections.length - targetCount);
};


// Create store
export const useNetworkStore = create<NetworkState>((set, get) => ({
  nodes: [],
  connections: [],
  
  // Mutate lastActive in place — no set() means no React re-render on every packet.
  // The renderer reads via getState() every 500ms, so it will pick up the change.
  updateNodeActivity: (nodeId: string, port?: number) => {
    const node = get().nodes.find(n => n.id === nodeId);
    if (node) {
      node.lastActive = Date.now();
      if (port !== undefined) node.ports.add(port);
    }
  },
  
  // Add or update a node (replace if exists)
  addOrUpdateNode: throttle((node: Node) => {
    totalNodesProcessed++;
    lastNodeAddTime = Date.now();
    
    set((state) => {
      // Normal flow - find and update node if it exists
      const nodeIndex = state.nodes.findIndex((n) => n.id === node.id);
      if (nodeIndex !== -1) {
        const updatedNodes = [...state.nodes];
        const existingNode = updatedNodes[nodeIndex];
        const mergedPorts = new Set([...(existingNode.ports || []), ...(node.ports || [])]);
        updatedNodes[nodeIndex] = {
          ...existingNode,
          ...node,
          ports: mergedPorts,
          networkIdentity: preferMappedIdentity(existingNode.networkIdentity, node.networkIdentity),
        };
        return { ...state, nodes: updatedNodes };
      } else {
        totalNodesAdded++;
        
        // Ensure new nodes have an initialized ports set
        const newNode = { ...node, ports: new Set(node.ports || []) };

        // Check if we're approaching the max node count
        if (state.nodes.length >= MAX_NODES) {
          // Perform pruning to make room for new node
          const prunedNodes = pruneOldestNodes(state.nodes);
          return { ...state, nodes: [...prunedNodes, newNode] };
        }
        
        // Otherwise just add the new node
        return { ...state, nodes: [...state.nodes, newNode] };
      }
    });
  }, 10), // Throttle to 10ms to prevent too many updates
  
  // COMPATIBILITY FUNCTION: Add node with separate id and data params (old API)
  addNode: (id: string, data: Partial<Node> = {}) => {
    const now = Date.now();
    
    // Convert to the new format
    const node: Node = {
      id,
      ...data,
      networkIdentity: data.networkIdentity ?? classifyNetworkName(undefined),
      lastActive: now, // Set current time as lastActive
      ports: new Set(),
    };
    
    // Call the new function
    useNetworkStore.getState().addOrUpdateNode(node);
  },
  
  // Add or update a connection.
  // Existing connections mutate lastActive in place (no set() = no re-render per packet).
  // New connections call set() so subscribers see the structural change.
  addOrUpdateConnection: throttle((connection: Connection) => {
    const existing = get().connections.find(c => c.id === connection.id);
    if (existing) {
      const elapsed = Math.max(0, connection.lastActive - existing.lastActive) / 1000;
      const decay = Math.exp(-elapsed / FLOW_WEIGHT_DECAY_SECONDS);
      const packetCount = (existing.packetCount ?? 1) * decay + (connection.packetCount ?? 1);
      const byteCount = (existing.byteCount ?? 0) * decay + (connection.byteCount ?? connection.size ?? 0);
      existing.lastActive = connection.lastActive;
      if (connection.protocol) existing.protocol = connection.protocol;
      if (connection.srcPort) existing.srcPort = connection.srcPort;
      if (connection.dstPort) existing.dstPort = connection.dstPort;
      existing.packetCount = packetCount;
      existing.byteCount = byteCount;
      existing.weight = getConnectionWeight(packetCount, byteCount);
    } else {
      set((state) => {
        const nextConnection = {
          ...connection,
          packetCount: connection.packetCount ?? 1,
          byteCount: connection.byteCount ?? connection.size ?? 0,
          weight: connection.weight ?? getConnectionWeight(connection.packetCount ?? 1, connection.byteCount ?? connection.size ?? 0),
        };
        if (state.connections.length > EMERGENCY_MAX_CONNECTIONS) {
          const prunedConnections = pruneOldestConnections(state.connections, Math.floor(EMERGENCY_MAX_CONNECTIONS * 0.9));
          return { ...state, connections: [...prunedConnections, nextConnection] };
        }
        return { ...state, connections: [...state.connections, nextConnection] };
      });
    }
  }, 10),
  
  // Atomically add/update a batch of src-node + dst-node + connection triples.
  // A single set() call ensures nodes and their connections always land together,
  // preventing the orphan-node window caused by independent per-call throttles.
  addFlowBatch: (flows) => {
    if (flows.length === 0) return;
    set((state) => {
      const nodeById = new Map<string, Node>(state.nodes.map(n => [n.id, n]));
      const connById = new Map<string, Connection>(state.connections.map(c => [c.id, c]));

      flows.forEach(({ src, dst, conn }) => {
        const eSrc = nodeById.get(src.id);
        if (eSrc) {
          eSrc.lastActive = src.lastActive;
          src.ports?.forEach(p => eSrc.ports.add(p));
          // Refresh the inspector detail so it always describes the most recent
          // record for this node, not the one that first created it. Guarded on
          // presence: a flow without detail must not blank out a node's existing
          // detail, otherwise the popup would flicker to empty between records.
          if (src.detail) {
            eSrc.detail = src.detail;
            eSrc.detailAt = src.detailAt;
            eSrc.detailPeer = src.detailPeer;
          }
          eSrc.networkIdentity = preferMappedIdentity(eSrc.networkIdentity, src.networkIdentity);
        } else {
          nodeById.set(src.id, { ...src, ports: new Set(src.ports) });
        }

        const eDst = nodeById.get(dst.id);
        if (eDst) {
          eDst.lastActive = dst.lastActive;
          dst.ports?.forEach(p => eDst.ports.add(p));
          if (dst.detail) {
            eDst.detail = dst.detail;
            eDst.detailAt = dst.detailAt;
            eDst.detailPeer = dst.detailPeer;
          }
          eDst.networkIdentity = preferMappedIdentity(eDst.networkIdentity, dst.networkIdentity);
        } else {
          nodeById.set(dst.id, { ...dst, ports: new Set(dst.ports) });
        }

        const eConn = connById.get(conn.id);
        if (eConn) {
          const elapsed = Math.max(0, conn.lastActive - eConn.lastActive) / 1000;
          const decay = Math.exp(-elapsed / FLOW_WEIGHT_DECAY_SECONDS);
          const packetCount = (eConn.packetCount ?? 1) * decay + (conn.packetCount ?? 1);
          const byteCount = (eConn.byteCount ?? 0) * decay + (conn.byteCount ?? conn.size ?? 0);
          eConn.lastActive = conn.lastActive;
          if (conn.protocol) eConn.protocol = conn.protocol;
          if (conn.srcPort) eConn.srcPort = conn.srcPort;
          if (conn.dstPort) eConn.dstPort = conn.dstPort;
          if (conn.packetColor) eConn.packetColor = conn.packetColor;
          eConn.packetCount = packetCount;
          eConn.byteCount = byteCount;
          eConn.weight = getConnectionWeight(packetCount, byteCount);
        } else {
          const packetCount = conn.packetCount ?? 1;
          const byteCount = conn.byteCount ?? conn.size ?? 0;
          connById.set(conn.id, {
            ...conn,
            packetCount,
            byteCount,
            weight: conn.weight ?? getConnectionWeight(packetCount, byteCount),
          });
        }
      });

      let nodes = Array.from(nodeById.values());
      let connections = Array.from(connById.values());

      // Continuous lifetime-based expiry, run every flush (50 ms). This is the
      // primary cleanup: it removes a handful of entries at a time, always ones
      // the renderer has already finished fading (+2s buffer past the visual
      // lifetime), so pruning is never visible. Capacity cliffs are what caused
      // the render flashes — entries still on screen vanishing in bulk.
      const now = Date.now();
      const { connectionLifetime, nodeLifetime } = usePhysicsStore.getState();
      const { isPined } = usePinStore.getState();
      connections = connections.filter(c => now - c.lastActive <= connectionLifetime + 2000);
      nodes = nodes.filter(n => now - n.lastActive <= nodeLifetime + 2000 || isPined(n.id));

      // Emergency capacity stops only — gentle trims just below the cap.
      if (nodes.length > MAX_NODES) nodes = pruneOldestNodes(nodes);
      if (connections.length > EMERGENCY_MAX_CONNECTIONS) {
        connections = pruneOldestConnections(connections, Math.floor(EMERGENCY_MAX_CONNECTIONS * 0.9));
      }

      return { nodes, connections };
    });
  },

  // COMPATIBILITY FUNCTION: Add connection (old API wrapper for addOrUpdateConnection)
  addConnection: (connection: Partial<Connection>) => {
    const now = Date.now();
    
    // Ensure it has required fields
    if (!connection.id || !connection.source || !connection.target) {
      logger.error('Connection missing required fields:', connection);
      return;
    }
    
    // Add the lastActive timestamp
    const fullConnection: Connection = {
      ...connection as Connection,
      lastActive: now,
      srcPort: connection.srcPort,
      dstPort: connection.dstPort
    };
    
    // Call the new function
    useNetworkStore.getState().addOrUpdateConnection(fullConnection);
  },
  
  // Remove a node
  removeNode: (id: string) => {
    set((state) => {
      totalNodesRemoved++;
      return {
        ...state,
        nodes: state.nodes.filter((node) => node.id !== id),
        connections: state.connections.filter(c => c.source !== id && c.target !== id),
      };
    });
  },
  
  // Remove a connection
  removeConnection: (id: string) => {
    set((state) => ({
      ...state,
      connections: state.connections.filter(
        (connection) => connection.id !== id
      ),
    }));
  },
  
  // Clear all nodes and connections
  clearNetwork: () => {
    // Don't clear position cache on network clear - preserve layout for next session
    // But reset memory status
    isHighMemory = false;
    lastMemoryCheck = 0;
    
    set({ nodes: [], connections: [] });
  },
  
  // Remove inactive elements based on lastActive timestamp
  removeInactiveElements: () => {
    const now = Date.now();
    const { isPined } = usePinStore.getState();
    const { connectionLifetime, nodeLifetime } = usePhysicsStore.getState();

    set((state) => {
      // Respect the user-configured lifetimes from the physics panel.
      // Add a small buffer so the store never prunes before the layout engine does.
      const connectionExpirationTime = connectionLifetime + 2000;
      const nodeExpirationTime = nodeLifetime + 2000;
      
      // Preserve newest nodes up to the user's configured display limit.
      // Using maxNodes from settings so cleanup respects the same cap as the renderer.
      const maxNodes = Math.min(useSettingsStore.getState().maxNodes, displayProfile().maxNodes);
      const PRESERVE_NEWEST_COUNT = Math.floor(maxNodes * 0.8);
      
      // Sort nodes by activity time (most recent first)
      const sortedNodes = [...state.nodes].sort((a, b) => b.lastActive - a.lastActive);
      
      // Keep newest nodes regardless of activity, then filter older ones
      const preservedNodes = sortedNodes.slice(0, PRESERVE_NEWEST_COUNT);
      const olderNodes = sortedNodes.slice(PRESERVE_NEWEST_COUNT);
      
      const activeOlderNodes = olderNodes.filter(
        (node) => now - node.lastActive < nodeExpirationTime || isPined(node.id)
      );
      
      // Final node list is preserved + active older nodes
      const activeNodes = [...preservedNodes, ...activeOlderNodes];
      
      const activeConnections = state.connections.filter(
        (connection) => now - connection.lastActive < connectionExpirationTime
      );
      
      const nodesRemoved = state.nodes.length - activeNodes.length;
      if (nodesRemoved > 0) {
        totalNodesRemoved += nodesRemoved;
      }
      
      // Only update if something changed
      if (activeNodes.length !== state.nodes.length || 
          activeConnections.length !== state.connections.length) {
        return {
          ...state,
          nodes: activeNodes,
          connections: activeConnections,
        };
      }
      
      // No changes
      return state;
    });
  },
  
  // Limit network size to stay under memory constraints
  limitNetworkSize: (maxNodes: number, maxConnections: number) => {
    // Apply memory-based adjustments
    const highMemory = checkMemoryUsage();
    const { isPined } = usePinStore.getState();
    
    // Use more aggressive limits when memory is high
    const effectiveMaxNodes = highMemory ? Math.floor(maxNodes * 0.5) : maxNodes;
    const effectiveMaxConnections = highMemory ? Math.floor(maxConnections * 0.5) : maxConnections;
    
    set((state) => {
      // Check if we need to update anything
      const needsNodeTrim = state.nodes.length > effectiveMaxNodes;
      const needsConnectionTrim = state.connections.length > effectiveMaxConnections;
      
      if (!needsNodeTrim && !needsConnectionTrim) {
        return state;
      }
      
      let updatedNodes = state.nodes;
      let updatedConnections = state.connections;
      
      // Trim nodes if needed
      if (needsNodeTrim) {
        // Sort by activity (most recent first)
        const sortedNodes = [...state.nodes].sort((a, b) => b.lastActive - a.lastActive);
        
        // Keep only most recent, plus any pinned nodes
        const pinnedNodes = sortedNodes.filter(node => isPined(node.id));
        const unpinnedNodes = sortedNodes.filter(node => !isPined(node.id));
        updatedNodes = [...pinnedNodes, ...unpinnedNodes.slice(0, effectiveMaxNodes - pinnedNodes.length)];
        totalNodesRemoved += (state.nodes.length - updatedNodes.length);
        
        logger.log(`Network size limited: reduced from ${state.nodes.length} to ${updatedNodes.length} nodes`);
      }
      
      // Trim connections if needed
      if (needsConnectionTrim) {
        // Sort by activity (most recent first)
        updatedConnections = [...state.connections].sort((a, b) => b.lastActive - a.lastActive);
        
        // Keep only most recent
        updatedConnections = updatedConnections.slice(0, effectiveMaxConnections);
        
        logger.log(`Network size limited: reduced from ${state.connections.length} to ${updatedConnections.length} connections`);
      }
      
      return { 
        ...state,
        nodes: updatedNodes,
        connections: updatedConnections
      };
    });
  },
  
  // Stats for monitoring efficiency
  getEfficiencyStats: () => {
    const { nodes, connections } = get();
    const now = Date.now();
    
    // Calculate average age
    const totalAge = nodes.reduce((sum, node) => sum + (now - node.lastActive), 0);
    const avgAge = nodes.length > 0 ? totalAge / nodes.length : 0;
    
    return {
      nodeCount: nodes.length,
      connectionCount: connections.length,
      pruneCount: totalNodesRemoved,
      avgAge: avgAge
    };
  },

  // Positions now owned by useGraphLayout — this is a no-op kept for interface compatibility
  repositionOverlappingNodes: () => {}
}));
