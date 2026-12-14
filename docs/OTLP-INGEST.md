# Local OTLP ingestion

## Goal

A receiver on this machine accepts an OpenTelemetry export and hands each batch to the connector.

## Objective

Store the batch, then publish it. Subscribers read from the connector in [OTEL-CONNECTOR.md](OTEL-CONNECTOR.md). The cloud-test record is defined in [THOUSANDEYES-OTEL.md](THOUSANDEYES-OTEL.md), and the Galaxies view that uses it to enrich WAN groups is defined in [THOUSANDEYES-GALAXIES.md](THOUSANDEYES-GALAXIES.md).

The OpenTelemetry Collector receives traffic on OTLP/gRPC or OTLP/HTTP and forwards binary OTLP over HTTP to the receiver. VIBES acknowledges batches after SQLite commits them. The database preserves the decoded protobuf bytes, including resource attributes, units, and original event timestamps. Exact retries are deduplicated by signal and content digest. In-process consumers still see a retry, and they use the digest to ignore one they already applied.

## Run locally

Set the same private VIBES_OTLP_TOKEN environment variable in the receiver and Collector processes. Start the receiver from backend with Go and a C compiler:

    go run ./cmd/otlp-ingest -db /absolute/path/to/local/vibes-telemetry.db

Start an OpenTelemetry Collector with docs/examples/otel-collector-local.yaml. It accepts local traffic on ports 4317 and 4318 and forwards it to the receiver on loopback port 14318. Keep the database outside the Git checkout and restrict filesystem access to operators. This lab receiver stores raw batches and does not expire them automatically. Use a short capture window and monitor disk usage.

Use a separately configured authenticated TLS Collector endpoint when testing a real ThousandEyes stream. The provided Collector settings bind to loopback for local test data. The local receiver remains on loopback.

## Check the data

Run this query against the SQLite file using your SQLite client:

    SELECT signal, count(*) AS batches, sum(length(payload)) AS bytes
    FROM otlp_batches GROUP BY signal;

Each signal maps to its OTLP export request type. The current Inspector still reads its normalized fixture.

## Rows for the NOC Room sensors panel

`SensorsFromMetrics` reads `network.latency`, `network.loss`, and `network.jitter` from a metrics export. Latency is converted from seconds to milliseconds. Loss stays a percentage. Jitter stays milliseconds. A missing or explicitly unrecorded value stays null, not zero. Points for the same agent and test keep the newest timestamp.

The venue room comes only from a caller-supplied map of source agent id, then agent name. An unmapped agent has an empty room. The rows are ordered worst first: down, then poor, then fair, then good. Thresholds match the NOC page: loss above 1% and 5%, latency above 150 ms and 300 ms, jitter above 30 ms and 60 ms.

This does not write those rows into the live IAUS API. The panel appears only when that API's `sensors` list is non-empty.
