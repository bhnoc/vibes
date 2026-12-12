# Feature request: show ThousandEyes cloud targets as galaxies

## Goal

On the VIBES map, take the targets resolved by ThousandEyes tests against Google Cloud, Azure, and AWS, and draw those targets as exoplanets. Targets that belong to the same cloud sit together in one galaxy. Every other target network is an outer galaxy of its own, identified by its autonomous system.

Venue teams and venue infrastructure stay on the inner ring. Galaxies sit outside that ring.

## Why

A cloud test resolves to many addresses. Drawn one by one on the outer ring, those addresses look like unrelated internet hosts. Grouping them by cloud, and grouping every other network by its autonomous system, makes the outside of the map readable: three named clouds, then one group per remaining network.

## What a viewer should see

- One galaxy named AWS, one named Azure, and one named GCP.
- Inside each galaxy, the resolved targets of that cloud, spread as separate hosts. Those hosts are the exoplanets.
- Every other resolved target AS as its own outer galaxy, named with the AS number and the network name. Example: `AS13335 Cloudflare, Inc.`
- Hover and the node inspector show that galaxy name.
- A team or an infrastructure host stays in its venue group. It is never moved into a galaxy.
- A public address with no AS and no cloud stays a single unmapped point on the outer ring, as it does today.

Galaxy positions follow the same rule as team positions: they do not jump when traffic changes. Hosts inside a galaxy stay inside that galaxy's territory.

## How a target is classified

A target is a public address on the map. Its network comes from the address lookup the map already performs (AS number and AS name). A cloud hostname is also enough to name the cloud.

| Cloud | Recognised by |
| --- | --- |
| AWS | AS numbers 7224, 8987, 9059, 10124, 14618, 16509, 19047, 38895; an AS name containing Amazon or AWS; a host under amazonaws.com, cloudfront.net, or amazon.com |
| Azure | AS numbers 6584, 8068, 8069, 8070, 8071, 8075, 12076, 35106; an AS name containing Microsoft or Azure; a host under azure.com, azurewebsites.net, windows.net, or microsoft.com |
| GCP | AS numbers 15169, 19527, 36040, 36492, 43515, 45566, 139190, 396982; an AS name containing Google, Google Cloud, or GCP; a host under googleapis.com, googleusercontent.com, 1e100.net, google.com, or gcp.gvt2.com |

A cloud hostname wins over a different AS, so a target such as `bucket.s3.amazonaws.com` stays in the AWS galaxy even if the lookup names another network. Any remaining AS becomes `galaxy:as:AS<number>`. An address with neither a cloud nor an AS is left unmapped.

## What this branch already does

`frontend/src/network/galaxies.ts` implements the rule above. The layout applies it to unmapped public addresses once the AS lookup has returned. In the team ring, each galaxy is a shared home on the outer ring, and its hosts spread inside that territory. Hover and the inspector show the galaxy label. Team and infrastructure group keys are unchanged.

Tests cover the three clouds, a hostname that overrides a different AS, a non-cloud AS, an address that stays unmapped, and outer-ring placement of the galaxy homes.

## What is still open

The map does not yet ask ThousandEyes for the list of tests or their resolved targets. A target appears in its galaxy only after that address is already a node and the AS lookup has completed. The hostname rule is in the classifier. The layout path currently passes the AS number and AS name from the lookup, not the hostname, so a cloud hostname takes effect when the classifier is called with that host.

This does not write to the live IAUS boards.

## How to check

1. Open the map with public targets whose AS is Amazon, Microsoft, or Google, plus at least one other public AS.
2. Confirm the three clouds form three separate groups outside the teams, and the other AS forms its own group.
3. Confirm a venue team node does not move into a galaxy.
4. Hover a cloud target and confirm the label is AWS, Azure, or GCP.
5. Run `npx vitest run src/network/galaxies.test.ts src/hooks/teamRingLayout.test.ts` from `frontend`.
