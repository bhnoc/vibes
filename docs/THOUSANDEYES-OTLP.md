# Feature request: Ingest ThousandEyes OpenTelemetry data model v2

The cloud-test stream for the Galaxies view is [THOUSANDEYES-OTEL.md](THOUSANDEYES-OTEL.md). How measurements enrich the traffic-driven view is documented in [THOUSANDEYES-GALAXIES.md](THOUSANDEYES-GALAXIES.md). This page is the earlier request to ingest streams for the service-health card.

## Goal

Add a Collector-backed OTLP ingestion path for VIBES. Accept metrics, traces, and activity logs from configured ThousandEyes v2 streams. Make the data available for authorized event analysis, then use a curated projection for the existing Service health card and future Building and Insights views.

## Confirmed source coverage

| Signal | Data |
| --- | --- |
| Network & App Synthetics metrics | Agent-to-server and agent-to-agent latency, loss, jitter; BGP path changes, reachability and update counts; HTTP, DNS server, DNS trace, DNSSEC, page load, web transaction, FTP, SIP, RTP, and API test and step results. Enabled network and BGP layers can add observations to an application test. BGP updates are driven by prefix announcements or withdrawals. |
| Endpoint Experience metrics | Scheduled HTTP and agent-to-server tests, dynamic agent-to-server tests, and local-network observations such as loss, latency, DNS resolution, network score, CPU, memory, and agent score. Dynamic agent-to-server and local network streaming require model v2. |
| Traces | Browser page-load and web-transaction spans with request timing and HTTP attributes. The detailed trace schema also lists API test spans and step IDs, while the general support table lists API as metrics-only. Accept API spans if emitted and verify availability against an actual configured stream before marking that source supported. |
| Activity logs | Account activity events with event time, observed time, severity, body, resources, and potentially identifying account and user attributes. |

Sources: [V2 overview](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/data-model/data-model-v2), [metrics](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/data-model/data-model-v2/metrics), [traces](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/data-model/data-model-v2/traces), [logs](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/data-model/data-model-v2/logs), [support and limitations](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/support-and-limitations).

## Proposed design

1. **Receive OTLP at a Collector.** Configure ThousandEyes to push to a reachable, authenticated TLS endpoint. Support OTLP/gRPC and OTLP/HTTP where the source supports the signal and transport. Verify each combination with a real export. The published HTTP exporter example explicitly shows a metrics endpoint. [ThousandEyes Collector configuration](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/otel-collector-config)
2. **Preserve all three signal types.** Route accepted records to an operator-only backend with bounded buffering and retention. Keep source and observed timestamps, OTLP types and units, resource and record attributes, and trace/span IDs. Preserve valid unknown metrics and attributes. Record ingestion errors and avoid duplicate records on retries where stable identity is available.
3. **Project service health into VIBES.** Use account, test, source agent, and event time where present. Keep the agent-to-zone mapping explicit. Keep BGP monitor identity without inventing an agent, and handle activity logs independently of test IDs. For the first Inspector projection, convert latency from seconds to milliseconds when the declared unit requires it, and keep missing values distinct from zero. Do not copy raw log bodies, full URLs, or user attributes into public dashboards.
4. **Use one time reference.** Prove the existing Inspector card with real network metrics first. Building and Insights can consume the same projection once their source is available. Resolve historical samples at the selected event timestamp and surface stale or absent data.

## Acceptance checks

- Send representative v2 metrics, traces, and activity logs from sanitized fixtures through the Collector and verify each lands in the correct pipeline.
- Confirm receipt from a lab ThousandEyes stream. Start with one Enterprise Agent test and verify timestamp, agent, latency, loss, and units against the source. Validate browser traces and activity logs independently.
- Verify that extra valid metrics survive ingestion even when no VIBES card displays them. Verify that duplicate delivery, missing measurements, and delayed samples do not mislead the Inspector.
- Verify public output contains only approved service-health fields and that transport credentials stay server-side.

This request tracks the connector. The current Inspector prototype consumes a local fixture.
