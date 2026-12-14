# OpenTelemetry connector

## Goal

Any part of VIBES can subscribe to an OpenTelemetry export without a receiver of its own.

## Objective

Decode metrics, traces, and logs, keep names and attributes the connector has never seen, and hand each batch to the subscribers. The connector does not know about galaxies, room sensors, the inspector, or a feature that has not been written yet. The feature that wants the data decides what to read.

Package: `vibes-network-visualizer/internal/otelconn`.

There are four ways in. Pick from the table, then read that section. The later sections (the record, delivery, limits) apply to all four.

| You are | Way |
| --- | --- |
| Go code in the same process as the receiver, and you do not own `main` | [1. Register from your package](#1-register-from-your-package) |
| Go code that creates the `Connector` itself (a test, or a server you are writing) | [2. Use on a connector you own](#2-use-on-a-connector-you-own) |
| Another process, or an OpenTelemetry Collector on this machine | [3. Push OTLP/HTTP](#3-push-otlphttp) |
| ThousandEyes, or any sender that speaks OTLP/gRPC | [4. Collector in front](#4-collector-in-front) |
| A feature that starts after batches are already stored | [5. Replay a stored batch](#5-replay-a-stored-batch) |

The process that ships today listens on loopback and speaks OTLP/HTTP only. It does not open a gRPC port. gRPC senders stop at the Collector in way 4.

## 1. Register from your package

Use this when the feature lives in its own package and the `otlp-ingest` process should call it.

`Register` stores the callback. `main` binds every registered callback with `Attach` before it listens. `init` runs before `main`, so a registration made in `init` is in time. A registration made after `Attach` is not called until some future `Attach`, and the current `main` calls `Attach` once.

The name matches `^[a-z0-9][a-z0-9-]{0,62}$`. The same name cannot be registered twice. The name is the only text that shows up when your callback fails.

```go
package venue

import (
    "context"

    "vibes-network-visualizer/internal/otelconn"
)

func init() {
    if err := otelconn.Register("venue", consume); err != nil {
        panic(err)
    }
}

func consume(ctx context.Context, batch otelconn.Batch) error {
    if batch.Signal != otelconn.Metrics {
        return nil
    }
    for _, rec := range batch.Records {
        if rec.Name != "venue.future.score" || !rec.HasNumber {
            continue
        }
        zone, ok := otelconn.Lookup(rec, "future.zone")
        if !ok {
            continue
        }
        _ = zone.Text
        _ = rec.Number
        _ = rec.Unit
    }
    return nil
}
```

The receiver binary must import the package, or `init` never runs. Add a blank import next to the other imports in `backend/cmd/otlp-ingest/main.go`:

```go
import _ "vibes-network-visualizer/internal/venue"
```

Return `nil` when the batch is not yours. Return an error when you could not apply a batch you do own. The error text is thrown away. The log line is `otel connector metrics: consumers failed: venue`. Put the detail in your own log if you need it, and do not write attribute values, log bodies, or the bearer token into that log.

A panic in the callback is contained. The other callbacks still run. The export is still acknowledged, because the batch is already in SQLite. Catch up with [way 5](#5-replay-a-stored-batch).

## 2. Use on a connector you own

Use this when you construct the `Connector` and you decide when `Publish` runs. Tests do this. A future server that embeds the connector does this too.

```go
conn := otelconn.New()
stop, err := conn.Use("venue", consume)
if err != nil {
    return err
}
defer stop()

err = conn.Publish(ctx, otelconn.Metrics, digest, exportRequest)
```

`consume` has the same signature as in way 1. `stop` removes this callback. A second call of `stop` does nothing. `Publish` calls the callbacks that are registered at that moment, in the order of `Use`.

`digest` is optional here. Pass the SHA-256 of the protobuf bytes when you have it. Consumers use it as the idempotency key. Pass `nil` from a test that does not retry.

`exportRequest` must be one of:

| `signal` | Go type |
| --- | --- |
| `otelconn.Metrics` | `*collector/metrics/v1.ExportMetricsServiceRequest` |
| `otelconn.Traces` | `*collector/trace/v1.ExportTraceServiceRequest` |
| `otelconn.Logs` | `*collector/logs/v1.ExportLogsServiceRequest` |

A mismatched pair returns an error and does not call callbacks. `Decode` is the same walk without fan-out:

```go
records, err := otelconn.Decode(otelconn.Metrics, exportRequest)
```

## 3. Push OTLP/HTTP

Use this from another process or from a Collector exporter. The handler is `receiver` in `backend/cmd/otlp-ingest`. It stores the batch, then `Publish`es it to the connector from way 1.

Start it from `backend/`:

```
VIBES_OTLP_TOKEN='replace-with-a-long-random-secret' go run ./cmd/otlp-ingest -addr 127.0.0.1:14318 -db /absolute/path/to/vibes-telemetry.db
```

`-addr` must be a loopback IP and a port. The token is the environment variable, not a flag and not a file in the repo.

### Request

`POST` one of:

- `http://127.0.0.1:14318/v1/metrics`
- `http://127.0.0.1:14318/v1/traces`
- `http://127.0.0.1:14318/v1/logs`

Headers:

| Header | Value |
| --- | --- |
| `Authorization` | `Bearer` followed by a space and the same secret as `VIBES_OTLP_TOKEN` |
| `Content-Type` | `application/x-protobuf`. A charset parameter is accepted. JSON OTLP is rejected. |
| `Content-Encoding` | omit it, `identity`, or `gzip` |

The body is the protobuf `ExportMetricsServiceRequest`, `ExportTraceServiceRequest`, or `ExportLogsServiceRequest` for that path. A gzip body is decompressed before it is hashed, stored, and decoded. The compressed and decompressed bodies must each be at most 8 MiB.

The check on `Authorization` hashes the header and compares the digests in constant time. A missing header, a wrong scheme, and a wrong secret all get the same rejection.

### Responses

Success is HTTP 200, `Content-Type: application/x-protobuf`, and an empty body. An empty body is the empty OTLP export response.

Failure is HTTP 4xx or 503 with a protobuf `google.rpc.Status` body. The message is fixed. It does not echo the payload.

| HTTP | Status code | When |
| --- | --- | --- |
| 401 | 16 Unauthenticated | The bearer token does not match |
| 415 | 3 InvalidArgument | The content type or content encoding is not one of the values above |
| 400 | 3 InvalidArgument | The body cannot be read, gzip is invalid, or the protobuf is not the export type for that path |
| 413 | 8 ResourceExhausted | The body, or the gzip result, is larger than 8 MiB |
| 503 | 14 Unavailable | SQLite did not accept the batch |

A callback error does not change this response. The batch is already stored. The process log names the callback. It does not include the payload.

Sending the same decompressed bytes again stores one row (`signal`, SHA-256 digest) and still calls the callbacks again. See [Delivery](#delivery).

### Collector exporter fragment

This is the local forwarder. It is not a ThousandEyes endpoint. The full file is `docs/examples/otel-collector-local.yaml`.

```yaml
exporters:
  otlphttp/vibes:
    endpoint: http://127.0.0.1:14318
    headers:
      Authorization: "Bearer ${env:VIBES_OTLP_TOKEN}"
    compression: gzip

service:
  pipelines:
    metrics:
      receivers: [otlp]
      exporters: [otlphttp/vibes]
    traces:
      receivers: [otlp]
      exporters: [otlphttp/vibes]
    logs:
      receivers: [otlp]
      exporters: [otlphttp/vibes]
```

`endpoint` is the origin only. The Collector appends `/v1/metrics`, `/v1/traces`, and `/v1/logs`. One exporter serves all three pipelines. Set `VIBES_OTLP_TOKEN` in the Collector process to the same value as the receiver.

## 4. Collector in front

Use this for ThousandEyes, and for any sender that speaks OTLP/gRPC.

ThousandEyes sends one signal per stream. A cloud test that needs metrics and a network-path trace is two streams. A gRPC URL has no path (`https://collector.example.com`). An HTTP URL is the full path. gRPC lets both streams share one host. The Collector listens on both.

```yaml
receivers:
  otlp:
    protocols:
      grpc:
        endpoint: 127.0.0.1:4317
      http:
        endpoint: 127.0.0.1:4318
```

That bind is for a local test. A ThousandEyes stream needs a different edge:

- HTTPS on TCP port 443
- A certificate from a public CA (`insecure: false`)
- Reachable from the ThousandEyes streaming addresses for the account region (US1, US2, or EU1)
- The Collector credential in the stream's custom headers, which is the secret the Collector checks. That secret is not the ThousandEyes API token. The API token creates the stream. The header secret is what ThousandEyes sends on the export.

The Collector then exports to the loopback receiver with way 3. Do not put the loopback receiver on a public address, and do not point a ThousandEyes stream at `127.0.0.1`.

Creating the stream is `POST https://api.thousandeyes.com/v7/streams` with `type` `opentelemetry`. The caller sends `Authorization: Bearer` with an API key, and `aid` when the key belongs to more than one account group. The caller needs permission to edit streaming integrations, view tests, and view tags. `signal` is `metric`, `trace`, or `log`. `trace` and `log` require `dataModelVersion` `v2`. A trace stream that should carry the network path sets `inputConfig.trace.netpath.enabled` to true. Leaving `inputConfig` off enables HAR traces and leaves the network path off.

`endpointType` is `grpc` or `http`. After save, `GET /v7/streams/{id}` returns `streamStatus`: `pending`, then `connected`, or `failing`.

Delivery from ThousandEyes is best effort. Retries last at most 30 seconds, then the measurement is dropped. A full Collector queue also drops data. At most 30 streams are allowed per account group and data model version. Shared tests are not streamed.

## 5. Replay a stored batch

Use this when the feature was not registered at the time the export arrived. The row is the original protobuf. Decode it with the same function the live path uses.

```sql
SELECT signal, digest, received_at, payload
FROM otlp_batches
WHERE signal = ?;
```

`signal` is `metrics`, `traces`, or `logs`. `payload` is the decompressed protobuf. `digest` is the SHA-256 of that payload. Pass both into `Publish`, or call `Decode` if you only need the records:

```go
req := &colmetrics.ExportMetricsServiceRequest{}
if err := proto.Unmarshal(payload, req); err != nil {
    return err
}
records, err := otelconn.Decode(otelconn.Metrics, req)
```

Use a placeholder for `signal` in the query. Do not paste the column into the SQL string.

The table has no retention. A long run fills the disk. Keep the file outside the git checkout and restrict it to the operators who run the receiver.

## The record

`otelconn.Record` is one metric point, one span, one span event, or one log record.

| Field | Meaning |
| --- | --- |
| `Signal` | `metrics`, `traces`, or `logs` |
| `Name` | Metric name, span name, `span-name/event-name`, or the log event name. A log with no event name uses the instrumentation scope name. |
| `Description`, `Unit` | Copied from the metric. Empty on spans and logs. The unit is not converted. `s` stays seconds. `1` stays a ratio. `ms` stays milliseconds. |
| `ScopeName`, `ScopeVersion`, `SchemaURL` | Instrumentation scope, then the schema URL. A scope schema URL replaces the resource schema URL. |
| `TimeUnixNano` | Point time, span end, span-event time, or log event time. |
| `StartTimeUnixNano` | Point start, or span start. |
| `ObservedTimeUnixNano` | Log observed time. |
| `Recorded` | False when the point has the OpenTelemetry no-recorded-value flag. The record is still delivered. |
| `HasNumber`, `Number` | Set for a recorded gauge or sum point. False on a missing point, so a missing latency is not zero. |
| `HasCount`, `Count`, `HasSum`, `Sum` | Set for a recorded histogram, exponential histogram, or summary. `HasSum` is false when the protobuf left the sum unset. |
| `TraceID`, `SpanID`, `ParentSpanID` | Lowercase hex. Empty when the id was empty. |
| `SpanKind` | Protobuf enum name, such as `SPAN_KIND_CLIENT`. Empty on metric and log records. |
| `StatusCode` | `ok`, `error`, or empty. |
| `SeverityText`, `SeverityNumber` | Log severity. The number is the OTLP severity enum. |
| `Body` | Log body. See attributes below for how non-strings are reduced. |
| `Attributes` | Resource attributes, then scope attributes, then the point, span, or log attributes. A later key replaces an earlier one. |
| `DroppedAttributes` | How many attributes did not fit, plus the count OpenTelemetry already marked dropped on a log. |

`otelconn.Lookup(rec, key)` reads one attribute. The key is the OpenTelemetry key, unchanged.

Histogram points also set `histogram.buckets` to `bound:count` pairs separated by commas, at most 32 buckets. The last open bucket uses `+Inf`. Extra buckets set `histogram.buckets.dropped`. An exponential histogram sets `histogram.scale`. A summary sets `summary.quantile.<q>` for up to eight quantiles.

A span event is a second record. Its name is the span name, a slash, and the event name. It keeps the span's trace and span ids. Its attributes start from the span attributes, then the event attributes replace on the same key. At most 32 events per span are emitted.

### Attribute values

| Protobuf value | What you get |
| --- | --- |
| string, bool, int, double | `Kind` `string`, `bool`, `int`, or `double`. `Text` is always set. `Int`, `Float`, or `Bool` is set for that kind. |
| array of scalars | One string, scalars joined with `, `. |
| array of nested values | The string `array:<count>`. |
| map of scalars | The string `map:<count>`, and each child under `parent.child`. |
| bytes | The string `bytes:<length>`. The bytes themselves are not copied. |

Strings are cut at 256 Unicode code points. A key longer than that is dropped. A record keeps at most 128 attributes. Further keys increment `DroppedAttributes`.

## Delivery

1. The HTTP handler checks the token, the content type, and the size.
2. It unmarshals the protobuf for that path.
3. It inserts the decompressed payload into `otlp_batches`. The primary key is `(signal, digest)`.
4. It calls every callback currently on the connector.
5. It returns HTTP 200.

A callback that returns an error or panics does not stop the others, and it does not change step 5. The batch is already stored. Replay it with way 5 if the callback needs another chance.

A retry of the same bytes inserts nothing new and still runs step 4. If the callback writes somewhere, skip a digest it has already applied. The key is `batch.Signal` plus `batch.Digest` (32 raw bytes, the SHA-256 of the decompressed protobuf).

Callbacks registered after a batch was published do not see it. Register in `init`, import the package from `main`, and replay the table for anything that arrived earlier.

`Publish` stops calling further callbacks when the context is cancelled. The HTTP handler uses the request context.

A batch with more than 8192 records delivers the first 8192 and `Publish` returns an error. The HTTP handler logs that error and still returns 200 after the full payload is stored. Replay if you need the tail.

## What a callback should leave alone

- Do not convert a missing point into zero. `Recorded == false` or `HasNumber == false` means the value was not recorded.
- Do not assume a unit. Read `Unit` and convert in the feature that displays the number.
- Do not put log bodies, account attributes, or the bearer token into a public page or into a log line.
- Do not treat the callback error string as a channel back to ThousandEyes. The exporter has already been acknowledged.

## References

- [OTLP specification](https://opentelemetry.io/docs/specs/otlp/)
- [OTLP/HTTP](https://opentelemetry.io/docs/specs/otlp/#otlphttp)
- [OTLP/gRPC](https://opentelemetry.io/docs/specs/otlp/#otlpgrpc)
- [ThousandEyes getting started](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/getting-started)
- [URL target requirements](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/url-target-requirements)
- [Collector configuration](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/otel-collector-config)
- [Support and limitations](https://docs.thousandeyes.com/product-documentation/integration-guides/opentelemetry/support-and-limitations)
- [Create a stream](https://developer.cisco.com/docs/thousandeyes/create-data-stream/)
