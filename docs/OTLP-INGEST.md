# Local OTLP ingestion

The VIBES OTLP receiver stores metrics, traces, and logs in SQLite. The OpenTelemetry Collector receives traffic on OTLP/gRPC or OTLP/HTTP and forwards binary OTLP over HTTP to the receiver. VIBES acknowledges batches after SQLite commits them. The database preserves the decoded protobuf bytes, including resource attributes, units, and original event timestamps. Exact retries are deduplicated by signal and content digest.

## Run locally

Set the same private VIBES_OTLP_TOKEN environment variable in the receiver and Collector processes. Start the receiver from backend with Go and a C compiler:

    go run ./cmd/otlp-ingest -db /absolute/path/to/local/vibes-telemetry.db

Start an OpenTelemetry Collector with docs/examples/otel-collector-local.yaml. It accepts local traffic on ports 4317 and 4318 and forwards it to the receiver on loopback port 14318. Keep the database outside the Git checkout and restrict filesystem access to operators. This lab receiver stores raw batches and does not expire them automatically. Use a short capture window and monitor disk usage.

Use a separately configured authenticated TLS Collector endpoint when testing a real ThousandEyes stream. The provided Collector settings bind to loopback for local test data. The local receiver remains on loopback.

## Check the data

Run this query against the SQLite file using your SQLite client:

    SELECT signal, count(*) AS batches, sum(length(payload)) AS bytes
    FROM otlp_batches GROUP BY signal;

Each signal maps to its OTLP export request type. The current Inspector still reads its normalized fixture. The remaining UI step is to decode stored metric batches, map the ThousandEyes test and source agent to a zone, and return measurements to Inspector through the service-health API.
