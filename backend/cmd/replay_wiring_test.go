package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibes-network-visualizer/internal/capture"
)

// These tests cover the REQUEST-HANDLING wiring only. The replay engine itself is
// tested in internal/capture/syslog_replay_test.go, including the privacy
// guarantees. What matters here is the authority split: a client may pick a preset
// and a speed, and nothing else — in particular never a file path and never the
// live NIC.

// withReplayGlobals installs a temporary replay configuration and restores whatever
// was there before. The flags and the resolved archive set are process globals
// (they are written once in main() and read-only afterwards), so a test that
// mutated them without restoring would leak into every later test in the package.
func withReplayGlobals(t *testing.T, paths []string, pats []capture.HotPattern) {
	t.Helper()

	oldPaths, oldPats, oldByID := replayPaths, hotPatterns, hotPatternByID
	oldSpeed, oldMax := *replaySpeedDefault, *replayMaxClientSpeed
	oldActive := activeReplay.Load()

	replayPaths = paths
	hotPatterns = pats
	hotPatternByID = map[string]capture.HotPattern{}
	for _, p := range pats {
		hotPatternByID[p.ID] = p
	}

	t.Cleanup(func() {
		replayPaths, hotPatterns, hotPatternByID = oldPaths, oldPats, oldByID
		*replaySpeedDefault, *replayMaxClientSpeed = oldSpeed, oldMax
		activeReplay.Store(oldActive)
	})
}

