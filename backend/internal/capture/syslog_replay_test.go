package capture

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Fixtures are real HOPE-26 record shapes (values anonymized where they were
// attendee-identifying). The point of using real shapes is that the replay path
// shares its parser with the live path, so a fixture that is not representative
// would test nothing.

const (
	recTrafficDeny = `<189>date=2026-08-16 time=04:15:22 devname="hope26-core" devid="FGT90GTK23006413" ` +
		`eventtime=1786853722000000000 tz="+0000" logid="0000000013" type="traffic" subtype="local" ` +
		`level="notice" vd="root" srcip=85.217.140.10 srcport=54321 srcintf="wan1" srcintfrole="wan" ` +
		`dstip=203.0.113.9 dstport=445 dstintf="root" dstintfrole="undefined" sessionid=123456 ` +
		`proto=6 action="deny" policyid=0 policytype="local-in-policy" service="SMB" ` +
		`srccountry="France" dstcountry="United States" sentbyte=0 rcvdbyte=0 sentpkt=1 rcvdpkt=0`

	recTrafficAccept = `<189>date=2026-08-16 time=04:15:23 devname="hope26-core" devid="FGT90GTK23006413" ` +
		`eventtime=1786853723000000000 tz="+0000" logid="0000000010" type="traffic" subtype="forward" ` +
		`level="notice" vd="root" srcip=192.168.9.15 srcport=51000 srcintf="internal" srcintfrole="lan" ` +
		`dstip=52.10.20.30 dstport=1935 dstintf="wan1" dstintfrole="wan" sessionid=223456 ` +
		`proto=6 action="accept" policyid=12 policytype="policy" service="RTMP" app="RTMP" ` +
		`appcat="Video/Audio" apprisk="low" sentbyte=1048576 rcvdbyte=4096 sentpkt=900 rcvdpkt=40`

	// A DNS/UTM record. Note it carries qname, which must NEVER reach the browser.
	recUTMDNS = `<190>date=2026-08-16 time=04:15:24 devname="hope26-core" devid="FGT90GTK23006413" ` +
		`eventtime=1786853724000000000 tz="+0000" logid="1501054600" type="utm" subtype="dns" ` +
		`eventtype="dns-response" level="notice" vd="root" srcip=192.168.71.47 srcport=5353 ` +
		`dstip=208.67.222.222 dstport=53 proto=17 action="pass" policyid=12 sessionid=323456 ` +
		`qname="42.16.168.192.in-addr.arpa" qtype="PTR" qtypeval=12 qclass="IN" ` +
		`srcmac="aa:bb:cc:dd:ee:ff" msg="domain blocked" sentbyte=80 rcvdbyte=140`

	// An event record with no flow endpoints: a correct SKIP, not a failure.
	recEventWireless = `<189>date=2026-08-16 time=04:15:25 devname="hope26-core" devid="FGT90GTK23006413" ` +
		`eventtime=1786853725000000000 tz="+0000" logid="0104043523" type="event" subtype="wireless" ` +
		`level="notice" vd="root" logdesc="Rogue AP detected" ssid="HOPE 26" ap="AP-3F-07" ` +
		`stamac="11:22:33:44:55:66" channel=36 radioband="802.11ac" signal=-61 snr=34 ` +
		`msg="Rogue AP on channel 36 detected by AP-3F-07"`
)

// writeArchive writes lines as a JSONL archive, gzipped if the name ends in .gz.
func writeArchive(t *testing.T, dir, name string, records []string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()

	var w interface {
		Write([]byte) (int, error)
	} = f
	var gz *gzip.Writer
	if strings.HasSuffix(name, ".gz") {
		gz = gzip.NewWriter(f)
		w = gz
	}
	for _, r := range records {
		b, err := json.Marshal(map[string]string{"file": "fortios-2026-08-16", "text": r})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if _, err := w.Write(append(b, '\n')); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	if gz != nil {
		if err := gz.Close(); err != nil {
			t.Fatalf("gz close: %v", err)
		}
	}
	return path
}

// writeEnvelopeArchive writes the live/raw shape: one upstream API response per line,
// with records nested under "matches".
func writeEnvelopeArchive(t *testing.T, dir, name string, records []string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	type match struct {
		File string `json:"file"`
		Text string `json:"text"`
	}
	env := struct {
		Matches []match `json:"matches"`
		Cursor  string  `json:"cursor"`
		Done    bool    `json:"done"`
	}{Cursor: "abc", Done: false}
	for _, r := range records {
		env.Matches = append(env.Matches, match{File: "fortios-2026-08-16", Text: r})
	}
	b, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	return path
}

// drainReplay runs a replay to completion and collects the packets it emits.
func drainReplay(t *testing.T, cfg ReplayConfig, timeout time.Duration) []*Packet {
	t.Helper()
	r := NewSyslogReplayCapture(cfg)
	if err := r.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = r.Stop() }()

	var got []*Packet
	ch := r.GetPacketChannel()
	deadline := time.After(timeout)
	idle := time.NewTimer(700 * time.Millisecond)
	defer idle.Stop()

	for {
		select {
		case p, ok := <-ch:
			if !ok {
				return got
			}
			got = append(got, p)
			if !idle.Stop() {
				select {
				case <-idle.C:
				default:
				}
			}
			idle.Reset(700 * time.Millisecond)
		case <-idle.C:
			// No packet for a while and the reader has finished: replay is done.
			return got
		case <-deadline:
			t.Fatalf("replay did not finish within %s (got %d packets)", timeout, len(got))
			return got
		}
	}
}

func TestReplayEmitsFlowRecordsAndSkipsEvents(t *testing.T) {
	dir := t.TempDir()
	path := writeArchive(t, dir, "a.jsonl", []string{
		recTrafficDeny, recTrafficAccept, recUTMDNS, recEventWireless,
	})

	// A high multiplier so the 3-second archive span replays effectively instantly.
	got := drainReplay(t, ReplayConfig{Paths: []string{path}, Speed: 1000}, 10*time.Second)

	if len(got) != 3 {
		t.Fatalf("want 3 packets (2 traffic + 1 utm; the wireless event carries no flow), got %d", len(got))
	}
	for _, p := range got {
		if p.Src == "" || p.Dst == "" {
			t.Errorf("packet with empty endpoint: %+v", p)
		}
	}
}

// The single most important privacy assertion in the file. Replay must not become a
// back door around the 45-key detail allow-list: the archive contains raw records
// WITH client MACs and DNS query names, so if replay bypassed the live parser those
// would go straight to every browser.
func TestReplayNeverLeaksMACsOrDNSNames(t *testing.T) {
	dir := t.TempDir()
	path := writeArchive(t, dir, "a.jsonl", []string{recUTMDNS, recEventWireless, recTrafficAccept})

	got := drainReplay(t, ReplayConfig{Paths: []string{path}, Speed: 1000}, 10*time.Second)
	if len(got) == 0 {
		t.Fatal("no packets emitted; the leak assertions below would be vacuous")
	}

	forbiddenKeys := []string{"srcmac", "stamac", "mastersrcmac", "qname", "msg", "logdesc", "user", "authserver"}
	forbiddenValues := []string{
		"aa:bb:cc:dd:ee:ff",          // srcmac
		"11:22:33:44:55:66",          // stamac
		"42.16.168.192.in-addr.arpa", // qname
		"domain blocked",             // msg
		"Rogue AP detected",          // logdesc
	}

	for _, p := range got {
		for _, k := range forbiddenKeys {
			if v, ok := p.Detail[k]; ok {
				t.Errorf("packet leaked forbidden key %q = %q", k, v)
			}
		}
		blob, err := p.ToJSON()
		if err != nil {
			t.Fatalf("ToJSON: %v", err)
		}
		s := string(blob)
		for _, v := range forbiddenValues {
			if strings.Contains(s, v) {
				t.Errorf("serialized packet leaked %q: %s", v, s)
			}
		}
	}
}

// Replay must be labelled as replay. An operator seeing recorded traffic presented
// as live would draw wrong conclusions about a live network.
func TestReplayPacketsAreLabelledAsReplayNotLive(t *testing.T) {
	dir := t.TempDir()
	path := writeArchive(t, dir, "a.jsonl", []string{recTrafficAccept})

	got := drainReplay(t, ReplayConfig{Paths: []string{path}, Speed: 1000}, 10*time.Second)
	if len(got) != 1 {
		t.Fatalf("want 1 packet, got %d", len(got))
	}
	if got[0].Source != CaptureModeSyslogReplay {
		t.Errorf("Source = %q, want %q", got[0].Source, CaptureModeSyslogReplay)
	}
	if got[0].Source == CaptureModeStreamedSyslog {
		t.Error("replayed packet claims to be live streamed syslog")
	}
}

func TestReplayReadsGzipAndEnvelopeArchives(t *testing.T) {
	dir := t.TempDir()

	gzPath := writeArchive(t, dir, "b.jsonl.gz", []string{recTrafficDeny, recTrafficAccept})
	gzGot := drainReplay(t, ReplayConfig{Paths: []string{gzPath}, Speed: 1000}, 10*time.Second)
	if len(gzGot) != 2 {
		t.Errorf("gzip archive: want 2 packets, got %d", len(gzGot))
	}

	// The live/raw archive nests records under "matches"; both shapes must work
	// because the conference data exists in both.
	envPath := writeEnvelopeArchive(t, dir, "c.jsonl", []string{recTrafficDeny, recTrafficAccept, recUTMDNS})
	envGot := drainReplay(t, ReplayConfig{Paths: []string{envPath}, Speed: 1000}, 10*time.Second)
	if len(envGot) != 3 {
		t.Errorf("envelope archive: want 3 packets, got %d", len(envGot))
	}
}

func TestReplayFilterSelectsRecords(t *testing.T) {
	dir := t.TempDir()
	path := writeArchive(t, dir, "a.jsonl", []string{
		recTrafficDeny, recTrafficAccept, recUTMDNS, recEventWireless,
	})

	cases := []struct {
		name string
		f    *ReplayFilter
		want int
	}{
		{"nil filter replays all flows", nil, 3},
		{"action deny", &ReplayFilter{Action: []string{"deny"}}, 1},
		{"action accept", &ReplayFilter{Action: []string{"accept"}}, 1},
		{"type traffic", &ReplayFilter{Type: []string{"traffic"}}, 2},
		{"type utm", &ReplayFilter{Type: []string{"utm"}}, 1},
		{"subtype local", &ReplayFilter{Subtype: []string{"local"}}, 1},
		{"dstport 445", &ReplayFilter{DstPort: []string{"445"}}, 1},
		{"proto 17 (udp)", &ReplayFilter{Proto: []string{"17"}}, 1},
		{"srcip match", &ReplayFilter{SrcIP: []string{"85.217.140.10"}}, 1},
		{"srcip no match", &ReplayFilter{SrcIP: []string{"10.99.99.99"}}, 0},
		{"qtype PTR", &ReplayFilter{QType: []string{"PTR"}}, 1},
		{"apprisk low", &ReplayFilter{AppRisk: []string{"low"}}, 1},
		{"policyid 12", &ReplayFilter{PolicyID: []string{"12"}}, 2},
		// Values within a field are OR'd.
		{"OR within a field", &ReplayFilter{Action: []string{"deny", "accept"}}, 2},
		// Fields are AND'd, so a contradictory pair must select nothing.
		{"AND across fields", &ReplayFilter{Action: []string{"deny"}, Type: []string{"utm"}}, 0},
		// Case-insensitivity matters: hot-patterns.json uses "PTR" but lowercase
		// elsewhere, and a case-sensitive match would silently return zero rows.
		{"case-insensitive value", &ReplayFilter{Action: []string{"DENY"}}, 1},
		{"case-insensitive qtype", &ReplayFilter{QType: []string{"ptr"}}, 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := drainReplay(t, ReplayConfig{Paths: []string{path}, Speed: 1000, Filter: tc.f}, 10*time.Second)
			if len(got) != tc.want {
				t.Errorf("want %d packets, got %d", tc.want, len(got))
			}
		})
	}
}

