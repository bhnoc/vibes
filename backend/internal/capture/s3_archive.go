package capture

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// S3 archiving for the streamed syslog ingest.
//
// Two independent streams are written:
//
//	raw/dt=YYYY-MM-DD/hour=HH/<unix_ms>-<seq>.json.gz    exact upstream JSON responses
//	parsed/dt=YYYY-MM-DD/hour=HH/<unix_ms>-<seq>.ndjson.gz  derived *Packet as NDJSON
//
// The dt=/hour= key layout is Hive-style so Athena/Glue can partition-prune later.
//
// Design constraints:
//   - Fully async and best-effort. S3 being slow or erroring must NEVER block or break
//     the live visualization, so every enqueue is non-blocking and drops on a full queue.
//   - Bounded queues; drops are counted in status.
//   - Credentials come exclusively from the default AWS credential chain (EC2 IAM
//     instance role in production). No bucket names or credentials are ever hardcoded.
//   - If both bucket names are empty, archiving disables itself silently and the
//     visualizer runs unchanged (so local dev works with no AWS at all).

const (
	// archiveQueueDepth bounds each upload queue. Beyond this, items are dropped.
	archiveQueueDepth = 256

	// archiveBatchInterval is how often a batch is flushed to S3 even if not full.
	archiveBatchInterval = 60 * time.Second

	// archiveMaxBatchBytes flushes early once a batch's uncompressed size exceeds this,
	// keeping objects a reasonable size for analytics.
	archiveMaxBatchBytes = 8 << 20 // 8 MiB

	// archiveUploadTimeout bounds a single PutObject.
	archiveUploadTimeout = 30 * time.Second
)

// S3Uploader is the minimal S3 surface the archiver needs. Keeping it as an interface
// lets tests substitute a fake and keeps real AWS out of the test suite entirely.
type S3Uploader interface {
	PutObject(ctx context.Context, bucket, key string, body []byte, contentType, contentEncoding string) error
}

// S3ArchiveStatus is the public archiver state, surfaced through the syslog status API.
type S3ArchiveStatus struct {
	Enabled        bool   `json:"enabled"`
	RawBucketSet   bool   `json:"raw_bucket_set"`
	ParsedBucket   bool   `json:"parsed_bucket_set"`
	RawUploaded    uint64 `json:"raw_uploaded"`
	ParsedUploaded uint64 `json:"parsed_uploaded"`
	RawQueued      int    `json:"raw_queued"`
	ParsedQueued   int    `json:"parsed_queued"`
	Dropped        uint64 `json:"dropped"`
	Errors         uint64 `json:"errors"`
	LastError      string `json:"last_error,omitempty"`
	LastUploadAt   string `json:"last_upload_at,omitempty"`
}

// S3ArchiveConfig configures the dual-bucket archiver. Empty bucket names disable
// that stream; both empty disables archiving entirely.
type S3ArchiveConfig struct {
	RawBucket    string
	ParsedBucket string
	Prefix       string // optional key prefix, e.g. "hope26"
	Uploader     S3Uploader
}