// writeArchive drops a minimal one-record archive on disk so Start() has something
// real to open. Using a real file rather than a fake path matters: Start()
// validates every path, so a nonexistent one would fail for the wrong reason and
// the test would pass without exercising the branch it claims to.
func writeArchive(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "fortios-2026-08-16-1155.jsonl")
	rec := `<189>date=2026-08-16 time=11:55:00 devname="FG" devid="FG1" ` +
		`eventtime=1786881300000000000 tz="+0000" logid="0000000013" type="traffic" ` +
		`subtype="forward" level="notice" srcip=10.0.0.9 dstip=10.0.0.10 srcport=44444 ` +
		`dstport=443 proto=6 action="accept" policyid=7 sentbyte=100 rcvdbyte=200`
	line, err := json.Marshal(map[string]string{"file": "x", "text": rec})
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	if err := os.WriteFile(path, append(line, '\n'), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

func samplePatterns() []capture.HotPattern {
	return []capture.HotPattern{
		{
			ID:       "accept-flows",
			Title:    "Accepted forward flows",
			Category: "baseline",
			Severity: "info",
			Filter:   map[string]any{"type": []any{"traffic"}, "action": []any{"accept"}},
		},
		{
			ID:       "deny-flows",
			Title:    "Denied forward flows",
			Category: "baseline",
			Severity: "info",
			Filter:   map[string]any{"type": []any{"traffic"}, "action": []any{"deny"}},
		},
	}
}

// --- the security-relevant refusals ---------------------------------------

// A client naming a server-side file is the worst case: it turns replay into
// arbitrary file disclosure. This must be refused unconditionally, i.e. even on a
// host that was NOT started with -lockdown-capture-sources, because the archive set
// is an operator decision on every host, not a hardening option.
func TestReplayArchivePathParamsAreAlwaysRefused(t *testing.T) {
	withReplayGlobals(t, []string{writeArchive(t)}, samplePatterns())

	oldLockdown := *lockdownCaptureSources
	t.Cleanup(func() { *lockdownCaptureSources = oldLockdown })

	params := []string{
		"replay_dir=/etc",
		"replay_file=/etc/shadow",
		"replay_path=/etc/passwd",
		"replay_paths=/etc/passwd",
		"archive=/root",
		"archive_dir=/root",
		// Case must not be an escape hatch: url.Values is case-sensitive, so a
		// naive Get("replay_file") would sail straight past "?REPLAY_FILE=".
		"REPLAY_FILE=/etc/shadow",
		"Replay_Dir=/etc",
	}

	for _, lockdown := range []bool{false, true} {
		*lockdownCaptureSources = lockdown
		for _, p := range params {
			t.Run(p, func(t *testing.T) {
				manager := NewClientManager()
				req := httptest.NewRequest("GET", "/ws?replay=1&"+p, nil)
				w := httptest.NewRecorder()
				manager.HandleWebSocket(w, req)
				if w.Code != http.StatusForbidden {
					t.Fatalf("lockdown=%v %s: expected 403, got %d (%s)",
						lockdown, p, w.Code, strings.TrimSpace(w.Body.String()))
				}
			})
		}
	}
}

// Replay must not become a way to reach the NIC. Under lockdown, ?interface= is
// refused before anything else happens, and adding replay=1 must not change that.
func TestReplayCannotSmuggleAnInterfaceUnderLockdown(t *testing.T) {
	withReplayGlobals(t, []string{writeArchive(t)}, samplePatterns())

	old := *lockdownCaptureSources
	*lockdownCaptureSources = true
	t.Cleanup(func() { *lockdownCaptureSources = old })

	for _, url := range []string{
		"/ws?replay=1&interface=eth0",
		"/ws?interface=eth0&replay=1",
		"/ws?replay=1&dumpcap=1",
		"/ws?replay=1&netflow=1",
		"/ws?replay=1&pcap=x",
	} {
		t.Run(url, func(t *testing.T) {
			manager := NewClientManager()
			req := httptest.NewRequest("GET", url, nil)
			w := httptest.NewRecorder()
			manager.HandleWebSocket(w, req)
			if w.Code != http.StatusForbidden {
				t.Fatalf("expected 403, got %d (%s)", w.Code, strings.TrimSpace(w.Body.String()))
			}
		})
	}
}

// An unknown preset id must 404, NOT fall through to an empty filter. Falling
// through would replay the entire multi-day archive to a viewer who asked for one
// narrow pattern — the opposite of what they requested, and unbounded.
func TestUnknownPatternIs404NotUnfiltered(t *testing.T) {
	withReplayGlobals(t, []string{writeArchive(t)}, samplePatterns())

	manager := NewClientManager()
	req := httptest.NewRequest("GET", "/ws?replay=1&pattern=does-not-exist", nil)
	w := httptest.NewRecorder()
	manager.HandleWebSocket(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d (%s)", w.Code, strings.TrimSpace(w.Body.String()))
	}
}

// pattern= without replay=1 would otherwise connect the viewer to whatever the
// default source is while they believe they are looking at their chosen pattern.
func TestPatternWithoutReplayIsRejected(t *testing.T) {
	withReplayGlobals(t, []string{writeArchive(t)}, samplePatterns())

	manager := NewClientManager()
	req := httptest.NewRequest("GET", "/ws?pattern=accept-flows", nil)
	w := httptest.NewRecorder()
	manager.HandleWebSocket(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d (%s)", w.Code, strings.TrimSpace(w.Body.String()))
	}
}

// Asking for archive and live at once is ambiguous, and guessing either way risks
// an operator drawing live conclusions from history or vice versa.
func TestReplayAndSyslogTogetherIsRejected(t *testing.T) {
	withReplayGlobals(t, []string{writeArchive(t)}, samplePatterns())

	manager := NewClientManager()
	req := httptest.NewRequest("GET", "/ws?replay=1&syslog=1", nil)
	w := httptest.NewRecorder()
	manager.HandleWebSocket(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d (%s)", w.Code, strings.TrimSpace(w.Body.String()))
	}
}

// A server with no -replay-dir/-replay-file must refuse rather than silently serve
// simulated traffic labelled as a replay.
func TestReplayWithoutConfiguredArchiveIsRejected(t *testing.T) {
	withReplayGlobals(t, nil, nil)

	manager := NewClientManager()
	req := httptest.NewRequest("GET", "/ws?replay=1", nil)
	w := httptest.NewRecorder()
	manager.HandleWebSocket(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d (%s)", w.Code, strings.TrimSpace(w.Body.String()))
	}
}

// --- speed: the one free-form client input --------------------------------

func TestReplaySpeedIsClampedAndValidated(t *testing.T) {
	archive := writeArchive(t)

	tests := []struct {
		name      string
		query     string
		maxSpeed  float64
		wantCode  int // 0 means "accepted" (no error written before upgrade)
		wantSpeed float64
	}{
		{"default when absent", "", 500, 0, 60},
		{"honoured within bounds", "&replay_speed=120", 500, 0, 120},
		{"clamped to server max", "&replay_speed=99999", 500, 0, 500},
		{"exactly at max", "&replay_speed=500", 500, 0, 500},
		{"negative rejected", "&replay_speed=-5", 500, http.StatusBadRequest, 0},
		{"zero rejected", "&replay_speed=0", 500, http.StatusBadRequest, 0},
		{"non-numeric rejected", "&replay_speed=fast", 500, http.StatusBadRequest, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withReplayGlobals(t, []string{archive}, samplePatterns())
			*replayMaxClientSpeed = tt.maxSpeed
			activeReplay.Store(nil)

			manager := NewClientManager()
			req := httptest.NewRequest("GET", "/ws?replay=1"+tt.query, nil)
			w := httptest.NewRecorder()
			manager.HandleWebSocket(w, req)

			if tt.wantCode != 0 {
				if w.Code != tt.wantCode {
					t.Fatalf("expected %d, got %d (%s)", tt.wantCode, w.Code,
						strings.TrimSpace(w.Body.String()))
				}
				if activeReplay.Load() != nil {
					t.Fatal("a rejected request must not have constructed a replay capture")
				}
				return
			}

			rc := activeReplay.Load()
			if rc == nil {
				t.Fatal("expected a replay capture to be constructed")
			}
			defer rc.Stop()
			if got := rc.Status().Speed; got != tt.wantSpeed {
				t.Fatalf("speed: want %v, got %v", tt.wantSpeed, got)
			}
		})
	}
}

