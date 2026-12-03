package capture

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Archive replay: re-run recorded FortiOS syslog as if it were live.
//
// The HOPE 26 conference feed went dead when the firewall was shut down, but the
// whole conference is archived. This replays it through the SAME parser the live
// path used (classifyFortiOSLine), so what appears on screen is what appeared on
// screen at the time — not a re-derivation that could drift from the original.
//
// Why this is a separate source rather than a mode on SyslogManager: the manager's
// job is to own an upstream cursor and poll a remote HTTP endpoint. Replay has no
// cursor and no network. Sharing the type would mean a struct where half the fields
// are meaningless in either mode, and a Status() that lies about one of them.
//
// SECURITY: the archive path is fixed by the operator at process start and is NEVER
// derived from a request. A client-supplied path here would be an arbitrary-file-read
// on a public host, and a client-supplied *source* would reintroduce exactly the
// capture-source selection that -lockdown-capture-sources exists to prevent. Clients
// may influence only WHICH RECORDS are shown and HOW FAST (filter and speed), never
// WHAT IS READ. See enforceCaptureLockdown in cmd/main.go.

const (
	// CaptureModeSyslogReplay is the capture-mode / packet Source value for replayed
	// archive data.
	//
	// It is deliberately DISTINCT from CaptureModeStreamedSyslog. This value is
	// serialized to every browser in each packet's "source" field, and an operator
	// looking at a wall display must be able to tell recorded history from live
	// traffic. Labelling replay as live would be the single most misleading thing
	// this feature could do.
	CaptureModeSyslogReplay = "syslog_replay"

	// replayDefaultSpeed is real-time.
	replayDefaultSpeed = 1.0

	// replayMaxSpeed caps the multiplier. The hot-pattern presets ask for up to 500x
	// (day-long sessions), so the ceiling is above that with headroom rather than at
	// it.
	replayMaxSpeed = 5000.0

	// replayMinSpeed allows slow-motion. One preset is a reverse-DNS sweep that
	// completes within a single second, and is invisible at 1x.
	replayMinSpeed = 0.01

	// replayTick is the pacer wakeup interval. Records are released in the batch that
	// falls due each tick rather than one timer per record: at 500x a day of traffic
	// is ~24k records/sec, and a timer per record would spend more time scheduling
	// than parsing.
	replayTick = 50 * time.Millisecond

	// replayMaxBatch bounds how many packets one tick may emit. Without it, a burst
	// in the archive (or a large speed multiplier) hands the renderer a spike big
	// enough to stall it. Excess stays queued and is released on later ticks, so the
	// data is delayed, never dropped.
	replayMaxBatch = 2000

	// replayReadAhead is how many parsed packets are buffered ahead of the pacer.
	// Bounded so replaying a 1.1M-record day file does not pull the whole thing into
	// memory.
	replayReadAhead = 8192

	// replayMaxLineBytes bounds a single archive line. Real records are ~1KB; this
	// only ever trips on a corrupt or hostile file.
	replayMaxLineBytes = 1 << 20
)

// ReplayFilter selects which archived records are replayed.
//
// Field semantics: within a field the values are OR'd; across fields they are AND'd.
// An empty field means "no constraint on this field". This matches the filter objects
// in hot-patterns.json, which is the menu this exists to serve.
//
// Matching is on the RAW PARSED RECORD, not on the resulting Packet, because the
// interesting selectors (subtype, apprisk, crlevel, qtype) are log fields that the
// Packet deliberately does not carry. Note that this means a filter can select on a
// field that is NOT forwarded to the browser — filtering by it does not disclose it.
type ReplayFilter struct {
	Type     []string // FortiOS type: traffic, utm, event
	Subtype  []string // forward, local, dns, webfilter, wireless, ...
	Action   []string // accept, deny, blocked, ...
	Proto    []string // IP protocol NUMBER as a string ("6", "17", "1")
	SrcIP    []string
	DstIP    []string
	DstPort  []string
	SrcPort  []string
	App      []string
	AppRisk  []string
	Level    []string
	CRLevel  []string
	QType    []string
	PolicyID []string

	// TimeStart / TimeEnd bound the record's own timestamp (inclusive start,
	// exclusive end). Zero means unbounded on that side.
	TimeStart time.Time
	TimeEnd   time.Time
}

