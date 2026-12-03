package capture

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeUploader records PutObject calls in memory. No real AWS is ever contacted by
// these tests.
type fakeUploader struct {
	mu      sync.Mutex
	objects []fakeObject
	err     error         // when set, every PutObject fails
	delay   time.Duration // simulates a slow S3
}

type fakeObject struct {
	bucket, key, contentType, contentEncoding string
	body                                      []byte
}

func (f *fakeUploader) PutObject(ctx context.Context, bucket, key string, body []byte, contentType, contentEncoding string) error {
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	cp := make([]byte, len(body))
	copy(cp, body)
	f.objects = append(f.objects, fakeObject{bucket, key, contentType, contentEncoding, cp})
	return nil
}

func (f *fakeUploader) all() []fakeObject {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakeObject, len(f.objects))
	copy(out, f.objects)
	return out
}

func gunzip(t *testing.T, b []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(strings.NewReader(string(b)))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer zr.Close()
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	return string(out)
}

func TestS3Archiver_DisabledWithoutBuckets(t *testing.T) {
	// This is the local-dev path: no buckets configured, so archiving silently
	// disables and the visualizer keeps working with no AWS at all.
	a := NewS3Archiver(S3ArchiveConfig{})
	if a.Enabled() {
		t.Fatal("archiver should be disabled with no buckets")
	}
	if err := a.Start(); err != nil {
		t.Fatalf("Start on disabled archiver: %v", err)
	}
	// All operations must be safe no-ops.
	a.ArchiveRaw([]byte(`{"matches":[]}`))
	a.ArchiveParsed([]*Packet{{Src: "1.1.1.1"}})
	st := a.Status()
	if st.Enabled || st.RawUploaded != 0 || st.ParsedUploaded != 0 || st.Dropped != 0 {
		t.Errorf("disabled archiver recorded activity: %+v", st)
	}
	if err := a.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestS3Archiver_NilIsSafe(t *testing.T) {
	// The syslog manager holds a possibly-nil *S3Archiver; every method must tolerate it.
	var a *S3Archiver
	if a.Enabled() {
		t.Error("nil archiver should not be enabled")
	}
	a.ArchiveRaw([]byte("x"))
	a.ArchiveParsed([]*Packet{{Src: "1.1.1.1"}})
	if err := a.Start(); err != nil {
		t.Errorf("nil Start: %v", err)
	}
	if err := a.Stop(); err != nil {
		t.Errorf("nil Stop: %v", err)
	}
	if a.Status().Enabled {
		t.Error("nil Status should be zero")
	}
}

func TestS3Archiver_RawUpload(t *testing.T) {
	up := &fakeUploader{}
	a := NewS3Archiver(S3ArchiveConfig{RawBucket: "test-raw", Uploader: up})
	if !a.Enabled() {
		t.Fatal("archiver should be enabled")
	}
	if err := a.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}

	body := `{"matches":[{"file":"fortios-2026-08-16","text":"srcip=1.2.3.4"}],"cursor":"abc"}`
	a.ArchiveRaw([]byte(body))

	// Stop flushes the pending batch.
	if err := a.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	objs := up.all()
	if len(objs) != 1 {
		t.Fatalf("expected 1 object, got %d", len(objs))
	}
	o := objs[0]
	if o.bucket != "test-raw" {
		t.Errorf("bucket = %q, want test-raw", o.bucket)
	}
	if o.contentEncoding != "gzip" {
		t.Errorf("content encoding = %q, want gzip", o.contentEncoding)
	}
	// The archived payload must be the EXACT upstream JSON.
	if got := strings.TrimSpace(gunzip(t, o.body)); got != body {
		t.Errorf("raw archive body = %q, want exact upstream JSON %q", got, body)
	}
	if a.Status().RawUploaded != 1 {
		t.Errorf("raw_uploaded = %d, want 1", a.Status().RawUploaded)
	}
}