// A preset must actually reach the capture as a filter. If it silently did not,
// the UI would look correct while every preset showed identical unfiltered traffic.
func TestPatternProducesAFilteredReplay(t *testing.T) {
	withReplayGlobals(t, []string{writeArchive(t)}, samplePatterns())
	activeReplay.Store(nil)

	manager := NewClientManager()
	req := httptest.NewRequest("GET", "/ws?replay=1&pattern=deny-flows", nil)
	w := httptest.NewRecorder()
	manager.HandleWebSocket(w, req)

	rc := activeReplay.Load()
	if rc == nil {
		t.Fatalf("expected a replay capture; handler said %d (%s)", w.Code,
			strings.TrimSpace(w.Body.String()))
	}
	defer rc.Stop()

	st := rc.Status()
	if !st.Filtered {
		t.Fatal("a preset request must produce a filtered replay, not an unfiltered one")
	}
	if st.Mode != capture.CaptureModeSyslogReplay {
		t.Fatalf("mode: want %q, got %q", capture.CaptureModeSyslogReplay, st.Mode)
	}
}

// Without a preset, replay is legitimately unfiltered — this pins the contrast with
// the test above so a bug that marks everything Filtered=true would be caught.
func TestReplayWithoutPatternIsUnfiltered(t *testing.T) {
	withReplayGlobals(t, []string{writeArchive(t)}, samplePatterns())
	activeReplay.Store(nil)

	manager := NewClientManager()
	req := httptest.NewRequest("GET", "/ws?replay=1", nil)
	w := httptest.NewRecorder()
	manager.HandleWebSocket(w, req)

	rc := activeReplay.Load()
	if rc == nil {
		t.Fatalf("expected a replay capture; handler said %d", w.Code)
	}
	defer rc.Stop()
	if rc.Status().Filtered {
		t.Fatal("no preset was requested, so the replay must be unfiltered")
	}
}

// --- startup resolution ---------------------------------------------------

// resolveReplaySources must reject a bad -hot-patterns file at BOOT. Deferring
// validation to request time means a typo in a preset is discovered by a viewer,
// and an unknown filter key silently WIDENS the filter rather than narrowing it.
func TestResolveReplaySourcesRejectsBadPatternsAtStartup(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "hot-patterns.json")
	body := `[{"id":"x","title":"x","filter":{"not_a_real_key":["v"]}}]`
	if err := os.WriteFile(bad, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	withReplayGlobals(t, nil, nil)
	oldDir, oldFile, oldPats := *replayDir, *replayFile, *hotPatternsFile
	t.Cleanup(func() { *replayDir, *replayFile, *hotPatternsFile = oldDir, oldFile, oldPats })

	*replayDir, *replayFile, *hotPatternsFile = "", "", bad
	replayPaths = nil

	err := resolveReplaySources()
	if err == nil {
		t.Fatal("expected an error for an unknown filter key, got nil")
	}
	if !strings.Contains(err.Error(), "not_a_real_key") {
		t.Fatalf("error should name the offending key, got: %v", err)
	}
}

