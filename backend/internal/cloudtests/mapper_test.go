package cloudtests

import (
	"reflect"
	"testing"
	"time"

	"vibes-network-visualizer/internal/otelconn"
)

func attrs(values map[string]string) map[string]otelconn.Value {
	out := make(map[string]otelconn.Value, len(values))
	for key, value := range values {
		out[key] = otelconn.Value{Kind: otelconn.KindString, Text: value}
	}
	return out
}

func TestMapThousandEyesV2(t *testing.T) {
	at := uint64(time.Minute)
	metric := func(test, agent, address, name, unit string, value float64) otelconn.Record {
		return otelconn.Record{
			Signal: otelconn.Metrics, Name: name, Unit: unit, TimeUnixNano: at,
			HasNumber: true, Recorded: true, Number: value,
			Attributes: attrs(map[string]string{testKey: test, agentKey: agent, "server.address": address}),
		}
	}
	trace := func(test, agent, id, index, asn, provider string, timestamp uint64) otelconn.Record {
		return otelconn.Record{
			Signal: otelconn.Traces, ScopeName: pathScope, TraceID: id, SpanID: index, StartTimeUnixNano: timestamp,
			Attributes: attrs(map[string]string{testKey: test, agentKey: agent, "network.path.hop.index": index,
				"network.peer.as.number": asn, "cloud.provider": provider}),
		}
	}
	bgp := func(prefix, path string) otelconn.Record {
		return otelconn.Record{Signal: otelconn.Metrics, Recorded: true, TimeUnixNano: at,
			Attributes: attrs(map[string]string{testKey: "8089164", "network.prefix": prefix,
				"network.as.path": path, "thousandeyes.monitor.name": "test-monitor"})}
	}
	google := "142.250.117.138"
	azure := "20.112.250.133"
	stale := metric("8089164", "sky", google, "network.latency", "s", 90)
	stale.TimeUnixNano -= uint64(time.Second)
	missing := metric("8089179", "home", azure, "network.jitter", "ms", 2)
	missing.Recorded = false
	records := []otelconn.Record{
		metric("8089164", "sky", google, "network.latency", "s", 0.012),
		metric("8089164", "sky", google, "network.jitter", "ms", 3),
		metric("8089164", "sky", google, "network.loss", "1", 0.02),
		stale, missing, missing,
		trace("8089164", "sky", "google-current", "3", "15169", "gcp", at),
		trace("8089164", "sky", "google-current", "2", "5607", "", at),
		trace("8089164", "sky", "google-current", "1", "5607", "", at),
		trace("8089164", "another-agent", "google-other-agent", "1", "64512", "", at),
		trace("8089164", "sky", "stale", "1", "64513", "", at-uint64(30*time.Second)),
		trace("8089179", "home", "azure-current", "1", "8075", "", at),
		bgp("142.250.0.0/16", "64512 15169"),
		bgp("142.250.117.0/24", "5607 15169"),
	}
	got := Map(records, nil, 5*time.Second)
	if len(got) != 2 {
		t.Fatalf("got %d records, want 2", len(got))
	}
	g := got[0]
	if g.TargetAddress != google || g.TargetNetwork != "15169" || !reflect.DeepEqual(g.Path, []string{"5607", "15169"}) {
		t.Fatalf("unexpected Google route: %+v", g)
	}
	for name, check := range map[string]struct {
		actual *float64
		want   float64
	}{"delay": {g.DelayMS, 12}, "jitter": {g.JitterMS, 3}, "loss": {g.LossPercent, 2}} {
		if check.actual == nil || *check.actual != check.want {
			t.Errorf("%s = %v, want %g", name, check.actual, check.want)
		}
	}
	if g.BGPPath == nil || *g.BGPPath != "5607 15169" || g.BGPPrefix == nil || *g.BGPPrefix != "142.250.117.0/24" {
		t.Fatalf("expected the most specific covering Google route: %+v", g)
	}
	a := got[1]
	if a.TargetAddress != azure || a.TargetNetwork != "8075" || a.JitterMS != nil || a.BGPPath != nil {
		t.Fatalf("unexpected Azure record: %+v", a)
	}
}

func TestMapPreservesConfiguredTargetOnDNSFailure(t *testing.T) {
	at := uint64(time.Minute)
	row := otelconn.Record{
		Signal: otelconn.Metrics, Name: "network.latency", Unit: "s", TimeUnixNano: at,
		Attributes: attrs(map[string]string{testKey: "8089164", agentKey: "home", "error.type": "dns"}),
	}
	failedPath := otelconn.Record{
		Signal: otelconn.Traces, ScopeName: pathScope, TraceID: "failed", SpanID: "hop", StartTimeUnixNano: at,
		Attributes: attrs(map[string]string{testKey: "8089164", agentKey: "home", "error.type": "destination_not_reached",
			"network.path.hop.index": "1", "network.peer.as.number": "5607"}),
	}
	got := Map([]otelconn.Record{row, failedPath}, map[string]string{"8089164": "https://google.com/"}, time.Second)
	if len(got) != 1 || got[0].TargetAddress != "google.com" || got[0].TargetNetwork != "test:8089164" || got[0].DelayMS != nil {
		t.Fatalf("configured target or failure semantics lost: %+v", got)
	}
}
