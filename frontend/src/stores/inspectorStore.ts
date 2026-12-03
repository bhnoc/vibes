import { create } from 'zustand';

/**
 * Which node the inspector popup is showing, if any.
 *
 * Deliberately holds only the node *id*, not a node snapshot. Nodes are mutated in
 * place by addFlowBatch on every 50ms flush, so a snapshot would freeze at the
 * moment of the click and silently go stale while the popup was open. The popup
 * reads the live node out of networkStore by id instead, which means an open popup
 * updates itself as new records arrive for that node.
 */
export interface InspectorState {
  /** Node id under inspection, or null when the popup is closed. */
  nodeId: string | null;
  /** Where to anchor the popup, in screen coordinates. */
  x: number;
  y: number;
  open: (nodeId: string, x: number, y: number) => void;
  close: () => void;
}

export const useInspectorStore = create<InspectorState>((set) => ({
  nodeId: null,
  x: 0,
  y: 0,
  open: (nodeId, x, y) => set({ nodeId, x, y }),
  close: () => set({ nodeId: null }),
}));
