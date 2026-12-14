# Galaxies view

## Goal

Galaxies shows public WAN hosts from the live VIBES feed as groups outside the
teams, grouped by network (ASN) and labeled AWS, Azure, or Google Cloud when
recognized. ThousandEyes measurements color each group by the chosen metric and
add route details. VIBES animates observed connections between hosts, within and
across groups. The Overview map stays as it is.

## Objective

Draw those galaxies from the live feed, optionally enriched by the two
ThousandEyes OpenTelemetry v2 streams in #50. Telemetry is optional: the view
groups observed hosts on its own, and a `CloudTestRecord` enriches a group with
color and route details. Any producer can supply normalized `CloudTestRecord`
values via `publishCloudTests`; the ThousandEyes mapping is in
[THOUSANDEYES-OTEL.md](THOUSANDEYES-OTEL.md). An exact target address or claimed
ASN associates observed hosts with its telemetry group.

## Status

The view is implemented: grouping, distance, color, zoom level-of-detail, and
VIBES traffic (Overview byte-identical; in-galaxy and cross-galaxy shots both use
the shared `drawProjectile`). The live ThousandEyes feed is pending #50, so the
`/?preview=1#galaxies` preview uses example records, not a live stream.

## Measurement and route details

The input is one record per test. It has the target address, the target network, the path of distinct networks from the agent to that target, delay, jitter, and loss, and the BGP path when the test's BGP layer has sent one. Distance uses the agent path (`network.path.hop.index`, `network.peer.as.number`). The BGP path (`network.as.path`) is the route a monitor sees to the target prefix: monitor on the left, origin on the right. Both stay on the group. Several hops that share an AS number count as one network. An empty agent path means the group stays at distance 0.

1. **Build one group per target network.** Records that share a target network share the group. Name it AWS, Azure, or Google Cloud when the network is that provider. Any other network keeps its own name. For the chosen measurement, the group uses the highest value among its tests. A missing value stays missing.

2. **Apply the distance.** Distance counts networks from the target back along the path. 0 is the target network only. Raising it pulls the next networks into this same group. Lowering it lets them out. A network that two groups can both reach joins the closer target. An equal distance stays in the local group. Team machines stay in their team groups.

3. **Draw the 3D view.** The local group is the center. Galaxies sit outside it. Observed hosts and measured target addresses are points inside their galaxy.

4. **Color the group by the chosen measurement.** The choice is delay, jitter, or loss. Delay is the default. The blend passes through the halfway stop: hue 240 at the low end, hue 120 at halfway, hue 0 at the high end, then stays at 0. No reading for the chosen measurement leaves the ordinary color. Changing the distance does not change the color.

   | Measurement | Source field | Low, blue | Halfway | High, red |
   | --- | --- | --- | --- | --- |
   | Delay | `network.latency`, seconds converted to ms | 0 ms | 150 ms | 300 ms |
   | Jitter | `network.jitter`, already ms | 0 ms | 30 ms | 60 ms |
   | Loss | `network.loss`, percent | 0% | 1% | 5% |

5. **Cut text with camera distance.** Far: the group name. Middle: the name and the chosen measurement. Close: the addresses, the network names, and the BGP path. Drop labels that overlap. The group name stays. Hover or click shows the rest, including the BGP path, at any distance.

6. **Render VIBES traffic.** Subscribe to the same directed projectile events as Overview. Each observed connection retains its source, destination and travel time. A measurement from any source can update membership or color without firing a shot. The measurement-only preview is quiet.

Acceptance: with a VIBES feed and no measurements, public hosts appear in neutral
galaxies and observed connections animate. A measurement-only update recolors a
galaxy with zero shots. One VIBES connection sends one shot between its actual
endpoints, including two hosts within a single galaxy.

## Verify traffic inside a galaxy

Open `/?preview=1#galaxies`, select AWS, and zoom in until the two AWS host
addresses are visible. The preview stays quiet until you click **Demo traffic
inside AWS**. One VIBES projectile should travel from `52.95.110.1` to
`52.95.110.2`, using the same core shape and glow as Overview. Changing the
measurement should recolor the group without moving the camera or firing a shot.
Zoom back out and click **Demo laser: AWS → Azure** to check the cross-galaxy view.

## Live feed behavior

Host membership refreshes at most once every 250 ms during capture. Each galaxy
lists up to 64 hosts, including the unresolved WAN group. Test targets get
priority in that list. VIBES events can still display transient endpoints
outside the host list for the duration of a projectile.

A galaxy keeps its ring position while it is present. When its last observed
host ages out, the view removes the galaxy unless it still has a telemetry
record. A host point disappears once it is outside the visible host list and
has no active projectile.
