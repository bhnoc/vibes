package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestServiceHealthAt(t *testing.T) {
	start := time.Date(2026, 12, 8, 16, 0, 0, 0, time.UTC)
	data := serviceData{Nodes: map[string]serviceSeries{
		"node": {MaxAgeSeconds: 300, Samples: []serviceSample{
			{At: start, State: "healthy"},
			{At: start.Add(10 * time.Minute), State: "degraded"},
		}},
	}}
	tests := []struct {
		name   string
		offset time.Duration
		state  string
		count  int
	}{
		{"before first sample", -time.Second, "no sample", 0},
		{"fresh at the boundary", 5 * time.Minute, "healthy", 1},
		{"stale", 5*time.Minute + time.Second, "stale", 1},
		{"degraded", 10 * time.Minute, "degraded", 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/api/service-health?node=node&at="+start.Add(tc.offset).Format(time.RFC3339), nil)
			recorder := httptest.NewRecorder()
			data.serve(recorder, request)
			var result serviceSnapshot
			if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if recorder.Code != http.StatusOK || result.State != tc.state || len(result.Samples) != tc.count {
				t.Fatalf("unexpected response %d: %+v", recorder.Code, result)
			}
		})
	}
}
