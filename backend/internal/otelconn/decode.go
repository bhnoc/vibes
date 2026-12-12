package otelconn

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	collogs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	metrics "go.opentelemetry.io/proto/otlp/metrics/v1"
	traces "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

const (
	maxAttrs         = 128
	maxRunes         = 256
	maxRecords       = 8192
	maxEventsPerSpan = 32
	maxBuckets       = 32
	maxQuantiles     = 8

	noRecorded = uint32(metrics.DataPointFlags_DATA_POINT_FLAGS_NO_RECORDED_VALUE_MASK)
)

// Decode walks an OTLP export request into records.
// Accepted messages are ExportMetricsServiceRequest, ExportTraceServiceRequest,
// and ExportLogsServiceRequest. The signal argument must match the message.
// Units are copied as sent. A metric name the connector does not know is kept.
func Decode(signal Signal, msg proto.Message) ([]Record, error) {
	if msg == nil {
		return nil, nil
	}
	switch signal {
	case Metrics:
		req, ok := msg.(*colmetrics.ExportMetricsServiceRequest)
		if !ok {
			return nil, fmt.Errorf("metrics export required")
		}
		return decodeMetrics(req)
	case Traces:
		req, ok := msg.(*coltrace.ExportTraceServiceRequest)
		if !ok {
			return nil, fmt.Errorf("trace export required")
		}
		return decodeTraces(req)
	case Logs:
		req, ok := msg.(*collogs.ExportLogsServiceRequest)
		if !ok {
			return nil, fmt.Errorf("logs export required")
		}
		return decodeLogs(req)
	default:
		return nil, fmt.Errorf("unknown signal")
	}
}

func decodeMetrics(req *colmetrics.ExportMetricsServiceRequest) ([]Record, error) {
	var out []Record
	for _, rm := range req.GetResourceMetrics() {
		if len(out) >= maxRecords {
			return out, fmt.Errorf("batch exceeds %d records", maxRecords)
		}
		resourceAttrs := resourceAttributes(rm.GetResource().GetAttributes())
		schema := rm.GetSchemaUrl()
		for _, sm := range rm.GetScopeMetrics() {
			scopeSchema := schema
			if sm.GetSchemaUrl() != "" {
				scopeSchema = sm.GetSchemaUrl()
			}
			scopeAttrs := mergeAttrs(resourceAttrs, sm.GetScope().GetAttributes())
			scopeName, scopeVersion := scopeIdentity(sm.GetScope())
			for _, metric := range sm.GetMetrics() {
				points := metricRecords(metric, scopeAttrs, scopeName, scopeVersion, scopeSchema)
				out = append(out, points...)
				if len(out) >= maxRecords {
					return out[:maxRecords], fmt.Errorf("batch exceeds %d records", maxRecords)
				}
			}
		}
	}
	return out, nil
}

func metricRecords(metric *metrics.Metric, scope *attrSet, scopeName, scopeVersion, schema string) []Record {
	if metric == nil {
		return nil
	}
	name := clip(metric.GetName())
	desc := clip(metric.GetDescription())
	unit := clip(metric.GetUnit())
	var out []Record
	add := func(rec Record) {
		rec.Signal = Metrics
		rec.Name = name
		rec.Description = desc
		rec.Unit = unit
		rec.ScopeName = scopeName
		rec.ScopeVersion = scopeVersion
		rec.SchemaURL = clip(schema)
		out = append(out, rec)
	}
	if gauge := metric.GetGauge(); gauge != nil {
		for _, point := range gauge.GetDataPoints() {
			add(numberRecord(scope, point.GetAttributes(), point.GetTimeUnixNano(), point.GetStartTimeUnixNano(), point.GetFlags(), point.Value))
		}
	}
	if sum := metric.GetSum(); sum != nil {
		for _, point := range sum.GetDataPoints() {
			add(numberRecord(scope, point.GetAttributes(), point.GetTimeUnixNano(), point.GetStartTimeUnixNano(), point.GetFlags(), point.Value))
		}
	}
	if hist := metric.GetHistogram(); hist != nil {
		for _, point := range hist.GetDataPoints() {
			add(histogramRecord(scope, point))
		}
	}
	if exp := metric.GetExponentialHistogram(); exp != nil {
		for _, point := range exp.GetDataPoints() {
			add(expHistogramRecord(scope, point))
		}
	}
	if summary := metric.GetSummary(); summary != nil {
		for _, point := range summary.GetDataPoints() {
			add(summaryRecord(scope, point))
		}
	}
	return out
}

