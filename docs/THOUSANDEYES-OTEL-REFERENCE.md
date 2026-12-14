# ThousandEyes OTel mapping reference

## Goal

Give whoever builds the #50 work one authoritative, concrete reference: the exact
OpenTelemetry v2 keys to read, the stream-configuration schema to create the two
streams, and real values from live cloud tests to build fixtures against.

## Objective

Be the build reference for the OTLP to `CloudTestRecord` mapper and the two v2
stream creations. It pairs with [THOUSANDEYES-OTEL.md](THOUSANDEYES-OTEL.md) (the
narrative) and [THOUSANDEYES-GALAXIES.md](THOUSANDEYES-GALAXIES.md) (how the view
uses the record). The record shape itself is `CloudTestRecord` in
`frontend/src/network/galaxyRules.ts`.

## Status

The keys below are confirmed against the ThousandEyes for OpenTelemetry API
specification v7.0.118 (the `v2` metric and attribute enumerations) and the public
data-model-v2 docs, and the example values come from a live tenant pull of two
cloud tests on 2026-12-14. The local mapper and snapshot delivery passed synthetic end-to-end testing.
Live stream configuration and acceptance are pending #50.

## Attribute catalog (confirmed, data model v2)

### Metrics stream — `signal: metric`, `dataModelVersion: v2`

Metric names carrying the measurements: `network.latency`, `network.jitter`,
`network.loss`. Attributes to read:

| Attribute | Use |
| --- | --- |
| `thousandeyes.test.id` | identity; join key to the trace |
| `thousandeyes.test.name`, `thousandeyes.test.type` | label and kind |
| `thousandeyes.source.agent.id` | join key to the trace |
| `server.address`, else `network.peer.address` | target address |
| `thousandeyes.source.agent.network.as.number` / `.as.name` | the agent's own network (host placement) |
| `error.type` | failure note |

BGP arrives on this same metrics stream (a cloud test carries it unless
`bgpMeasurements` is false):

| Attribute | Use |
| --- | --- |
| `network.as.path` | space-separated AS numbers, monitor on the left, prefix origin on the right |
| `network.prefix` | the prefix the path is for; join key with `thousandeyes.test.id` |
| `thousandeyes.monitor.id` / `.name` / `.location` | the BGP monitor |

### Network-path trace stream — `signal: trace`, `dataModelVersion: v2`, `inputConfig.trace.netpath.enabled: true`

Scope name `thousandeyes.network.path.model` (`otel.scope.name`). Attributes:

| Attribute | Use |
| --- | --- |
| `network.path.hop.index` | receiving hop index along the path |
| `network.peer.as.number` | that hop's network (AS); consecutive same-AS hops are one network |
| `network.path.hop.rtt` | agent-to-hop round trip, ms (not span duration) |
| `cloud.provider` (+ `cloud.region` / `cloud.platform` / `cloud.service`) | names the cloud when known |
| `error.type` = `destination_not_reached` | path did not reach the target |
| `thousandeyes.test.id`, `thousandeyes.source.agent.id` | join keys back to the metrics |

## `CloudTestRecord` field mapping

| `CloudTestRecord` field | Stream | Source key(s) | Transform |
| --- | --- | --- | --- |
| `testId` | metrics | `thousandeyes.test.id` | as-is |
| `targetAddress` | metrics | `server.address` ?? `network.peer.address` | as-is |
| `targetNetwork` | trace | last-hop `network.peer.as.number`, or `cloud.provider` when set | AS number string |
| `targetLabel` | trace/metrics | `cloud.provider` or AS org name | `networkLabel()` maps 15169 → Google Cloud, 8075 → Azure, 16509 → AWS |
| `path` | trace | distinct `network.peer.as.number` ordered by `network.path.hop.index`, agent → target | collapse repeats; empty when no trace |
| `delayMs` | metrics | `network.latency` | seconds → ms (×1000) |
| `jitterMs` | metrics | `network.jitter` | already ms |
| `lossPercent` | metrics | `network.loss` | percent; ×100 when unit is `1` |
| `bgpPath` | metrics | `network.as.path` | as-is string, else null |
| `bgpPrefix` | metrics | `network.prefix` | as-is, else null |
| `bgpMonitor` | metrics | `thousandeyes.monitor.name` | as-is, else null |

