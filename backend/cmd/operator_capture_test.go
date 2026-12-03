package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A venue box on a tap runs -iface <tap> with lockdown so viewers cannot pick
// sources. Before -lockdown-allow-operator-capture, lockdown also erased the
// operator's own -iface/-pcap and a plain /ws silently showed simulated traffic.
func TestLockdownOperatorSources(t *testing.T) {
	cases := []struct {
		name          string
		allowOperator bool
		iface, pcap   string
		zeek          string
		dumpcap       bool
		wantIface     string
		wantPcap      string
		wantRefused   bool
	}{
		{name: "cloud default clears operator iface", iface: "eth1", wantIface: "", wantRefused: false},
		{name: "cloud default clears operator pcap", pcap: "/data/x.pcap", wantPcap: ""},
		{name: "cloud default refuses dumpcap", dumpcap: true, wantRefused: true},
		{name: "venue keeps operator iface", allowOperator: true, iface: "eth1", wantIface: "eth1"},
		{name: "venue keeps operator pcap", allowOperator: true, pcap: "/data/x.pcap", wantPcap: "/data/x.pcap"},
		{name: "venue allows operator dumpcap", allowOperator: true, dumpcap: true, wantRefused: false},
		{name: "venue still refuses zeek_tcp", allowOperator: true, zeek: ":4777", wantRefused: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			iface, pcap, refused := lockdownOperatorSources(tc.allowOperator, tc.iface, tc.pcap, tc.zeek, tc.dumpcap)
			if iface != tc.wantIface || pcap != tc.wantPcap || refused != tc.wantRefused {
				t.Fatalf("got (%q, %q, %v), want (%q, %q, %v)", iface, pcap, refused, tc.wantIface, tc.wantPcap, tc.wantRefused)
			}
		})
	}
}

func TestSimulatedFallbackAllowed(t *testing.T) {
	if !simulatedFallbackAllowed(false, "real") {
		t.Fatal("development (no lockdown) keeps the old fallback")
	}
	for _, mode := range []string{"real", "pcap_replay", "netflow_v9", "zeek_conn", "streamed_syslog"} {
		if simulatedFallbackAllowed(true, mode) {
			t.Fatalf("lockdown must not fall back to simulation for %s", mode)
		}
	}
}

// End to end: a venue box (lockdown + operator capture) still refuses every
// viewer-supplied selector, including one naming a different interface.
func TestVenueLockdownStillRefusesViewerSelectors(t *testing.T) {
	oldLock, oldAllow, oldIface := *lockdownCaptureSources, *lockdownAllowOperatorCapture, *iface
	*lockdownCaptureSources, *lockdownAllowOperatorCapture, *iface = true, true, "tap0"
	t.Cleanup(func() { *lockdownCaptureSources, *lockdownAllowOperatorCapture, *iface = oldLock, oldAllow, oldIface })

	for _, url := range []string{"/ws?interface=eth0", "/ws?pcap=x", "/ws?zeek_tcp=1", "/ws?netflow=1", "/ws?dumpcap=1"} {
		t.Run(url, func(t *testing.T) {
			w := httptest.NewRecorder()
			NewClientManager().HandleWebSocket(w, httptest.NewRequest("GET", url, nil))
			if w.Code != http.StatusForbidden {
				t.Fatalf("expected 403, got %d (%s)", w.Code, strings.TrimSpace(w.Body.String()))
			}
		})
	}
}

// End to end: when the operator's tap capture cannot start, the viewer gets an
// error, not synthetic packets. A nonexistent interface makes Start fail.
func TestVenueCaptureFailureDoesNotFallBackToSimulation(t *testing.T) {
	oldLock, oldAllow, oldIface := *lockdownCaptureSources, *lockdownAllowOperatorCapture, *iface
	*lockdownCaptureSources, *lockdownAllowOperatorCapture, *iface = true, true, "vibes-no-such-iface0"
	t.Cleanup(func() { *lockdownCaptureSources, *lockdownAllowOperatorCapture, *iface = oldLock, oldAllow, oldIface })

	w := httptest.NewRecorder()
	NewClientManager().HandleWebSocket(w, httptest.NewRequest("GET", "/ws", nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 capture failure, got %d (%s)", w.Code, strings.TrimSpace(w.Body.String()))
	}
	if !strings.Contains(w.Body.String(), "real capture failed") {
		t.Fatalf("body = %q, want a capture-failed message", w.Body.String())
	}
}

func TestParseNetflowListen(t *testing.T) {
	ok := map[string]string{"0.0.0.0:2055": "0.0.0.0", ":2055": "0.0.0.0", "10.0.0.5:9995": "10.0.0.5", "[::]:2055": "::"}
	for in, wantHost := range ok {
		host, port, err := parseNetflowListen(in)
		if err != nil || host != wantHost || port < 1024 {
			t.Fatalf("%q -> (%q, %d, %v)", in, host, port, err)
		}
	}
	for _, bad := range []string{"2055", "0.0.0.0:53", "0.0.0.0:70000", "eth0:2055", "0.0.0.0:abc"} {
		if _, _, err := parseNetflowListen(bad); err == nil {
			t.Fatalf("%q should be rejected", bad)
		}
	}
}

// -netflow-listen makes NetFlow the plain /ws source, like S3 and syslog.
func TestDefaultCaptureSystem_usesNetFlow_whenListenConfigured(t *testing.T) {
	oldS3, oldSyslog, oldNF := *s3ZeekBucket, *syslogEnable, *netflowListen
	*s3ZeekBucket, *syslogEnable, *netflowListen = "", false, "0.0.0.0:2055"
	t.Cleanup(func() { *s3ZeekBucket, *syslogEnable, *netflowListen = oldS3, oldSyslog, oldNF })
	if _, mode := defaultCaptureSystem(); mode != "netflow_v9" {
		t.Fatalf("mode = %q, want netflow_v9", mode)
	}
}
