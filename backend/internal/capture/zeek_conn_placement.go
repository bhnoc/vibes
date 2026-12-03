package capture

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

func jsonDuration(line string) string {
	var row struct {
		Duration json.RawMessage `json:"duration"`
	}
	if err := json.Unmarshal([]byte(line), &row); err != nil || len(row.Duration) == 0 {
		return ""
	}
	if row.Duration[0] == '"' {
		var duration string
		if err := json.Unmarshal(row.Duration, &duration); err != nil {
			return ""
		}
		return duration
	}
	return string(row.Duration)
}

func jsonService(line string) string {
	var row struct {
		Service string `json:"service"`
	}
	if err := json.Unmarshal([]byte(line), &row); err != nil {
		return ""
	}
	return row.Service
}

// setZeekConnDetail adds the conn fields the display animates on (projectile
// shape from service, flight time from duration) to the allow-listed Detail.
// Both are protocol metadata, not identifiers.
func setZeekConnDetail(packet *Packet, service, duration string) {
	service = strings.TrimSpace(service)
	duration = strings.TrimSpace(duration)
	if service == "-" {
		service = ""
	}
	if _, err := strconv.ParseFloat(duration, 64); err != nil {
		duration = ""
	}
	if service == "" && duration == "" {
		return
	}
	if packet.Detail == nil {
		packet.Detail = make(map[string]string, 2)
	}
	if service != "" {
		packet.Detail["service"] = service
	}
	if duration != "" {
		packet.Detail["duration"] = duration
	}
}

func parseZeekPlacementDuration(value string) time.Duration {
	seconds, err := strconv.ParseFloat(value, 64)
	if err != nil || seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return 0
	}
	return time.Duration(seconds * float64(time.Second))
}
