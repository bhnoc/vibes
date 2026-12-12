// Package otelconn accepts OpenTelemetry and hands each batch to whatever
// part of the process subscribed. It does not know which feature will read
// a record. Attributes it has never heard of stay on the record.
package otelconn

// Signal is one OTLP export stream.
type Signal string

const (
	Metrics Signal = "metrics"
	Traces  Signal = "traces"
	Logs    Signal = "logs"
)

// Kind is the scalar type of an attribute or a metric number.
type Kind string

const (
	KindEmpty  Kind = ""
	KindString Kind = "string"
	KindBool   Kind = "bool"
	KindInt    Kind = "int"
	KindDouble Kind = "double"
)

// Value is one attribute or one metric number.
// Text is always set for a present value so a caller can print it.
// Int, Float, and Bool are set when Kind says so.
// Arrays, maps, and byte blobs are not expanded. A byte blob becomes the
// text "bytes:<length>". An array or map of nested values becomes
// "array:<count>" or "map:<count>". An array of scalars is joined into Text.
type Value struct {
	Kind  Kind
	Text  string
	Int   int64
	Float float64
	Bool  bool
}

// Record is one metric point, one span, one span event, or one log record.
// The connector does not convert units and does not drop unknown names.
type Record struct {
	Signal               Signal
	Name                 string
	Description          string
	Unit                 string
	ScopeName            string
	ScopeVersion         string
	SchemaURL            string
	TimeUnixNano         uint64
	StartTimeUnixNano    uint64
	ObservedTimeUnixNano uint64
	// Recorded is false when the point is explicitly marked not recorded.
	// A false Recorded still produces a record. HasNumber stays false.
	Recorded bool
	// HasNumber is true when a gauge or sum point carried a number.
	HasNumber bool
	Number    float64
	// HasCount and HasSum are set for histogram, exponential histogram, and summary points.
	HasCount     bool
	Count        uint64
	HasSum       bool
	Sum          float64
	TraceID      string
	SpanID       string
	ParentSpanID string
	// SpanKind and StatusCode are set on spans. StatusCode is "ok", "error", or empty.
	SpanKind       string
	StatusCode     string
	SeverityText   string
	SeverityNumber int32
	// Body is the log body. Non-string bodies are reduced the same way as attributes.
	Body              Value
	Attributes        map[string]Value
	DroppedAttributes int
}

// Batch is one accepted export.
// Digest is the SHA-256 of the protobuf payload when the caller has one.
// A consumer that writes a side effect uses Signal plus Digest as its idempotency key.
type Batch struct {
	Signal  Signal
	Digest  []byte
	Records []Record
}

// Lookup returns an attribute. The key is the OpenTelemetry attribute key,
// unchanged. A missing key returns false.
func Lookup(rec Record, key string) (Value, bool) {
	if rec.Attributes == nil {
		return Value{}, false
	}
	v, ok := rec.Attributes[key]
	return v, ok
}
