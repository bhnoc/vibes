# ThousandEyes OpenTelemetry for the NOC

## Goal

The NOC receives each Black Hat cloud test as OpenTelemetry: the target, the path of networks, delay, jitter, loss, and the BGP path.

## Objective

Open two v2 streams, metrics and a network-path trace, and turn them into the optional measurement record the Galaxies view reads. How that view uses the record is in [THOUSANDEYES-GALAXIES.md](THOUSANDEYES-GALAXIES.md). The receiver that accepts the export is in [OTEL-CONNECTOR.md](OTEL-CONNECTOR.md). It stays generic, so a later feature can subscribe without a new receiver.

The concrete build reference — the exact v2 attribute keys confirmed against the API specification, the `CloudTestRecord` field mapping, the stream-configuration schema, and real values from live cloud tests for fixtures — is in [THOUSANDEYES-OTEL-REFERENCE.md](THOUSANDEYES-OTEL-REFERENCE.md).

Two credentials are involved, and they are not the same secret.

- **ThousandEyes API.** Creating and checking the stream uses `Authorization: Bearer` on `https://api.thousandeyes.com/v7`. Use an API key for the integration. An OAuth bearer token is for a person trying a call, and it carries that person's permissions. The value is shown only when it is created. Pass the account group as `aid` when the caller belongs to more than one group. The caller needs permission to edit streaming integrations, view tests, and view tags.
- **Collector credential.** ThousandEyes sends this on the export itself, in the stream's custom headers. The UI allows basic authentication, a bearer token, OAuth client credentials, or custom headers. TLS is required (`insecure: false`). The certificate must be signed by a public CA. The endpoint is HTTPS on TCP port 443, and it must be reachable from the ThousandEyes streaming addresses for the account's region (US1, US2, or EU1).

One stream carries one signal: `metric`, `trace`, or `log`. `trace` and `log` require data model `v2`. This feature needs two streams, both `v2`:

1. **Metrics.** `signal=metric`, `type=opentelemetry`. Match the cloud tests with `testMatch` (`id` plus `domain=cea`) or with `tagMatch` (`tagId`). `tagMatch` entries are OR. Tags must already exist in the account group.
2. **Network path.** `signal=trace`, `dataModelVersion=v2`, and `inputConfig.trace.netpath.enabled=true`. If `inputConfig` is omitted, only HAR application traces are on and the network path is off. Select Data Sources, Network Path, in the UI. A trace stream can carry HAR traces, network path, or both, but at least one source must be enabled.

`endpointType` is `grpc` or `http`. A gRPC URL has no path (`https://collector.example.com`). An HTTP URL is the full path the export will call. gRPC is the fit here because both streams can share one host. Delivery is best effort: retries run for at most 30 seconds, then the measurement is dropped. A full collector queue also drops data. At most 30 streams are allowed per account group and data model version. Shared tests are not streamed. After save, status is Pending, then Connected, or Failing. Read it back with `GET /v7/streams/{id}` and `streamStatus`.

## Status

The local mapper and delivery to Galaxies are implemented. The synthetic
pipeline test covers ingestion, correlation, recoloring, and a separate VIBES
connection. The remaining work is live stream setup and validation. See
[local delivery](THOUSANDEYES-OTEL-REFERENCE.md#local-delivery-for-50) and the
[live acceptance checklist](THOUSANDEYES-OTEL-REFERENCE.md#live-acceptance-checklist).

## What to read from metrics

Agent-to-server, and the network layer of an HTTP or page-load test when network measurements are on:

- Test and agent: `thousandeyes.test.id`, `thousandeyes.test.name`, `thousandeyes.test.type`, `thousandeyes.source.agent.id`
- Target address: `server.address`, otherwise `network.peer.address`
- Delay: `network.latency`, unit seconds, convert to milliseconds
- Jitter: `network.jitter`, already milliseconds
- Loss: `network.loss`, percent. A unit of `1` is a ratio; multiply by 100
- A missing point, or a point flagged as not recorded, stays missing. It is not zero. For the same test and agent, keep the newest timestamp.

## What to read from the network-path trace

This is the path the distance control uses. It runs from the agent to the target.

The trace is a tree: test task, then path attempt, then a client/server span pair per hop. On each edge, `network.path.hop.index` is the receiving hop and `network.peer.as.number` is that hop's network. Several hops with the same AS number are one network. `network.path.hop.rtt` is the round trip from the agent to that hop, in milliseconds. Span duration is not delay. `cloud.provider` on the hop names the cloud when ThousandEyes has it. A path that does not reach the target sets `error.type` to `destination_not_reached`. These traces do not include forward loss or link delay. The scope name is `thousandeyes.network.path.model`, version `1.0`.

## What to read from BGP

ThousandEyes sends the BGP path on the same metrics stream. A cloud test includes the BGP layer unless `bgpMeasurements` is set to false. A dedicated BGP test sends the same fields and metrics only.

- Path: `network.as.path`, a space-separated list of AS numbers. The monitor is on the left. The origin of the prefix is on the right. Example: `15169 3356 64512`.
- Prefix and monitor: `network.prefix`, `thousandeyes.monitor.id`, `thousandeyes.monitor.name`, `thousandeyes.monitor.location`.
- Counts: `bgp.path_changes.count` (a withdraw and a re-announce count as two), `bgp.reachability` (percent of a 15-minute round the monitor had a route), `bgp.updates.count`.

These rows arrive when a monitor announces or withdraws the prefix. A BGP monitor is not an Enterprise Agent, so the row has no `thousandeyes.source.agent.id`. Join them to the cloud test on `thousandeyes.test.id` and `network.prefix`, and keep the latest path for that prefix. The map shows this path on the group. The distance control still walks the network-path trace, because that path runs from the agent to the target.

## Record passed to the map

Join metrics and the path trace on `thousandeyes.test.id` and `thousandeyes.source.agent.id`. The record is: test id, target address, target network (the AS number of the last hop, or `cloud.provider` when set), the path of distinct networks from the agent to that target, delay, jitter, and loss, and the BGP path (`network.as.path`, prefix, and monitor) when the BGP layer has sent one. If the path trace is missing, send the target and the three measurements with an empty agent path. The map then keeps the group at distance 0 and still shows the BGP path.

## Public references

- [Getting started](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/getting-started)
- [URL target requirements](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/url-target-requirements)
- [Collector configuration](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/otel-collector-config)
- [Support and limitations](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/support-and-limitations)
- [Metrics, data model v2](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/data-model/data-model-v2/metrics)
- [Traces, data model v2](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/data-model/data-model-v2/traces)
- [What the BGP numbers mean](https://docs.thousandeyes.com/product-documentation/tests/thousandeyes-metrics-what-do-your-results-mean)
- [API authentication](https://docs.thousandeyes.com/product-documentation/getting-started/getting-started-with-the-thousandeyes-api)
- [Create a stream](https://developer.cisco.com/docs/thousandeyes/create-data-stream/)