func numberRecord(scope *attrSet, attrs []*common.KeyValue, when, start uint64, flags uint32, value any) Record {
	set := mergeAttrs(scope, attrs)
	rec := Record{
		TimeUnixNano:      when,
		StartTimeUnixNano: start,
		Recorded:          flags&noRecorded == 0,
		Attributes:        set.values,
		DroppedAttributes: set.dropped,
	}
	if !rec.Recorded {
		return rec
	}
	switch v := value.(type) {
	case *metrics.NumberDataPoint_AsDouble:
		rec.HasNumber = true
		rec.Number = v.AsDouble
	case *metrics.NumberDataPoint_AsInt:
		rec.HasNumber = true
		rec.Number = float64(v.AsInt)
	}
	return rec
}

func histogramRecord(scope *attrSet, point *metrics.HistogramDataPoint) Record {
	set := mergeAttrs(scope, point.GetAttributes())
	rec := distributionRecord(set, point.GetTimeUnixNano(), point.GetStartTimeUnixNano(), point.GetFlags(), point.GetCount(), point.Sum)
	bounds := point.GetExplicitBounds()
	counts := point.GetBucketCounts()
	n := len(counts)
	if len(bounds)+1 < n {
		n = len(bounds) + 1
	}
	if n > maxBuckets {
		set.add("histogram.buckets.dropped", intValue(int64(n-maxBuckets)))
		n = maxBuckets
	}
	var b strings.Builder
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		bound := "+Inf"
		if i < len(bounds) {
			bound = strconv.FormatFloat(bounds[i], 'g', -1, 64)
		}
		fmt.Fprintf(&b, "%s:%d", bound, counts[i])
	}
	if b.Len() > 0 {
		set.add("histogram.buckets", Value{Kind: KindString, Text: clip(b.String())})
	}
	rec.Attributes = set.values
	rec.DroppedAttributes = set.dropped
	return rec
}

func expHistogramRecord(scope *attrSet, point *metrics.ExponentialHistogramDataPoint) Record {
	set := mergeAttrs(scope, point.GetAttributes())
	rec := distributionRecord(set, point.GetTimeUnixNano(), point.GetStartTimeUnixNano(), point.GetFlags(), point.GetCount(), point.Sum)
	set.add("histogram.scale", intValue(int64(point.GetScale())))
	rec.Attributes = set.values
	rec.DroppedAttributes = set.dropped
	return rec
}

func summaryRecord(scope *attrSet, point *metrics.SummaryDataPoint) Record {
	set := mergeAttrs(scope, point.GetAttributes())
	sum := point.GetSum()
	rec := distributionRecord(set, point.GetTimeUnixNano(), point.GetStartTimeUnixNano(), point.GetFlags(), point.GetCount(), &sum)
	for i, q := range point.GetQuantileValues() {
		if i >= maxQuantiles || q == nil {
			break
		}
		key := "summary.quantile." + strconv.FormatFloat(q.GetQuantile(), 'g', -1, 64)
		set.add(key, doubleValue(q.GetValue()))
	}
	rec.Attributes = set.values
	rec.DroppedAttributes = set.dropped
	return rec
}

func distributionRecord(set *attrSet, when, start uint64, flags uint32, count uint64, sum *float64) Record {
	rec := Record{
		TimeUnixNano:      when,
		StartTimeUnixNano: start,
		Recorded:          flags&noRecorded == 0,
		Attributes:        set.values,
		DroppedAttributes: set.dropped,
	}
	if !rec.Recorded {
		return rec
	}
	rec.HasCount = true
	rec.Count = count
	if sum != nil {
		rec.HasSum = true
		rec.Sum = *sum
	}
	return rec
}