// IsZero reports whether the filter constrains nothing, so the common
// replay-everything case can skip per-record matching entirely.
func (f *ReplayFilter) IsZero() bool {
	if f == nil {
		return true
	}
	return len(f.Type) == 0 && len(f.Subtype) == 0 && len(f.Action) == 0 &&
		len(f.Proto) == 0 && len(f.SrcIP) == 0 && len(f.DstIP) == 0 &&
		len(f.DstPort) == 0 && len(f.SrcPort) == 0 && len(f.App) == 0 &&
		len(f.AppRisk) == 0 && len(f.Level) == 0 && len(f.CRLevel) == 0 &&
		len(f.QType) == 0 && len(f.PolicyID) == 0 &&
		f.TimeStart.IsZero() && f.TimeEnd.IsZero()
}

// matchAny reports whether v is in allow, treating an empty allow-list as
// "unconstrained". Comparison is case-insensitive: FortiOS is inconsistent about
// case across fields (qtype "PTR" vs action "deny"), and a filter that silently
// matches nothing because of capitalization is worse than useless — it looks like a
// finding that has disappeared.
func matchAny(allow []string, v string) bool {
	if len(allow) == 0 {
		return true
	}
	for _, a := range allow {
		if strings.EqualFold(a, v) {
			return true
		}
	}
	return false
}

// matches reports whether a parsed record satisfies the filter.
func (f *ReplayFilter) matches(fields map[string]string, ts time.Time) bool {
	if f.IsZero() {
		return true
	}
	if !f.TimeStart.IsZero() && ts.Before(f.TimeStart) {
		return false
	}
	if !f.TimeEnd.IsZero() && !ts.Before(f.TimeEnd) {
		return false
	}
	return matchAny(f.Type, fields["type"]) &&
		matchAny(f.Subtype, fields["subtype"]) &&
		matchAny(f.Action, fields["action"]) &&
		matchAny(f.Proto, fields["proto"]) &&
		matchAny(f.SrcIP, fields["srcip"]) &&
		matchAny(f.DstIP, fields["dstip"]) &&
		matchAny(f.DstPort, fields["dstport"]) &&
		matchAny(f.SrcPort, fields["srcport"]) &&
		matchAny(f.App, fields["app"]) &&
		matchAny(f.AppRisk, fields["apprisk"]) &&
		matchAny(f.Level, fields["level"]) &&
		matchAny(f.CRLevel, fields["crlevel"]) &&
		matchAny(f.QType, fields["qtype"]) &&
		matchAny(f.PolicyID, fields["policyid"])
}

// ReplayConfig configures an archive replay.
type ReplayConfig struct {
	// Paths are the archive files to replay, in order. Each is JSONL of
	// {"file":...,"text":...} envelopes, optionally gzipped (detected by .gz suffix).
	// Set by the operator, never by a client.
	Paths []string

	// Speed is the time-compression multiplier: 1.0 real-time, 60.0 a minute per
	// second, 0.1 slow motion. Clamped to [replayMinSpeed, replayMaxSpeed].
	Speed float64

	// Filter selects records. Nil or zero replays everything.
	Filter *ReplayFilter

	// Loop restarts from the beginning when the archive is exhausted, so a wall
	// display keeps showing traffic instead of going dark.
	Loop bool

	// MaxRecords stops after emitting this many packets (0 = unlimited).
	MaxRecords int
}

func (c ReplayConfig) withDefaults() ReplayConfig {
	if c.Speed <= 0 {
		c.Speed = replayDefaultSpeed
	}
	if c.Speed < replayMinSpeed {
		c.Speed = replayMinSpeed
	}
	if c.Speed > replayMaxSpeed {
		c.Speed = replayMaxSpeed
	}
	return c
}

