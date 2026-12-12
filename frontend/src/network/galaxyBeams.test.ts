import { describe, expect, it } from 'vitest';
import { beamsFor } from './galaxyBeams';

const aws = { id: '16509', addresses: ['52.95.110.1', '52.95.110.2'] };
const azure = { id: '8075', addresses: ['20.112.52.10'] };

describe('galaxy beams', () => {
  it('collapses every target in a cloud into one beam when far or middle', () => {
    expect(beamsFor([aws, azure], 'far')).toEqual([
      { id: '16509', cloudId: '16509', address: null },
      { id: '8075', cloudId: '8075', address: null },
    ]);
    expect(beamsFor([aws], 'middle')).toEqual([
      { id: '16509', cloudId: '16509', address: null },
    ]);
  });

  it('draws one beam per ThousandEyes target address up close', () => {
    expect(beamsFor([aws, azure], 'close')).toEqual([
      { id: '16509:52.95.110.1', cloudId: '16509', address: '52.95.110.1' },
      { id: '16509:52.95.110.2', cloudId: '16509', address: '52.95.110.2' },
      { id: '8075:20.112.52.10', cloudId: '8075', address: '20.112.52.10' },
    ]);
  });

  it('keeps one beam to a targeted cloud that has no address yet', () => {
    expect(beamsFor([{ id: '15169', addresses: [] }], 'close')).toEqual([
      { id: '15169', cloudId: '15169', address: null },
    ]);
  });

  it('draws nothing when no test has targeted a cloud', () => {
    expect(beamsFor([], 'far')).toEqual([]);
  });
});