func decodeTraces(req *coltrace.ExportTraceServiceRequest) ([]Record, error) {
	var out []Record
	for _, rs := range req.GetResourceSpans() {
		resourceAttrs := resourceAttributes(rs.GetResource().GetAttributes())
		schema := rs.GetSchemaUrl()
		for _, ss := range rs.GetScopeSpans() {
			scopeSchema := schema
			if ss.GetSchemaUrl() != "" {
				scopeSchema = ss.GetSchemaUrl()
			}
			scopeAttrs := mergeAttrs(resourceAttrs, ss.GetScope().GetAttributes())
			scopeName, scopeVersion := scopeIdentity(ss.GetScope())
			for _, span := range ss.GetSpans() {
				if span == nil {
					continue
				}
				if len(out) >= maxRecords {
					return out[:maxRecords], fmt.Errorf("batch exceeds %d records", maxRecords)
				}
				set := mergeAttrs(scopeAttrs, span.GetAttributes())
				rec := Record{
					Signal:            Traces,
					Name:              clip(span.GetName()),
					ScopeName:         scopeName,
					ScopeVersion:      scopeVersion,
					SchemaURL:         clip(scopeSchema),
					TimeUnixNano:      span.GetEndTimeUnixNano(),
					StartTimeUnixNano: span.GetStartTimeUnixNano(),
					Recorded:          true,
					TraceID:           hex.EncodeToString(span.GetTraceId()),
					SpanID:            hex.EncodeToString(span.GetSpanId()),
					ParentSpanID:      hex.EncodeToString(span.GetParentSpanId()),
					SpanKind:          span.GetKind().String(),
					Attributes:        set.values,
					DroppedAttributes: set.dropped,
				}
				if status := span.GetStatus(); status != nil {
					switch status.GetCode() {
					case traces.Status_STATUS_CODE_OK:
						rec.StatusCode = "ok"
					case traces.Status_STATUS_CODE_ERROR:
						rec.StatusCode = "error"
					}
				}
				out = append(out, rec)
				events := span.GetEvents()
				if len(events) > maxEventsPerSpan {
					events = events[:maxEventsPerSpan]
				}
				for _, event := range events {
					if event == nil || len(out) >= maxRecords {
						break
					}
					ev := mergeAttrs(set, event.GetAttributes())
					name := rec.Name
					if eventName := clip(event.GetName()); eventName != "" {
						name = name + "/" + eventName
					}
					out = append(out, Record{
						Signal:            Traces,
						Name:              name,
						ScopeName:         scopeName,
						ScopeVersion:      scopeVersion,
						SchemaURL:         rec.SchemaURL,
						TimeUnixNano:      event.GetTimeUnixNano(),
						Recorded:          true,
						TraceID:           rec.TraceID,
						SpanID:            rec.SpanID,
						ParentSpanID:      rec.ParentSpanID,
						Attributes:        ev.values,
						DroppedAttributes: ev.dropped,
					})
				}
			}
		}
	}
	return out, nil
}

func decodeLogs(req *collogs.ExportLogsServiceRequest) ([]Record, error) {
	var out []Record
	for _, rl := range req.GetResourceLogs() {
		resourceAttrs := resourceAttributes(rl.GetResource().GetAttributes())
		schema := rl.GetSchemaUrl()
		for _, sl := range rl.GetScopeLogs() {
			scopeSchema := schema
			if sl.GetSchemaUrl() != "" {
				scopeSchema = sl.GetSchemaUrl()
			}
			scopeAttrs := mergeAttrs(resourceAttrs, sl.GetScope().GetAttributes())
			scopeName, scopeVersion := scopeIdentity(sl.GetScope())
			for _, rec := range sl.GetLogRecords() {
				if rec == nil {
					continue
				}
				if len(out) >= maxRecords {
					return out[:maxRecords], fmt.Errorf("batch exceeds %d records", maxRecords)
				}
				set := mergeAttrs(scopeAttrs, rec.GetAttributes())
				name := clip(rec.GetEventName())
				if name == "" {
					name = scopeName
				}
				out = append(out, Record{
					Signal:               Logs,
					Name:                 name,
					ScopeName:            scopeName,
					ScopeVersion:         scopeVersion,
					SchemaURL:            clip(scopeSchema),
					TimeUnixNano:         rec.GetTimeUnixNano(),
					ObservedTimeUnixNano: rec.GetObservedTimeUnixNano(),
					Recorded:             true,
					TraceID:              hex.EncodeToString(rec.GetTraceId()),
					SpanID:               hex.EncodeToString(rec.GetSpanId()),
					SeverityText:         clip(rec.GetSeverityText()),
					SeverityNumber:       int32(rec.GetSeverityNumber()),
					Body:                 bodyValue(rec.GetBody()),
					Attributes:           set.values,
					DroppedAttributes:    set.dropped + int(rec.GetDroppedAttributesCount()),
				})
			}
		}
	}
	return out, nil
}

func bodyValue(v *common.AnyValue) Value {
	value, _, ok := fromAny(v)
	if !ok {
		return Value{}
	}
	return value
}

