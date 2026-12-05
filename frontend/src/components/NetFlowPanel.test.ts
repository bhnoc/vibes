import { describe, expect, it } from 'vitest';
import { showNetFlowPanel } from './NetFlowPanel';

describe('showNetFlowPanel', () => {
  it('shows read-only stats on a locked-down host only while NetFlow is the source', () => {
    expect(showNetFlowPanel('netflow_v9', true)).toBe(true);
    expect(showNetFlowPanel('s3_zeek_conn', true)).toBe(false);
  });

  it('offers the controls on an unlocked host whatever the source', () => {
    expect(showNetFlowPanel('simulated', false)).toBe(true);
  });

  it('waits for the server status before deciding', () => {
    expect(showNetFlowPanel('netflow_v9', null)).toBe(false);
  });
});
