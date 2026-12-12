package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	logs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	traces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	logData "go.opentelemetry.io/proto/otlp/logs/v1"
	metricData "go.opentelemetry.io/proto/otlp/metrics/v1"
	traceData "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
	"vibes-network-visualizer/internal/otelconn"
)

func TestReceiverPersistsAllSignals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "telemetry.db")
	db, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := receiver(db, "test-token", nil)
	cases := map[string]proto.Message{
		"metrics": &metrics.ExportMetricsServiceRequest{ResourceMetrics: []*metricData.ResourceMetrics{{}}},
		"traces":  &traces.ExportTraceServiceRequest{ResourceSpans: []*traceData.ResourceSpans{{}}},
		"logs":    &logs.ExportLogsServiceRequest{ResourceLogs: []*logData.ResourceLogs{{}}},
	}
	send := func(signal, token, encoding string, body []byte, want int) {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/v1/"+signal, bytes.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/x-protobuf")
		request.Header.Set("Content-Encoding", encoding)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != want {
			t.Fatalf("%s status = %d, want %d", signal, response.Code, want)
		}
	}
	for signal, message := range cases {
		payload, err := proto.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
		send(signal, "wrong-token", "", payload, http.StatusUnauthorized)
		send(signal, "test-token", "", []byte{0xff}, http.StatusBadRequest)
		send(signal, "test-token", "", payload, http.StatusOK)
		var compressed bytes.Buffer
		writer := gzip.NewWriter(&compressed)
		if _, err := writer.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		send(signal, "test-token", "gzip", compressed.Bytes(), http.StatusOK)
		var count int
		var stored []byte
		if err := db.QueryRow("SELECT COUNT(*), payload FROM otlp_batches WHERE signal = ?", signal).Scan(&count, &stored); err != nil {
			t.Fatal(err)
		}
		if count != 1 || !bytes.Equal(stored, payload) {
			t.Fatalf("%s: count = %d, stored payload = %x", signal, count, stored)
		}
	}
}

func TestReceiverPublishesToConnector(t *testing.T) {
	path := filepath.Join(t.TempDir(), "telemetry.db")
	db, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn := otelconn.New()
	var got otelconn.Batch
	if _, err := conn.Use("future-zone", func(_ context.Context, batch otelconn.Batch) error {
		got = batch
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	handler := receiver(db, "test-token", conn)
	message := &metrics.ExportMetricsServiceRequest{ResourceMetrics: []*metricData.ResourceMetrics{{
		ScopeMetrics: []*metricData.ScopeMetrics{{
			Metrics: []*metricData.Metric{{
				Name: "venue.future.score",
				Unit: "1",
				Data: &metricData.Metric_Gauge{Gauge: &metricData.Gauge{DataPoints: []*metricData.NumberDataPoint{{
					Value: &metricData.NumberDataPoint_AsDouble{AsDouble: 1},
					Attributes: []*common.KeyValue{
						{Key: "future.zone", Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: "hall-a"}}},
					},
				}}}},
			}},
		}},
	}}}
	payload, err := proto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/metrics", bytes.NewReader(payload))
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Content-Type", "application/x-protobuf")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	if len(got.Records) != 1 || got.Records[0].Name != "venue.future.score" || !got.Records[0].HasNumber {
		t.Fatalf("batch = %+v", got)
	}
	zone, ok := otelconn.Lookup(got.Records[0], "future.zone")
	if !ok || zone.Text != "hall-a" {
		t.Fatalf("zone = %+v", zone)
	}
	if len(got.Digest) != 32 {
		t.Fatalf("digest length = %d", len(got.Digest))
	}
}
