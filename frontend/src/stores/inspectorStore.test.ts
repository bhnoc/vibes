import { describe, it, expect, beforeEach } from 'vitest';
import { useInspectorStore } from './inspectorStore';

describe('inspectorStore', () => {
  beforeEach(() => {
    useInspectorStore.getState().close();
  });

  it('starts closed', () => {
    expect(useInspectorStore.getState().nodeId).toBeNull();
  });

  it('opens on a node id with an anchor position', () => {
    useInspectorStore.getState().open('192.168.68.218', 400, 250);
    const s = useInspectorStore.getState();
    expect(s.nodeId).toBe('192.168.68.218');
    expect(s.x).toBe(400);
    expect(s.y).toBe(250);
  });

  it('switches target when another node is clicked while open', () => {
    useInspectorStore.getState().open('10.0.0.1', 10, 10);
    useInspectorStore.getState().open('10.0.0.2', 20, 30);
    const s = useInspectorStore.getState();
    expect(s.nodeId).toBe('10.0.0.2');
    expect(s.x).toBe(20);
  });

  it('closes', () => {
    useInspectorStore.getState().open('10.0.0.1', 10, 10);
    useInspectorStore.getState().close();
    expect(useInspectorStore.getState().nodeId).toBeNull();
  });

  it('stores only an id, never a node snapshot', () => {
    // The popup must read the live node from networkStore so an open popup keeps
    // updating as new records arrive. Holding a snapshot here would freeze it at
    // click time — this asserts the shape that prevents that mistake.
    useInspectorStore.getState().open('10.0.0.1', 0, 0);
    const s = useInspectorStore.getState() as unknown as Record<string, unknown>;
    expect(Object.keys(s).sort()).toEqual(['close', 'nodeId', 'open', 'x', 'y']);
  });
});
