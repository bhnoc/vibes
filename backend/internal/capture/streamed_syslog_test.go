package capture

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A real record captured live from https://noc.hope.net/api/hunt on 2026-08-16.
const sampleFortiOSTraffic = `<189>date=2026-08-16 time=11:42:13 devname="hope26-core" devid="FGT90GTK23006413" eventtime=1786880533560587094 tz="+0000" logid="0000000013" type="traffic" subtype="forward" level="notice" vd="root" srcip=192.168.66.35 srcport=16393 srcintf="HOPE 26" dstip=192.168.1.40 dstport=16393 dstintf="lan" srccountry="Reserved" dstcountry="Reserved" sessionid=11338207 proto=17 action="deny" service="udp/16393" duration=0 sentbyte=0 rcvdbyte=0 sentpkt=0 rcvdpkt=0 crscore=30 crlevel="high" srcmac="02:00:5e:00:00:01" msg="Connection Failed"`

// More real records captured live on 2026-08-16, one per observed skip/parse bucket.
// A 2000-record live sample bucketed as: 1611 flows parsed, 346 event records with no
// endpoints at all, 36 wireless records carrying srcip but no dstip, 7 event/system
// records — and ZERO type=traffic or type=utm records that failed to parse.
const (
	// type=event/wireless with neither srcip nor dstip: radio-level state, no flow.
	sampleFortiOSWirelessEvent = `<189>date=2026-08-16 time=12:39:19 devname="hope26-core" devid="FGT90GTK23006413" eventtime=1786883959109293675 tz="+0000" logid="0104043563" type="event" subtype="wireless" level="notice" vd="root" logdesc="Rogue AP detected" ssid="N/A" bssid="02:00:5e:00:00:02" aptype=0 rate=286 radioband="11AXGHE20" channel=11 action="rogue-ap-detected" manuf="N/A" security="WPA2 Personal" encryption="AES" signal=-77 noise=-95 live=7 age=0 onwire="no" detectionmethod="N/A" stamac="N/A" apscan="N/A" sndetected="FP231K5N2509D6QW" radioiddetected=0 stacount=0 snclosest="FP231K5N2509D6QW" radioidclosest=0 apstatus=0 msg="AP  02:00:5e:00:00:02 chan 11 live 7"`

	// type=event/wireless carrying srcip but NO dstip: here srcip is the station's own
	// newly-detected address, not one end of a conversation. There is no destination to
	// draw an edge to, so this is a correct skip and not a truncated flow record.
	sampleFortiOSWirelessClientIP = `<189>date=2026-08-16 time=12:38:40 devname="hope26-core" devid="FGT90GTK23006413" eventtime=1786883920148263664 tz="+0000" logid="0104043579" type="event" subtype="wireless" level="notice" vd="root" logdesc="Wireless client IP assigned" sn="FP231K5N2509D6VQ" ap="Mezzanine outside door" vap="HOPE 26" ssid="HOPE 26" trafficmode="tunnel" radioid=1 user="N/A" group="N/A" stamac="02:00:5e:00:00:03" authserver="N/A" srcip=192.168.64.33 channel=1 radioband="802.11ax,n,g-only (2G)" signal=-45 snr=50 security="WPA3 SAE" encryption="AES" action="client-ip-detected" reason="Reserved 0" mpsk="N/A" msg="Client 02:00:5e:00:00:03 had an IP address detected (by SAVE packets)."`

	// type=event/system: a device log line with no network flow whatsoever.
	sampleFortiOSSystemEvent = `<190>date=2026-08-16 time=12:38:11 devname="hope26-core" devid="FGT90GTK23006413" eventtime=1786883890874778189 tz="+0000" logid="0100022053" type="event" subtype="system" level="information" vd="root" logdesc="Startup validation of IPAM addresses was completed" msg="Validation of all auto-assigned IP addresses is complete"`

	// type=traffic/local ICMP: a REAL flow that legitimately has no srcport/dstport.
	// Zero ports must not be mistaken for a parse failure — this one must emit a packet.
	sampleFortiOSICMPLocal = `<189>date=2026-08-16 time=12:39:36 devname="hope26-core" devid="FGT90GTK23006413" eventtime=1786883975447517806 tz="+0000" logid="0001000014" type="traffic" subtype="local" level="notice" vd="root" srcip=192.168.0.2 srcname="ap-0001" identifier=18889 srcintf="lan" srcintfrole="lan" dstip=192.168.3.254 dstintf="root" dstintfrole="undefined" srccountry="Reserved" dstcountry="Reserved" sessionid=11358536 proto=1 action="accept" policyid=0 policytype="local-in-policy" service="PING" trandisp="noop" app="PING" duration=60 sentbyte=84 rcvdbyte=84 sentpkt=1 rcvdpkt=1 srchwvendor="eero" devtype="Network Generic" mastersrcmac="02:00:5e:00:00:04" srcmac="02:00:5e:00:00:04" srcserver=0`
)