// ReplayStatus is a snapshot for the UI / API.
type ReplayStatus struct {
	State          string  `json:"state"`
	Mode           string  `json:"mode"`
	Speed          float64 `json:"speed"`
	Files          int     `json:"files"`
	FileIndex      int     `json:"file_index"`
	CurrentFile    string  `json:"current_file,omitempty"`
	LinesRead      uint64  `json:"lines_read"`
	RecordsMatched uint64  `json:"records_matched"`
	RecordsFilterd uint64  `json:"records_filtered"`
	RecordsSkipped uint64  `json:"records_skipped"`
	ParseFailures  uint64  `json:"parse_failures"`
	PacketsEmitted uint64  `json:"packets_emitted"`
	Buffered       int     `json:"buffered"`
	Loops          uint64  `json:"loops"`
	Filtered       bool    `json:"filtered"`
	ArchiveStart   string  `json:"archive_start,omitempty"`
	ArchiveNow     string  `json:"archive_now,omitempty"`
	LastError      string  `json:"last_error,omitempty"`
}

// SyslogReplayCapture replays archived FortiOS syslog as a PacketCapture.
//
// It satisfies the same 3-method interface as every other source, which is why no
// existing code needed to change to accommodate it.
type SyslogReplayCapture struct {
	cfg ReplayConfig

	packetChan chan *Packet

	mu          sync.Mutex
	state       string
	lastError   string
	fileIndex   int
	currentFile string
	archiveNow  time.Time
	archiveHead time.Time

	linesRead       atomic.Uint64
	recordsMatched  atomic.Uint64
	recordsFiltered atomic.Uint64
	recordsSkipped  atomic.Uint64
	parseFailures   atomic.Uint64
	packetsEmitted  atomic.Uint64
	loops           atomic.Uint64

	// queue holds parsed packets awaiting their release time.
	queue   []timedPacket
	queueMu sync.Mutex

	running   bool
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	startMu   sync.Mutex
	closeOnce sync.Once
}

// timedPacket pairs a packet with the archive time it should be released at.
type timedPacket struct {
	pkt *Packet
	at  time.Time // the record's own timestamp, from the archive
}

// NewSyslogReplayCapture builds an unstarted replay source.
func NewSyslogReplayCapture(cfg ReplayConfig) *SyslogReplayCapture {
	return &SyslogReplayCapture{
		cfg:        cfg.withDefaults(),
		packetChan: make(chan *Packet, replayReadAhead),
		state:      "stopped",
	}
}