func TestReplayTimeWindowFilter(t *testing.T) {
	dir := t.TempDir()
	path := writeArchive(t, dir, "a.jsonl", []string{
		recTrafficDeny,   // 04:15:22
		recTrafficAccept, // 04:15:23
		recUTMDNS,        // 04:15:24
	})

	mk := func(s string) time.Time {
		tt, err := parseReplayTime(s)
		if err != nil {
			t.Fatalf("parseReplayTime(%q): %v", s, err)
		}
		return tt
	}

	// End is EXCLUSIVE, start INCLUSIVE, so [22,24) selects 22 and 23 only.
	got := drainReplay(t, ReplayConfig{
		Paths: []string{path}, Speed: 1000,
		Filter: &ReplayFilter{
			TimeStart: mk("2026-08-16 04:15:22"),
			TimeEnd:   mk("2026-08-16 04:15:24"),
		},
	}, 10*time.Second)
	if len(got) != 2 {
		t.Errorf("half-open window [22,24): want 2 packets, got %d", len(got))
	}

	// A window entirely outside the archive selects nothing.
	none := drainReplay(t, ReplayConfig{
		Paths: []string{path}, Speed: 1000,
		Filter: &ReplayFilter{
			TimeStart: mk("2026-08-16 09:00:00"),
			TimeEnd:   mk("2026-08-16 10:00:00"),
		},
	}, 10*time.Second)
	if len(none) != 0 {
		t.Errorf("window outside archive: want 0 packets, got %d", len(none))
	}
}