func TestParseFortiOSFields(t *testing.T) {
	tests := []struct {
		name   string
		line   string
		want   map[string]string // subset that must match exactly
		absent []string
	}{
		{
			name: "quoted value containing a space",
			line: sampleFortiOSTraffic,
			want: map[string]string{
				"srcintf": "HOPE 26",
				"devname": "hope26-core",
				"msg":     "Connection Failed",
				"srcip":   "192.168.66.35",
				"proto":   "17",
			},
		},
		{
			name: "syslog priority stripped and date/time kept",
			line: sampleFortiOSTraffic,
			want: map[string]string{
				"date": "2026-08-16",
				"time": "11:42:13",
				"tz":   "+0000",
			},
		},
		{
			name: "multiple multi-word quoted values",
			line: `type="event" ssid="Social Media" manuf="Ruckus Wireless" security="OPEN" msg="AP Social Media chan 11 live 9"`,
			want: map[string]string{
				"ssid":     "Social Media",
				"manuf":    "Ruckus Wireless",
				"security": "OPEN",
				"msg":      "AP Social Media chan 11 live 9",
			},
		},
		{
			name: "empty quoted value",
			line: `srcip=10.0.0.1 msg="" dstip=10.0.0.2`,
			want: map[string]string{"msg": "", "srcip": "10.0.0.1", "dstip": "10.0.0.2"},
		},
		{
			name: "escaped quote inside quoted value",
			line: `msg="said \"hi\" loudly" srcip=10.0.0.1`,
			want: map[string]string{"msg": `said "hi" loudly`, "srcip": "10.0.0.1"},
		},
		{
			name: "truncated unterminated quote yields what was read",
			line: `srcip=10.0.0.1 srcintf="HOPE 2`,
			want: map[string]string{"srcip": "10.0.0.1", "srcintf": "HOPE 2"},
		},
		{
			name:   "bare token without equals is skipped",
			line:   `srcip=10.0.0.1 GARBAGE dstip=10.0.0.2`,
			want:   map[string]string{"srcip": "10.0.0.1", "dstip": "10.0.0.2"},
			absent: []string{"GARBAGE"},
		},
		{
			name: "extra whitespace between pairs",
			line: `srcip=10.0.0.1    dstip=10.0.0.2`,
			want: map[string]string{"srcip": "10.0.0.1", "dstip": "10.0.0.2"},
		},
		{
			name: "empty line",
			line: "",
			want: map[string]string{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseFortiOSFields(tc.line)
			for k, want := range tc.want {
				v, ok := got[k]
				if !ok {
					t.Errorf("field %q missing (got %d fields)", k, len(got))
					continue
				}
				if v != want {
					t.Errorf("field %q = %q, want %q", k, v, want)
				}
			}
			for _, k := range tc.absent {
				if _, ok := got[k]; ok {
					t.Errorf("field %q should be absent, got %q", k, got[k])
				}
			}
		})
	}
}

func TestParseFortiOSLine(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		wantNil  bool
		src      string
		dst      string
		srcPort  int
		dstPort  int
		size     int
		protocol string
	}{
		{
			name: "real deny record uses size floor", line: sampleFortiOSTraffic,
			src: "192.168.66.35", dst: "192.168.1.40",
			srcPort: 16393, dstPort: 16393,
			size: syslogMinSize, protocol: ProtocolUDP,
		},
		{
			// Real ICMP flow: no srcport/dstport upstream at all, but a genuine
			// conversation that must still be drawn.
			name: "real icmp local record has no ports but still emits", line: sampleFortiOSICMPLocal,
			src: "192.168.0.2", dst: "192.168.3.254",
			srcPort: 0, dstPort: 0,
			size: 168, protocol: ProtocolICMP,
		},
		{
			name: "tcp with byte counts summed",
			line: `srcip=10.1.1.5 srcport=443 dstip=10.2.2.9 dstport=51000 proto=6 sentbyte=1200 rcvdbyte=340`,
			src:  "10.1.1.5", dst: "10.2.2.9", srcPort: 443, dstPort: 51000,
			size: 1540, protocol: ProtocolTCP,
		},
		{
			name: "icmp proto 1",
			line: `srcip=10.1.1.5 dstip=10.2.2.9 proto=1 sentbyte=64 rcvdbyte=0`,
			src:  "10.1.1.5", dst: "10.2.2.9", size: 64, protocol: ProtocolICMP,
		},
		{
			name: "unknown proto maps to OTHER",
			line: `srcip=10.1.1.5 dstip=10.2.2.9 proto=47 sentbyte=10 rcvdbyte=10`,
			src:  "10.1.1.5", dst: "10.2.2.9", size: 20, protocol: ProtocolOther,
		},
		{
			name: "missing proto maps to OTHER",
			line: `srcip=10.1.1.5 dstip=10.2.2.9 sentbyte=5 rcvdbyte=5`,
			src:  "10.1.1.5", dst: "10.2.2.9", size: 10, protocol: ProtocolOther,
		},
		{
			name: "missing ports default to zero",
			line: `srcip=10.1.1.5 dstip=10.2.2.9 proto=6 sentbyte=100 rcvdbyte=0`,
			src:  "10.1.1.5", dst: "10.2.2.9", srcPort: 0, dstPort: 0,
			size: 100, protocol: ProtocolTCP,
		},
		{
			name: "non-numeric byte counts fall back to floor",
			line: `srcip=10.1.1.5 dstip=10.2.2.9 proto=6 sentbyte=abc rcvdbyte=`,
			src:  "10.1.1.5", dst: "10.2.2.9", size: syslogMinSize, protocol: ProtocolTCP,
		},
		{
			// Wireless/event records carry no flow endpoints — nothing to draw.
			name:    "event record without srcip/dstip is skipped",
			line:    `<189>date=2026-08-16 time=11:54:49 type="event" subtype="wireless" logdesc="Rogue AP detected" ssid="Social Media" signal=-84`,
			wantNil: true,
		},
		{name: "missing dstip is skipped", line: `srcip=10.1.1.5 proto=6`, wantNil: true},
		{name: "missing srcip is skipped", line: `dstip=10.1.1.5 proto=6`, wantNil: true},
		{name: "empty line is skipped", line: ``, wantNil: true},
		{name: "garbage line is skipped", line: `not a syslog record at all`, wantNil: true},
		{name: "truncated mid-key is skipped", line: `<189>date=2026-08-16 time=11:42:13 srci`, wantNil: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseFortiOSLine(tc.line)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("expected nil packet, got %+v", got)
				}
				return
			}
			if got == nil {
				t.Fatal("expected a packet, got nil")
			}
			if got.Src != tc.src || got.Dst != tc.dst {
				t.Errorf("src/dst = %s/%s, want %s/%s", got.Src, got.Dst, tc.src, tc.dst)
			}
			if got.SrcPort != tc.srcPort || got.DstPort != tc.dstPort {
				t.Errorf("ports = %d/%d, want %d/%d", got.SrcPort, got.DstPort, tc.srcPort, tc.dstPort)
			}
			if got.Size != tc.size {
				t.Errorf("size = %d, want %d", got.Size, tc.size)
			}
			if got.Protocol != tc.protocol {
				t.Errorf("protocol = %q, want %q", got.Protocol, tc.protocol)
			}
			if got.Type != "packet" {
				t.Errorf("type = %q, want %q", got.Type, "packet")
			}
			if got.Source != CaptureModeStreamedSyslog {
				t.Errorf("source = %q, want %q", got.Source, CaptureModeStreamedSyslog)
			}
			if got.Size <= 0 {
				t.Error("size must be nonzero so the packet is visible in the renderer")
			}
		})
	}
}

