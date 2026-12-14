package main

import (
	"sort"
	"unicode/utf8"

	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	metrics "go.opentelemetry.io/proto/otlp/metrics/v1"
)

const (
	metricLatency = "network.latency"
	metricLoss    = "network.loss"
	metricJitter  = "network.jitter"

	attrAgentID   = "thousandeyes.source.agent.id"
	attrAgentName = "thousandeyes.source.agent.name"
	attrTestName  = "thousandeyes.test.name"
	attrErrorType = "error.type"

	maxAttrRunes = 256
)

// Sensor is one row of the IAUS NOC "Room sensors" panel.
// Loss is a percentage. Latency and jitter are milliseconds.
// A nil measurement stays nil so the panel can show it as missing.
type Sensor struct {
	Room    string   `json:"room,omitempty"`
	Name    string   `json:"name,omitempty"`
	Grade   string   `json:"grade"`
	Status  string   `json:"status"`
	Seen    bool     `json:"seen"`
	Note    string   `json:"note,omitempty"`
	Loss    *float64 `json:"loss"`
	Latency *float64 `json:"latency"`
	Jitter  *float64 `json:"jitter"`
}

type reading struct {
	when  uint64
	value float64
}

type sample struct {
	name, agentID, agentName, errType string
	when                              uint64
	loss, latency, jitter             *reading
}

// SensorsFromMetrics reads ThousandEyes network.latency, network.loss, and
// network.jitter from an OTLP metrics export. rooms maps a source agent id,
// or failing that an agent name, to a venue room. Unmapped agents keep an
// empty room. The result is ordered worst first, which is the order the NOC
// panel displays.
func SensorsFromMetrics(req *collector.ExportMetricsServiceRequest, rooms map[string]string) []Sensor {
	if req == nil {
		return nil
	}
	grouped := map[string]*sample{}
	for _, rm := range req.GetResourceMetrics() {
		var resource []*common.KeyValue
		if rm.GetResource() != nil {
			resource = rm.GetResource().GetAttributes()
		}
		for _, sm := range rm.GetScopeMetrics() {
			for _, metric := range sm.GetMetrics() {
				kind, ok := metricKind(metric.GetName())
				if !ok {
					continue
				}
				for _, point := range numberPoints(metric) {
					if point.GetFlags()&uint32(metrics.DataPointFlags_DATA_POINT_FLAGS_NO_RECORDED_VALUE_MASK) != 0 {
						continue
					}
					value, ok := pointValue(point)
					if !ok {
						continue
					}
					value = scale(kind, metric.GetUnit(), value)
					attrs := attrMap(resource, point.GetAttributes())
					key := groupKey(attrs)
					row := grouped[key]
					if row == nil {
						row = &sample{}
						grouped[key] = row
					}
					when := point.GetTimeUnixNano()
					if when >= row.when {
						row.when = when
						row.name = attrs[attrTestName]
						row.agentID = attrs[attrAgentID]
						row.agentName = attrs[attrAgentName]
						if errType := attrs[attrErrorType]; errType != "" {
							row.errType = errType
						}
					}
					switch kind {
					case metricLoss:
						row.loss = newer(row.loss, when, value)
					case metricLatency:
						row.latency = newer(row.latency, when, value)
					case metricJitter:
						row.jitter = newer(row.jitter, when, value)
					}
				}
			}
		}
	}
	out := make([]Sensor, 0, len(grouped))
	for _, row := range grouped {
		if row.loss == nil && row.latency == nil && row.jitter == nil {
			continue
		}
		sensor := Sensor{
			Name:    row.name,
			Status:  "up",
			Seen:    row.when > 0,
			Loss:    valueOf(row.loss),
			Latency: valueOf(row.latency),
			Jitter:  valueOf(row.jitter),
		}
		if sensor.Name == "" {
			sensor.Name = row.agentName
		}
		if room := rooms[row.agentID]; room != "" {
			sensor.Room = clip(room)
		} else if room := rooms[row.agentName]; room != "" {
			sensor.Room = clip(room)
		}
		if row.errType != "" {
			sensor.Status = "down"
			sensor.Note = row.errType
		}
		sensor.Grade = grade(sensor)
		out = append(out, sensor)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if rank(out[i]) != rank(out[j]) {
			return rank(out[i]) < rank(out[j])
		}
		if cmp := worse(out[i].Latency, out[j].Latency); cmp != 0 {
			return cmp > 0
		}
		if cmp := worse(out[i].Loss, out[j].Loss); cmp != 0 {
			return cmp > 0
		}
		return worse(out[i].Jitter, out[j].Jitter) > 0
	})
	return out
}

