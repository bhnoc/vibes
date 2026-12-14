// Package cloudtests converts decoded ThousandEyes v2 records to the Galaxies
// record shape. The caller supplies the records for its collection window.
package cloudtests

import (
	"math"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"vibes-network-visualizer/internal/otelconn"
)

const (
	testKey   = "thousandeyes.test.id"
	agentKey  = "thousandeyes.source.agent.id"
	pathScope = "thousandeyes.network.path.model"
)

type CloudTestRecord struct {
	TestID        string   `json:"testId"`
	TargetAddress string   `json:"targetAddress"`
	TargetNetwork string   `json:"targetNetwork"`
	TargetLabel   string   `json:"targetLabel"`
	Path          []string `json:"path"`
	DelayMS       *float64 `json:"delayMs"`
	JitterMS      *float64 `json:"jitterMs"`
	LossPercent   *float64 `json:"lossPercent"`
	BGPPath       *string  `json:"bgpPath"`
	BGPPrefix     *string  `json:"bgpPrefix"`
	BGPMonitor    *string  `json:"bgpMonitor"`
}

// Relevant reports whether a decoded record can contribute to the snapshot.
func Relevant(r otelconn.Record) bool {
	if attribute(r, testKey) == "" {
		return false
	}
	switch r.Signal {
	case otelconn.Metrics:
		return isNetworkMetric(r.Name) || attribute(r, "network.as.path") != ""
	case otelconn.Traces:
		return r.ScopeName == pathScope && r.StartTimeUnixNano != 0
	}
	return false
}

type testAgent struct {
	test, agent string
}

type traceRun struct {
	at      uint64
	failed  bool
	address string
	hops    map[int]hop
}

type hop struct {
	asn, provider string
}

type route struct {
	at      uint64
	prefix  netip.Prefix
	path    string
	monitor string
}

// Map retains the latest sample of each metric per test and agent. It joins
// the nearest trace within maxTraceSkew and keeps BGP separate from the agent
// join. configuredTargets maps test IDs to their configured host or URL.
func Map(records []otelconn.Record, configuredTargets map[string]string, maxTraceSkew time.Duration) []CloudTestRecord {
	metrics := map[testAgent]map[string]otelconn.Record{}
	traces := map[testAgent]map[string]*traceRun{}
	routes := map[string]map[netip.Prefix]route{}
	for _, record := range records {
		if !Relevant(record) {
			continue
		}
		test := attribute(record, testKey)
		key := testAgent{test, attribute(record, agentKey)}
		switch record.Signal {
		case otelconn.Metrics:
			if prefix, err := netip.ParsePrefix(attribute(record, "network.prefix")); err == nil {
				path := attribute(record, "network.as.path")
				if path != "" && record.Recorded {
					prefix = prefix.Masked()
					if routes[test] == nil {
						routes[test] = map[netip.Prefix]route{}
					}
					old, exists := routes[test][prefix]
					if !exists || record.TimeUnixNano > old.at {
						routes[test][prefix] = route{record.TimeUnixNano, prefix, path, attribute(record, "thousandeyes.monitor.name")}
					}
				}
			}
			if key.agent == "" || !isNetworkMetric(record.Name) {
				continue
			}
			if metrics[key] == nil {
				metrics[key] = map[string]otelconn.Record{}
			}
			old, exists := metrics[key][record.Name]
			if !exists || record.TimeUnixNano > old.TimeUnixNano {
				metrics[key][record.Name] = record
			}
		case otelconn.Traces:
			if key.agent == "" || record.ScopeName != pathScope || record.TraceID == "" || record.SpanID == "" {
				continue
			}
			if traces[key] == nil {
				traces[key] = map[string]*traceRun{}
			}
			run := traces[key][record.TraceID]
			if run == nil {
				run = &traceRun{hops: map[int]hop{}}
				traces[key][record.TraceID] = run
			}
			at := record.StartTimeUnixNano
			if at == 0 {
				at = record.TimeUnixNano
			}
			if at != 0 && (run.at == 0 || at < run.at) {
				run.at = at
			}
			run.failed = run.failed || attribute(record, "error.type") == "destination_not_reached"
			if address := attribute(record, "server.address"); address != "" && run.address == "" {
				run.address = address
			}
			index, err := strconv.Atoi(attribute(record, "network.path.hop.index"))
			asn := attribute(record, "network.peer.as.number")
			if err == nil && index >= 0 && asn != "" {
				provider := attribute(record, "cloud.provider")
				if existing, ok := run.hops[index]; !ok || (existing.asn == asn && existing.provider == "") {
					run.hops[index] = hop{asn, provider}
				}
			}
		}
	}

	keys := make([]testAgent, 0, len(metrics))
	for key := range metrics {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].test != keys[j].test {
			return keys[i].test < keys[j].test
		}
		return keys[i].agent < keys[j].agent
	})
	out := make([]CloudTestRecord, 0, len(keys))
	for _, key := range keys {
		points := metrics[key]
		latest := latestMetric(points)
		record := CloudTestRecord{
			TestID:      key.test,
			Path:        []string{},
			DelayMS:     metricValue(points["network.latency"], "s", 1000),
			JitterMS:    metricValue(points["network.jitter"], "s", 1000),
			LossPercent: metricValue(points["network.loss"], "1", 100),
		}
		record.TargetAddress = metricTarget(latest)
		run := matchingTrace(traces[key], latest.TimeUnixNano, record.TargetAddress, maxTraceSkew)
		if run != nil {
			if record.TargetAddress == "" {
				record.TargetAddress = run.address
			}
			indexes := make([]int, 0, len(run.hops))
			for index := range run.hops {
				indexes = append(indexes, index)
			}
			sort.Ints(indexes)
			seen := map[string]bool{}
			for _, index := range indexes {
				h := run.hops[index]
				if !seen[h.asn] {
					record.Path = append(record.Path, h.asn)
					seen[h.asn] = true
				}
			}
			if !run.failed && len(indexes) != 0 {
				target := run.hops[indexes[len(indexes)-1]]
				record.TargetNetwork, record.TargetLabel = target.asn, target.provider
			}
		}
		if r, ok := bestRoute(routes[key.test], record.TargetAddress); ok {
			prefix := r.prefix.String()
			record.BGPPath, record.BGPPrefix = &r.path, &prefix
			if r.monitor != "" {
				record.BGPMonitor = &r.monitor
			}
			if record.TargetNetwork == "" {
				path := strings.Fields(r.path)
				if len(path) != 0 {
					if _, err := strconv.ParseUint(path[len(path)-1], 10, 32); err == nil {
						record.TargetNetwork = path[len(path)-1]
					}
				}
			}
		}
		if record.TargetAddress == "" {
			record.TargetAddress = configuredTargets[key.test]
			if record.TargetAddress == "" {
				record.TargetAddress = attribute(latest, "url.full")
			}
			if targetURL, err := url.Parse(record.TargetAddress); err == nil && targetURL.Hostname() != "" {
				record.TargetAddress = targetURL.Hostname()
			}
		}
		if record.TargetAddress == "" {
			// A test's name is useful as a label but is not an address.
			record.TargetLabel = attribute(latest, "thousandeyes.test.name")
		}
		if record.TargetNetwork == "" {
			record.TargetNetwork = "test:" + key.test
			if record.TargetLabel == "" {
				record.TargetLabel = record.TargetAddress
			}
		}
		out = append(out, record)
	}
	return out
}