// TestClassifyFortiOSLine pins the distinction between "not traffic" (a correct skip)
// and "malformed" (real data loss). All non-synthetic cases are records sampled live
// from the HOPE-26 NOC on 2026-08-16.
func TestClassifyFortiOSLine(t *testing.T) {
	tests := []struct {
		name       string
		line       string
		want       syslogOutcome
		wantPacket bool
	}{
		{
			name: "real traffic flow emits a packet",
			line: sampleFortiOSTraffic, want: syslogOutcomePacket, wantPacket: true,
		},
		{
			name: "real icmp flow with no ports emits a packet",
			line: sampleFortiOSICMPLocal, want: syslogOutcomePacket, wantPacket: true,
		},
		{
			name: "real rogue-AP event is skipped, not a failure",
			line: sampleFortiOSWirelessEvent, want: syslogOutcomeSkipped,
		},
		{
			// The subtle one: srcip IS present, so a naive check would call this a
			// truncated flow record. It is a station address with no peer — a real skip.
			name: "real wireless client-ip event with srcip but no dstip is skipped",
			line: sampleFortiOSWirelessClientIP, want: syslogOutcomeSkipped,
		},
		{
			name: "real event/system record is skipped",
			line: sampleFortiOSSystemEvent, want: syslogOutcomeSkipped,
		},
		{
			// A flow-bearing log type missing an endpoint is genuine breakage: upstream
			// always sends both for traffic/utm, so this must alarm rather than hide.
			name: "traffic record missing dstip is malformed",
			line: `type="traffic" subtype="forward" srcip=10.0.0.1 srcport=53 proto=17`,
			want: syslogOutcomeMalformed,
		},
		{
			name: "utm record missing srcip is malformed",
			line: `type="utm" subtype="dns" dstip=96.45.45.45 dstport=53 proto=17`,
			want: syslogOutcomeMalformed,
		},
		{
			// No type at all and no endpoints: assume it meant to be a flow so a future
			// upstream format change surfaces instead of being silently skipped.
			name: "untyped record with no endpoints is malformed",
			line: `logid="0000000013" action="deny" service="udp/16393"`,
			want: syslogOutcomeMalformed,
		},
		{name: "no key=value pairs is malformed", line: `not a syslog record at all`, want: syslogOutcomeMalformed},
		{name: "empty line is malformed", line: ``, want: syslogOutcomeMalformed},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, outcome := classifyFortiOSLine(tc.line)
			if outcome != tc.want {
				t.Errorf("outcome = %d, want %d", outcome, tc.want)
			}
			if (got != nil) != tc.wantPacket {
				t.Errorf("packet != nil = %v, want %v", got != nil, tc.wantPacket)
			}
			// ParseFortiOSLine must stay consistent with the classifier.
			if p := ParseFortiOSLine(tc.line); (p != nil) != tc.wantPacket {
				t.Errorf("ParseFortiOSLine disagrees: nil = %v", p == nil)
			}
		})
	}
}

func TestEventTimeToUnixMS(t *testing.T) {
	// 2026-08-16T11:42:13.560Z, the eventtime from the live sample record.
	const wantMS = int64(1786880533560)

	tests := []struct {
		name   string
		in     string
		want   int64
		wantOK bool
	}{
		{name: "nanoseconds (HOPE-26 FortiGate)", in: "1786880533560587094", want: wantMS, wantOK: true},
		{name: "microseconds", in: "1786880533560587", want: wantMS, wantOK: true},
		{name: "milliseconds", in: "1786880533560", want: wantMS, wantOK: true},
		{name: "seconds", in: "1786880533", want: 1786880533000, wantOK: true},
		{name: "empty", in: "", wantOK: false},
		{name: "non-numeric", in: "abc", wantOK: false},
		{name: "zero", in: "0", wantOK: false},
		{name: "negative", in: "-5", wantOK: false},
		// Absurd magnitudes must be rejected outright rather than producing a
		// year-56000 or 1970 timestamp.
		{name: "absurdly large is rejected", in: "999999999999999999999", wantOK: false},
		{name: "tiny value is rejected", in: "5", wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := eventTimeToUnixMS(tc.in)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (got %d)", ok, tc.wantOK, got)
			}
			if ok && got != tc.want {
				t.Errorf("ms = %d (%s), want %d (%s)",
					got, time.UnixMilli(got).UTC(), tc.want, time.UnixMilli(tc.want).UTC())
			}
		})
	}
}

