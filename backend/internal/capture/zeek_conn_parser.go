package capture

import (
	"bufio"
	"io"
	"strconv"
	"strings"
)

type zeekTSVHeader struct {
	separator    string
	setSeparator string
	emptyField   string
	unsetField   string
	fields       map[string]int
	types        []string
}

func parseZeekConnLog(reader io.Reader) []*Packet {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	format := ""
	header := zeekTSVHeader{}
	var packets []*Packet
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		if format == "" {
			switch {
			case strings.HasPrefix(line, "{"):
				format = "json"
			case strings.HasPrefix(line, "#separator "):
				format = "tsv"
			default:
				return packets
			}
		}
		if format == "json" {
			if packet := parseZeekConnJSONLine([]byte(line)); packet != nil {
				duration := jsonDuration(line)
				packet.placementDuration = parseZeekPlacementDuration(duration)
				setZeekConnDetail(packet, jsonService(line), duration)
				packets = append(packets, packet)
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			header.applyDirective(line)
			continue
		}
		if packet := header.parseRow(line); packet != nil {
			packets = append(packets, packet)
		}
	}
	return packets
}

func (header *zeekTSVHeader) applyDirective(line string) {
	if strings.HasPrefix(line, "#separator ") {
		header.separator = decodeZeekValue(strings.TrimPrefix(line, "#separator "))
		return
	}
	if header.separator == "" {
		return
	}
	parts := strings.Split(line, header.separator)
	if len(parts) < 2 {
		return
	}
	switch parts[0] {
	case "#set_separator":
		header.setSeparator = decodeZeekValue(parts[1])
	case "#empty_field":
		header.emptyField = decodeZeekValue(parts[1])
	case "#unset_field":
		header.unsetField = decodeZeekValue(parts[1])
	case "#fields":
		header.fields = make(map[string]int, len(parts)-1)
		for index, field := range parts[1:] {
			header.fields[field] = index
		}
	case "#types":
		header.types = parts[1:]
	}
}

func (header zeekTSVHeader) parseRow(line string) *Packet {
	columns := strings.Split(line, header.separator)
	if len(columns) != len(header.fields) || len(header.types) != len(header.fields) {
		return nil
	}
	value := func(field string) (string, bool) {
		index, ok := header.fields[field]
		if !ok || index >= len(columns) {
			return "", false
		}
		raw := columns[index]
		if raw == header.unsetField || raw == header.emptyField {
			return "", true
		}
		if strings.HasPrefix(header.types[index], "set[") {
			return strings.Join(strings.Split(raw, header.setSeparator), ","), true
		}
		return raw, true
	}

	source, sourceOK := value("id.orig_h")
	destination, destinationOK := value("id.resp_h")
	if !sourceOK || !destinationOK || source == "" || destination == "" {
		return nil
	}
	sourcePort, sourcePortOK := parseTSVPort(value("id.orig_p"))
	destinationPort, destinationPortOK := parseTSVPort(value("id.resp_p"))
	timestamp, timestampOK := parseTSVNumber(value("ts"))
	origBytes, origBytesOK := parseTSVNumber(value("orig_bytes"))
	respBytes, respBytesOK := parseTSVNumber(value("resp_bytes"))
	proto, protoOK := value("proto")
	// Network names are optional and named differently per sensor build: NCAE
	// used the enrichment package's id.enrichment_all_*.network_name, Black Hat's
	// sensor writes id.orig_network_name / id.resp_network_name. A file with
	// neither still parses; the hosts are just unnamed.
	sourceNetwork := firstZeekValue(value, "id.enrichment_all_orig.network_name", "id.orig_network_name")
	destinationNetwork := firstZeekValue(value, "id.enrichment_all_resp.network_name", "id.resp_network_name")
	if !sourcePortOK || !destinationPortOK || !timestampOK || !origBytesOK || !respBytesOK || !protoOK {
		return nil
	}

	row := zeekConnJSON{Ts: numberValue(timestamp), OrigBytes: origBytes, RespBytes: respBytes, Proto: proto}
	row.ID.OrigH = source
	row.ID.OrigP = sourcePort
	row.ID.RespH = destination
	row.ID.RespP = destinationPort
	row.ID.EnrichmentAllOrig.NetworkName = sourceNetwork
	row.ID.EnrichmentAllResp.NetworkName = destinationNetwork
	packet := zeekRowToPacket(&row)
	duration, _ := value("duration")
	if duration != "" {
		packet.placementDuration = parseZeekPlacementDuration(duration)
	}
	service, _ := value("service")
	setZeekConnDetail(packet, service, duration)
	return packet
}

// firstZeekValue returns the first non-empty value among fields present in the
// header ("" when none are).
func firstZeekValue(value func(string) (string, bool), fields ...string) string {
	for _, field := range fields {
		if v, ok := value(field); ok && v != "" {
			return v
		}
	}
	return ""
}

func parseTSVPort(raw string, present bool) (string, bool) {
	if !present || raw == "" {
		return raw, present
	}
	port, err := strconv.ParseUint(raw, 10, 16)
	if err != nil {
		return "", false
	}
	return strconv.FormatUint(port, 10), true
}

func parseTSVNumber(raw string, present bool) (*float64, bool) {
	if !present || raw == "" {
		return nil, present
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return nil, false
	}
	return &value, true
}

func numberValue(value *float64) float64 {
	if value == nil {
		return 0
	}
	return *value
}

func decodeZeekValue(value string) string {
	decoded, err := strconv.Unquote(`"` + value + `"`)
	if err != nil {
		return ""
	}
	return decoded
}