type attrSet struct {
	values  map[string]Value
	dropped int
}

func resourceAttributes(attrs []*common.KeyValue) *attrSet {
	return mergeAttrs(nil, attrs)
}

func scopeIdentity(scope *common.InstrumentationScope) (string, string) {
	if scope == nil {
		return "", ""
	}
	return clip(scope.GetName()), clip(scope.GetVersion())
}

func mergeAttrs(base *attrSet, attrs []*common.KeyValue) *attrSet {
	next := &attrSet{values: map[string]Value{}}
	if base != nil {
		for k, v := range base.values {
			next.values[k] = v
		}
		next.dropped = base.dropped
	}
	for _, attr := range attrs {
		if attr == nil {
			continue
		}
		value, extra, ok := fromAny(attr.GetValue())
		if !ok {
			next.dropped++
			continue
		}
		next.add(attr.GetKey(), value)
		for k, v := range extra {
			next.add(attr.GetKey()+"."+k, v)
		}
	}
	return next
}

func (a *attrSet) add(key string, value Value) {
	if a.values == nil {
		a.values = map[string]Value{}
	}
	if key == "" || utf8.RuneCountInString(key) > maxRunes {
		a.dropped++
		return
	}
	if _, exists := a.values[key]; !exists && len(a.values) >= maxAttrs {
		a.dropped++
		return
	}
	a.values[key] = value
}

func fromAny(v *common.AnyValue) (Value, map[string]Value, bool) {
	if v == nil || v.Value == nil {
		return Value{}, nil, false
	}
	switch t := v.Value.(type) {
	case *common.AnyValue_StringValue:
		return Value{Kind: KindString, Text: clip(t.StringValue)}, nil, true
	case *common.AnyValue_BoolValue:
		return Value{Kind: KindBool, Bool: t.BoolValue, Text: strconv.FormatBool(t.BoolValue)}, nil, true
	case *common.AnyValue_IntValue:
		return intValue(t.IntValue), nil, true
	case *common.AnyValue_DoubleValue:
		return doubleValue(t.DoubleValue), nil, true
	case *common.AnyValue_BytesValue:
		return Value{Kind: KindString, Text: fmt.Sprintf("bytes:%d", len(t.BytesValue))}, nil, true
	case *common.AnyValue_ArrayValue:
		return arrayValue(t.ArrayValue), nil, true
	case *common.AnyValue_KvlistValue:
		return mapSummary(t.KvlistValue)
	default:
		return Value{}, nil, false
	}
}

func arrayValue(arr *common.ArrayValue) Value {
	if arr == nil || len(arr.Values) == 0 {
		return Value{Kind: KindString, Text: "array:0"}
	}
	parts := make([]string, 0, len(arr.Values))
	for _, item := range arr.Values {
		value, extra, ok := fromAny(item)
		if !ok || len(extra) > 0 || value.Kind == KindString && (strings.HasPrefix(value.Text, "array:") || strings.HasPrefix(value.Text, "map:") || strings.HasPrefix(value.Text, "bytes:")) {
			return Value{Kind: KindString, Text: fmt.Sprintf("array:%d", len(arr.Values))}
		}
		parts = append(parts, value.Text)
	}
	return Value{Kind: KindString, Text: clip(strings.Join(parts, ", "))}
}

func mapSummary(list *common.KeyValueList) (Value, map[string]Value, bool) {
	if list == nil {
		return Value{Kind: KindString, Text: "map:0"}, nil, true
	}
	extra := map[string]Value{}
	for _, item := range list.Values {
		if item == nil {
			continue
		}
		value, nested, ok := fromAny(item.GetValue())
		if !ok || len(nested) > 0 {
			continue
		}
		if item.GetKey() == "" || utf8.RuneCountInString(item.GetKey()) > maxRunes {
			continue
		}
		extra[item.GetKey()] = value
	}
	return Value{Kind: KindString, Text: fmt.Sprintf("map:%d", len(list.Values))}, extra, true
}

func intValue(v int64) Value {
	return Value{Kind: KindInt, Int: v, Text: strconv.FormatInt(v, 10)}
}

func doubleValue(v float64) Value {
	return Value{Kind: KindDouble, Float: v, Text: strconv.FormatFloat(v, 'g', -1, 64)}
}

func clip(value string) string {
	if utf8.RuneCountInString(value) <= maxRunes {
		return value
	}
	runes := []rune(value)
	return string(runes[:maxRunes])
}