func TestFortiOSTimestampMS(t *testing.T) {
	t.Run("prefers eventtime and is sane", func(t *testing.T) {
		p := ParseFortiOSLine(sampleFortiOSTraffic)
		if p == nil {
			t.Fatal("parse failed")
		}
		want := int64(1786880533560)
		if p.Timestamp != want {
			t.Errorf("timestamp = %d (%s), want %d (%s)",
				p.Timestamp, time.UnixMilli(p.Timestamp).UTC(), want, time.UnixMilli(want).UTC())
		}
		// Guard against the classic unit-conversion blowups.
		y := time.UnixMilli(p.Timestamp).UTC().Year()
		if y < 2000 || y > 2100 {
			t.Errorf("timestamp year %d is out of any sane range", y)
		}
	})

	t.Run("falls back to date+time+tz when eventtime absent", func(t *testing.T) {
		f := parseFortiOSFields(`date=2026-08-16 time=11:42:13 tz="+0000" srcip=1.1.1.1 dstip=2.2.2.2`)
		got := fortiOSTimestampMS(f)
		want := time.Date(2026, 8, 16, 11, 42, 13, 0, time.UTC).UnixMilli()
		if got != want {
			t.Errorf("ms = %d (%s), want %d", got, time.UnixMilli(got).UTC(), want)
		}
	})

	t.Run("honours a non-UTC tz offset", func(t *testing.T) {
		f := parseFortiOSFields(`date=2026-08-16 time=11:42:13 tz="-0400"`)
		got := fortiOSTimestampMS(f)
		want := time.Date(2026, 8, 16, 15, 42, 13, 0, time.UTC).UnixMilli()
		if got != want {
			t.Errorf("ms = %d (%s), want %d (%s)",
				got, time.UnixMilli(got).UTC(), want, time.UnixMilli(want).UTC())
		}
	})

	t.Run("falls back to now when nothing parseable", func(t *testing.T) {
		before := time.Now().UnixMilli()
		got := fortiOSTimestampMS(parseFortiOSFields(`srcip=1.1.1.1 dstip=2.2.2.2`))
		after := time.Now().UnixMilli()
		if got < before || got > after {
			t.Errorf("expected current time in [%d,%d], got %d", before, after, got)
		}
	})

	t.Run("bad eventtime falls through to date+time", func(t *testing.T) {
		f := parseFortiOSFields(`eventtime=0 date=2026-08-16 time=11:42:13 tz="+0000"`)
		want := time.Date(2026, 8, 16, 11, 42, 13, 0, time.UTC).UnixMilli()
		if got := fortiOSTimestampMS(f); got != want {
			t.Errorf("ms = %d, want %d", got, want)
		}
	})
}

func TestSyslogCursorCodec(t *testing.T) {
	// The exact cursor string returned live by the upstream on 2026-08-16.
	const live = "eyJmIjoiZm9ydGlvcy0yMDI2LTA4LTE2IiwibyI6MzQzOTExNzI0fQ"

	t.Run("decodes a real upstream cursor", func(t *testing.T) {
		c, err := decodeSyslogCursor(live)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		if c.File != "fortios-2026-08-16" || c.Offset != 343911724 {
			t.Errorf("got %+v", c)
		}
	})

	t.Run("round trips", func(t *testing.T) {
		in := syslogCursor{File: "fortios-2026-08-16", Offset: 12345}
		out, err := decodeSyslogCursor(encodeSyslogCursor(in))
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		if out != in {
			t.Errorf("got %+v, want %+v", out, in)
		}
	})

	t.Run("rejects bad input", func(t *testing.T) {
		for _, s := range []string{"", "!!!not base64!!!", base64.RawURLEncoding.EncodeToString([]byte("{not json")), base64.RawURLEncoding.EncodeToString([]byte(`{"o":5}`))} {
			if _, err := decodeSyslogCursor(s); err == nil {
				t.Errorf("expected error for %q", s)
			}
		}
	})

	// A cold-start cursor carries d:"b" (backward) and points at the OLDEST record
	// returned; reusing it verbatim walks backward through history forever.
	t.Run("forwardCursor advances past a cold-start page", func(t *testing.T) {
		cold := syslogCursor{File: "f1", Offset: 1000, Direction: "b"}
		got := forwardCursor(cold, 250)
		want := syslogCursor{File: "f1", Offset: 1250}
		if got != want {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})

	t.Run("forwardCursor leaves an already-forward cursor alone", func(t *testing.T) {
		fwd := syslogCursor{File: "f1", Offset: 1000}
		if got := forwardCursor(fwd, 250); got != fwd {
			t.Errorf("got %+v, want %+v", got, fwd)
		}
	})
}

// --- pacer ---

func TestSyslogPacer(t *testing.T) {
	mkPackets := func(n int) []*Packet {
		out := make([]*Packet, n)
		for i := range out {
			out[i] = &Packet{Type: "packet", Src: "1.1.1.1", Dst: "2.2.2.2", Size: 64}
		}
		return out
	}

	t.Run("burst is metered out across the interval, not all at once", func(t *testing.T) {
		m := NewSyslogManager(SyslogConfig{Interval: 4 * time.Second})
		m.bufferPackets(mkPackets(500))

		ticks := m.ticksPerInterval() // 4s / 50ms = 80
		first := m.takeBatch(ticks)
		if len(first) == 500 {
			t.Fatal("pacer released the whole burst at once — this strobes the renderer")
		}
		want := 500 / ticks
		if len(first) != want {
			t.Errorf("first batch = %d, want %d (buffer/ticks)", len(first), want)
		}

		// Draining tick by tick must eventually release everything with no loss.
		total := len(first)
		for i := 0; i < ticks*4 && total < 500; i++ {
			total += len(m.takeBatch(ticks))
		}
		if total != 500 {
			t.Errorf("released %d of 500 packets", total)
		}
		if m.Status().Buffered != 0 {
			t.Errorf("buffer not drained: %d left", m.Status().Buffered)
		}
	})

	t.Run("underrun releases what exists and never fabricates packets", func(t *testing.T) {
		m := NewSyslogManager(SyslogConfig{Interval: 4 * time.Second})
		ticks := m.ticksPerInterval()

		// Empty buffer: nothing at all, no synthetic filler.
		if got := m.takeBatch(ticks); len(got) != 0 {
			t.Fatalf("empty buffer released %d packets — must never invent data", len(got))
		}

		// Fewer packets than ticks: still drains one per tick rather than stalling.
		m.bufferPackets(mkPackets(3))
		total := 0
		for i := 0; i < 10; i++ {
			total += len(m.takeBatch(ticks))
		}
		if total != 3 {
			t.Errorf("released %d, want exactly the 3 buffered", total)
		}
	})

	t.Run("overrun bounds the buffer and drops oldest", func(t *testing.T) {
		m := NewSyslogManager(SyslogConfig{Interval: 4 * time.Second})

		// Tag packets so we can prove the OLDEST were the ones dropped.
		over := syslogPacerBufferMax + 500
		pkts := make([]*Packet, over)
		for i := range pkts {
			pkts[i] = &Packet{Type: "packet", Src: fmt.Sprintf("10.0.0.%d", i), Size: 64}
		}
		m.bufferPackets(pkts)

		st := m.Status()
		if st.Buffered != syslogPacerBufferMax {
			t.Errorf("buffered = %d, want cap %d", st.Buffered, syslogPacerBufferMax)
		}
		if st.PacketsDropped != uint64(over-syslogPacerBufferMax) {
			t.Errorf("dropped = %d, want %d", st.PacketsDropped, over-syslogPacerBufferMax)
		}
		// The first surviving packet must be the one right after the dropped prefix.
		batch := m.takeBatch(1)
		if len(batch) == 0 {
			t.Fatal("no packets survived")
		}
		wantSrc := fmt.Sprintf("10.0.0.%d", over-syslogPacerBufferMax)
		if batch[0].Src != wantSrc {
			t.Errorf("oldest surviving src = %q, want %q (oldest should be dropped)", batch[0].Src, wantSrc)
		}
	})

	t.Run("repeated bursts stay bounded", func(t *testing.T) {
		m := NewSyslogManager(SyslogConfig{Interval: 4 * time.Second})
		for i := 0; i < 20; i++ {
			m.bufferPackets(mkPackets(500))
			if got := m.Status().Buffered; got > syslogPacerBufferMax {
				t.Fatalf("buffer grew past cap: %d > %d", got, syslogPacerBufferMax)
			}
		}
	})
}

func TestSyslogJitterStaysInBand(t *testing.T) {
	base := 4 * time.Second
	lo := time.Duration(float64(base) * (1 - syslogJitterFraction))
	hi := time.Duration(float64(base) * (1 + syslogJitterFraction))
	for i := 0; i < 500; i++ {
		got := syslogJitter(base)
		if got < lo || got > hi {
			t.Fatalf("jitter %s outside [%s,%s]", got, lo, hi)
		}
	}
	if syslogJitter(0) != 0 {
		t.Error("jitter(0) should be 0")
	}
}

// --- poller (httptest only; never touches the network) ---

// syslogTestServer serves canned upstream responses and records the requests it received.
type syslogTestServer struct {
	mu       sync.Mutex
	requests []map[string]string // query params per request
	handler  func(i int, q map[string]string) (int, string)
	srv      *httptest.Server
}

func newSyslogTestServer(handler func(i int, q map[string]string) (int, string)) *syslogTestServer {
	h := &syslogTestServer{handler: handler}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := map[string]string{}
		for k, v := range r.URL.Query() {
			if len(v) > 0 {
				q[k] = v[0]
			}
		}
		h.mu.Lock()
		i := len(h.requests)
		h.requests = append(h.requests, q)
		h.mu.Unlock()

		code, body := h.handler(i, q)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	return h
}

func (h *syslogTestServer) close() { h.srv.Close() }

func (h *syslogTestServer) reqs() []map[string]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]map[string]string, len(h.requests))
	copy(out, h.requests)
	return out
}