func TestResolveReplaySourcesFromFileList(t *testing.T) {
	a := writeArchive(t)
	b := writeArchive(t)

	withReplayGlobals(t, nil, nil)
	oldDir, oldFile, oldPats := *replayDir, *replayFile, *hotPatternsFile
	t.Cleanup(func() { *replayDir, *replayFile, *hotPatternsFile = oldDir, oldFile, oldPats })

	// Whitespace and a trailing comma are the shapes a hand-edited systemd unit
	// actually produces; they must not turn into empty paths that fail Start().
	*replayDir, *replayFile, *hotPatternsFile = "", a+" , "+b+",", ""
	replayPaths = nil

	if err := resolveReplaySources(); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(replayPaths) != 2 || replayPaths[0] != a || replayPaths[1] != b {
		t.Fatalf("want [%s %s], got %v", a, b, replayPaths)
	}
}

func TestResolveReplaySourcesRejectsMissingDir(t *testing.T) {
	withReplayGlobals(t, nil, nil)
	oldDir, oldFile, oldPats := *replayDir, *replayFile, *hotPatternsFile
	t.Cleanup(func() { *replayDir, *replayFile, *hotPatternsFile = oldDir, oldFile, oldPats })

	*replayDir, *replayFile, *hotPatternsFile = filepath.Join(t.TempDir(), "nope"), "", ""
	replayPaths = nil

	if err := resolveReplaySources(); err == nil {
		t.Fatal("expected an error for a nonexistent -replay-dir")
	}
}

// No flags at all must leave replay simply unavailable — not error, since replay is
// opt-in and the live-syslog deployment does not use it.
func TestResolveReplaySourcesIsANoopWhenUnconfigured(t *testing.T) {
	withReplayGlobals(t, nil, nil)
	oldDir, oldFile, oldPats := *replayDir, *replayFile, *hotPatternsFile
	t.Cleanup(func() { *replayDir, *replayFile, *hotPatternsFile = oldDir, oldFile, oldPats })

	*replayDir, *replayFile, *hotPatternsFile = "", "", ""
	replayPaths = nil

	if err := resolveReplaySources(); err != nil {
		t.Fatalf("unconfigured replay must not be an error, got: %v", err)
	}
	if len(replayPaths) != 0 || len(hotPatterns) != 0 {
		t.Fatalf("expected nothing configured, got %d paths / %d patterns",
			len(replayPaths), len(hotPatterns))
	}
}

// --- the API surface ------------------------------------------------------

// /api/replay/status must not disclose the server's directory layout. The host is
// public and unauthenticated, so an absolute archive path in a JSON response is a
// free filesystem hint.
func TestReplayStatusDoesNotLeakArchivePaths(t *testing.T) {
	archive := writeArchive(t)
	withReplayGlobals(t, []string{archive}, samplePatterns())

	rc := capture.NewSyslogReplayCapture(capture.ReplayConfig{Paths: []string{archive}})
	if err := rc.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer rc.Stop()
	activeReplay.Store(rc)

	body := invokeReplayHandler(t, "/api/replay/status")

	dir := filepath.Dir(archive)
	if strings.Contains(body, dir) {
		t.Fatalf("response leaked the archive directory %q:\n%s", dir, body)
	}
	// The base name is fine and useful (it names the archive window); the point is
	// that it must be a base name and nothing more.
	if strings.Contains(body, archive) {
		t.Fatalf("response leaked the full archive path:\n%s", body)
	}
}

