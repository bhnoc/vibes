package capture

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestS3ZeekPlacement_usesDurationAndFallsBackForUnsetOrInvalidValues(t *testing.T) {
	// Given
	input := zeekTSVWithDuration(
		"1794389100\t10.0.0.1\t50000\t192.0.2.1\t443\tNCAE\tInternet\ttcp\t10\t20\t15.5",
		"1794389120\t10.0.0.2\t50001\t192.0.2.2\t443\tNCAE\tInternet\ttcp\t10\t20\t-",
		"1794389130\t10.0.0.3\t50002\t192.0.2.3\t443\tNCAE\tInternet\ttcp\t10\t20\tinvalid",
	)

	// When
	packets := parseZeekConnLog(strings.NewReader(input))

	// Then
	if len(packets) != 3 {
		t.Fatalf("packet count = %d, want 3", len(packets))
	}
	if packets[0].placementDuration != 15500*time.Millisecond {
		t.Fatalf("duration placement = %s, want 15.5s", packets[0].placementDuration)
	}
	if packets[1].placementDuration != 0 || packets[2].placementDuration != 0 {
		t.Fatalf("fallback durations = %s/%s, want 0/0", packets[1].placementDuration, packets[2].placementDuration)
	}
	encoded, err := json.Marshal(packets[0])
	if err != nil {
		t.Fatalf("marshal packet: %v", err)
	}
	if strings.Contains(string(encoded), "placementDuration") {
		t.Fatalf("packet wire schema leaked placement metadata: %s", encoded)
	}
}

func TestS3ZeekPlacement_readsJSONDurationWithoutChangingPacketSchema(t *testing.T) {
	// Given
	input := strings.Join([]string{
		`{"ts":1794389100,"duration":12.25,"id":{"orig_h":"10.0.0.1","orig_p":50000,"resp_h":"192.0.2.1","resp_p":443},"proto":"tcp","orig_bytes":10,"resp_bytes":20}`,
		`{"ts":1794389120,"duration":"-","id":{"orig_h":"10.0.0.2","orig_p":50001,"resp_h":"192.0.2.2","resp_p":443},"proto":"tcp","orig_bytes":10,"resp_bytes":20}`,
	}, "\n")

	// When
	packets := parseZeekConnLog(strings.NewReader(input))

	// Then
	if len(packets) != 2 || packets[0].placementDuration != 12250*time.Millisecond || packets[1].placementDuration != 0 {
		t.Fatalf("JSON placement durations = %v", packets)
	}
}

func zeekTSVWithDuration(rows ...string) string {
	header := []string{
		`#separator \x09`,
		"#set_separator\t,",
		"#empty_field\t(empty)",
		"#unset_field\t-",
		"#path\tconn",
		"#fields\tts\tid.orig_h\tid.orig_p\tid.resp_h\tid.resp_p\tid.enrichment_all_orig.network_name\tid.enrichment_all_resp.network_name\tproto\torig_bytes\tresp_bytes\tduration",
		"#types\ttime\taddr\tport\taddr\tport\tset[string]\tset[string]\tenum\tcount\tcount\tinterval",
	}
	return strings.Join(append(header, rows...), "\n")
}