func syslogBody(t *testing.T, cursor string, scanned int64, texts ...string) string {
	t.Helper()
	type match struct {
		File string `json:"file"`
		Text string `json:"text"`
	}
	ms := make([]match, 0, len(texts))
	for _, tx := range texts {
		ms = append(ms, match{File: "fortios-2026-08-16", Text: tx})
	}
	payload := map[string]interface{}{
		"matches":       ms,
		"cursor":        cursor,
		"done":          false,
		"scanned_bytes": scanned,
		"matched":       len(ms),
		"file":          "fortios-2026-08-16",
		"total_bytes":   1288737756,
		"order":         "oldest",
	}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func trafficLine(srcip string) string {
	return fmt.Sprintf(`<189>date=2026-08-16 time=11:42:13 devname="hope26-core" eventtime=1786880533560587094 tz="+0000" type="traffic" srcip=%s srcport=1234 srcintf="HOPE 26" dstip=10.9.9.9 dstport=53 proto=17 action="deny" sentbyte=100 rcvdbyte=50`, srcip)
}

func TestSyslogPoller_ColdStartThenCursor(t *testing.T) {
	coldCursor := encodeSyslogCursor(syslogCursor{File: "fortios-2026-08-16", Offset: 1000, Direction: "b"})
	nextCursor := encodeSyslogCursor(syslogCursor{File: "fortios-2026-08-16", Offset: 2000})

	srv := newSyslogTestServer(func(i int, q map[string]string) (int, string) {
		switch i {
		case 0:
			return 200, syslogBody(t, coldCursor, 250, trafficLine("192.168.66.35"))
		default:
			return 200, syslogBody(t, nextCursor, 10, trafficLine("192.168.66.36"))
		}
	})
	defer srv.close()

	m := NewSyslogManager(SyslogConfig{URL: srv.srv.URL, Interval: 50 * time.Millisecond, Limit: 500})

	// First poll: must be a COLD START (order=newest, NO tail, NO cursor), because
	// upstream returns zero matches for tail=1 without a cursor.
	if _, err := m.pollOnce(context.Background()); err != nil {
		t.Fatalf("cold poll: %v", err)
	}
	reqs := srv.reqs()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request, got %d", len(reqs))
	}
	if reqs[0]["order"] != "newest" {
		t.Errorf("cold start order = %q, want %q", reqs[0]["order"], "newest")
	}
	if _, ok := reqs[0]["tail"]; ok {
		t.Error("cold start must NOT send tail=1 (upstream returns no matches)")
	}
	if c, ok := reqs[0]["cursor"]; ok && c != "" {
		t.Errorf("cold start must not send a cursor, got %q", c)
	}
	if got := m.Status().ColdStarts; got != 1 {
		t.Errorf("cold_starts = %d, want 1", got)
	}

	// The cold cursor (d:"b", offset 1000) must be converted forward to 1000+250.
	st := m.Status()
	if st.CursorOffset != 1250 || st.CursorFile != "fortios-2026-08-16" {
		t.Errorf("cursor = %s@%d, want fortios-2026-08-16@1250", st.CursorFile, st.CursorOffset)
	}

	// Second poll: must tail with the forward cursor.
	if _, err := m.pollOnce(context.Background()); err != nil {
		t.Fatalf("second poll: %v", err)
	}
	reqs = srv.reqs()
	if reqs[1]["tail"] != "1" {
		t.Errorf("cursor poll tail = %q, want 1", reqs[1]["tail"])
	}
	sent, err := decodeSyslogCursor(reqs[1]["cursor"])
	if err != nil {
		t.Fatalf("decode sent cursor: %v", err)
	}
	if sent.Offset != 1250 || sent.Direction != "" {
		t.Errorf("sent cursor = %+v, want offset 1250 with no direction", sent)
	}

	// Cursor advanced from the response (no re-read / stall).
	if got := m.Status().CursorOffset; got != 2000 {
		t.Errorf("cursor offset = %d, want 2000", got)
	}
	if got := m.Status().RecordsParsed; got != 2 {
		t.Errorf("records_parsed = %d, want 2", got)
	}
	if got := m.Status().PollsOK; got != 2 {
		t.Errorf("polls_ok = %d, want 2", got)
	}
}

