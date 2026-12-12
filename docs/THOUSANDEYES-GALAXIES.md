# Feature request: galaxies centered on ThousandEyes test targets

## Goal

A ThousandEyes test streamed onto the board that targets AWS, Azure, or another cloud provider is seen as an outer galaxy. The addresses that test resolves are the exoplanets around the center of that galaxy.

A galaxy is one or more networks. Its center is always the target network of the test. By default the galaxy is that one network, the way the autonomous system already defines it. Raising or lowering the distance adds or removes networks around that same center. The networks that no outer galaxy has taken stay in the local galaxy.

## The flow

1. A test arrives on the stream. It has a target and a path of networks from the local network out to that target.
2. The target's network becomes the center of a galaxy. Tests that share the same target network share that galaxy. A network the tests do not target never becomes a center.
3. Name the galaxy from its center. AWS, Azure, and GCP keep those names. Any other provider is named by its autonomous system, for example `AS13335 Cloudflare, Inc.`
4. Distance is measured in networks, outward from the center, along the test path. The center is distance 0. The next distinct network toward the venue is distance 1. Routers inside one autonomous system are still one network.
5. The galaxy's radius starts at 0. It contains only the center. The resolved targets are the exoplanets there.
6. Increasing the radius to N adds every network on that path whose distance from the center is N or less. Those networks join this galaxy. They do not become galaxies of their own.
7. Decreasing the radius releases the networks beyond the new radius. They return to the local galaxy.
8. The local galaxy is what remains: the venue, and every path network farther from the center than the radius. One control sizes the outer galaxy and sets the local edge. There is no second boundary.
9. A network within reach of two centers joins the nearer center. At an equal distance it stays in the local galaxy, so it is never drawn twice.

Venue teams and venue infrastructure stay in their venue groups.

## Example

A streamed path, from the venue out, is Local, Transit, Cloud edge, AWS. AWS is the target network, so AWS is the center.

| Radius | AWS galaxy | Local galaxy |
| --- | --- | --- |
| 0, the default | AWS only | Local, Transit, Cloud edge |
| 1 | AWS and Cloud edge | Local, Transit |
| 2 | AWS, Cloud edge, and Transit | Local |

A second test aimed at Azure has its own center. Transit joins Azure only when Azure's radius reaches it and that distance is shorter than the distance to AWS. Otherwise it stays where the nearer center, or the local galaxy, already has it.

## How a center is named

| Cloud | Centre network |
| --- | --- |
| AWS | AS 7224, 8987, 9059, 10124, 14618, 16509, 19047, 38895; a name containing Amazon or AWS; a host under amazonaws.com, cloudfront.net, or amazon.com |
| Azure | AS 6584, 8068, 8069, 8070, 8071, 8075, 12076, 35106; a name containing Microsoft or Azure; a host under azure.com, azurewebsites.net, windows.net, or microsoft.com |
| GCP | AS 15169, 19527, 36040, 36492, 43515, 45566, 139190, 396982; a name containing Google, Google Cloud, or GCP; a host under googleapis.com, googleusercontent.com, 1e100.net, google.com, or gcp.gvt2.com |

A cloud hostname wins over a different autonomous system. Any other target network is `galaxy:as:AS<number>` with its network name.

## What this branch already does

`frontend/src/network/galaxies.ts` names a public address as AWS, Azure, GCP, or one galaxy per autonomous system. That is the default radius only, and only for addresses already on the map. It does not read a streamed test, so it cannot tell a target network from any other public address, and it has no radius.

## What is still open

The board still needs the streamed path, the target network as the center, and the radius that adds or removes networks around that center.

This does not write to the live IAUS boards.

## How to check

1. Stream a test aimed at AWS, one aimed at Azure, and one aimed at another provider.
2. At radius 0, confirm one outer galaxy per target network, named for that provider, and confirm the resolved targets sit in it.
3. Raise the AWS radius by one and confirm the next network toward the venue joins the AWS galaxy. Confirm it does not form a new galaxy. Lower the radius and confirm that network returns to the local galaxy.
4. Confirm a venue team node stays in its venue group.
5. From `frontend`, run `npx vitest run src/network/galaxies.test.ts src/hooks/teamRingLayout.test.ts`. Those tests cover default naming only.