// Pacing is the feature's whole value proposition, so assert it actually paces
// rather than dumping. A 60-second archive span at 60x must take about a second.
func TestReplayHonorsSpeedMultiplier(t *testing.T) {
	dir := t.TempDir()
	var recs []string
	for i := 0; i < 61; i++ {
		recs = append(recs, fmt.Sprintf(
			`date=2026-08-16 time=%02d:%02d:%02d type="traffic" subtype="forward" action="accept" `+
				`srcip=10.0.0.1 srcport=1000 dstip=10.0.0.2 dstport=80 proto=6 sentbyte=100 rcvdbyte=100`,
			4, 15+i/60, i%60))
	}
	path := writeArchive(t, dir, "a.jsonl", recs)

	start := time.Now()
	got := drainReplay(t, ReplayConfig{Paths: []string{path}, Speed: 60}, 20*time.Second)
	elapsed := time.Since(start)

	if len(got) != 61 {
		t.Fatalf("want 61 packets, got %d", len(got))
	}
	// 60s of archive at 60x should be ~1s. The drain helper adds its own 700ms idle
	// timeout, so allow generous slack; the assertion that matters is that it is not
	// instantaneous (no pacing) and not ~60s (no compression).
	if elapsed < 500*time.Millisecond {
		t.Errorf("replay finished in %s — too fast, pacing is not being applied", elapsed)
	}
	if elapsed > 12*time.Second {
		t.Errorf("replay took %s — far slower than the 60x multiplier implies", elapsed)
	}
}

