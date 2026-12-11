package main

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	logs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	traces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	logData "go.opentelemetry.io/proto/otlp/logs/v1"
	metricData "go.opentelemetry.io/proto/otlp/metrics/v1"
	traceData "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestReceiverPersistsAllSignals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "telemetry.db")
	db, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := receiver(db, "test-token")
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
