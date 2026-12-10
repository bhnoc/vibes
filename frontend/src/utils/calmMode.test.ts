import { describe, expect, it } from 'vitest';
import { CALM_PROFILE, NORMAL_PROFILE, calmFor, profileFor } from './calmMode';

describe('calm mode', () => {
  it('turns on for phone-sized screens and off for desktops', () => {
    expect(calmFor('', 390)).toBe(true);
    expect(calmFor('', 768)).toBe(true);
    expect(calmFor('', 1440)).toBe(false);
    expect(calmFor('', 0)).toBe(false); // no real viewport
  });

  it('honours ?calm=1 and ?calm=0 on any screen', () => {
    expect(calmFor('?calm=1', 1920)).toBe(true);
    expect(calmFor('?pulses=1&calm=0', 390)).toBe(false);
  });

  it('is slower and sparser than normal', () => {
    expect(profileFor('', 390)).toBe(CALM_PROFILE);
    expect(CALM_PROFILE.travelScale).toBeGreaterThan(NORMAL_PROFILE.travelScale);
    expect(CALM_PROFILE.maxNodes).toBeLessThan(NORMAL_PROFILE.maxNodes);
    expect(CALM_PROFILE.shotsGlobal).toBeLessThan(NORMAL_PROFILE.shotsGlobal);
    expect(CALM_PROFILE.flowMaxDots).toBeLessThan(NORMAL_PROFILE.flowMaxDots);
  });
});