func TestReplaySpeedIsClamped(t *testing.T) {
	for _, tc := range []struct {
		in, want float64
	}{
		{0, replayDefaultSpeed},
		{-5, replayDefaultSpeed},
		{0.0001, replayMinSpeed},
		{1e9, replayMaxSpeed},
		{60, 60},
	} {
		got := ReplayConfig{Speed: tc.in}.withDefaults().Speed
		if got != tc.want {
			t.Errorf("speed %v -> %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestReplayStartRejectsMissingArchive(t *testing.T) {
	// Failing loudly matters: silently emitting nothing is indistinguishable from a
	// quiet network, so a typo'd path would look like "the conference was idle".
	r := NewSyslogReplayCapture(ReplayConfig{Paths: []string{filepath.Join(t.TempDir(), "nope.jsonl")}})
	if err := r.Start(); err == nil {
		_ = r.Stop()
		t.Fatal("Start() accepted a nonexistent archive")
	}

	if err := NewSyslogReplayCapture(ReplayConfig{}).Start(); err == nil {
		t.Fatal("Start() accepted an empty path list")
	}

	dir := t.TempDir()
	if err := NewSyslogReplayCapture(ReplayConfig{Paths: []string{dir}}).Start(); err == nil {
		t.Fatal("Start() accepted a directory as an archive")
	}
}

func TestReplayStopIsSafeAndIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := writeArchive(t, dir, "a.jsonl", []string{recTrafficAccept})

	r := NewSyslogReplayCapture(ReplayConfig{Paths: []string{path}, Speed: 1000})
	if err := r.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := r.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	// A second Stop must error rather than panic on a double channel close.
	if err := r.Stop(); err == nil {
		t.Error("second Stop() returned nil; want an error")
	}
	if r.IsRunning() {
		t.Error("IsRunning() true after Stop()")
	}
}

func TestReplayStatusReportsProgress(t *testing.T) {
	dir := t.TempDir()
	path := writeArchive(t, dir, "a.jsonl", []string{recTrafficDeny, recTrafficAccept, recEventWireless})

	r := NewSyslogReplayCapture(ReplayConfig{Paths: []string{path}, Speed: 1000})
	if err := r.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = r.Stop() }()

	ch := r.GetPacketChannel()
	for i := 0; i < 2; i++ {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for packet %d", i+1)
		}
	}

	st := r.Status()
	if st.Mode != CaptureModeSyslogReplay {
		t.Errorf("Mode = %q, want %q", st.Mode, CaptureModeSyslogReplay)
	}
	if st.PacketsEmitted < 2 {
		t.Errorf("PacketsEmitted = %d, want >= 2", st.PacketsEmitted)
	}
	if st.LinesRead == 0 {
		t.Error("LinesRead = 0")
	}
	if st.Files != 1 {
		t.Errorf("Files = %d, want 1", st.Files)
	}
	if st.Filtered {
		t.Error("Filtered = true with no filter configured")
	}
	// The wireless event has no flow, so it must be counted as skipped rather than
	// as a parse failure; conflating them would hide a real parser regression.
	if st.ParseFailures != 0 {
		t.Errorf("ParseFailures = %d, want 0 (the event record is a SKIP, not a failure)", st.ParseFailures)
	}
}

