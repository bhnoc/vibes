# Galaxies view

## Goal

Galaxies is an optional view. The VIBES engine stays the primary display, with the
local network as the central galaxy. Each network that a ThousandEyes test targets
appears as an outer galaxy, grouped by our rules (network/ASN, labeled AWS, Azure,
or Google Cloud when recognized) and arranged by distance from the target in hops.
ThousandEyes measurements color each galaxy by the chosen metric. VIBES animates
observed connections between hosts, within and across galaxies, with the original
laser beams. The Overview map stays as it is.

## Objective

By default an outer galaxy exists only when a ThousandEyes test targets that
network, so the view stays curated rather than filling with every observed
destination. The two OpenTelemetry v2 streams in #50 supply the target, its
network, the path of networks by hop distance, the measurements, and the BGP path
as a `CloudTestRecord` (`frontend/src/network/galaxyRules.ts`). VIBES supplies the
host-to-host traffic and the observed hosts that sit inside those galaxies. An
optional VIBES data source and a selector let an operator reveal observed WAN
targets that no ThousandEyes test covers, on demand.

## Status

The Galaxies view is implemented. Outer galaxies are gated by ThousandEyes test
targets by default. **Show observed WAN** adds observed non-targeted networks.
Galaxies orbit the local network without spinning their internal layouts. Focus
pauses the orbit and shows observed host connections using the Overview strokes
and projectile path. Cross-galaxy projectiles use the same core shape and glow
on a camera-facing billboard. Overview retains its existing appearance and
ambient flow.

The #50 mapper and snapshot delivery work in a local simulation.
`/?preview=1#galaxies` uses example measurements. The live recolor gate is
verified with real tenant data (a real 262 ms update recolored the Azure galaxy
with no shot); see
[the recorded evidence](THOUSANDEYES-OTEL-REFERENCE.md#recorded-evidence-2026-12-14-live-recolor).
The connection-animation gate and the stream configuration remain, so see
[the live acceptance checklist](THOUSANDEYES-OTEL-REFERENCE.md#live-acceptance-checklist)
for the remaining merge criteria.

## Measurement and route details

The mapper emits one record per test and agent. It has the target address, the target network, the path of distinct networks from the agent to that target, delay, jitter, and loss, and the BGP path when the test's BGP layer has sent one. Distance uses the agent path (`network.path.hop.index`, `network.peer.as.number`). The BGP path (`network.as.path`) is the route a monitor sees to the target prefix: monitor on the left, origin on the right. Both stay on the group. Several hops that share an AS number count as one network. An empty agent path means the group stays at distance 0.

1. **Build one outer galaxy per targeted network.** By default a galaxy exists for a network only when a ThousandEyes test targets it. Records that share a target network share the galaxy. Name it AWS, Azure, or Google Cloud when the network is that provider; any other network keeps its own name. For the chosen measurement, the galaxy uses the highest value among its tests. A missing value stays missing. Observed WAN targets with no ThousandEyes test appear only when the operator turns on the VIBES selector.

2. **Apply the distance.** Distance counts networks from the target back along the path. 0 is the target network only. Raising it pulls the next networks into this same galaxy. Lowering it lets them out. A network that two galaxies can both reach joins the closer target. An equal distance stays in the local group. Team machines stay in their team groups.

3. **Draw the 3D view.** The local network is the center. Outer galaxies orbit slowly at stable ring positions, with each host layout holding its orientation. Focusing a galaxy pauses the orbit. Observed hosts and measured target addresses are points inside their galaxy.

4. **Color the galaxy by the chosen measurement.** The choice is delay, jitter, or loss. Delay is the default. The blend passes through the halfway stop: hue 240 at the low end, hue 120 at halfway, hue 0 at the high end, then stays at 0. No reading for the chosen measurement leaves the galaxy a neutral color. Changing the distance does not change the color.

   | Measurement | Source field | Low, blue | Halfway | High, red |
   | --- | --- | --- | --- | --- |
   | Delay | `network.latency`, seconds converted to ms | 0 ms | 150 ms | 300 ms |
   | Jitter | `network.jitter`, already ms | 0 ms | 30 ms | 60 ms |
   | Loss | `network.loss`, percent | 0% | 1% | 5% |

5. **Cut text with camera distance.** Far: the galaxy name. Middle: the name and the chosen measurement. Close: the addresses, the network names, and the BGP path. Drop labels that overlap. The galaxy name stays. Hover or click shows the rest, including the BGP path, at any distance.

6. **Render VIBES traffic.** Subscribe to the same directed projectile events as Overview, using the same shot drawing. Each observed connection animates once from its source to its destination, including two hosts inside one galaxy. A measurement update can recolor a galaxy with zero shots.

Acceptance: with the feed, a ThousandEyes-targeted network appears as a colored
outer galaxy; a measurement-only update recolors it with zero shots; one VIBES
connection sends one shot between its actual endpoints, including two hosts within
a single galaxy; and the optional VIBES selector reveals observed non-targeted WAN
galaxies when turned on. The Overview map is unchanged.

## Verify traffic inside a galaxy

Open `/?preview=1#galaxies`, select AWS, and zoom in until the two AWS host
addresses are visible. The preview stays quiet until you click **Demo traffic
inside AWS**. One VIBES projectile should travel from `52.95.110.1` to
`52.95.110.2`, using the same core shape and glow as Overview. Changing the
measurement should recolor the galaxy without moving the camera or firing a shot.
Zoom back out and click **Demo laser: AWS → Azure** to check the cross-galaxy view.

## Selector and live feed behavior

By default the outer galaxies are exactly the networks that ThousandEyes tests
target. The optional VIBES selector adds observed WAN targets that no test covers;
these group by resolved ASN, and a host with no resolved ASN appears under
**WAN · Unknown network**.

When the selector is on, host membership refreshes at most once every 250 ms during
capture. Each galaxy lists up to 64 hosts. Test targets get priority in that list.
VIBES events can still display transient endpoints outside the host list for the
duration of a projectile. A galaxy keeps its assigned place relative to its
neighbors while it is present. In the focused view, observed links use the
same curved connection strokes as Overview. Projectiles follow those curves,
and the links fade with the configured connection lifetime.
A ThousandEyes-targeted galaxy stays while its test exists; a selector-added galaxy
is removed when its last observed host ages out. A host point disappears once it is
outside the visible host list and has no active projectile.
