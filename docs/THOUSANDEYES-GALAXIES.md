# Feature request: show cloud test targets as groups on the map

Draw each cloud test as its own group in a 3D view on the future Black Hat NOC, outside the teams. Black Hat always runs cloud tests.

The input is one record per test from the OpenTelemetry stream. It has the target address, the target network, the path of distinct networks from the agent to that target, delay, jitter, and loss, and the BGP path when the test's BGP layer has sent one. Distance uses the agent path (`network.path.hop.index`, `network.peer.as.number`). The BGP path (`network.as.path`) is the route a monitor sees to the target prefix: monitor on the left, origin on the right. Both stay on the group. Several hops that share an AS number count as one network. An empty agent path means the group stays at distance 0.

1. **Build one group per target network.** Records that share a target network share the group. Name it AWS, Azure, or Google Cloud when the network is that provider. Any other network keeps its own name. For the chosen measurement, the group uses the highest value among its tests. A missing value stays missing.

2. **Apply the distance.** Distance counts networks from the target back along the path. 0 is the target network only. Raising it pulls the next networks into this same group. Lowering it lets them out. A network that two groups can both reach joins the closer target. An equal distance stays in the local group. Team machines stay in their team groups.

3. **Draw the 3D view.** The local group is the center. Each cloud group sits outside it. The target addresses are points inside their group.

4. **Color the group by the chosen measurement.** The choice is delay, jitter, or loss. Delay is the default. The same blue-to-red blend is used for all three: hue 240 at the low end, hue 0 at the high end, straight blend, clamped. No reading for the chosen measurement leaves the ordinary color. Changing the distance does not change the color.

   | Measurement | Source field | Low, blue | Halfway | High, red |
   | --- | --- | --- | --- | --- |
   | Delay | `network.latency`, seconds converted to ms | 0 ms | 150 ms | 300 ms |
   | Jitter | `network.jitter`, already ms | 0 ms | 30 ms | 60 ms |
   | Loss | `network.loss`, percent | 0% | 1% | 5% |

5. **Cut text with camera distance.** Far: the group name. Middle: the name and the chosen measurement. Close: the addresses, the network names, and the BGP path. Drop labels that overlap. The group name stays. Hover or click shows the rest, including the BGP path, at any distance.

Done when the 3D view shows three clouds as three groups, raising the distance adds a network to that same group, and switching the measurement from delay to jitter or loss recolors the groups on that scale. A far camera shows names and colors with no addresses. Only clouds a test reaches get a group.