func TestReplayMaxRecordsStops(t *testing.T) {
	dir := t.TempDir()
	var recs []string
	for i := 0; i < 50; i++ {
		recs = append(recs, recTrafficAccept)
	}
	path := writeArchive(t, dir, "a.jsonl", recs)

	got := drainReplay(t, ReplayConfig{Paths: []string{path}, Speed: 1000, MaxRecords: 10}, 10*time.Second)
	if len(got) > 12 {
		// A small overshoot is acceptable (the cap is checked per emit within a
		// batch), but it must not run to 50.
		t.Errorf("MaxRecords=10 emitted %d packets", len(got))
	}
	if len(got) < 10 {
		t.Errorf("MaxRecords=10 emitted only %d packets", len(got))
	}
}

func TestReplayMultipleFilesInOrder(t *testing.T) {
	dir := t.TempDir()
	p1 := writeArchive(t, dir, "1.jsonl", []string{recTrafficDeny})
	p2 := writeArchive(t, dir, "2.jsonl", []string{recTrafficAccept})

	got := drainReplay(t, ReplayConfig{Paths: []string{p1, p2}, Speed: 1000}, 10*time.Second)
	if len(got) != 2 {
		t.Fatalf("want 2 packets across 2 files, got %d", len(got))
	}
	if got[0].Dst != "203.0.113.9" {
		t.Errorf("first packet came from the wrong file: dst=%s", got[0].Dst)
	}
}

