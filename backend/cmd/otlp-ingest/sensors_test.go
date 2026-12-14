package main

import (
	"math"
	"testing"

	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	metrics "go.opentelemetry.io/proto/otlp/metrics/v1"
	resource "go.opentelemetry.io/proto/otlp/resource/v1"
)

func TestSensorsFromMetricsUsesNOCUnitsAndRoomMap(t *testing.T) {
	req := export(
		resourceAttrs(kv(attrAgentID, "agent-east"), kv(attrAgentName, "Venue east"), kv(attrTestName, "Registration portal")),
		gauge(metricLatency, "s", point(10, 0.184)),
		gauge(metricLoss, "%", point(10, 2.5)),
		gauge(metricJitter, "ms", point(10, 12)),
	)
	got := SensorsFromMetrics(req, map[string]string{"agent-east": "Greenwich 1"})
	if len(got) != 1 {
		t.Fatalf("sensors = %d", len(got))
	}
	row := got[0]
	if row.Room != "Greenwich 1" || row.Name != "Registration portal" || row.Status != "up" || row.Grade != "fair" || !row.Seen {
		t.Fatalf("row = %+v", row)
	}
	if !closeTo(row.Latency, 184) || !closeTo(row.Loss, 2.5) || !closeTo(row.Jitter, 12) {
		t.Fatalf("measurements = latency %v loss %v jitter %v", row.Latency, row.Loss, row.Jitter)
	}
}

func TestSensorsFromMetricsLeavesMissingValuesUnset(t *testing.T) {
	req := export(
		resourceAttrs(kv(attrAgentName, "Venue east"), kv(attrTestName, "DNS")),
		gauge(metricLoss, "%", &metrics.NumberDataPoint{
			TimeUnixNano: 10,
			Flags:        uint32(metrics.DataPointFlags_DATA_POINT_FLAGS_NO_RECORDED_VALUE_MASK),
			Value:        &metrics.NumberDataPoint_AsDouble{AsDouble: 0},
		}),
		gauge(metricJitter, "ms", point(10, 4)),
	)
	got := SensorsFromMetrics(req, nil)
	if len(got) != 1 || got[0].Loss != nil || got[0].Latency != nil || !closeTo(got[0].Jitter, 4) || got[0].Room != "" {
		t.Fatalf("row = %+v", got)
	}
	if got[0].Grade != "good" {
		t.Fatalf("grade = %s", got[0].Grade)
	}
}

func TestSensorsFromMetricsKeepsLatestPointAndSortsWorstFirst(t *testing.T) {
	healthy := resourceAttrs(kv(attrAgentID, "a"), kv(attrTestName, "healthy"))
	degraded := resourceAttrs(kv(attrAgentID, "b"), kv(attrTestName, "degraded"))
	down := resourceAttrs(kv(attrAgentID, "c"), kv(attrTestName, "down"), kv(attrErrorType, "timeout"))
	req := &collector.ExportMetricsServiceRequest{ResourceMetrics: []*metrics.ResourceMetrics{
		{Resource: healthy, ScopeMetrics: []*metrics.ScopeMetrics{{Metrics: []*metrics.Metric{
			gauge(metricLatency, "s", point(2, 0.020), point(1, 0.010)),
		}}}},
		{Resource: degraded, ScopeMetrics: []*metrics.ScopeMetrics{{Metrics: []*metrics.Metric{
			gauge(metricLatency, "ms", point(2, 180)),
			gauge(metricLoss, "1", point(2, 0.02)),
		}}}},
		{Resource: down, ScopeMetrics: []*metrics.ScopeMetrics{{Metrics: []*metrics.Metric{
			gauge(metricLatency, "s", point(2, 0.010)),
		}}}},
	}}
	got := SensorsFromMetrics(req, nil)
	if len(got) != 3 {
		t.Fatalf("sensors = %+v", got)
	}
	if got[0].Name != "down" || got[0].Status != "down" || got[0].Note != "timeout" || got[0].Grade != "poor" {
		t.Fatalf("first = %+v", got[0])
	}
	if got[1].Name != "degraded" || got[1].Grade != "fair" || !closeTo(got[1].Latency, 180) || !closeTo(got[1].Loss, 2) {
		t.Fatalf("second = %+v", got[1])
	}
	if got[2].Name != "healthy" || !closeTo(got[2].Latency, 20) || got[2].Grade != "good" {
		t.Fatalf("third = %+v", got[2])
	}
}

func TestSensorsFromMetricsIgnoresOtherMetrics(t *testing.T) {
	req := export(resourceAttrs(kv(attrTestName, "page")), gauge("web.page_load.duration", "s", point(1, 2)))
	if got := SensorsFromMetrics(req, nil); len(got) != 0 {
		t.Fatalf("sensors = %+v", got)
	}
	if got := SensorsFromMetrics(nil, nil); got != nil {
		t.Fatalf("nil request = %+v", got)
	}
}

func export(res *resource.Resource, series ...*metrics.Metric) *collector.ExportMetricsServiceRequest {
	return &collector.ExportMetricsServiceRequest{ResourceMetrics: []*metrics.ResourceMetrics{{
		Resource:     res,
		ScopeMetrics: []*metrics.ScopeMetrics{{Metrics: series}},
	}}}
}

func resourceAttrs(attrs ...*common.KeyValue) *resource.Resource {
	return &resource.Resource{Attributes: attrs}
}

func gauge(name, unit string, points ...*metrics.NumberDataPoint) *metrics.Metric {
	return &metrics.Metric{
		Name: name,
		Unit: unit,
		Data: &metrics.Metric_Gauge{Gauge: &metrics.Gauge{DataPoints: points}},
	}
}

func point(when uint64, value float64, extra ...*common.KeyValue) *metrics.NumberDataPoint {
	return &metrics.NumberDataPoint{
		TimeUnixNano: when,
		Attributes:   extra,
		Value:        &metrics.NumberDataPoint_AsDouble{AsDouble: value},
	}
}

func kv(key, value string) *common.KeyValue {
	return &common.KeyValue{Key: key, Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: value}}}
}

func closeTo(got *float64, want float64) bool {
	return got != nil && math.Abs(*got-want) < 1e-9
}