func attribute(record otelconn.Record, key string) string {
	value, _ := otelconn.Lookup(record, key)
	return strings.TrimSpace(value.Text)
}

func isNetworkMetric(name string) bool {
	return name == "network.latency" || name == "network.jitter" || name == "network.loss"
}

func latestMetric(points map[string]otelconn.Record) otelconn.Record {
	var latest otelconn.Record
	for _, name := range []string{"network.latency", "network.jitter", "network.loss"} {
		if point, ok := points[name]; ok && (latest.Name == "" || point.TimeUnixNano > latest.TimeUnixNano) {
			latest = point
		}
	}
	return latest
}

func metricTarget(record otelconn.Record) string {
	if address := attribute(record, "server.address"); address != "" {
		return address
	}
	return attribute(record, "network.peer.address")
}

func metricValue(record otelconn.Record, scaledUnit string, multiplier float64) *float64 {
	if !record.Recorded || !record.HasNumber {
		return nil
	}
	value := record.Number
	if record.Unit == scaledUnit {
		value *= multiplier
	}
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return nil
	}
	return &value
}

func matchingTrace(runs map[string]*traceRun, at uint64, address string, skew time.Duration) *traceRun {
	if at == 0 || skew < 0 {
		return nil
	}
	var best *traceRun
	delta := uint64(skew)
	var bestID string
	for id, run := range runs {
		if run.at == 0 || (address != "" && run.address != "" && address != run.address) {
			continue
		}
		gap := run.at - at
		if run.at < at {
			gap = at - run.at
		}
		if gap < delta || (gap == delta && (best == nil || id < bestID)) {
			best, delta, bestID = run, gap, id
		}
	}
	return best
}

func bestRoute(routes map[netip.Prefix]route, address string) (route, bool) {
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return route{}, false
	}
	var best route
	for prefix, candidate := range routes {
		if prefix.Contains(ip.Unmap()) && (!best.prefix.IsValid() || prefix.Bits() > best.prefix.Bits()) {
			best = candidate
		}
	}
	return best, best.prefix.IsValid()
}