Join and freshness rules:

- Join metrics and the trace on `thousandeyes.test.id` + `thousandeyes.source.agent.id`.
- Join BGP to the test on `thousandeyes.test.id` + `network.prefix`; keep the latest path per prefix. A BGP row has no `thousandeyes.source.agent.id`.
- For one test and agent keep the newest timestamp. A missing point, or one flagged not-recorded, stays `null` — never zero.
- If the trace is missing, emit the target and the three measurements with an empty `path`; the view keeps the group at distance 0 and still shows the BGP path.

## Stream configuration (create two v2 streams)

From the API spec v7.0.118 (`POST /v7/streams`, `GET /v7/streams/{id}`):

- `signal`: `metric` | `trace` | `log`; `trace` and `log` force `dataModelVersion: v2`.
- `endpointType`: `grpc` (default, URL has no path, e.g. `https://collector.example.com`) or `http` (full path URL). gRPC lets both streams share one host.
- Select the cloud tests with `testMatch` (`{ id, domain: cea }`) or `tagMatch` (`{ tagId }`, OR-ed; tags must already exist).
- Trace stream: `inputConfig.trace.netpath.enabled: true`. At least one trace source (HAR or netpath) must stay enabled; omitting `inputConfig` leaves only HAR on.
- Optional `filters` (`testTypes`, `metricsFilter.excludedMetrics`, `attributesFilter.excludedAttributes`) and `exporterConfig` (`authorization.oAuth2` or `splunkHec`).
- After save, `streamStatus` is `pending`, then `connected` or `failing`. At most 30 streams per account group and data model version. Shared tests are not streamed.

## Real values from live cloud tests (fixtures)

Pulled 2026-12-14 from two enabled cloud tests; targets and ASNs are public:

- **Google** — test `8089164` (`https://google.com`). Target `142.250.117.138`, **AS 15169** (Google LLC), prefix `142.250.117.0/24`. Agent paths e.g. `5607 → 15169` (Sky UK) or `5089 → 15169` (Virgin Media). Hop RTT ~1–12 ms (blue).
- **Azure / Microsoft** — test `8089179` (`https://azure.com`). Targets `20.112.250.133`, `20.70.246.20`, `20.76.201.171`, **AS 8075** (Microsoft), prefixes `20.64.0.0/10`, `20.192.0.0/10`. Transit AS `20326` (TeraSwitch) and `749` (DoD) seen on some paths. Hop RTT ~7–260 ms (anycast variance → recolors toward red).
- **AWS** — **AS 16509**, used by the preview example records.

Label mapping to confirm in `networkLabel()`: 15169 → Google Cloud, 8075 → Azure, 16509 → AWS; any other AS keeps its number, unresolved falls under WAN · Unknown network.

## References (public)