func TestS3Archiver_ParsedUploadIsNDJSON(t *testing.T) {
	up := &fakeUploader{}
	a := NewS3Archiver(S3ArchiveConfig{ParsedBucket: "test-parsed", Uploader: up})
	if err := a.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}

	pkts := []*Packet{
		{Type: "packet", Src: "192.168.66.35", Dst: "192.168.1.40", SrcPort: 16393, DstPort: 16393, Size: 64, Protocol: ProtocolUDP, Timestamp: 1786880533560, Source: CaptureModeStreamedSyslog},
		{Type: "packet", Src: "10.0.0.1", Dst: "10.0.0.2", Size: 1540, Protocol: ProtocolTCP, Timestamp: 1786880533999, Source: CaptureModeStreamedSyslog},
	}
	a.ArchiveParsed(pkts)
	if err := a.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	objs := up.all()
	if len(objs) != 1 {
		t.Fatalf("expected 1 object, got %d", len(objs))
	}
	if objs[0].contentType != "application/x-ndjson" {
		t.Errorf("content type = %q, want application/x-ndjson", objs[0].contentType)
	}

	lines := strings.Split(strings.TrimSpace(gunzip(t, objs[0].body)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 NDJSON lines, got %d: %q", len(lines), lines)
	}
	for i, ln := range lines {
		var p Packet
		if err := json.Unmarshal([]byte(ln), &p); err != nil {
			t.Fatalf("line %d not valid JSON: %v", i, err)
		}
		if p.Src != pkts[i].Src || p.Size != pkts[i].Size || p.Timestamp != pkts[i].Timestamp {
			t.Errorf("line %d = %+v, want %+v", i, p, *pkts[i])
		}
	}
}

func TestS3Archiver_KeyLayoutIsPartitionFriendly(t *testing.T) {
	tests := []struct {
		name   string
		prefix string
		stream string
		ext    string
		re     string
	}{
		{
			name: "raw without prefix", stream: "raw", ext: "json.gz",
			re: `^raw/dt=\d{4}-\d{2}-\d{2}/hour=\d{2}/\d+-\d{6}\.json\.gz$`,
		},
		{
			name: "parsed without prefix", stream: "parsed", ext: "ndjson.gz",
			re: `^parsed/dt=\d{4}-\d{2}-\d{2}/hour=\d{2}/\d+-\d{6}\.ndjson\.gz$`,
		},
		{
			name: "with prefix", prefix: "hope26", stream: "raw", ext: "json.gz",
			re: `^hope26/raw/dt=\d{4}-\d{2}-\d{2}/hour=\d{2}/\d+-\d{6}\.json\.gz$`,
		},
		{
			name: "prefix trailing slash is not doubled", prefix: "hope26/", stream: "raw", ext: "json.gz",
			re: `^hope26/raw/dt=\d{4}-\d{2}-\d{2}/hour=\d{2}/\d+-\d{6}\.json\.gz$`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := NewS3Archiver(S3ArchiveConfig{RawBucket: "b", Prefix: tc.prefix, Uploader: &fakeUploader{}})
			key := a.key(tc.stream, tc.ext)
			if !regexp.MustCompile(tc.re).MatchString(key) {
				t.Errorf("key %q does not match %s", key, tc.re)
			}
		})
	}

	t.Run("keys are unique across rapid calls", func(t *testing.T) {
		a := NewS3Archiver(S3ArchiveConfig{RawBucket: "b", Uploader: &fakeUploader{}})
		seen := map[string]bool{}
		for i := 0; i < 200; i++ {
			k := a.key("raw", "json.gz")
			if seen[k] {
				t.Fatalf("duplicate key %q — would overwrite an archive object", k)
			}
			seen[k] = true
		}
	})
}

func TestS3Archiver_UploadErrorsAreCountedNotFatal(t *testing.T) {
	up := &fakeUploader{err: errors.New("AccessDenied: no instance role")}
	a := NewS3Archiver(S3ArchiveConfig{RawBucket: "test-raw", Uploader: up})
	if err := a.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	a.ArchiveRaw([]byte(`{"matches":[]}`))
	if err := a.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	st := a.Status()
	if st.Errors == 0 {
		t.Error("upload error should be counted")
	}
	if st.LastError == "" || !strings.Contains(st.LastError, "AccessDenied") {
		t.Errorf("last_error = %q, want the S3 failure", st.LastError)
	}
	if st.RawUploaded != 0 {
		t.Errorf("raw_uploaded = %d, want 0", st.RawUploaded)
	}
}

