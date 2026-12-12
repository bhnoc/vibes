package otelconn

import (
	"context"
	"fmt"
	"testing"

	collogs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	logs "go.opentelemetry.io/proto/otlp/logs/v1"
	metrics "go.opentelemetry.io/proto/otlp/metrics/v1"
	resource "go.opentelemetry.io/proto/otlp/resource/v1"
	traces "go.opentelemetry.io/proto/otlp/trace/v1"
)

func TestUnknownMetricReachesConsumer(t *testing.T) {
	req := &colmetrics.ExportMetricsServiceRequest{
		ResourceMetrics: []*metrics.ResourceMetrics{{
			Resource: &resource.Resource{Attributes: []*common.KeyValue{
				strAttr("tenant", "blackhat"),
			}},
			ScopeMetrics: []*metrics.ScopeMetrics{{
				Scope: &common.InstrumentationScope{Name: "future.scope", Version: "1"},
				Metrics: []*metrics.Metric{{
					Name: "venue.future.score",
					Unit: "1",
					Data: &metrics.Metric_Gauge{Gauge: &metrics.Gauge{DataPoints: []*metrics.NumberDataPoint{{
						TimeUnixNano: 10,
						Value:        &metrics.NumberDataPoint_AsDouble{AsDouble: 0.25},
						Attributes: []*common.KeyValue{
							strAttr("future.zone", "hall-a"),
						},
					}}}},
				}},
			}},
		}},
	}
	conn := New()
	var got Batch
	if _, err := conn.Use("future-score", func(_ context.Context, batch Batch) error {
		got = batch
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	digest := []byte("digest-bytes-32-bytes-pad-here!!")
	if err := conn.Publish(context.Background(), Metrics, digest, req); err != nil {
		t.Fatal(err)
	}
	if len(got.Records) != 1 {
		t.Fatalf("records = %d", len(got.Records))
	}
	rec := got.Records[0]
	if rec.Name != "venue.future.score" || rec.Unit != "1" || !rec.HasNumber || rec.Number != 0.25 {
		t.Fatalf("record = %+v", rec)
	}
	if zone, ok := Lookup(rec, "future.zone"); !ok || zone.Text != "hall-a" {
		t.Fatalf("future.zone = %+v ok=%v", zone, ok)
	}
	if tenant, ok := Lookup(rec, "tenant"); !ok || tenant.Text != "blackhat" {
		t.Fatalf("tenant = %+v", tenant)
	}
	if rec.ScopeName != "future.scope" || rec.ScopeVersion != "1" {
		t.Fatalf("scope = %s %s", rec.ScopeName, rec.ScopeVersion)
	}
	if string(got.Digest) != string(digest) {
		t.Fatal("digest was not copied onto the batch")
	}
}

func TestMissingPointStaysMissing(t *testing.T) {
	req := &colmetrics.ExportMetricsServiceRequest{
		ResourceMetrics: []*metrics.ResourceMetrics{{
			ScopeMetrics: []*metrics.ScopeMetrics{{
				Metrics: []*metrics.Metric{{
					Name: "network.latency",
					Unit: "s",
					Data: &metrics.Metric_Gauge{Gauge: &metrics.Gauge{DataPoints: []*metrics.NumberDataPoint{{
						Flags: uint32(metrics.DataPointFlags_DATA_POINT_FLAGS_NO_RECORDED_VALUE_MASK),
						Value: &metrics.NumberDataPoint_AsDouble{AsDouble: 0},
					}}}},
				}},
			}},
		}},
	}
	records, err := Decode(Metrics, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Recorded || records[0].HasNumber || records[0].Unit != "s" {
		t.Fatalf("record = %+v", records[0])
	}
}

func TestHistogramAndTraceAndLog(t *testing.T) {
	metricsReq := &colmetrics.ExportMetricsServiceRequest{
		ResourceMetrics: []*metrics.ResourceMetrics{{
			ScopeMetrics: []*metrics.ScopeMetrics{{
				Metrics: []*metrics.Metric{{
					Name: "future.histogram",
					Data: &metrics.Metric_Histogram{Histogram: &metrics.Histogram{DataPoints: []*metrics.HistogramDataPoint{{
						Count:          3,
						Sum:            floatPtr(1.5),
						ExplicitBounds: []float64{1},
						BucketCounts:   []uint64{2, 1},
					}}}},
				}},
			}},
		}},
	}
	got, err := Decode(Metrics, metricsReq)
	if err != nil || len(got) != 1 || !got[0].HasCount || got[0].Count != 3 || !got[0].HasSum || got[0].Sum != 1.5 {
		t.Fatalf("histogram = %+v err=%v", got, err)
	}
	if buckets, ok := Lookup(got[0], "histogram.buckets"); !ok || buckets.Text != "1:2,+Inf:1" {
		t.Fatalf("buckets = %+v", buckets)
	}

	traceReq := &coltrace.ExportTraceServiceRequest{
		ResourceSpans: []*traces.ResourceSpans{{
			ScopeSpans: []*traces.ScopeSpans{{
				Scope: &common.InstrumentationScope{Name: "thousandeyes.network.path.model", Version: "1.0"},
				Spans: []*traces.Span{{
					TraceId:           []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
					SpanId:            []byte{1, 2, 3, 4, 5, 6, 7, 8},
					Name:              "hop",
					StartTimeUnixNano: 5,
					EndTimeUnixNano:   9,
					Kind:              traces.Span_SPAN_KIND_CLIENT,
					Status:            &traces.Status{Code: traces.Status_STATUS_CODE_ERROR},
					Attributes:        []*common.KeyValue{intAttr("network.peer.as.number", 16509)},
					Events: []*traces.Span_Event{{
						Name: "observed",
						Attributes: []*common.KeyValue{
							strAttr("future.note", "keep-me"),
						},
					}},
				}},
			}},
		}},
	}
	spans, err := Decode(Traces, traceReq)
	if err != nil || len(spans) != 2 {
		t.Fatalf("spans = %+v err=%v", spans, err)
	}
	if spans[0].Name != "hop" || spans[0].StatusCode != "error" || spans[0].SpanKind != "SPAN_KIND_CLIENT" {
		t.Fatalf("span = %+v", spans[0])
	}
	if asn, ok := Lookup(spans[0], "network.peer.as.number"); !ok || asn.Int != 16509 {
		t.Fatalf("asn = %+v", asn)
	}
	if spans[1].Name != "hop/observed" {
		t.Fatalf("event name = %s", spans[1].Name)
	}
	if note, ok := Lookup(spans[1], "future.note"); !ok || note.Text != "keep-me" {
		t.Fatalf("note = %+v", note)
	}

	logReq := &collogs.ExportLogsServiceRequest{
		ResourceLogs: []*logs.ResourceLogs{{
			ScopeLogs: []*logs.ScopeLogs{{
				LogRecords: []*logs.LogRecord{{
					EventName:    "account.activity",
					SeverityText: "INFO",
					Body:         &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: "signed in"}},
					Attributes:   []*common.KeyValue{strAttr("future.action", "login")},
				}},
			}},
		}},
	}
	entries, err := Decode(Logs, logReq)
	if err != nil || len(entries) != 1 {
		t.Fatalf("logs = %+v err=%v", entries, err)
	}
	if entries[0].Name != "account.activity" || entries[0].Body.Text != "signed in" {
		t.Fatalf("log = %+v", entries[0])
	}
	if action, ok := Lookup(entries[0], "future.action"); !ok || action.Text != "login" {
		t.Fatalf("action = %+v", action)
	}
}

func TestPointAttributeOverridesResource(t *testing.T) {
	req := &colmetrics.ExportMetricsServiceRequest{
		ResourceMetrics: []*metrics.ResourceMetrics{{
			Resource: &resource.Resource{Attributes: []*common.KeyValue{strAttr("zone", "resource")}},
			ScopeMetrics: []*metrics.ScopeMetrics{{
				Metrics: []*metrics.Metric{{
					Name: "custom",
					Data: &metrics.Metric_Gauge{Gauge: &metrics.Gauge{DataPoints: []*metrics.NumberDataPoint{{
						Value:      &metrics.NumberDataPoint_AsInt{AsInt: 2},
						Attributes: []*common.KeyValue{strAttr("zone", "point")},
					}}}},
				}},
			}},
		}},
	}
	records, err := Decode(Metrics, req)
	if err != nil {
		t.Fatal(err)
	}
	zone, ok := Lookup(records[0], "zone")
	if !ok || zone.Text != "point" || !records[0].HasNumber || records[0].Number != 2 {
		t.Fatalf("record = %+v", records[0])
	}
}

func TestUnsubscribeAndIsolation(t *testing.T) {
	conn := New()
	stop, err := conn.Use("first", func(context.Context, Batch) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	var second int
	if _, err := conn.Use("second", func(context.Context, Batch) error {
		second++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Use("Bad_Name", func(context.Context, Batch) error { return nil }); err == nil {
		t.Fatal("expected the name to be rejected")
	}
	stop()
	stop()
	req := &colmetrics.ExportMetricsServiceRequest{}
	if err := conn.Publish(context.Background(), Metrics, nil, req); err != nil {
		t.Fatal(err)
	}
	if second != 1 {
		t.Fatalf("second = %d", second)
	}
	conn2 := New()
	var registered int
	if err := Register("registered-future", func(_ context.Context, batch Batch) error {
		if batch.Signal != Metrics {
			t.Errorf("signal = %s", batch.Signal)
		}
		registered++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := Attach(conn2); err != nil {
		t.Fatal(err)
	}
	if err := conn2.Publish(context.Background(), Metrics, nil, req); err != nil {
		t.Fatal(err)
	}
	if registered != 1 {
		t.Fatalf("registered calls = %d", registered)
	}
	if err := Register("registered-future", func(context.Context, Batch) error { return nil }); err == nil {
		t.Fatal("expected a duplicate name to fail")
	}
	if _, err := conn.Use("boom", func(context.Context, Batch) error {
		panic("consumer bug")
	}); err != nil {
		t.Fatal(err)
	}
	var after int
	if _, err := conn.Use("after", func(context.Context, Batch) error {
		after++
		return fmt.Errorf("keep the telemetry out of this error")
	}); err != nil {
		t.Fatal(err)
	}
	err = conn.Publish(context.Background(), Metrics, nil, req)
	if err == nil || err.Error() != "consumers failed: boom, after" {
		t.Fatalf("err = %v", err)
	}
	if second != 2 || after != 1 {
		t.Fatalf("second = %d after = %d", second, after)
	}
}

func strAttr(key, value string) *common.KeyValue {
	return &common.KeyValue{Key: key, Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: value}}}
}

func intAttr(key string, value int64) *common.KeyValue {
	return &common.KeyValue{Key: key, Value: &common.AnyValue{Value: &common.AnyValue_IntValue{IntValue: value}}}
}

func floatPtr(v float64) *float64 { return &v }
