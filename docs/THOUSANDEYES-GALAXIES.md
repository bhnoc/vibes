# Cloud test groups

## Goal

On the future Black Hat NOC, each cloud a ThousandEyes test targets is its own group, outside the teams. The group is colored by the chosen measurement, and one laser runs from the local network to that cloud.

## Objective

Draw those groups in the Clouds view from the OpenTelemetry records in [THOUSANDEYES-OTEL.md](THOUSANDEYES-OTEL.md). Black Hat always runs cloud tests. The existing overview map, its groups, and its shots stay as they are.

The input is one record per test. It has the target address, the target network, the path of distinct networks from the agent to that target, delay, jitter, and loss, and the BGP path when the test's BGP layer has sent one. Distance uses the agent path (`network.path.hop.index`, `network.peer.as.number`). The BGP path (`network.as.path`) is the route a monitor sees to the target prefix: monitor on the left, origin on the right. Both stay on the group. Several hops that share an AS number count as one network. An empty agent path means the group stays at distance 0.

1. **Build one group per target network.** Records that share a target network share the group. Name it AWS, Azure, or Google Cloud when the network is that provider. Any other network keeps its own name. For the chosen measurement, the group uses the highest value among its tests. A missing value stays missing.

2. **Apply the distance.** Distance counts networks from the target back along the path. 0 is the target network only. Raising it pulls the next networks into this same group. Lowering it lets them out. A network that two groups can both reach joins the closer target. An equal distance stays in the local group. Team machines stay in their team groups.

3. **Draw the 3D view.** The local group is the center. Each cloud group sits outside it. The target addresses are points inside their group.

4. **Color the group by the chosen measurement.** The choice is delay, jitter, or loss. Delay is the default. The blend passes through the halfway stop: hue 240 at the low end, hue 120 at halfway, hue 0 at the high end, then stays at 0. No reading for the chosen measurement leaves the ordinary color. Changing the distance does not change the color.

   | Measurement | Source field | Low, blue | Halfway | High, red |
   | --- | --- | --- | --- | --- |
   | Delay | `network.latency`, seconds converted to ms | 0 ms | 150 ms | 300 ms |
   | Jitter | `network.jitter`, already ms | 0 ms | 30 ms | 60 ms |
   | Loss | `network.loss`, percent | 0% | 1% | 5% |

5. **Cut text with camera distance.** Far: the group name. Middle: the name and the chosen measurement. Close: the addresses, the network names, and the BGP path. Drop labels that overlap. The group name stays. Hover or click shows the rest, including the BGP path, at any distance.

6. **Draw one laser per targeted cloud.** The laser starts at the local network and ends on a cloud only when a ThousandEyes test targets that cloud. Far and middle: one laser to the cloud, even when that cloud holds many addresses. Close: one laser per target address. A cloud with no recorded address still gets the one laser to the cloud.

Done when the Clouds view shows three clouds as three groups, raising the distance adds a network to that same group, and switching the measurement from delay to jitter or loss recolors the groups on that scale. A far camera shows names, colors, and one laser per cloud, with no addresses. A close camera shows one laser per target address. The overview map is unchanged. Only clouds a test reaches get a group and a laser.
