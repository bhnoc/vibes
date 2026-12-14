# Galaxy red-shift latency trend (proposed)

## Goal

When a galaxy is colored by latency, show whether that latency is trending worse
or better over the last 15–30 minutes using a red-shift / blue-shift visual,
analogous to the Doppler effect, with operator-adjustable intensity. The NOC then
sees not just how high the latency is, but which way it is moving.

## Objective

Layer an optional shift on top of the existing delay color scale in the Galaxies
view. It does not replace the base blue→red color (hue 240 → hue 0 in
[THOUSANDEYES-GALAXIES.md](THOUSANDEYES-GALAXIES.md)); it nudges it:

- Latency increasing (worsening) → red-shift (toward red / warm glow).
- Latency decreasing (improving) → blue-shift (toward blue / cool glow).
- Flat → no shift.

Active only when the selected measurement is delay. An intensity control makes the
effect more or less evident; 0 means off. Jitter and loss keep the plain scale.

## Status

Proposed. Not implemented and not in the scope of PR #51. Tracked as a feature
request in bhnoc/vibes #53. Owner: kkevin77 (@kkevin77).

## Behavior (for the build)

- Window: compare the current delay to the delay ~15 or ~30 minutes ago
  (operator-selectable). Requires a short per-galaxy history of the delay value.
- Magnitude: the shift scales with the change over the window, clamped, and
  multiplied by the intensity control.
- Cold start: a galaxy with less than one window of history shows no shift.
- No side effects: grouping, distance, the base color stops, and Overview are
  unchanged.

## References

- [THOUSANDEYES-GALAXIES.md](THOUSANDEYES-GALAXIES.md) — the color scale this builds on.
- [HSL color model](https://en.wikipedia.org/wiki/HSL_and_HSV)
- [Redshift (Doppler analogy)](https://en.wikipedia.org/wiki/Redshift)