// S3Archiver batches and asynchronously uploads raw upstream JSON and parsed packets.
// A nil *S3Archiver is safe to use: every method is a no-op.
type S3Archiver struct {
	cfg S3ArchiveConfig

	rawCh    chan []byte
	parsedCh chan []*Packet

	mu           sync.Mutex
	lastError    string
	lastUploadAt time.Time

	rawUploaded    atomic.Uint64
	parsedUploaded atomic.Uint64
	dropped        atomic.Uint64
	errors         atomic.Uint64
	seq            atomic.Uint64

	enabled bool
	started bool
	startMu sync.Mutex
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// NewS3Archiver builds an archiver. If both buckets are empty, the returned archiver
// is disabled and all operations are cheap no-ops (local dev with no AWS).
func NewS3Archiver(cfg S3ArchiveConfig) *S3Archiver {
	a := &S3Archiver{
		cfg:      cfg,
		rawCh:    make(chan []byte, archiveQueueDepth),
		parsedCh: make(chan []*Packet, archiveQueueDepth),
		enabled:  cfg.RawBucket != "" || cfg.ParsedBucket != "",
	}
	if !a.enabled {
		log.Printf("📦 S3 archiving disabled (no -s3-raw-bucket / -s3-parsed-bucket set)")
	}
	return a
}

// Enabled reports whether any bucket is configured.
func (a *S3Archiver) Enabled() bool {
	return a != nil && a.enabled
}

// Start launches the batching goroutines. No-op when disabled or already started.
func (a *S3Archiver) Start() error {
	if a == nil || !a.enabled {
		return nil
	}
	a.startMu.Lock()
	defer a.startMu.Unlock()
	if a.started {
		return nil
	}
	if a.cfg.Uploader == nil {
		return fmt.Errorf("s3 archiver: no uploader configured")
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.started = true

	a.wg.Add(2)
	go a.rawLoop(ctx)
	go a.parsedLoop(ctx)

	log.Printf("📦 S3 archiving started (raw=%q parsed=%q prefix=%q)",
		a.cfg.RawBucket, a.cfg.ParsedBucket, a.cfg.Prefix)
	return nil
}

// Stop cancels the batchers and waits for them to exit, flushing what they hold.
func (a *S3Archiver) Stop() error {
	if a == nil || !a.enabled {
		return nil
	}
	a.startMu.Lock()
	cancel := a.cancel
	wasStarted := a.started
	a.started = false
	a.cancel = nil
	a.startMu.Unlock()

	if !wasStarted {
		return nil
	}
	if cancel != nil {
		cancel()
	}
	a.wg.Wait()
	log.Printf("📦 S3 archiving stopped")
	return nil
}

// Status returns a snapshot for the API.
func (a *S3Archiver) Status() S3ArchiveStatus {
	if a == nil {
		return S3ArchiveStatus{}
	}
	st := S3ArchiveStatus{
		Enabled:        a.enabled,
		RawBucketSet:   a.cfg.RawBucket != "",
		ParsedBucket:   a.cfg.ParsedBucket != "",
		RawUploaded:    a.rawUploaded.Load(),
		ParsedUploaded: a.parsedUploaded.Load(),
		RawQueued:      len(a.rawCh),
		ParsedQueued:   len(a.parsedCh),
		Dropped:        a.dropped.Load(),
		Errors:         a.errors.Load(),
	}
	a.mu.Lock()
	st.LastError = a.lastError
	if !a.lastUploadAt.IsZero() {
		st.LastUploadAt = a.lastUploadAt.UTC().Format(time.RFC3339)
	}
	a.mu.Unlock()
	return st
}

// ArchiveRaw enqueues an exact upstream JSON response. Non-blocking: a full queue
// drops the item rather than slowing the poller.
func (a *S3Archiver) ArchiveRaw(body []byte) {
	if a == nil || !a.enabled || a.cfg.RawBucket == "" || len(body) == 0 {
		return
	}
	// Copy: the caller's buffer may be reused.
	cp := make([]byte, len(body))
	copy(cp, body)
	select {
	case a.rawCh <- cp:
	default:
		a.countDrop("raw")
	}
}

// ArchiveParsed enqueues derived packets. Non-blocking, same drop policy as ArchiveRaw.
func (a *S3Archiver) ArchiveParsed(pkts []*Packet) {
	if a == nil || !a.enabled || a.cfg.ParsedBucket == "" || len(pkts) == 0 {
		return
	}
	cp := make([]*Packet, len(pkts))
	copy(cp, pkts)
	select {
	case a.parsedCh <- cp:
	default:
		a.countDrop("parsed")
	}
}

func (a *S3Archiver) countDrop(stream string) {
	n := a.dropped.Add(1)
	if n == 1 || n%100 == 0 {
		log.Printf("📦 S3 archive queue full — dropped %s batch (total drops=%d)", stream, n)
	}
}

// rawLoop batches upstream JSON responses into one gzipped object per flush. Each
// response is written as its own line so a batch is valid NDJSON of envelopes.
func (a *S3Archiver) rawLoop(ctx context.Context) {
	defer a.wg.Done()

	var batch bytes.Buffer
	ticker := time.NewTicker(archiveBatchInterval)
	defer ticker.Stop()

	flush := func() {
		if batch.Len() == 0 {
			return
		}
		body := make([]byte, batch.Len())
		copy(body, batch.Bytes())
		batch.Reset()
		a.upload(a.cfg.RawBucket, a.key("raw", "json.gz"), body, &a.rawUploaded)
	}

	for {
		select {
		case <-ctx.Done():
			// Drain anything still queued before the final flush, otherwise items
			// enqueued just before Stop() would be silently discarded.
			for {
				select {
				case b := <-a.rawCh:
					batch.Write(b)
					batch.WriteByte('\n')
					continue
				default:
				}
				break
			}
			flush()
			return
		case b := <-a.rawCh:
			batch.Write(b)
			batch.WriteByte('\n')
			if batch.Len() >= archiveMaxBatchBytes {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

// parsedLoop batches derived packets into gzipped NDJSON objects.
func (a *S3Archiver) parsedLoop(ctx context.Context) {
	defer a.wg.Done()

	var batch bytes.Buffer
	enc := json.NewEncoder(&batch) // Encode writes one JSON value + '\n' => NDJSON
	ticker := time.NewTicker(archiveBatchInterval)
	defer ticker.Stop()

	flush := func() {
		if batch.Len() == 0 {
			return
		}
		body := make([]byte, batch.Len())
		copy(body, batch.Bytes())
		batch.Reset()
		a.upload(a.cfg.ParsedBucket, a.key("parsed", "ndjson.gz"), body, &a.parsedUploaded)
	}

	encodeAll := func(pkts []*Packet) {
		for _, p := range pkts {
			if err := enc.Encode(p); err != nil {
				a.noteError(fmt.Errorf("encode packet: %w", err))
				return
			}
		}
	}

	for {
		select {
		case <-ctx.Done():
			// Drain anything still queued before the final flush, otherwise items
			// enqueued just before Stop() would be silently discarded.
			for {
				select {
				case pkts := <-a.parsedCh:
					encodeAll(pkts)
					continue
				default:
				}
				break
			}
			flush()
			return
		case pkts := <-a.parsedCh:
			encodeAll(pkts)
			if batch.Len() >= archiveMaxBatchBytes {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

// key builds a partition-friendly object key:
//
//	<prefix/>{raw|parsed}/dt=YYYY-MM-DD/hour=HH/<unix_ms>-<seq>.<ext>
func (a *S3Archiver) key(stream, ext string) string {
	now := time.Now().UTC()
	seq := a.seq.Add(1)
	k := fmt.Sprintf("%s/dt=%s/hour=%02d/%d-%06d.%s",
		stream, now.Format("2006-01-02"), now.Hour(), now.UnixMilli(), seq, ext)
	if a.cfg.Prefix != "" {
		k = strings.TrimSuffix(a.cfg.Prefix, "/") + "/" + k
	}
	return k
}

// upload gzips body and PutObjects it, best-effort. Failures are counted and logged;
// nothing here can affect the live pipeline.
func (a *S3Archiver) upload(bucket, key string, body []byte, counter *atomic.Uint64) {
	if bucket == "" || len(body) == 0 {
		return
	}

	gz, err := gzipBytes(body)
	if err != nil {
		a.noteError(fmt.Errorf("gzip %s: %w", key, err))
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), archiveUploadTimeout)
	defer cancel()

	contentType := "application/json"
	if strings.HasSuffix(key, ".ndjson.gz") {
		contentType = "application/x-ndjson"
	}

	if err := a.cfg.Uploader.PutObject(ctx, bucket, key, gz, contentType, "gzip"); err != nil {
		a.noteError(fmt.Errorf("put s3://%s/%s: %w", bucket, key, err))
		return
	}

	counter.Add(1)
	a.mu.Lock()
	a.lastUploadAt = time.Now()
	a.lastError = ""
	a.mu.Unlock()
}

func (a *S3Archiver) noteError(err error) {
	n := a.errors.Add(1)
	a.mu.Lock()
	a.lastError = err.Error()
	a.mu.Unlock()
	if n == 1 || n%50 == 0 {
		log.Printf("📦 S3 archive error (total=%d): %v", n, err)
	}
}

func gzipBytes(b []byte) ([]byte, error) {
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	if _, err := zw.Write(b); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
