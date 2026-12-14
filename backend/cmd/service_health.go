package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"sort"
	"time"
)

var serviceHealthFile = flag.String("service-health-file", "", "optional local normalized service-health JSON file")

type serviceSample struct {
	At        time.Time `json:"at"`
	LatencyMS *float64  `json:"latencyMs"`
	State     string    `json:"state"`
}

type serviceSeries struct {
	TestID        string          `json:"testId"`
	TestName      string          `json:"testName"`
	AgentID       string          `json:"agentId"`
	AgentName     string          `json:"agentName"`
	Zone          string          `json:"zone"`
	MaxAgeSeconds int             `json:"maxAgeSeconds"`
	Samples       []serviceSample `json:"samples"`
}

type serviceData struct {
	Example bool                     `json:"example"`
	Nodes   map[string]serviceSeries `json:"nodes"`
}

type serviceSnapshot struct {
	serviceSeries
	Example bool   `json:"example"`
	State   string `json:"state"`
}

func registerServiceHealth() {
	if *serviceHealthFile == "" || *lockdownCaptureSources {
		http.HandleFunc("/api/service-health", http.NotFound)
		return
	}
	raw, err := os.ReadFile(*serviceHealthFile)
	if err != nil {
		log.Fatalf("read service health: %v", err)
	}
	var data serviceData
	if err := json.Unmarshal(raw, &data); err != nil {
		log.Fatalf("decode service health: %v", err)
	}
	for node, series := range data.Nodes {
		if series.MaxAgeSeconds <= 0 || series.TestID == "" || series.AgentID == "" || series.TestName == "" || series.AgentName == "" || series.Zone == "" {
			log.Fatalf("invalid service health mapping for %q", node)
		}
		sort.SliceStable(series.Samples, func(i, j int) bool {
			return series.Samples[i].At.Before(series.Samples[j].At)
		})
		for i, sample := range series.Samples {
			if sample.At.IsZero() || (sample.State != "healthy" && sample.State != "degraded") ||
				(sample.LatencyMS != nil && *sample.LatencyMS < 0) ||
				(i > 0 && sample.At.Equal(series.Samples[i-1].At)) {
				log.Fatalf("invalid service health sample for %q", node)
			}
		}
	}
	http.HandleFunc("/api/service-health", data.serve)
}

func (data serviceData) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	at := time.Now()
	if value := r.URL.Query().Get("at"); value != "" {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			http.Error(w, "at must be an RFC3339 timestamp", http.StatusBadRequest)
			return
		}
		at = parsed
	}
	series, ok := data.Nodes[r.URL.Query().Get("node")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	series = series.asOf(at)
	_ = json.NewEncoder(w).Encode(serviceSnapshot{serviceSeries: series, Example: data.Example, State: series.stateAt(at)})
}

func (series serviceSeries) asOf(at time.Time) serviceSeries {
	end := sort.Search(len(series.Samples), func(i int) bool { return series.Samples[i].At.After(at) })
	series.Samples = series.Samples[max(0, end-30):end]
	return series
}

func (series serviceSeries) stateAt(at time.Time) string {
	samples := series.Samples
	if len(samples) == 0 {
		return "no sample"
	}
	latest := samples[len(samples)-1]
	if at.Sub(latest.At).Seconds() > float64(series.MaxAgeSeconds) {
		return "stale"
	}
	return latest.State
}