// Start opens the archive and launches the read and pace goroutines.
func (r *SyslogReplayCapture) Start() error {
	r.startMu.Lock()
	defer r.startMu.Unlock()
	if r.running {
		return fmt.Errorf("syslog replay already running")
	}
	if len(r.cfg.Paths) == 0 {
		return fmt.Errorf("syslog replay requires at least one archive path")
	}
	// Fail fast and loudly if the archive is unreadable, rather than starting and
	// then silently emitting nothing — an empty graph is indistinguishable from a
	// quiet network, so a missing file must be an error at Start.
	for _, p := range r.cfg.Paths {
		st, err := os.Stat(p)
		if err != nil {
			return fmt.Errorf("archive %q: %w", p, err)
		}
		if st.IsDir() {
			return fmt.Errorf("archive %q is a directory", p)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.running = true

	r.mu.Lock()
	r.state = "replaying"
	r.mu.Unlock()

	r.wg.Add(2)
	go r.readLoop(ctx)
	go r.paceLoop(ctx)

	log.Printf("▶️  syslog replay started: %d file(s), speed %.2fx, filtered=%v, loop=%v",
		len(r.cfg.Paths), r.cfg.Speed, !r.cfg.Filter.IsZero(), r.cfg.Loop)
	return nil
}

// Stop cancels both goroutines and waits for them.
func (r *SyslogReplayCapture) Stop() error {
	r.startMu.Lock()
	cancel := r.cancel
	wasRunning := r.running
	r.running = false
	r.cancel = nil
	r.startMu.Unlock()

	if !wasRunning {
		return fmt.Errorf("syslog replay not running")
	}
	if cancel != nil {
		cancel()
	}
	r.wg.Wait()

	r.mu.Lock()
	r.state = "stopped"
	r.mu.Unlock()

	r.queueMu.Lock()
	r.queue = nil
	r.queueMu.Unlock()

	// Close exactly once even across repeated Start/Stop cycles: the consumer
	// ranges over this channel, and closing a closed channel panics.
	r.closeOnce.Do(func() { close(r.packetChan) })

	log.Printf("▶️  syslog replay stopped (emitted %d packets)", r.packetsEmitted.Load())
	return nil
}

// GetPacketChannel returns the channel replayed packets are delivered on.
func (r *SyslogReplayCapture) GetPacketChannel() <-chan *Packet {
	return r.packetChan
}

// IsRunning reports whether replay is active.
func (r *SyslogReplayCapture) IsRunning() bool {
	r.startMu.Lock()
	defer r.startMu.Unlock()
	return r.running
}

// Status returns a snapshot for the UI / API.
func (r *SyslogReplayCapture) Status() ReplayStatus {
	r.mu.Lock()
	st := ReplayStatus{
		State:          r.state,
		Mode:           CaptureModeSyslogReplay,
		Speed:          r.cfg.Speed,
		Files:          len(r.cfg.Paths),
		FileIndex:      r.fileIndex,
		CurrentFile:    r.currentFile,
		LinesRead:      r.linesRead.Load(),
		RecordsMatched: r.recordsMatched.Load(),
		RecordsFilterd: r.recordsFiltered.Load(),
		RecordsSkipped: r.recordsSkipped.Load(),
		ParseFailures:  r.parseFailures.Load(),
		PacketsEmitted: r.packetsEmitted.Load(),
		Loops:          r.loops.Load(),
		Filtered:       !r.cfg.Filter.IsZero(),
		LastError:      r.lastError,
	}
	if !r.archiveHead.IsZero() {
		st.ArchiveStart = r.archiveHead.UTC().Format(time.RFC3339)
	}
	if !r.archiveNow.IsZero() {
		st.ArchiveNow = r.archiveNow.UTC().Format(time.RFC3339)
	}
	r.mu.Unlock()

	r.queueMu.Lock()
	st.Buffered = len(r.queue)
	r.queueMu.Unlock()
	return st
}

// --- read side ---

// readLoop walks the archive, parses matching records and queues them with their
// archive timestamps. It applies backpressure so a fast reader cannot outrun the
// pacer and pull an entire day file into memory.
func (r *SyslogReplayCapture) readLoop(ctx context.Context) {
	defer r.wg.Done()

	for {
		for i, path := range r.cfg.Paths {
			if ctx.Err() != nil {
				return
			}
			r.mu.Lock()
			r.fileIndex = i
			r.currentFile = filepath.Base(path)
			r.mu.Unlock()

			if err := r.readFile(ctx, path); err != nil {
				if ctx.Err() != nil {
					return
				}
				r.setLastError(fmt.Sprintf("%s: %v", filepath.Base(path), err))
				log.Printf("▶️  syslog replay: %s: %v", filepath.Base(path), err)
				// Continue to the next file: one corrupt archive should not abort a
				// multi-day replay.
			}
		}

		if !r.cfg.Loop || ctx.Err() != nil {
			break
		}
		r.loops.Add(1)
		// A loop restarts archive time, so clear the clock anchor. Without this the
		// pacer would treat the next record as billions of seconds "late" and dump
		// the whole file at once.
		r.mu.Lock()
		r.archiveHead = time.Time{}
		r.mu.Unlock()
	}

	// Drain what is queued, then mark finished. State is only "finished" once the
	// pacer has nothing left, so the UI does not claim completion mid-drain.
	for ctx.Err() == nil {
		r.queueMu.Lock()
		n := len(r.queue)
		r.queueMu.Unlock()
		if n == 0 {
			break
		}
		if !syslogSleep(ctx, replayTick) {
			return
		}
	}
	r.mu.Lock()
	if r.state == "replaying" {
		r.state = "finished"
	}
	r.mu.Unlock()
	log.Printf("▶️  syslog replay finished: %d packets from %d line(s)",
		r.packetsEmitted.Load(), r.linesRead.Load())
}

// archiveEnvelope is one line of an archive file. Both the backfill and live/raw
// archives use this shape, so one decoder covers both.
type archiveEnvelope struct {
	File string `json:"file"`
	Text string `json:"text"`

	// Live/raw archives store the whole upstream API response, whose records live
	// under "matches". Backfill archives store one record per line at the top level.
	// Decoding both into one struct lets a single pass handle either without the
	// caller having to know which kind of file it opened.
	Matches []struct {
		File string `json:"file"`
		Text string `json:"text"`
	} `json:"matches"`
}

func (r *SyslogReplayCapture) readFile(ctx context.Context, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	var src io.Reader = f
	if strings.HasSuffix(strings.ToLower(path), ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return fmt.Errorf("gzip: %w", err)
		}
		defer func() { _ = gz.Close() }()
		src = gz
	}

	sc := bufio.NewScanner(src)
	sc.Buffer(make([]byte, 0, 64*1024), replayMaxLineBytes)

	for sc.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		r.linesRead.Add(1)

		var env archiveEnvelope
		if err := json.Unmarshal([]byte(line), &env); err != nil {
			r.parseFailures.Add(1)
			continue
		}

		if len(env.Matches) > 0 {
			for _, m := range env.Matches {
				if !r.handleRecord(ctx, m.Text) {
					return ctx.Err()
				}
			}
			continue
		}
		if env.Text == "" {
			r.parseFailures.Add(1)
			continue
		}
		if !r.handleRecord(ctx, env.Text) {
			return ctx.Err()
		}
	}
	return sc.Err()
}

