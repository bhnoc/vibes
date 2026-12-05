package capture

import (
	"strings"
	"testing"
)

func TestParseZeekConnLog_mapsNestedJSONNetworks(t *testing.T) {
	// Given
	input := `{"ts":1712345678.125,"id":{"orig_h":"10.1.2.3","orig_p":51515,"resp_h":"198.51.100.7","resp_p":443,"enrichment_all_orig":{"network_name":["NCAE Users","Campus"]},"enrichment_all_resp":{"network_name":["Internet"]}},"proto":"tcp","orig_bytes":120,"resp_bytes":80}`

	// When
	packets := parseZeekConnLog(strings.NewReader(input))

	// Then
	if len(packets) != 1 {
		t.Fatalf("packet count = %d, want 1", len(packets))
	}
	packet := packets[0]
	if packet.SrcNetwork != "NCAE Users,Campus" || packet.DstNetwork != "Internet" {
		t.Fatalf("networks = %q -> %q, want %q -> %q", packet.SrcNetwork, packet.DstNetwork, "NCAE Users,Campus", "Internet")
	}
	if packet.Src != "10.1.2.3" || packet.Dst != "198.51.100.7" || packet.Size != 200 {
		t.Fatalf("packet = %+v", packet)
	}
}

func TestParseZeekConnLog_mapsExactFlattenedJSONNetworkKeys(t *testing.T) {
	// Given
	input := `{"ts":"2026-11-11T12:13:14.125Z","id.orig_h":"10.2.3.4","id.orig_p":"53000","id.resp_h":"203.0.113.9","id.resp_p":"53","id.enrichment_all_orig.network_name":["Research","Wireless"],"id.enrichment_all_resp.network_name":"External DNS","proto":"udp","orig_bytes":"40","resp_bytes":"60"}`

	// When
	packets := parseZeekConnLog(strings.NewReader(input))

	// Then
	if len(packets) != 1 {
		t.Fatalf("packet count = %d, want 1", len(packets))
	}
	packet := packets[0]
	if packet.SrcNetwork != "Research,Wireless" || packet.DstNetwork != "External DNS" {
		t.Fatalf("networks = %q -> %q", packet.SrcNetwork, packet.DstNetwork)
	}
	if packet.Protocol != ProtocolUDP || packet.Timestamp != 1794399194125 {
		t.Fatalf("protocol/timestamp = %q/%d", packet.Protocol, packet.Timestamp)
	}
}

func TestParseZeekConnLog_usesReorderedTSVHeadersAndDeclaredSeparators(t *testing.T) {
	// Given
	input := strings.Join([]string{
		`#separator \x7c`,
		`#set_separator|;`,
		`#empty_field|(empty)`,
		`#unset_field|-`,
		`#path|conn`,
		`#fields|proto|id.resp_p|id.orig_h|resp_bytes|id.enrichment_all_resp.network_name|ts|id.orig_p|orig_bytes|id.resp_h|id.enrichment_all_orig.network_name`,
		`#types|enum|port|addr|count|set[string]|time|port|count|addr|set[string]`,
		`tcp|443|10.10.0.8|75|Internet;CDN|1712345678.25|49152|25|192.0.2.10|NCAE;Students`,
	}, "\n")

	// When
	packets := parseZeekConnLog(strings.NewReader(input))

	// Then
	if len(packets) != 1 {
		t.Fatalf("packet count = %d, want 1", len(packets))
	}
	packet := packets[0]
	if packet.Src != "10.10.0.8" || packet.Dst != "192.0.2.10" || packet.SrcPort != 49152 || packet.DstPort != 443 {
		t.Fatalf("endpoints = %s:%d -> %s:%d", packet.Src, packet.SrcPort, packet.Dst, packet.DstPort)
	}
	if packet.SrcNetwork != "NCAE,Students" || packet.DstNetwork != "Internet,CDN" || packet.Size != 100 {
		t.Fatalf("mapped packet = %+v", packet)
	}
}

func TestParseZeekConnLog_normalizesExactUnsetEmptyAndSetValues(t *testing.T) {
	// Given
	input := standardZeekTSV(
		"1712345678.5\t10.0.0.1\t50000\t192.0.2.5\t80\t-\t(empty)\ttcp\t-\t(empty)",
		"1712345679.5\t10.0.0.2\t50001\t192.0.2.6\t443\tNCAE,(empty)-suffix,Lab\tExternal\ttcp\t10\t20",
	)

	// When
	packets := parseZeekConnLog(strings.NewReader(input))

	// Then
	if len(packets) != 2 {
		t.Fatalf("packet count = %d, want 2", len(packets))
	}
	if packets[0].SrcNetwork != "" || packets[0].DstNetwork != "" || packets[0].Size != 64 {
		t.Fatalf("unset/empty packet = %+v", packets[0])
	}
	if packets[1].SrcNetwork != "NCAE,(empty)-suffix,Lab" || packets[1].DstNetwork != "External" {
		t.Fatalf("set normalization = %q -> %q", packets[1].SrcNetwork, packets[1].DstNetwork)
	}
}

func TestParseZeekConnLog_skipsMalformedRowsAndContinues(t *testing.T) {
	// Given
	input := standardZeekTSV(
		"1712345678.5\t10.0.0.1\tbad-port\t192.0.2.5\t80\tNCAE\tExternal\ttcp\t10\t20",
		"1712345678.5\ttoo\tfew",
		"1712345680.5\t10.0.0.3\t50002\t192.0.2.7\t22\tNCAE\tDatacenter\ttcp\t30\t40",
	)

	// When
	packets := parseZeekConnLog(strings.NewReader(input))

	// Then
	if len(packets) != 1 {
		t.Fatalf("packet count = %d, want 1", len(packets))
	}
	if packets[0].Src != "10.0.0.3" || packets[0].DstPort != 22 {
		t.Fatalf("packet after malformed rows = %+v", packets[0])
	}
}