func metricKind(name string) (string, bool) {
	switch name {
	case metricLatency, metricLoss, metricJitter:
		return name, true
	default:
		return "", false
	}
}

func numberPoints(metric *metrics.Metric) []*metrics.NumberDataPoint {
	if gauge := metric.GetGauge(); gauge != nil {
		return gauge.GetDataPoints()
	}
	if sum := metric.GetSum(); sum != nil {
		return sum.GetDataPoints()
	}
	return nil
}

func pointValue(point *metrics.NumberDataPoint) (float64, bool) {
	switch value := point.Value.(type) {
	case *metrics.NumberDataPoint_AsDouble:
		return value.AsDouble, true
	case *metrics.NumberDataPoint_AsInt:
		return float64(value.AsInt), true
	default:
		return 0, false
	}
}

// scale converts a documented ThousandEyes unit into the NOC units:
// latency seconds to milliseconds, loss left as a percentage, jitter left
// as milliseconds. An explicit unit on the metric overrides the default.
func scale(kind, unit string, value float64) float64 {
	switch kind {
	case metricLatency:
		if unit == "ms" {
			return value
		}
		return value * 1000
	case metricJitter:
		if unit == "s" || unit == "sec" || unit == "seconds" {
			return value * 1000
		}
		return value
	case metricLoss:
		if unit == "1" {
			return value * 100
		}
		return value
	default:
		return value
	}
}

func groupKey(attrs map[string]string) string {
	id := attrs[attrAgentID]
	if id == "" {
		id = attrs[attrAgentName]
	}
	return id + "\x00" + attrs[attrTestName]
}

func attrMap(lists ...[]*common.KeyValue) map[string]string {
	out := map[string]string{}
	for _, list := range lists {
		for _, attr := range list {
			if attr == nil || attr.GetValue() == nil {
				continue
			}
			text, ok := attr.GetValue().Value.(*common.AnyValue_StringValue)
			if !ok {
				continue
			}
			out[attr.GetKey()] = clip(text.StringValue)
		}
	}
	return out
}

func grade(sensor Sensor) string {
	if sensor.Status != "up" {
		return "poor"
	}
	level := "good"
	if worseThan(sensor.Loss, 5) || worseThan(sensor.Latency, 300) || worseThan(sensor.Jitter, 60) {
		return "poor"
	}
	if worseThan(sensor.Loss, 1) || worseThan(sensor.Latency, 150) || worseThan(sensor.Jitter, 30) {
		level = "fair"
	}
	return level
}

func worseThan(value *float64, limit float64) bool {
	return value != nil && *value > limit
}

func rank(sensor Sensor) int {
	switch sensor.Grade {
	case "poor":
		return 0
	case "fair":
		return 1
	default:
		return 2
	}
}

// worse reports which measurement should sort first. A missing value is
// less severe than a recorded one.
func worse(a, b *float64) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	case *a > *b:
		return 1
	case *a < *b:
		return -1
	default:
		return 0
	}
}

func newer(current *reading, when uint64, value float64) *reading {
	if current != nil && when < current.when {
		return current
	}
	return &reading{when: when, value: value}
}

func valueOf(reading *reading) *float64 {
	if reading == nil {
		return nil
	}
	value := reading.value
	return &value
}

func clip(value string) string {
	if utf8.RuneCountInString(value) <= maxAttrRunes {
		return value
	}
	runes := []rune(value)
	return string(runes[:maxAttrRunes])
}