// handleRecord parses one raw syslog line, applies the filter and queues it.
// Returns false if the context was cancelled.
func (r *SyslogReplayCapture) handleRecord(ctx context.Context, text string) bool {
	// Parse the fields ONCE and reuse them for both filtering and packet
	// construction. Calling classifyFortiOSLine first and then re-parsing to filter
	// would double the parse cost on a 900k-record replay.
	fields := parseFortiOSFields(text)
	if len(fields) == 0 {
		r.parseFailures.Add(1)
		return true
	}

	ts := time.UnixMilli(fortiOSTimestampMS(fields))
	if !r.cfg.Filter.matches(fields, ts) {
		r.recordsFiltered.Add(1)
		return true
	}

	// Reuse the LIVE parser so replay is provably identical to what was originally
	// broadcast, including the 45-key detail allow-list that keeps attendee MACs and
	// DNS names off the wire. Any divergence here would be a privacy regression.
	pkt, outcome := classifyFortiOSLine(text)
	if pkt == nil {
		if outcome == syslogOutcomeSkipped {
			r.recordsSkipped.Add(1)
		} else {
			r.parseFailures.Add(1)
		}
		return true
	}

	// Mark the packet as replayed, not live. classifyFortiOSLine stamps
	// CaptureModeStreamedSyslog because it is shared with the live path; overriding
	// it here is what keeps recorded history visibly distinct in the browser.
	pkt.Source = CaptureModeSyslogReplay

	r.recordsMatched.Add(1)
	return r.enqueue(ctx, timedPacket{pkt: pkt, at: ts})
}

// enqueue adds a packet to the pacer queue, blocking while the queue is full so the
// reader cannot outrun the pacer. Returns false if the context was cancelled.
func (r *SyslogReplayCapture) enqueue(ctx context.Context, tp timedPacket) bool {
	for {
		r.queueMu.Lock()
		if len(r.queue) < replayReadAhead {
			r.queue = append(r.queue, tp)
			r.queueMu.Unlock()
			return true
		}
		r.queueMu.Unlock()

		if !syslogSleep(ctx, replayTick) {
			return false
		}
	}
}

// --- pace side ---