func TestSyslogPoller_ErrorHandling(t *testing.T) {
	t.Run("non-200 backs off and counts a bad poll", func(t *testing.T) {
		srv := newSyslogTestServer(func(i int, q map[string]string) (int, string) {
			return 503, `{"error":"unavailable"}`
		})
		defer srv.close()

		m := NewSyslogManager(SyslogConfig{URL: srv.srv.URL, Interval: 10 * time.Millisecond})
		if _, err := m.pollOnce(context.Background()); err == nil {
			t.Fatal("expected an error for HTTP 503")
		}

		// Backoff must grow, and be capped.
		d1 := m.bumpBackoff()
		d2 := m.bumpBackoff()
		if d2 <= d1 {
			t.Errorf("backoff did not grow: %s then %s", d1, d2)
		}
		for i := 0; i < 20; i++ {
			m.bumpBackoff()
		}
		if got := m.Status().BackoffMS; got > syslogBackoffMax.Milliseconds() {
			t.Errorf("backoff %dms exceeded cap %dms", got, syslogBackoffMax.Milliseconds())
		}
		if m.Status().State != "backoff" {
			t.Errorf("state = %q, want backoff", m.Status().State)
		}
		m.clearBackoff()
		if got := m.Status().BackoffMS; got != 0 {
			t.Errorf("backoff not cleared: %d", got)
		}
	})

	t.Run("HTTP 400 bad cursor resets to a cold start", func(t *testing.T) {
		srv := newSyslogTestServer(func(i int, q map[string]string) (int, string) {
			return 400, `{"error":"bad cursor"}`
		})
		defer srv.close()

		m := NewSyslogManager(SyslogConfig{URL: srv.srv.URL, Interval: 10 * time.Millisecond})
		m.setCursor(syslogCursor{File: "fortios-2026-08-16", Offset: 999})
		if _, err := m.pollOnce(context.Background()); err == nil {
			t.Fatal("expected an error for HTTP 400")
		}
		if got := m.Status().CursorFile; got != "" {
			t.Errorf("cursor should be reset after bad-cursor, got %q", got)
		}
	})

	t.Run("null cursor with done resets to a cold start", func(t *testing.T) {
		srv := newSyslogTestServer(func(i int, q map[string]string) (int, string) {
			return 200, `{"matches":[],"cursor":null,"done":true,"scanned_bytes":0,"matched":0,"file":null,"total_bytes":1,"order":"oldest"}`
		})
		defer srv.close()

		m := NewSyslogManager(SyslogConfig{URL: srv.srv.URL, Interval: 10 * time.Millisecond})
		m.setCursor(syslogCursor{File: "gone-file", Offset: 5})
		if _, err := m.pollOnce(context.Background()); err != nil {
			t.Fatalf("poll: %v", err)
		}
		if got := m.Status().CursorFile; got != "" {
			t.Errorf("cursor should be reset, got %q", got)
		}
	})

	t.Run("malformed JSON is an error, not a panic", func(t *testing.T) {
		srv := newSyslogTestServer(func(i int, q map[string]string) (int, string) {
			return 200, `{"matches": [ truncated`
		})
		defer srv.close()

		m := NewSyslogManager(SyslogConfig{URL: srv.srv.URL, Interval: 10 * time.Millisecond})
		if _, err := m.pollOnce(context.Background()); err == nil {
			t.Fatal("expected a decode error")
		}
		if m.Status().LastError == "" {
			t.Error("last_error should be populated")
		}
	})

	// Malformed records and non-traffic records must land in DIFFERENT counters.
	// A quarter of the live HOPE-26 feed is wireless event logging, so counting those
	// as parse failures would leave parse_failures permanently ~26% and make a real
	// parser regression invisible.
	t.Run("malformed and non-traffic records use separate counters", func(t *testing.T) {
		srv := newSyslogTestServer(func(i int, q map[string]string) (int, string) {
			return 200, syslogBody(t, encodeSyslogCursor(syslogCursor{File: "f", Offset: 1}), 10,
				trafficLine("10.0.0.1"),                 // parsed
				sampleFortiOSWirelessEvent,              // skipped: real event record
				`type="event" ssid="no flow here"`,      // skipped: event, no endpoints
				"total garbage",                         // malformed: no key=value pairs
				`type="traffic" srcip=10.0.0.9 proto=6`, // malformed: flow log, no dstip
			)
		})
		defer srv.close()

		m := NewSyslogManager(SyslogConfig{URL: srv.srv.URL, Interval: 10 * time.Millisecond})
		if _, err := m.pollOnce(context.Background()); err != nil {
			t.Fatalf("poll: %v", err)
		}
		st := m.Status()
		if st.RecordsParsed != 1 {
			t.Errorf("records_parsed = %d, want 1", st.RecordsParsed)
		}
		if st.RecordsSkipped != 2 {
			t.Errorf("records_skipped = %d, want 2", st.RecordsSkipped)
		}
		if st.ParseFailures != 2 {
			t.Errorf("parse_failures = %d, want 2", st.ParseFailures)
		}
	})

	t.Run("unreachable upstream never panics", func(t *testing.T) {
		srv := newSyslogTestServer(func(i int, q map[string]string) (int, string) { return 200, "{}" })
		srv.close() // closed: connection refused
		m := NewSyslogManager(SyslogConfig{URL: srv.srv.URL, Interval: 10 * time.Millisecond})
		if _, err := m.pollOnce(context.Background()); err == nil {
			t.Fatal("expected a connection error")
		}
	})
}

