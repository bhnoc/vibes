# Feature request: show ThousandEyes cloud targets as galaxies

## Goal

A ThousandEyes test streamed onto the board that targets AWS, Azure, or another cloud provider is seen as an outer galaxy. The addresses that test resolves are the exoplanets inside that galaxy.

The current network is the local galaxy. Its outer edge sits a chosen number of hops from the test target. Hops on the near side of that edge stay local. The cloud past the edge is the outer galaxy.

By default those outer galaxies are grouped the way autonomous systems already define them: one galaxy per autonomous system. AWS, Azure, and GCP keep those names when the system is that cloud. Any other cloud provider the tests target is an outer galaxy named by its autonomous system.

## Why

A streamed test is a path, not a single dot. The venue and the networks close to it are one place. The cloud the test hits is another. Putting every public address on the map into its own group mixes venue traffic with clouds the tests never measured. The board should only promote the external clouds those tests actually reach.

## What a viewer should see

- A local galaxy for the current network. It holds the path from the measuring agent out to the chosen hop boundary.
- A test that targets AWS, Azure, GCP, or another cloud provider shows that provider as an outer galaxy. A provider the tests do not target does not appear.
- By default, one outer galaxy per autonomous system. AWS, Azure, and GCP keep those names. Another provider is named with its AS number and network name, for example `AS13335 Cloudflare, Inc.`
- Resolved targets inside a galaxy are the exoplanets.
- Moving the hop boundary changes which networks along the path are still inside the local galaxy, and which are outside it and therefore grouped as outer galaxies. It does not change the default that an outer galaxy is one autonomous system.
- Hover and the node inspector show the galaxy name.
- A team or an infrastructure host inside the venue stays in its venue group.

Galaxy positions do not jump when traffic changes. Hosts stay inside their galaxy.

## Where the local galaxy ends

Count hops backward from the target, along the path of the streamed test.

The boundary is that hop count. Hops on the agent side of the boundary belong to the local galaxy. The target, and every hop on the target side of the boundary, is external. Those external hops are then grouped by autonomous system.

No hop count is fixed in this request. The control is "how many hops from the target." Until a count is chosen, the outer galaxies are still the autonomous systems of the external clouds the tests hit. The hop count only decides how much of the path before the target is pulled back into the local galaxy.

Example. A test path is agent, venue edge, transit, cloud edge, target. With the boundary one hop from the target, the target and the cloud edge are outside the local galaxy and group by their autonomous systems. With the boundary three hops from the target, transit is outside as well, and it becomes its own outer galaxy if its autonomous system is different.

## How an outer galaxy is named

Only an external network past the hop boundary is eligible, and only if a streamed test hit it.

| Cloud | Recognised by |
| --- | --- |
| AWS | AS numbers 7224, 8987, 9059, 10124, 14618, 16509, 19047, 38895; an AS name containing Amazon or AWS; a host under amazonaws.com, cloudfront.net, or amazon.com |
| Azure | AS numbers 6584, 8068, 8069, 8070, 8071, 8075, 12076, 35106; an AS name containing Microsoft or Azure; a host under azure.com, azurewebsites.net, windows.net, or microsoft.com |
| GCP | AS numbers 15169, 19527, 36040, 36492, 43515, 45566, 139190, 396982; an AS name containing Google, Google Cloud, or GCP; a host under googleapis.com, googleusercontent.com, 1e100.net, google.com, or gcp.gvt2.com |

A cloud hostname wins over a different AS. Any other external autonomous system becomes `galaxy:as:AS<number>`.

## What this branch already does

`frontend/src/network/galaxies.ts` is the default grouping only: a public address already on the map is placed in AWS, Azure, GCP, or in one galaxy per autonomous system. It does not read a ThousandEyes test stream, and it does not apply a hop boundary. Venue groups are unchanged.

## What is still open

The board does not yet take the streamed test path and count hops back from the target. Until that exists, the sketch cannot tell the local galaxy from an external cloud, and it will group public addresses that no streamed test hit.

This does not write to the live IAUS boards.

## How to check

1. Stream one ThousandEyes test that hits AWS, one that hits Azure, and one that hits GCP, plus a test whose target is some other network.
2. With the default, confirm one outer galaxy per autonomous system, and the three cloud names where the system is that cloud.
3. Move the hop boundary closer to the agent and confirm a network that was inside the local galaxy becomes its own outer galaxy, still named by its autonomous system.
4. Confirm a venue team node does not move.
5. From `frontend`, run `npx vitest run src/network/galaxies.test.ts src/hooks/teamRingLayout.test.ts`. Those tests cover the default autonomous-system grouping, not the hop boundary.