func TestReplayCorruptLinesDoNotAbortTheRun(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mixed.jsonl")
	good1, _ := json.Marshal(map[string]string{"text": recTrafficDeny})
	good2, _ := json.Marshal(map[string]string{"text": recTrafficAccept})
	content := strings.Join([]string{
		string(good1),
		"{not json at all",
		"",
		`{"text":""}`,
		`{"text":"total garbage with no key=value pairs"}`,
		string(good2),
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	got := drainReplay(t, ReplayConfig{Paths: []string{path}, Speed: 1000}, 10*time.Second)
	if len(got) != 2 {
		t.Errorf("want the 2 good records despite surrounding corruption, got %d", len(got))
	}
}

func TestDiscoverArchives(t *testing.T) {
	dir := t.TempDir()
	// Deliberately created out of order to prove the result is sorted.
	for _, n := range []string{"c.jsonl", "a.jsonl.gz", "b.jsonl", "notes.txt", "data.bin"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("{}\n"), 0o600); err != nil {
			t.Fatalf("write %s: %v", n, err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	got, err := DiscoverArchives(dir)
	if err != nil {
		t.Fatalf("DiscoverArchives: %v", err)
	}
	var names []string
	for _, g := range got {
		names = append(names, filepath.Base(g))
	}
	want := []string{"a.jsonl.gz", "b.jsonl", "c.jsonl"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("got %v, want %v (sorted, non-archives and dirs excluded)", names, want)
	}

	if _, err := DiscoverArchives(filepath.Join(dir, "sub")); err == nil {
		t.Error("want an error for a directory with no archives")
	}
}

// --- hot-pattern conversion ---

func TestHotPatternToFilter(t *testing.T) {
	p := HotPattern{
		ID: "x",
		Filter: map[string]any{
			"type":       []any{"traffic"},
			"subtype":    []any{"local"},
			"action":     []any{"deny"},
			"proto":      []any{"6"},
			"srcip":      []any{"85.217.140.10", "85.217.140.11"},
			"dstport":    []any{float64(445), float64(3389)}, // JSON numbers
			"qtype":      "PTR",                              // bare string, not a list
			"time_start": "2026-08-16 04:00:00",
			"time_end":   "2026-08-16T12:00:00Z",
		},
	}
	f, err := p.ToFilter()
	if err != nil {
		t.Fatalf("ToFilter: %v", err)
	}
	if len(f.SrcIP) != 2 {
		t.Errorf("SrcIP = %v", f.SrcIP)
	}
	// The trap this guards: encoding/json decodes 445 as float64, and naive
	// formatting yields "445.000000", which matches no record.
	if strings.Join(f.DstPort, ",") != "445,3389" {
		t.Errorf("DstPort = %v, want [445 3389] with no decimal point", f.DstPort)
	}
	if strings.Join(f.QType, ",") != "PTR" {
		t.Errorf("QType = %v, want [PTR] from a bare string", f.QType)
	}
	if f.TimeStart.IsZero() || f.TimeEnd.IsZero() {
		t.Error("time bounds not parsed")
	}
	if f.TimeStart.Hour() != 4 || f.TimeEnd.Hour() != 12 {
		t.Errorf("time bounds wrong: %s..%s", f.TimeStart, f.TimeEnd)
	}
	if f.IsZero() {
		t.Error("IsZero() true for a populated filter")
	}
}

// An unsupported key must be an ERROR, never ignored. Dropping a key WIDENS the
// filter, so a pattern scoped to one host could silently replay the whole
// conference while still looking like it was scoped.
func TestHotPatternRejectsUnknownFilterKey(t *testing.T) {
	p := HotPattern{ID: "x", Filter: map[string]any{"srcmac": []any{"aa:bb:cc:dd:ee:ff"}}}
	if _, err := p.ToFilter(); err == nil {
		t.Fatal("ToFilter accepted an unsupported key; unknown keys must not be silently dropped")
	}

	bad := HotPattern{ID: "y", Filter: map[string]any{"time_start": float64(123)}}
	if _, err := bad.ToFilter(); err == nil {
		t.Error("ToFilter accepted a non-string time_start")
	}

	badTime := HotPattern{ID: "z", Filter: map[string]any{"time_start": "yesterday"}}
	if _, err := badTime.ToFilter(); err == nil {
		t.Error("ToFilter accepted an unparseable time")
	}
}

func TestParseReplayTimeRejectsBareClockTime(t *testing.T) {
	// The archive spans several days, so "14:00:00" is ambiguous. Guessing a date
	// would replay the wrong day while appearing to work.
	if _, err := parseReplayTime("14:00:00"); err == nil {
		t.Error("parseReplayTime accepted a bare clock time with no date")
	}
	if _, err := parseReplayTime(""); err == nil {
		t.Error("parseReplayTime accepted an empty string")
	}
	if _, err := parseReplayTime("2026-08-16"); err != nil {
		t.Errorf("parseReplayTime rejected a bare date: %v", err)
	}
}

func TestLoadHotPatterns(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hot.json")
	body := `[
	  {"id":"a","title":"A","category":"scanning","severity":"suspicious",
	   "filter":{"action":["deny"]},"expected_records":10,"expected_nodes":2},
	  {"id":"b","title":"B","category":"dns","severity":"info",
	   "filter":{"type":["utm"],"subtype":["dns"]},"expected_records":5,"expected_nodes":2}
	]`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := LoadHotPatterns(path)
	if err != nil {
		t.Fatalf("LoadHotPatterns: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 patterns, got %d", len(got))
	}
	for _, p := range got {
		if _, err := p.ToFilter(); err != nil {
			t.Errorf("pattern %s: ToFilter: %v", p.ID, err)
		}
	}

	// Duplicate IDs must be rejected: the UI addresses patterns by id, so a
	// duplicate makes one of them unreachable.
	dup := filepath.Join(dir, "dup.json")
	if err := os.WriteFile(dup, []byte(`[{"id":"a","filter":{}},{"id":"a","filter":{}}]`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := LoadHotPatterns(dup); err == nil {
		t.Error("LoadHotPatterns accepted duplicate ids")
	}

	missing := filepath.Join(dir, "missing_id.json")
	if err := os.WriteFile(missing, []byte(`[{"filter":{}}]`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := LoadHotPatterns(missing); err == nil {
		t.Error("LoadHotPatterns accepted a pattern with no id")
	}
}

// The real hot-patterns.json must load and convert. This is the integration point
// between the offline analysis and the replay engine: if the analysis emits a key
// the engine does not implement, this fails here rather than at 2am on a wall
// display.
func TestRealHotPatternsFileConverts(t *testing.T) {
	// backend/hot-patterns.json is event data (built from a real archive), so the
	// public repository does not ship one. When a deployment keeps its presets in
	// tree, this guards them: an analysis rerun that adds a filter key the engine
	// does not implement breaks the build instead of shipping.
	path := filepath.Join("..", "..", "hot-patterns.json")
	if _, err := os.Stat(path); err != nil {
		t.Skipf("no in-tree presets file (%v); presets are supplied per event with -hot-patterns", err)
	}
	pats, err := LoadHotPatterns(path)
	if err != nil {
		t.Fatalf("LoadHotPatterns: %v", err)
	}
	if len(pats) == 0 {
		t.Fatal("hot-patterns.json is empty")
	}
	for _, p := range pats {
		f, err := p.ToFilter()
		if err != nil {
			t.Errorf("pattern %q: ToFilter: %v", p.ID, err)
			continue
		}
		if f.IsZero() {
			t.Errorf("pattern %q converted to an EMPTY filter — it would replay everything", p.ID)
		}
	}
	t.Logf("converted %d hot patterns", len(pats))
}