func TestSyslogPoller_SendsRequiredHeaders(t *testing.T) {
	var gotUA, gotAccept atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA.Store(r.Header.Get("User-Agent"))
		gotAccept.Store(r.Header.Get("Accept"))
		_, _ = w.Write([]byte(`{"matches":[],"cursor":null,"done":false,"order":"oldest"}`))
	}))
	defer srv.Close()

	m := NewSyslogManager(SyslogConfig{URL: srv.URL})
	if _, err := m.pollOnce(context.Background()); err != nil {
		t.Fatalf("poll: %v", err)
	}
	if ua, _ := gotUA.Load().(string); ua != syslogUserAgent {
		t.Errorf("User-Agent = %q, want browser-like UA", ua)
	}
	if a, _ := gotAccept.Load().(string); a != "application/json" {
		t.Errorf("Accept = %q, want application/json", a)
	}
}

func TestSyslogManager_Lifecycle(t *testing.T) {
	srv := newSyslogTestServer(func(i int, q map[string]string) (int, string) {
		return 200, syslogBody(t, encodeSyslogCursor(syslogCursor{File: "f", Offset: int64(i + 1)}), 10,
			trafficLine("192.168.66.35"))
	})
	defer srv.close()

	m := NewSyslogManager(SyslogConfig{URL: srv.srv.URL, Interval: 30 * time.Millisecond})

	ch := make(chan *Packet, 64)
	m.subscribe(ch)

	if err := m.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !m.IsRunning() {
		t.Error("IsRunning should be true after Start")
	}
	// Start again must be a harmless no-op (no duplicate goroutines).
	if err := m.Start(); err != nil {
		t.Fatalf("second Start: %v", err)
	}

	select {
	case p := <-ch:
		if p == nil {
			t.Fatal("nil packet")
		}
		if p.Src != "192.168.66.35" {
			t.Errorf("src = %q, want 192.168.66.35", p.Src)
		}
		if p.Source != CaptureModeStreamedSyslog {
			t.Errorf("source = %q", p.Source)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for a paced packet")
	}

	if err := m.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if m.IsRunning() {
		t.Error("IsRunning should be false after Stop")
	}
	// Stop again must not deadlock or panic.
	if err := m.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	if got := m.Status().State; got != "stopped" {
		t.Errorf("state = %q, want stopped", got)
	}

	m.unsubscribe(ch)
}

func TestStreamedSyslogCapture_SubscribeUnsubscribe(t *testing.T) {
	c := NewStreamedSyslogCapture()
	if c == nil {
		t.Fatal("NewStreamedSyslogCapture returned nil")
	}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := c.Start(); err == nil {
		t.Error("double Start should error")
	}
	if c.GetPacketChannel() == nil {
		t.Error("GetPacketChannel returned nil")
	}
	if err := c.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := c.Stop(); err == nil {
		t.Error("double Stop should error")
	}
}

// TestSyslogStatusOmitsUpstreamURL guards the public/unauthenticated status endpoint:
// it must never echo the configured upstream URL or other connection material.
func TestSyslogStatusOmitsUpstreamURL(t *testing.T) {
	m := NewSyslogManager(SyslogConfig{URL: "https://secret.internal.example/api/hunt?token=abc123"})
	b, err := json.Marshal(m.Status())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, bad := range []string{"secret.internal.example", "token", "abc123", syslogUserAgent} {
		if bytesContains(b, bad) {
			t.Errorf("status leaked %q: %s", bad, b)
		}
	}
}

func bytesContains(b []byte, sub string) bool {
	return len(sub) > 0 && len(b) >= len(sub) && indexOf(string(b), sub) >= 0
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// A real record captured from the live HOPE-26 feed on 2026-08-16. Used to pin the
// detail projection against actual upstream output rather than a hand-written
// approximation: it carries a client MAC, an AP name, NAT translation and app
// identification all at once.
const sampleFortiOSDNSForward = `<189>date=2026-08-16 time=19:10:35 devname="hope26-core" devid="FGT90GTK23006413" eventtime=1786907434823515291 tz="+0000" logid="0000000013" type="traffic" subtype="forward" level="notice" vd="root" srcip=192.168.68.218 srcport=55531 srcintf="HOPE 26" srcintfrole="lan" srcssid="HOPE 26" apsn="FP231K5N2509D727" ap="Mezzanine Middle" channel=77 radioband="802.11ax (6G)" signal=-45 snr=50 dstip=96.45.45.45 dstport=53 dstintf="wan1" dstintfrole="wan" srccountry="Reserved" dstcountry="United States" sessionid=13260620 proto=17 action="accept" policyid=2 policytype="policy" poluuid="08f33628-84a6-51f1-6050-8f78c3f75264" policyname="WiFi to  Internet" service="DNS" trandisp="snat" transip=207.237.147.210 transport=55531 appid=16195 app="DNS" appcat="Network.Service" apprisk="elevated" applist="wifi-default" appact="detected" duration=180 sentbyte=71 rcvdbyte=428 sentpkt=1 rcvdpkt=1 utmaction="allow" countdns=1 mastersrcmac="02:00:5e:00:00:05" srcmac="02:00:5e:00:00:05" srcserver=0`

// A UTM/DNS record, which is the record type that carries qname (the domain the
// attendee looked up). Used to prove qname never reaches the browser.
const sampleFortiOSDNSQuery = `<189>date=2026-08-16 time=19:10:35 devname="hope26-core" devid="FGT90GTK23006413" eventtime=1786907434000000000 tz="+0000" logid="1501054600" type="utm" subtype="dns" eventtype="dns-query" level="information" vd="root" policyid=2 srcip=192.168.68.218 srcport=55531 srcintf="HOPE 26" srcintfrole="lan" dstip=96.45.45.45 dstport=53 dstintf="wan1" dstintfrole="wan" proto=17 profile="hope-dns" xid=41805 qname="www.facebook.com" qtype="A" qtypeval=1 qclass="IN"`

func TestFortiOSDetailExcludesPrivacySensitiveFields(t *testing.T) {
	// The dashboard is world-readable during the conference. Client-identifying
	// data must never leave the backend, so this asserts on the projection rather
	// than trusting the allow-list to be read correctly.
	banned := []string{
		"srcmac", "mastersrcmac", "stamac", // device hardware addresses
		"qname",          // attendee browsing history
		"msg", "logdesc", // free text that embeds client MACs
		"user", "authserver", "group", // identity fields
		"poluuid", "devid", "apsn", "sn", "eventtime", "xid", // internal IDs
	}

	for _, line := range []string{
		sampleFortiOSTraffic,
		sampleFortiOSICMPLocal,
		sampleFortiOSDNSForward,
		sampleFortiOSDNSQuery,
		sampleFortiOSWirelessClientIP,
	} {
		p := ParseFortiOSLine(line)
		if p == nil {
			continue // event records with no flow produce no packet at all
		}
		for _, k := range banned {
			if v, ok := p.Detail[k]; ok {
				t.Errorf("Detail leaked banned field %q = %q", k, v)
			}
		}
		// Belt and braces: no value may contain a MAC-shaped string, which catches
		// a MAC arriving via some *other* allow-listed field's free text.
		for k, v := range p.Detail {
			if macLike.MatchString(v) {
				t.Errorf("Detail[%q] = %q contains a MAC-shaped value", k, v)
			}
		}
	}
}

var macLike = regexp.MustCompile(`(?i)\b([0-9a-f]{2}:){5}[0-9a-f]{2}\b`)

func TestFortiOSDetailIncludesOperationalContext(t *testing.T) {
	p := ParseFortiOSLine(sampleFortiOSDNSForward)
	if p == nil {
		t.Fatal("expected a packet")
	}
	// These are the fields that answer "why is this node on my screen".
	want := map[string]string{
		"type": "traffic", "subtype": "forward", "action": "accept",
		"srcintf": "HOPE 26", "dstintf": "wan1",
		"dstcountry": "United States",
		"policyname": "WiFi to  Internet", "service": "DNS",
		"app": "DNS", "appcat": "Network.Service", "apprisk": "elevated",
		"ap": "Mezzanine Middle", "radioband": "802.11ax (6G)",
		"sentbyte": "71", "rcvdbyte": "428", "sessionid": "13260620",
		"trandisp": "snat", "transip": "207.237.147.210",
		"devname": "hope26-core", "time": "19:10:35",
	}
	for k, v := range want {
		if got := p.Detail[k]; got != v {
			t.Errorf("Detail[%q] = %q, want %q", k, got, v)
		}
	}
}

func TestFortiOSDetailOmitsEmptyAndNA(t *testing.T) {
	// "N/A" is upstream's null. Forwarding it would fill the popup with noise.
	f := map[string]string{"action": "accept", "app": "N/A", "service": ""}
	d := fortiOSDetail(f)
	if _, ok := d["app"]; ok {
		t.Error(`"N/A" value was forwarded`)
	}
	if _, ok := d["service"]; ok {
		t.Error("empty value was forwarded")
	}
	if d["action"] != "accept" {
		t.Errorf("action = %q, want accept", d["action"])
	}
}

func TestFortiOSDetailNilWhenNothingMatches(t *testing.T) {
	// nil (not an empty map) so `json:"detail,omitempty"` drops the key entirely
	// and packets from other capture modes are byte-identical on the wire.
	if d := fortiOSDetail(map[string]string{"nosuchfield": "x"}); d != nil {
		t.Errorf("expected nil, got %v", d)
	}
}

func TestFortiOSDetailTruncatesHostileValues(t *testing.T) {
	long := strings.Repeat("A", fortiOSDetailMaxValueLen*3)
	d := fortiOSDetail(map[string]string{"policyname": long})
	got := d["policyname"]
	if len([]rune(got)) > fortiOSDetailMaxValueLen+1 {
		t.Errorf("value not truncated: %d runes", len([]rune(got)))
	}
	if !strings.HasSuffix(got, "…") {
		t.Error("truncated value should be marked with an ellipsis")
	}
}

func TestPacketDetailAbsentForOtherCaptureModes(t *testing.T) {
	// Simulated/live-interface packets must not gain a detail key.
	p := NewPacket("10.0.0.1", "10.0.0.2", 1, 2, 64, ProtocolTCP)
	b, err := p.ToJSON()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "detail") {
		t.Errorf("detail present on a non-syslog packet: %s", b)
	}
}
