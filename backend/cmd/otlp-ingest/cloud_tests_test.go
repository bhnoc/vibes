package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	metrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	metricData "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"

	"vibes-network-visualizer/internal/cloudtests"
	"vibes-network-visualizer/internal/otelconn"
)

func TestCloudSnapshotFromAcceptedOTLP(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cloud-tests.json")
	db, err := openStore(filepath.Join(dir, "otlp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn := otelconn.New()
	snapshot := &cloudSnapshot{path: path}
	if _, err := conn.Use("cloud-tests", snapshot.consume); err != nil {
		t.Fatal(err)
	}
	attr := func(key, value string) *common.KeyValue {
		return &common.KeyValue{Key: key, Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: value}}}
	}
	msg := &metrics.ExportMetricsServiceRequest{ResourceMetrics: []*metricData.ResourceMetrics{{
		ScopeMetrics: []*metricData.ScopeMetrics{{Metrics: []*metricData.Metric{{
			Name: "network.latency", Unit: "s",
			Data: &metricData.Metric_Gauge{Gauge: &metricData.Gauge{DataPoints: []*metricData.NumberDataPoint{{
				Attributes: []*common.KeyValue{
					attr("thousandeyes.test.id", "8089164"),
					attr("thousandeyes.source.agent.id", "home"),
					attr("server.address", "142.250.117.138"),
				},
				TimeUnixNano: 100,
				Value:        &metricData.NumberDataPoint_AsDouble{AsDouble: 0.012},
			}}}},
		}}}},
	}}}
	body, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	handler := receiver(db, "test-token", conn)
	for range 2 {
		req := httptest.NewRequest(http.MethodPost, "/v1/metrics", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-token")
		req.Header.Set("Content-Type", "application/x-protobuf")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusOK {
			t.Fatalf("ingest status %d", response.Code)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var records []cloudtests.CloudTestRecord
	if err := json.Unmarshal(raw, &records); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.batches) != 1 || len(records) != 1 || records[0].DelayMS == nil || *records[0].DelayMS != 12 {
		t.Fatalf("unexpected normalized snapshot: %s", raw)
	}
}