func TestS3Archiver_FullQueueDropsInsteadOfBlocking(t *testing.T) {
	// A slow/stuck S3 must never block the caller. The archiver is deliberately NOT
	// started here, so nothing drains the queue: enqueues must fill the bound and then
	// drop, all without blocking.
	up := &fakeUploader{delay: time.Hour}
	a := NewS3Archiver(S3ArchiveConfig{RawBucket: "test-raw", ParsedBucket: "test-parsed", Uploader: up})

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < archiveQueueDepth*3; i++ {
			a.ArchiveRaw([]byte(`{"matches":[]}`))
			a.ArchiveParsed([]*Packet{{Src: "1.1.1.1"}})
		}
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ArchiveRaw/ArchiveParsed blocked — S3 backpressure must never stall the pipeline")
	}

	st := a.Status()
	if st.Dropped == 0 {
		t.Error("expected drops to be counted when the queue is full")
	}
	if st.RawQueued > archiveQueueDepth || st.ParsedQueued > archiveQueueDepth {
		t.Errorf("queues exceeded bound: raw=%d parsed=%d cap=%d", st.RawQueued, st.ParsedQueued, archiveQueueDepth)
	}
}

func TestS3Archiver_OnlyConfiguredStreamsUpload(t *testing.T) {
	t.Run("raw only", func(t *testing.T) {
		up := &fakeUploader{}
		a := NewS3Archiver(S3ArchiveConfig{RawBucket: "only-raw", Uploader: up})
		if err := a.Start(); err != nil {
			t.Fatalf("Start: %v", err)
		}
		a.ArchiveRaw([]byte(`{"a":1}`))
		a.ArchiveParsed([]*Packet{{Src: "1.1.1.1"}}) // no parsed bucket: must be dropped silently
		if err := a.Stop(); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		for _, o := range up.all() {
			if o.bucket != "only-raw" {
				t.Errorf("unexpected upload to %q", o.bucket)
			}
		}
		if a.Status().ParsedUploaded != 0 {
			t.Error("parsed should not upload without a parsed bucket")
		}
	})

	t.Run("parsed only", func(t *testing.T) {
		up := &fakeUploader{}
		a := NewS3Archiver(S3ArchiveConfig{ParsedBucket: "only-parsed", Uploader: up})
		if err := a.Start(); err != nil {
			t.Fatalf("Start: %v", err)
		}
		a.ArchiveRaw([]byte(`{"a":1}`))
		a.ArchiveParsed([]*Packet{{Src: "1.1.1.1"}})
		if err := a.Stop(); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		for _, o := range up.all() {
			if o.bucket != "only-parsed" {
				t.Errorf("unexpected upload to %q", o.bucket)
			}
		}
		if a.Status().RawUploaded != 0 {
			t.Error("raw should not upload without a raw bucket")
		}
	})
}

func TestS3Archiver_StartRequiresUploader(t *testing.T) {
	a := NewS3Archiver(S3ArchiveConfig{RawBucket: "b"})
	if err := a.Start(); err == nil {
		t.Error("Start should fail when enabled with no uploader")
	}
}

func TestS3Archiver_EmptyInputsIgnored(t *testing.T) {
	up := &fakeUploader{}
	a := NewS3Archiver(S3ArchiveConfig{RawBucket: "b", ParsedBucket: "p", Uploader: up})
	if err := a.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	a.ArchiveRaw(nil)
	a.ArchiveRaw([]byte{})
	a.ArchiveParsed(nil)
	a.ArchiveParsed([]*Packet{})
	if err := a.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := len(up.all()); got != 0 {
		t.Errorf("expected no uploads for empty input, got %d", got)
	}
}

func TestS3Archiver_ArchiveRawCopiesCallerBuffer(t *testing.T) {
	// The poller reuses/owns its response buffer; the archiver must not retain it.
	up := &fakeUploader{}
	a := NewS3Archiver(S3ArchiveConfig{RawBucket: "b", Uploader: up})
	if err := a.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	buf := []byte(`{"original":true}`)
	a.ArchiveRaw(buf)
	for i := range buf { // caller mutates its buffer immediately after
		buf[i] = 'X'
	}
	if err := a.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	objs := up.all()
	if len(objs) != 1 {
		t.Fatalf("expected 1 object, got %d", len(objs))
	}
	if got := strings.TrimSpace(gunzip(t, objs[0].body)); got != `{"original":true}` {
		t.Errorf("archived body was corrupted by caller mutation: %q", got)
	}
}

func TestGzipBytesRoundTrip(t *testing.T) {
	in := strings.Repeat(`{"srcip":"192.168.66.35"}`, 100)
	gz, err := gzipBytes([]byte(in))
	if err != nil {
		t.Fatalf("gzipBytes: %v", err)
	}
	if len(gz) >= len(in) {
		t.Errorf("gzip did not compress: %d >= %d", len(gz), len(in))
	}
	if got := gunzip(t, gz); got != in {
		t.Error("round trip mismatch")
	}
}