// paceLoop releases queued packets on the archive's own timeline, compressed by
// Speed.
//
// The mapping is anchored once, on the first record: wall-clock elapsed since start
// maps to archive-time elapsed since the first record's timestamp. Anchoring per
// record instead would accumulate drift, and anchoring to "now" would make a replay
// of an old archive emit everything immediately.
func (r *SyslogReplayCapture) paceLoop(ctx context.Context) {
	defer r.wg.Done()

	ticker := time.NewTicker(replayTick)
	defer ticker.Stop()

	var wallStart time.Time

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.queueMu.Lock()
			if len(r.queue) == 0 {
				r.queueMu.Unlock()
				continue
			}
			head := r.queue[0].at
			r.queueMu.Unlock()

			// Anchor on the first record actually seen.
			r.mu.Lock()
			if r.archiveHead.IsZero() {
				r.archiveHead = head
				wallStart = time.Now()
			}
			archiveHead := r.archiveHead
			r.mu.Unlock()
			if wallStart.IsZero() {
				wallStart = time.Now()
			}

			// How far into the archive we should be by now.
			elapsed := time.Since(wallStart)
			cutoff := archiveHead.Add(time.Duration(float64(elapsed) * r.cfg.Speed))

			batch := r.takeDue(cutoff)
			if len(batch) == 0 {
				continue
			}

			r.mu.Lock()
			r.archiveNow = batch[len(batch)-1].at
			r.mu.Unlock()

			for _, tp := range batch {
				select {
				case r.packetChan <- tp.pkt:
					n := r.packetsEmitted.Add(1)
					if r.cfg.MaxRecords > 0 && n >= uint64(r.cfg.MaxRecords) {
						r.mu.Lock()
						r.state = "finished"
						r.mu.Unlock()
						return
					}
				case <-ctx.Done():
					return
				default:
					// Consumer is not keeping up. Put it back rather than dropping:
					// unlike the live path, replay has no real-time obligation, so
					// falling behind is preferable to losing records from a finite
					// archive the operator is trying to review.
					r.requeue(tp)
				}
			}
		}
	}
}

// takeDue removes and returns queued packets whose archive time has arrived,
// bounded by replayMaxBatch.
func (r *SyslogReplayCapture) takeDue(cutoff time.Time) []timedPacket {
	r.queueMu.Lock()
	defer r.queueMu.Unlock()

	n := 0
	for n < len(r.queue) && n < replayMaxBatch {
		if r.queue[n].at.After(cutoff) {
			break
		}
		n++
	}
	if n == 0 {
		return nil
	}
	batch := make([]timedPacket, n)
	copy(batch, r.queue[:n])
	rest := copy(r.queue, r.queue[n:])
	for i := rest; i < len(r.queue); i++ {
		r.queue[i] = timedPacket{}
	}
	r.queue = r.queue[:rest]
	return batch
}

// requeue puts a packet back at the head of the queue.
func (r *SyslogReplayCapture) requeue(tp timedPacket) {
	r.queueMu.Lock()
	r.queue = append([]timedPacket{tp}, r.queue...)
	r.queueMu.Unlock()
}

func (r *SyslogReplayCapture) setLastError(msg string) {
	r.mu.Lock()
	r.lastError = msg
	r.mu.Unlock()
}

// --- archive discovery ---

// DiscoverArchives returns replayable archive files under dir, sorted so replay runs
// chronologically.
//
// Sorting is lexicographic on the base name, which is correct here because the
// archive naming is zero-padded ISO-8601 (fortios-2026-08-16, dt=2026-08-16/HH-MM).
// It is NOT a general-purpose chronological sort, and a future naming scheme without
// that property would silently replay out of order.
func DiscoverArchives(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		low := strings.ToLower(name)
		if !strings.HasSuffix(low, ".jsonl") && !strings.HasSuffix(low, ".jsonl.gz") &&
			!strings.HasSuffix(low, ".json") && !strings.HasSuffix(low, ".json.gz") {
			continue
		}
		out = append(out, filepath.Join(dir, name))
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil, fmt.Errorf("no archive files (*.jsonl[.gz]) in %s", dir)
	}
	return out, nil
}

// --- hot-pattern presets ---

// HotPattern is one entry of the curated pattern menu (hot-patterns.json). It is the
// bridge between the offline data analysis and this replay engine: the analysis
// measured each pattern's record counts, and Filter selects exactly those records.
type HotPattern struct {
	ID              string         `json:"id"`
	Title           string         `json:"title"`
	Description     string         `json:"description"`
	Category        string         `json:"category"`
	Severity        string         `json:"severity"`
	Filter          map[string]any `json:"filter"`
	ExpectedRecords int            `json:"expected_records"`
	ExpectedNodes   int            `json:"expected_nodes"`
	Evidence        string         `json:"evidence"`
	ReplayHint      string         `json:"replay_hint"`
}