func standardZeekTSV(rows ...string) string {
	header := []string{
		`#separator \x09`,
		"#set_separator\t,",
		"#empty_field\t(empty)",
		"#unset_field\t-",
		"#path\tconn",
		"#fields\tts\tid.orig_h\tid.orig_p\tid.resp_h\tid.resp_p\tid.enrichment_all_orig.network_name\tid.enrichment_all_resp.network_name\tproto\torig_bytes\tresp_bytes",
		"#types\ttime\taddr\tport\taddr\tport\tset[string]\tset[string]\tenum\tcount\tcount",
	}
	return strings.Join(append(header, rows...), "\n")
}

func TestParseZeekConnLog_carriesServiceAndDurationInDetailForProjectiles(t *testing.T) {
	// Given: the live NCAE column subset that matters, one TLS row and one with unset service
	header := strings.Join([]string{
		`#separator \x09`, "#set_separator\t,", "#empty_field\t(empty)", "#unset_field\t-", "#path\tconn",
		"#fields\tts\tid.orig_h\tid.orig_p\tid.resp_h\tid.resp_p\tid.enrichment_all_orig.network_name\tid.enrichment_all_resp.network_name\tproto\tservice\tduration\torig_bytes\tresp_bytes",
		"#types\ttime\taddr\tport\taddr\tport\tstring\tstring\tenum\tstring\tinterval\tcount\tcount",
	}, "\n")
	tsv := header + "\n" +
		"1794513300.1\t172.18.255.30\t50000\t104.26.1.102\t443\twan-subnet\t-\ttcp\tssl\t1.250000\t900\t4000\n" +
		"1794513301.2\t10.67.18.35\t39653\t172.18.0.12\t53\t-\tcompetition-dns-server\tudp\t-\t-\t-\t-"

	// When
	packets := parseZeekConnLog(strings.NewReader(tsv))
	jsonPackets := parseZeekConnLog(strings.NewReader(`{"ts":1794513300.1,"id.orig_h":"10.0.0.1","id.orig_p":1,"id.resp_h":"10.0.0.2","id.resp_p":22,"proto":"tcp","service":"ssh","duration":0.5}`))

	// Then
	if len(packets) != 2 || len(jsonPackets) != 1 {
		t.Fatalf("packets = %d/%d, want 2/1", len(packets), len(jsonPackets))
	}
	if got := packets[0].Detail; got["service"] != "ssl" || got["duration"] != "1.250000" {
		t.Fatalf("tls detail = %v", got)
	}
	if packets[1].Detail != nil {
		t.Fatalf("unset service/duration should add no detail, got %v", packets[1].Detail)
	}
	if got := jsonPackets[0].Detail; got["service"] != "ssh" || got["duration"] != "0.5" {
		t.Fatalf("json detail = %v", got)
	}
}

// Black Hat Europe 2026's sensor: no id.enrichment_* columns at all, names in
// id.orig_network_name / id.resp_network_name (empty at the time). The old
// parser required the enrichment columns and dropped every row.
func TestParseZeekConnLog_blackHatHeaderWithoutEnrichmentColumns(t *testing.T) {
	header := strings.Join([]string{
		`#separator \x09`, "#set_separator\t,", "#empty_field\t(empty)", "#unset_field\t-", "#path\tconn",
		"#fields\tts\tuid\tid.orig_h\tid.orig_p\tid.resp_h\tid.resp_p\tid.orig_network_name\tid.orig_network_ssid\tid.resp_network_name\tproto\tservice\tduration\torig_bytes\tresp_bytes",
		"#types\ttime\tstring\taddr\tport\taddr\tport\tstring\tstring\tstring\tenum\tstring\tinterval\tcount\tcount",
	}, "\n")
	tsv := header + "\n" +
		"1796488789.66\tCa1\t10.220.251.11\t59355\t203.0.113.4\t443\t-\t-\t-\ttcp\tssl\t1.5\t900\t4000\n" +
		"1796488790.10\tCa2\t10.220.251.21\t49701\t172.16.16.16\t53\tattendee-wifi\tBHEU\tnoc-dns\tudp\tdns\t0.005\t90\t122"

	packets := parseZeekConnLog(strings.NewReader(tsv))
	if len(packets) != 2 {
		t.Fatalf("packets = %d, want 2 (rows must not need enrichment columns)", len(packets))
	}
	if packets[0].SrcNetwork != "" || packets[0].DstNetwork != "" {
		t.Fatalf("unset names should stay empty, got %q/%q", packets[0].SrcNetwork, packets[0].DstNetwork)
	}
	if packets[1].SrcNetwork != "attendee-wifi" || packets[1].DstNetwork != "noc-dns" {
		t.Fatalf("Black Hat names = %q/%q", packets[1].SrcNetwork, packets[1].DstNetwork)
	}

	jsonPackets := parseZeekConnLog(strings.NewReader(`{"ts":1796488790.1,"id.orig_h":"10.0.0.1","id.orig_p":1,"id.resp_h":"10.0.0.2","id.resp_p":53,"proto":"udp","id.orig_network_name":"attendee-wifi","id.resp_network_name":"-"}`))
	if len(jsonPackets) != 1 || jsonPackets[0].SrcNetwork != "attendee-wifi" || jsonPackets[0].DstNetwork != "" {
		t.Fatalf("json = %+v", jsonPackets)
	}
}