// An absent menu must marshal as [] rather than null, or a UI iterating the list
// crashes on a deployment that simply has no presets configured.
func TestPatternsEndpointReturnsEmptyArrayNotNull(t *testing.T) {
	withReplayGlobals(t, nil, nil)

	body := invokeReplayHandler(t, "/api/replay/patterns")

	var resp struct {
		Available bool              `json:"available"`
		Patterns  []json.RawMessage `json:"patterns"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("unmarshal %q: %v", body, err)
	}
	if resp.Available {
		t.Fatal("available must be false with no archive configured")
	}
	if !strings.Contains(body, `"patterns":[]`) {
		t.Fatalf("patterns must serialise as [], got:\n%s", body)
	}
}

func TestPatternsEndpointListsLoadedPresets(t *testing.T) {
	withReplayGlobals(t, []string{writeArchive(t)}, samplePatterns())

	body := invokeReplayHandler(t, "/api/replay/patterns")

	var resp struct {
		Available    bool                 `json:"available"`
		ArchiveFiles int                  `json:"archive_files"`
		Patterns     []capture.HotPattern `json:"patterns"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !resp.Available || resp.ArchiveFiles != 1 {
		t.Fatalf("want available with 1 file, got %v / %d", resp.Available, resp.ArchiveFiles)
	}
	if len(resp.Patterns) != 2 || resp.Patterns[0].ID != "accept-flows" {
		t.Fatalf("unexpected preset list: %+v", resp.Patterns)
	}
}

// invokeReplayHandler builds a fresh mux with just the replay endpoints so the test
// does not depend on main()'s global http.DefaultServeMux, which cannot have the
// same pattern registered twice across tests.
func invokeReplayHandler(t *testing.T, path string) string {
	t.Helper()

	mux := http.NewServeMux()
	registerReplayEndpoints(mux)

	req := httptest.NewRequest("GET", path, nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("%s: expected 200, got %d (%s)", path, w.Code, strings.TrimSpace(w.Body.String()))
	}
	return w.Body.String()
}

// TestSyslogIngestIsStartedAlongsideReplay guards a regression that reached
// production: the commit adding archive replay pasted the resolveReplaySources()
// call *over* the `if *syslogEnable { startSyslogIngest() }` block in main()
// instead of beside it. Both survived code review because each looks correct in
// isolation, the binary still booted, replay worked, and the only symptom was a
// log line reading "poller is stopped — start the server with -syslog-enable" on
// a host whose ExecStart did in fact pass -syslog-enable. Live capture was dead
// for as long as that binary ran, and with it the S3 archiver that produces the
// very archive replay reads.
//
// There is no seam to unit-test main()'s body, so this asserts on the source: the
// call must exist, and it must be reachable from main() rather than only defined.
// A source-level assertion is unusual, and it is the right tool here — the failure
// mode is "correct function, never called", which no amount of testing the
// function itself can catch.
func TestSyslogIngestIsStartedAlongsideReplay(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	text := string(src)

	const call = "startSyslogIngest()"
	if !strings.Contains(text, "func startSyslogIngest()") {
		t.Fatal("startSyslogIngest is gone entirely; if it was renamed, update this test")
	}

	// Count real call sites: every occurrence of the name followed by "()" that is
	// not the declaration itself. Position relative to the declaration proves
	// nothing (the helper is defined above main() in this file).
	if strings.Count(text, call)-strings.Count(text, "func "+call) < 1 {
		t.Error("startSyslogIngest() is defined but never called: -syslog-enable will " +
			"be accepted and silently do nothing, killing live capture and S3 archiving")
	}

	mainAt := strings.Index(text, "\nfunc main()")
	if mainAt < 0 {
		t.Fatal("cannot locate func main()")
	}
	body := text[mainAt:]
	if !strings.Contains(body, call) {
		t.Error("startSyslogIngest() is not called from main(); it must run at boot, " +
			"not only from a helper that main() may or may not reach")
	}

	// The poller and the replay resolve are independent sources. If a future edit
	// replaces one with the other again, this is the assertion that fires.
	if !strings.Contains(body, "resolveReplaySources()") {
		t.Error("resolveReplaySources() is not called from main(); replay would be " +
			"configured but never resolved")
	}
}

// TestReplayEndpointsSendJSONContentType guards a bug that only manifests in a
// browser. Both replay handlers wrote their body with json.NewEncoder without
// setting Content-Type, so net/http sniffed the payload and labelled it
// "text/plain; charset=utf-8". curl does not care, so every command-line check
// passed and the endpoint looked healthy. But this host also sends
// X-Content-Type-Options: nosniff, and under that header a browser is entitled to
// refuse to treat a text/plain body as JSON — which is exactly the "API endpoint
// failure" the picker would report while curl showed a perfectly good 200.
func TestReplayEndpointsSendJSONContentType(t *testing.T) {
	withReplayGlobals(t, []string{"/tmp/does-not-matter.jsonl"}, []capture.HotPattern{
		{ID: "p1", Title: "one"},
	})

	for _, path := range []string{"/api/replay/patterns", "/api/replay/status"} {
		mux := http.NewServeMux()
		registerReplayEndpoints(mux)

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

		if rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", path, rec.Code)
			continue
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json" {
			t.Errorf("%s: Content-Type = %q, want application/json "+
				"(a sniffed text/plain is unparseable under nosniff)", path, got)
		}
		// The body must still actually be JSON — a correct header on a broken body
		// would be a worse failure than the one this test was written for.
		var anyJSON map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &anyJSON); err != nil {
			t.Errorf("%s: body is not valid JSON: %v", path, err)
		}
	}
}