// LoadHotPatterns reads and validates a hot-patterns.json file.
func LoadHotPatterns(path string) ([]HotPattern, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []HotPattern
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	seen := make(map[string]struct{}, len(out))
	for i, p := range out {
		if p.ID == "" {
			return nil, fmt.Errorf("pattern %d has no id", i)
		}
		if _, dup := seen[p.ID]; dup {
			// IDs address a pattern from the UI, so a duplicate would make one of
			// them unreachable.
			return nil, fmt.Errorf("duplicate pattern id %q", p.ID)
		}
		seen[p.ID] = struct{}{}
	}
	return out, nil
}

// ToFilter converts a hot-pattern's JSON filter object into a ReplayFilter.
//
// Unknown keys are an ERROR rather than being ignored. Silently dropping a key the
// engine does not implement would widen the filter — a pattern scoped to one host
// could quietly replay the entire conference, and the operator would have no
// indication that the constraint was discarded.
func (p HotPattern) ToFilter() (*ReplayFilter, error) {
	f := &ReplayFilter{}
	for key, raw := range p.Filter {
		switch strings.ToLower(key) {
		case "time_start", "time_end":
			s, ok := raw.(string)
			if !ok {
				return nil, fmt.Errorf("pattern %s: %s must be a string", p.ID, key)
			}
			t, err := parseReplayTime(s)
			if err != nil {
				return nil, fmt.Errorf("pattern %s: %s: %w", p.ID, key, err)
			}
			if strings.EqualFold(key, "time_start") {
				f.TimeStart = t
			} else {
				f.TimeEnd = t
			}
			continue
		}

		vals, err := toStringList(raw)
		if err != nil {
			return nil, fmt.Errorf("pattern %s: %s: %w", p.ID, key, err)
		}
		switch strings.ToLower(key) {
		case "type":
			f.Type = vals
		case "subtype":
			f.Subtype = vals
		case "action":
			f.Action = vals
		case "proto":
			f.Proto = vals
		case "srcip":
			f.SrcIP = vals
		case "dstip":
			f.DstIP = vals
		case "dstport":
			f.DstPort = vals
		case "srcport":
			f.SrcPort = vals
		case "app":
			f.App = vals
		case "apprisk":
			f.AppRisk = vals
		case "level":
			f.Level = vals
		case "crlevel":
			f.CRLevel = vals
		case "qtype":
			f.QType = vals
		case "policyid":
			f.PolicyID = vals
		default:
			return nil, fmt.Errorf("pattern %s: unsupported filter key %q", p.ID, key)
		}
	}
	return f, nil
}

// toStringList coerces a JSON filter value to a list of strings. Numbers are
// accepted and rendered without a decimal point, because JSON has no integer type
// and encoding/json decodes dstport 5555 as float64 5555 — formatting that naively
// would produce "5555.000000" and match nothing.
func toStringList(raw any) ([]string, error) {
	switch v := raw.(type) {
	case string:
		return []string{v}, nil
	case float64:
		return []string{formatJSONNumber(v)}, nil
	case bool:
		return []string{strconv.FormatBool(v)}, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			sub, err := toStringList(e)
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected string, number or list, got %T", raw)
	}
}

func formatJSONNumber(f float64) string {
	if f == float64(int64(f)) {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// parseReplayTime accepts the timestamp forms the pattern file and API use.
// A bare "HH:MM:SS" is rejected rather than guessed at: the archive spans several
// days, so a time with no date is ambiguous, and picking a day for the operator
// would silently replay the wrong one.
func parseReplayTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("empty time")
	}
	layouts := []string{
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04",
		"2006-01-02 15:04",
		"2006-01-02",
	}
	for _, l := range layouts {
		// Archive records carry tz="+0000", so a bare timestamp is UTC.
		if t, err := time.ParseInLocation(l, s, time.UTC); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized time %q (want RFC3339 or 'YYYY-MM-DD HH:MM:SS')", s)
}