- [Metrics, data model v2](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/data-model/data-model-v2/metrics)
- [Traces, data model v2](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/data-model/data-model-v2/traces)
- [Collector configuration](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/otel-collector-config)
- [What the BGP numbers mean](https://docs.thousandeyes.com/product-documentation/tests/thousandeyes-metrics-what-do-your-results-mean)
- [API authentication](https://docs.thousandeyes.com/product-documentation/getting-started/getting-started-with-the-thousandeyes-api)
- [Create a stream](https://developer.cisco.com/docs/thousandeyes/create-data-stream/)

## Local delivery for #50

Run `otlp-ingest` with `-cloud-tests-out /path/to/cloud-tests.json`. If test
metadata is available separately, pass `-cloud-targets /path/to/targets.json`
with a JSON object mapping test IDs to their configured host or URL. This
preserves the target when DNS fails. Keep these deployment files outside the
repository.

Start the VIBES backend with `-cloud-tests-file /path/to/cloud-tests.json`
using the same snapshot path. The ingester writes normalized records
atomically. The Galaxies page reads them from `/api/cloud-tests` and passes
them to `publishCloudTests`, preserving the current distance and measurement
selection. Preview continues to use its example records. Live delivery is
disabled when the backend runs with capture sources locked down.

For the initial capture, the mapper retains up to 30 minutes of received
batches, capped at 20,000 decoded records between batches. It matches a trace
within two minutes of the latest metric for that test and agent. Check this
window against the actual test interval and the first matched exports. The
raw OTLP SQLite store remains available for capture inspection. The live
acceptance check still requires a real connection and a live recolor.

## Verification and handoff

The local simulation ran the real OTLP ingester, SQLite store, VIBES backend,
and Galaxies page. It submitted an authenticated synthetic v2 path trace and
two metrics batches for one agent, with two targets in the same ASN. A latency
update from 12 to 300 ms recolored the existing galaxy and emitted no
projectiles. A separate synthetic Zeek connection entered through the TCP
feed and produced one directional projectile on the same curved stroke used
by Overview. The stroke remained visible after the projectile ended. The
wide view was also checked for orbital movement.

Run `go test ./...` under `backend` with Go, a C compiler and libpcap
development headers. The capture tests require local loopback listeners.
Run `npm test` and `npm run build` under `frontend`. If Node exposes an
incomplete Web Storage stub, run Vitest with it disabled (for example
`node --no-experimental-webstorage node_modules/vitest/vitest.mjs run` on
Node 24).

## Live acceptance checklist

- [ ] Configure the two v2 streams for a known test and agent. Send **Metrics**
  and **Network Path** to the authenticated TLS Collector and verify both
  arrive in the OTLP SQLite store.
- [ ] Inspect a real pair of batches for the same test and agent. Confirm
  that the API snapshot has the expected target, path, and metric units.
  Check the trace matching window against the test cadence.
- [x] Confirm a real measurement updates the correct galaxy with zero
  additional shots. **Verified 2026-12-14** with live tenant data (see below).
- [ ] In `/#galaxies`, observe a real connection and verify one shot follows
  its source-to-destination stroke. Requires the backend traffic feed, so it
  runs on a Go host.

## Recorded evidence (2026-12-14, live recolor)

This exercised the real recolor path end to end in the frontend, driven only by
live ThousandEyes data served at `/api/cloud-tests` and picked up by the
`GalaxyPage` poll into `publishCloudTests`. No example records were used (the
control panel read **Measurements loaded.**).

Source tests and the values pulled from the tenant this hour:

| Galaxy | Test | Agent path (distinct ASNs) | Baseline delay | Updated delay |
| --- | --- | --- | --- | --- |
| Google Cloud (AS 15169) | `8089164` google.com | Sky UK 5607 → Google 15169 | 7 ms (blue) | 7 ms (unchanged) |
| Azure (AS 8075) | `8089179` azure.com | Microsoft 8075 | 9 ms (blue) | **262 ms (orange-red)** |

The 262 ms is a real last-hop RTT measured on the Alibaba-London agent for the
azure.com test, not a synthetic value. On the update only the Azure galaxy
recolored; Google was unchanged; the status bar showed `PACKETS: 0`,
`CONNECTIONS: 0`, so no projectile fired. Only the two ThousandEyes-tested
networks appeared as galaxies, with **Show observed WAN** off (gating held).

Baseline (both targets low latency, blue):

![Galaxies live baseline](images/galaxies-live-baseline.png)

After a live measurement update (Azure recolored to hot, no shot fired):

![Galaxies live recolor](images/galaxies-live-recolor.png)

What remains for a Go host: the two v2 stream configurations into the TLS
Collector and SQLite, the real batch inspection, and the connection-animation
gate (one shot on its source-to-destination stroke) from the backend traffic
feed. The frontend here cannot run that feed.

Keep [PR #51](https://github.com/bhnoc/vibes/pull/51) on hold until the
remaining live checks pass. The red-shift proposal is tracked separately in
[GALAXY-REDSHIFT.md](GALAXY-REDSHIFT.md).
