package capture

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Streamed FortiGate/FortiOS syslog ingest over HTTP.
//
// Originally built for the HOPE 26 conference NOC, whose upstream search endpoint
// is https://noc.hope.net/api/hunt - that "hunt" is the UPSTREAM's name for its
// endpoint and is the one place the word legitimately remains. Our own mode,
// selector and flags are all named "syslog".
//
// The upstream endpoint serves raw FortiOS/FortiGate syslog TEXT (key=value), not
// NetFlow. Each poll returns up to `limit` records plus an opaque base64 cursor that
// encodes {"f":<file>,"o":<byte offset>}.
//
// Verified upstream behaviour (2026-08-16, live against https://noc.hope.net/api/hunt):
//
//   - `tail=1` WITHOUT a cursor always returns matches:[] and forces order=oldest.
//     A cold start therefore must use `order=newest` and NO `tail` parameter.
//   - The cold-start response returns records in DESCENDING (newest-first) order and
//     its cursor points at the OLDEST record it returned, with an extra field
//     {"d":"b"} meaning "scan backwards". Reusing that cursor verbatim walks
//     BACKWARD through history forever — it never tails live traffic.
//   - To convert a cold-start cursor into a forward/live cursor we drop the "d" field
//     and advance the offset by `scanned_bytes`, which lands just past the newest
//     record already delivered. Subsequent responses return ascending-ish records and
//     forward cursors (no "d"), which are used verbatim from then on.
//   - An unparseable cursor returns HTTP 400 {"error":"bad cursor"}; a cursor naming an
//     unknown file returns 200 with cursor:null and done:true. Both are handled by
//     falling back to a fresh cold start.
//   - `limit` is server-capped at 500 regardless of what is requested.
//   - No auth. A browser-like User-Agent and `accept: application/json` are sent.
const (
	// CaptureModeStreamedSyslog is the capture-mode / packet Source value for this
	// ingest path. It ingests streamed FortiGate/FortiOS syslog over HTTP - not
	// NetFlow and not live interface capture - and was originally built for the
	// HOPE 26 conference NOC (noc.hope.net). The name describes the transport
	// rather than the venue so the mode reads correctly wherever it is reused.
	//
	// NOTE: this value is serialized - it goes out over the WebSocket in every
	// packet's "source" field and in the /api/syslog/status mode report - so
	// changing it is a wire-format change for any consumer.
	CaptureModeStreamedSyslog = "streamed_syslog"

	// HOPE26SyslogURL is the HOPE 26 NOC upstream this source was built against
	// (gone since the event). There is deliberately no default: an operator names
	// their event's endpoint with -syslog-url.
	HOPE26SyslogURL = "https://noc.hope.net/api/hunt"

	// DefaultSyslogInterval is the base poll interval; actual sleeps jitter around it.
	DefaultSyslogInterval = 4 * time.Second

	// DefaultSyslogLimit is the records-per-poll request size (upstream caps at 500).
	DefaultSyslogLimit = 500

	// syslogUserAgent is a browser-like UA, which the upstream expects.
	syslogUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) " +
		"AppleWebKit/537.36 (KHTML, like Gecko) Chrome/128.0.0.0 Safari/537.36"

	// syslogJitterFraction spreads poll sleeps +/-25% around the configured interval so
	// many instances do not synchronize onto the upstream.
	syslogJitterFraction = 0.25

	// syslogMinSize is the floor applied to Packet.Size when a record reports
	// sentbyte=0 and rcvdbyte=0. Deny/blocked records legitimately carry zero bytes,
	// but a zero-size packet is invisible in the renderer (it scales sprite/particle
	// size by Size), so those flows would silently vanish from the visualization.
	// 64 bytes is the minimum Ethernet frame size, making it a truthful lower bound
	// for "a packet existed but carried no payload we were told about".
	syslogMinSize = 64

	// syslogPacerTick is how often the pacer releases buffered packets. Small enough
	// that a 500-record burst spread over ~4s looks continuous to the renderer.
	//
	// Measured against live HOPE 26 traffic this must not be too small. takeBatch
	// releases at least one packet per tick, so the tick sets a *floor* release rate of
	// 1/tick. At 50ms that floor is 20 pkt/s, but the observed live arrival rate is
	// ~14 pkt/s (~56 records per 4s poll). Draining faster than data arrives empties
	// the buffer partway through each interval and the canvas goes blank until the next
	// poll lands. 100ms puts the floor at 10 pkt/s, just under the arrival rate, so the
	// buffer stays primed and output is continuous. Still far finer than one frame at
	// 60fps, so bursts remain smooth.
	syslogPacerTick = 100 * time.Millisecond

	// syslogPacerBufferMax bounds the pacer buffer. Beyond this the OLDEST packets are
	// dropped (counted in status) so a sustained upstream burst cannot grow memory
	// without limit. Sized at ~4 full polls' worth of records.
	syslogPacerBufferMax = 2000

	// backoff bounds for upstream failures — never hot-loop against the API.
	syslogBackoffMin = 2 * time.Second
	syslogBackoffMax = 60 * time.Second
)

// SyslogStatus is the public ingest state for the UI / API.
//
// It deliberately does NOT include the configured upstream URL or any request
// headers: this status is served by an unauthenticated public endpoint, so it
// reports only counters and operational state, never connection material.
type SyslogStatus struct {
	State           string `json:"state"` // "stopped" | "polling" | "backoff" | "error"
	IntervalMS      int64  `json:"interval_ms"`
	Limit           int    `json:"limit"`
	PollsOK         uint64 `json:"polls_ok"`
	PollsBad        uint64 `json:"polls_bad"`
	RecordsParsed   uint64 `json:"records_parsed"`
	RecordsSkipped  uint64 `json:"records_skipped"`
	ParseFailures   uint64 `json:"parse_failures"`
	PacketsEmitted  uint64 `json:"packets_emitted"`
	PacketsDropped  uint64 `json:"packets_dropped"`
	Buffered        int    `json:"buffered"`
	Cursor          string `json:"cursor,omitempty"`      // decoded file+offset, human readable
	CursorFile      string `json:"cursor_file,omitempty"` // e.g. "fortios-2026-08-16"
	CursorOffset    int64  `json:"cursor_offset,omitempty"`
	ColdStarts      uint64 `json:"cold_starts"`
	BackoffMS       int64  `json:"backoff_ms,omitempty"`
	LastPollAt      string `json:"last_poll_at,omitempty"`
	LastRecordAt    string `json:"last_record_at,omitempty"`
	LastError       string `json:"last_error,omitempty"`
	SubscriberCnt   int    `json:"subscribers"`
	ArchiveEnabled  bool   `json:"archive_enabled"`
	ArchiveRawOK    uint64 `json:"archive_raw_ok,omitempty"`
	ArchiveParsedOK uint64 `json:"archive_parsed_ok,omitempty"`
	ArchiveDropped  uint64 `json:"archive_dropped,omitempty"`
	ArchiveErrors   uint64 `json:"archive_errors,omitempty"`
	ArchiveLastErr  string `json:"archive_last_error,omitempty"`
}

// SyslogConfig configures the streamed syslog poller.
type SyslogConfig struct {
	URL      string        // base endpoint; required
	Interval time.Duration // base poll interval; defaults to DefaultSyslogInterval
	Limit    int           // records per poll; defaults to DefaultSyslogLimit (server caps at 500)
	Client   *http.Client  // optional; defaults to a 30s-timeout client
	Archiver *S3Archiver   // optional; nil disables archiving
}

func (c SyslogConfig) withDefaults() SyslogConfig {
	if c.Interval <= 0 {
		c.Interval = DefaultSyslogInterval
	}
	if c.Limit <= 0 || c.Limit > 500 {
		c.Limit = DefaultSyslogLimit
	}
	if c.Client == nil {
		c.Client = &http.Client{Timeout: 30 * time.Second}
	}
	return c
}

// syslogResponse is the upstream JSON envelope.
type syslogResponse struct {
	Matches []struct {
		File string `json:"file"`
		Text string `json:"text"`
	} `json:"matches"`
	Cursor       *string `json:"cursor"`
	Done         bool    `json:"done"`
	ScannedBytes int64   `json:"scanned_bytes"`
	Matched      int     `json:"matched"`
	File         *string `json:"file"`
	TotalBytes   int64   `json:"total_bytes"`
	Order        string  `json:"order"`
}

// syslogCursor is the decoded cursor payload: file + byte offset (+ optional direction).
type syslogCursor struct {
	File      string `json:"f"`
	Offset    int64  `json:"o"`
	Direction string `json:"d,omitempty"` // "b" == backward (cold-start cursors only)
}

func decodeSyslogCursor(s string) (syslogCursor, error) {
	var c syslogCursor
	if s == "" {
		return c, fmt.Errorf("empty cursor")
	}
	// Upstream emits unpadded base64; accept both URL-safe and standard alphabets.
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		if raw, err = base64.RawStdEncoding.DecodeString(s); err != nil {
			return c, fmt.Errorf("decode cursor base64: %w", err)
		}
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, fmt.Errorf("decode cursor json: %w", err)
	}
	if c.File == "" {
		return c, fmt.Errorf("cursor missing file")
	}
	return c, nil
}

func encodeSyslogCursor(c syslogCursor) string {
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// forwardCursor converts any cursor into a live/forward-tailing cursor. Cold-start
// cursors carry {"d":"b"} and point at the OLDEST record returned, so the offset is
// advanced past everything already delivered (scannedBytes) and the direction dropped.
func forwardCursor(c syslogCursor, scannedBytes int64) syslogCursor {
	if c.Direction != "" {
		c.Offset += scannedBytes
		c.Direction = ""
	}
	return c
}

// --- manager (one process-wide poller, fan-out to WS subscribers) ---

// SyslogManager polls the upstream syslog API, parses FortiOS syslog records into
// Packets, paces them out smoothly, and fans them out to subscribers.
type SyslogManager struct {
	cfg SyslogConfig

	mu         sync.Mutex
	state      string
	lastError  string
	lastPoll   time.Time
	lastRecord time.Time
	cursor     syslogCursor
	backoff    time.Duration
	subs       map[chan *Packet]struct{}

	// pacer buffer, guarded by bufMu
	bufMu sync.Mutex
	buf   []*Packet

	pollsOK        atomic.Uint64
	pollsBad       atomic.Uint64
	recordsParsed  atomic.Uint64
	recordsSkipped atomic.Uint64
	parseFailures  atomic.Uint64
	packetsEmitted atomic.Uint64
	packetsDropped atomic.Uint64
	coldStarts     atomic.Uint64

	running bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	startMu sync.Mutex
}

var (
	globalSyslogOnce sync.Once
	globalSyslog     *SyslogManager
)

// GetSyslogManager returns the process-wide syslog ingest manager, creating it on first
// use with default configuration.
func GetSyslogManager() *SyslogManager {
	globalSyslogOnce.Do(func() {
		globalSyslog = NewSyslogManager(SyslogConfig{})
	})
	return globalSyslog
}

// ConfigureSyslogManager initializes the process-wide manager with cfg. It must be
// called before the first GetSyslogManager() (i.e. at startup) to take effect; if the
// manager already exists, cfg is ignored and the existing manager is returned.
func ConfigureSyslogManager(cfg SyslogConfig) *SyslogManager {
	globalSyslogOnce.Do(func() {
		globalSyslog = NewSyslogManager(cfg)
	})
	return globalSyslog
}

// NewSyslogManager builds an unstarted syslog manager.
func NewSyslogManager(cfg SyslogConfig) *SyslogManager {
	return &SyslogManager{
		cfg:   cfg.withDefaults(),
		state: "stopped",
		subs:  make(map[chan *Packet]struct{}),
	}
}

// Start launches the poll and pace goroutines. Safe to call more than once; extra
// calls are no-ops.
func (m *SyslogManager) Start() error {
	m.startMu.Lock()
	defer m.startMu.Unlock()
	if m.running {
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.running = true

	m.mu.Lock()
	m.state = "polling"
	m.mu.Unlock()

	m.wg.Add(2)
	go m.pollLoop(ctx)
	go m.paceLoop(ctx)

	log.Printf("🎯 streamed syslog ingest started (interval %s, limit %d, pacing buffer max %d)",
		m.cfg.Interval, m.cfg.Limit, syslogPacerBufferMax)
	return nil
}

// Stop cancels both goroutines and waits for them to exit. Subscribers stay attached
// so WebSocket clients survive a restart.
func (m *SyslogManager) Stop() error {
	m.startMu.Lock()
	cancel := m.cancel
	wasRunning := m.running
	m.running = false
	m.cancel = nil
	m.startMu.Unlock()

	if !wasRunning {
		return nil
	}
	if cancel != nil {
		cancel()
	}
	m.wg.Wait()

	m.mu.Lock()
	m.state = "stopped"
	m.mu.Unlock()

	m.bufMu.Lock()
	m.buf = nil
	m.bufMu.Unlock()

	log.Printf("🎯 streamed syslog ingest stopped")
	return nil
}

// IsRunning reports whether the poller is active.
func (m *SyslogManager) IsRunning() bool {
	m.startMu.Lock()
	defer m.startMu.Unlock()
	return m.running
}

// Status returns a snapshot for the UI / API.
func (m *SyslogManager) Status() SyslogStatus {
	m.mu.Lock()
	st := SyslogStatus{
		State:          m.state,
		IntervalMS:     m.cfg.Interval.Milliseconds(),
		Limit:          m.cfg.Limit,
		PollsOK:        m.pollsOK.Load(),
		PollsBad:       m.pollsBad.Load(),
		RecordsParsed:  m.recordsParsed.Load(),
		RecordsSkipped: m.recordsSkipped.Load(),
		ParseFailures:  m.parseFailures.Load(),
		PacketsEmitted: m.packetsEmitted.Load(),
		PacketsDropped: m.packetsDropped.Load(),
		ColdStarts:     m.coldStarts.Load(),
		LastError:      m.lastError,
		SubscriberCnt:  len(m.subs),
	}
	if m.cursor.File != "" {
		st.CursorFile = m.cursor.File
		st.CursorOffset = m.cursor.Offset
		st.Cursor = fmt.Sprintf("%s@%d", m.cursor.File, m.cursor.Offset)
	}
	if m.backoff > 0 {
		st.BackoffMS = m.backoff.Milliseconds()
	}
	if !m.lastPoll.IsZero() {
		st.LastPollAt = m.lastPoll.UTC().Format(time.RFC3339)
	}
	if !m.lastRecord.IsZero() {
		st.LastRecordAt = m.lastRecord.UTC().Format(time.RFC3339)
	}
	m.mu.Unlock()

	m.bufMu.Lock()
	st.Buffered = len(m.buf)
	m.bufMu.Unlock()

	if a := m.cfg.Archiver; a != nil {
		ast := a.Status()
		st.ArchiveEnabled = ast.Enabled
		st.ArchiveRawOK = ast.RawUploaded
		st.ArchiveParsedOK = ast.ParsedUploaded
		st.ArchiveDropped = ast.Dropped
		st.ArchiveErrors = ast.Errors
		st.ArchiveLastErr = ast.LastError
	}
	return st
}

// --- poll loop ---

func (m *SyslogManager) pollLoop(ctx context.Context) {
	defer m.wg.Done()

	for {
		if ctx.Err() != nil {
			return
		}

		n, err := m.pollOnce(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			d := m.bumpBackoff()
			bad := m.pollsBad.Load()
			if bad == 1 || bad%10 == 0 {
				log.Printf("🎯 syslog poll failed (n=%d): %v — backing off %s", bad, err, d)
			}
			if !syslogSleep(ctx, d) {
				return
			}
			continue
		}

		m.clearBackoff()

		// Sleep the full interval; the pacer drains the buffer meanwhile. When a poll
		// returned a full page there is more history to catch up on, so poll again
		// promptly rather than idling.
		wait := syslogJitter(m.cfg.Interval)
		if n >= m.cfg.Limit {
			wait = syslogPacerTick
		}
		if !syslogSleep(ctx, wait) {
			return
		}
	}
}

// pollOnce performs a single upstream request and buffers the resulting packets.
// It returns the number of records received. Poll outcome counters are recorded here
// (not in pollLoop) so status is accurate no matter who drives the poll.
func (m *SyslogManager) pollOnce(ctx context.Context) (n int, err error) {
	defer func() {
		// A cancelled context is a shutdown, not an upstream failure.
		if err != nil {
			if ctx.Err() == nil {
				m.pollsBad.Add(1)
			}
			return
		}
		m.pollsOK.Add(1)
	}()

	m.mu.Lock()
	cur := m.cursor
	m.mu.Unlock()

	reqURL, cold, err := m.buildURL(cur)
	if err != nil {
		return 0, err
	}
	if cold {
		m.coldStarts.Add(1)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("accept", "application/json")
	req.Header.Set("User-Agent", syslogUserAgent)

	resp, err := m.cfg.Client.Do(req)
	if err != nil {
		m.setLastError(err.Error())
		return 0, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	// Bound the read so a pathological upstream cannot exhaust memory.
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		m.setLastError(err.Error())
		return 0, fmt.Errorf("read body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		// HTTP 400 "bad cursor" means our persisted position is unusable; reset to a
		// cold start so we recover instead of looping on a poisoned cursor forever.
		if resp.StatusCode == http.StatusBadRequest && cur.File != "" {
			log.Printf("🎯 syslog: upstream rejected cursor (HTTP 400) — resetting to cold start")
			m.resetCursor()
		}
		e := fmt.Sprintf("upstream HTTP %d", resp.StatusCode)
		m.setLastError(e)
		return 0, fmt.Errorf("%s", e)
	}

	var hr syslogResponse
	if err := json.Unmarshal(body, &hr); err != nil {
		m.setLastError("bad JSON from upstream")
		return 0, fmt.Errorf("decode response: %w", err)
	}

	// Archive the exact upstream JSON, best-effort and never blocking.
	if a := m.cfg.Archiver; a != nil {
		a.ArchiveRaw(body)
	}

	// Advance the cursor. A nil cursor with done=true means the file we named is gone
	// (e.g. daily rollover), so drop back to a cold start on the current file.
	if hr.Cursor == nil || *hr.Cursor == "" {
		if hr.Done {
			log.Printf("🎯 syslog: upstream returned no cursor (done) — resetting to cold start")
			m.resetCursor()
		}
	} else if nc, err := decodeSyslogCursor(*hr.Cursor); err == nil {
		m.setCursor(forwardCursor(nc, hr.ScannedBytes))
	} else {
		log.Printf("🎯 syslog: undecodable cursor from upstream: %v", err)
	}

	m.mu.Lock()
	m.lastPoll = time.Now()
	m.lastError = ""
	if m.state != "stopped" {
		m.state = "polling"
	}
	m.mu.Unlock()

	// Parse records into packets.
	pkts := make([]*Packet, 0, len(hr.Matches))
	for _, mt := range hr.Matches {
		p, outcome := classifyFortiOSLine(mt.Text)
		if p == nil {
			// Non-traffic records (wireless/system events) are an expected, large
			// fraction of this feed and are counted separately from malformed ones so
			// a genuine parser regression is not camouflaged by them.
			if outcome == syslogOutcomeSkipped {
				m.recordsSkipped.Add(1)
			} else {
				m.parseFailures.Add(1)
			}
			continue
		}
		m.recordsParsed.Add(1)
		pkts = append(pkts, p)
	}

	if len(pkts) > 0 {
		m.mu.Lock()
		m.lastRecord = time.Now()
		m.mu.Unlock()
		if a := m.cfg.Archiver; a != nil {
			a.ArchiveParsed(pkts)
		}
		m.bufferPackets(pkts)
	}

	return len(hr.Matches), nil
}

// buildURL constructs the poll URL. With no cursor it builds a COLD START
// (order=newest, no tail) because tail=1 without a cursor returns zero matches
// upstream. With a cursor it builds a tailing request.
func (m *SyslogManager) buildURL(cur syslogCursor) (string, bool, error) {
	u, err := url.Parse(m.cfg.URL)
	if err != nil {
		return "", false, fmt.Errorf("bad syslog URL: %w", err)
	}
	q := u.Query()
	q.Set("q", "")
	q.Set("mode", "plain")
	q.Set("file", "all")
	q.Set("limit", strconv.Itoa(m.cfg.Limit))

	cold := cur.File == ""
	if cold {
		// Verified: tail=1 with no cursor yields matches:[]; order=newest yields records.
		q.Set("order", "newest")
	} else {
		q.Set("tail", "1")
		q.Set("cursor", encodeSyslogCursor(cur))
	}
	u.RawQuery = q.Encode()
	return u.String(), cold, nil
}

func (m *SyslogManager) setCursor(c syslogCursor) {
	m.mu.Lock()
	m.cursor = c
	m.mu.Unlock()
}

func (m *SyslogManager) resetCursor() {
	m.mu.Lock()
	m.cursor = syslogCursor{}
	m.mu.Unlock()
}

func (m *SyslogManager) setLastError(msg string) {
	m.mu.Lock()
	m.lastError = msg
	m.mu.Unlock()
}

func (m *SyslogManager) bumpBackoff() time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.backoff <= 0 {
		m.backoff = syslogBackoffMin
	} else {
		m.backoff *= 2
		if m.backoff > syslogBackoffMax {
			m.backoff = syslogBackoffMax
		}
	}
	m.state = "backoff"
	return m.backoff
}

func (m *SyslogManager) clearBackoff() {
	m.mu.Lock()
	m.backoff = 0
	m.mu.Unlock()
}

// --- pacing buffer ---
//
// Records arrive in bursts of up to 500 every few seconds. Emitting them on arrival
// strobes the renderer (one huge spike, then nothing). Instead each burst is buffered
// and metered out on a fast tick, releasing roughly buffered/(remaining ticks) packets
// per tick so the buffer drains evenly across one poll interval.

func (m *SyslogManager) bufferPackets(pkts []*Packet) {
	m.bufMu.Lock()
	m.buf = append(m.buf, pkts...)
	// Overrun: bound the buffer, dropping OLDEST first (stale packets are the least
	// interesting for a live view) and counting the drops.
	if over := len(m.buf) - syslogPacerBufferMax; over > 0 {
		m.buf = m.buf[over:]
		m.bufMu.Unlock()
		m.packetsDropped.Add(uint64(over))
		dropped := m.packetsDropped.Load()
		log.Printf("🎯 syslog pacer overrun: dropped %d oldest packets (total dropped=%d)", over, dropped)
		return
	}
	m.bufMu.Unlock()
}

// ticksPerInterval is how many pacer ticks fit in one poll interval (min 1).
func (m *SyslogManager) ticksPerInterval() int {
	n := int(m.cfg.Interval / syslogPacerTick)
	if n < 1 {
		n = 1
	}
	return n
}

func (m *SyslogManager) paceLoop(ctx context.Context) {
	defer m.wg.Done()

	ticker := time.NewTicker(syslogPacerTick)
	defer ticker.Stop()

	ticks := m.ticksPerInterval()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			batch := m.takeBatch(ticks)
			// Underrun: nothing buffered, so emit nothing. We never synthesize filler
			// packets — an idle upstream must look idle, not fabricated.
			for _, p := range batch {
				m.broadcast(p)
				m.packetsEmitted.Add(1)
			}
		}
	}
}

// takeBatch removes and returns the packets due for release this tick: an even share
// of the buffer across the remaining ticks in the interval, always at least 1 so a
// small buffer still drains.
func (m *SyslogManager) takeBatch(ticks int) []*Packet {
	m.bufMu.Lock()
	defer m.bufMu.Unlock()

	n := len(m.buf)
	if n == 0 {
		return nil
	}
	take := n / ticks
	if take < 1 {
		take = 1
	}
	if take > n {
		take = n
	}
	batch := make([]*Packet, take)
	copy(batch, m.buf[:take])
	// Shift the remainder down and clear the tail so released packets are not retained.
	rest := copy(m.buf, m.buf[take:])
	for i := rest; i < n; i++ {
		m.buf[i] = nil
	}
	m.buf = m.buf[:rest]
	return batch
}

// --- fan-out ---

func (m *SyslogManager) broadcast(p *Packet) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for ch := range m.subs {
		select {
		case ch <- p:
		default:
			// Drop if a subscriber is slow — never block the pacer.
		}
	}
}

func (m *SyslogManager) subscribe(ch chan *Packet) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.subs == nil {
		m.subs = make(map[chan *Packet]struct{})
	}
	m.subs[ch] = struct{}{}
}

func (m *SyslogManager) unsubscribe(ch chan *Packet) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.subs, ch)
}

// syslogSleep waits d, returning false if ctx was cancelled first.
func syslogSleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// syslogJitter spreads d by +/-syslogJitterFraction.
func syslogJitter(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	span := float64(d) * syslogJitterFraction
	// rand.Float64 in [0,1) -> offset in [-span, +span)
	return time.Duration(float64(d) + (rand.Float64()*2-1)*span)
}

// --- FortiOS syslog parsing ---

// syslogOutcome is how one upstream record was classified. "Not traffic" and
// "malformed" are deliberately distinct: conflating them lets a real parser
// regression hide inside a large, permanently-expected skip count.
type syslogOutcome int

const (
	// syslogOutcomePacket: a flow was extracted and will be visualized.
	syslogOutcomePacket syslogOutcome = iota

	// syslogOutcomeSkipped: a well-formed record that carries no flow to draw.
	// FortiOS type="event" records (wireless assoc/deauth/rogue-AP, system
	// perf-stats, ...) describe device or radio state, not a conversation between
	// two endpoints. Verified against 2000 live HOPE-26 records: every type=traffic
	// and type=utm record carried both srcip and dstip, and every record missing an
	// endpoint was type=event. These are correct skips, not data loss.
	syslogOutcomeSkipped

	// syslogOutcomeMalformed: the record should have described a flow but could not
	// be parsed — no key=value fields at all, or a flow-bearing record (traffic/utm)
	// missing an endpoint, which means truncation or an upstream format change.
	// This counter going above ~zero is a real alarm.
	syslogOutcomeMalformed
)

// ParseFortiOSLine parses one FortiOS/FortiGate syslog record into a Packet.
// It returns nil when the line carries no usable flow. Callers that report counters
// should use classifyFortiOSLine so a non-traffic record is not miscounted as a
// parse failure.
func ParseFortiOSLine(line string) *Packet {
	p, _ := classifyFortiOSLine(line)
	return p
}

// classifyFortiOSLine parses one record and reports why no Packet was produced.
//
// A nil Packet with syslogOutcomeSkipped is normal and expected (roughly 10-27% of
// the HOPE-26 feed is wireless event logging); a nil Packet with
// syslogOutcomeMalformed means we are losing something we should be drawing.
func classifyFortiOSLine(line string) (*Packet, syslogOutcome) {
	f := parseFortiOSFields(line)
	if len(f) == 0 {
		// No key=value pairs at all: garbage, or a line truncated before its first
		// field. Nothing can be said about it, so it is malformed rather than skipped.
		return nil, syslogOutcomeMalformed
	}

	src := f["srcip"]
	dst := f["dstip"]
	if src == "" || dst == "" {
		// Event records (rogue AP, wireless assoc, admin login, ...) carry no flow
		// endpoints. There is nothing to draw, so skip rather than invent addresses.
		// A traffic/utm record missing an endpoint is a different story: those always
		// carry both upstream, so treat it as malformed and let it show up in status.
		if fortiOSRecordCarriesFlow(f) {
			return nil, syslogOutcomeMalformed
		}
		return nil, syslogOutcomeSkipped
	}

	proto := fortiOSProtocol(f["proto"])

	// Size from sentbyte+rcvdbyte. Deny/blocked flows report 0/0; a zero-size packet
	// is invisible in the renderer, so fall back to a minimum-frame floor.
	size := atoiSafe(f["sentbyte"]) + atoiSafe(f["rcvdbyte"])
	if size <= 0 {
		size = syslogMinSize
	}

	return &Packet{
		Type:      "packet",
		Src:       src,
		Dst:       dst,
		SrcPort:   atoiSafe(f["srcport"]),
		DstPort:   atoiSafe(f["dstport"]),
		Size:      size,
		Protocol:  proto,
		Timestamp: fortiOSTimestampMS(f),
		Source:    CaptureModeStreamedSyslog,
		Detail:    fortiOSDetail(f),
	}, syslogOutcomePacket
}

// fortiOSDetailFields is the allow-list of log fields forwarded to the browser for
// node inspection, in display order.
//
// Default-deny by design. A live sample of 553 HOPE-26 records carried 115 distinct
// keys; forwarding all of them would put attendee-identifying data on a world-
// readable dashboard. Specifically excluded, and why:
//
//   - srcmac, mastersrcmac, stamac — client hardware addresses. Present in 71% of
//     records and they identify a *person's device* across sessions and SSIDs. This
//     is the single most sensitive field in the feed.
//   - qname — the DNS name requested (24% of records). This is attendee browsing
//     history: the live sample includes www.facebook.com and account/oauth
//     endpoints. Not appropriate for a public wall display.
//   - msg, logdesc — free text that frequently embeds a client MAC ("AP sent
//     deauthentication frame to client b6:a4:...") , so allow-listing them would
//     reintroduce MACs through the back door.
//   - user, authserver, group — always "N/A" in this deployment, so they add no
//     value while being exactly the fields that would leak identity if that ever
//     changed upstream.
//   - poluuid, devid, apsn, sn, eventtime, xid — internal identifiers with no
//     operator meaning at a glance.
//
// What remains answers "what is this flow and why was it allowed/blocked" without
// identifying who generated it.
var fortiOSDetailFields = []string{
	// What kind of record put this node on screen.
	"type", "subtype", "level", "action", "utmaction",
	// Where it entered and left, and geography.
	"srcintf", "srcintfrole", "dstintf", "dstintfrole", "srccountry", "dstcountry",
	// Which rule matched.
	"policyid", "policyname", "policytype", "service",
	// Application identification and risk.
	"app", "appcat", "apprisk", "appact", "applist", "profile", "eventtype",
	// Web filtering verdict (category description, not the URL/qname itself).
	"cat", "catdesc",
	// Wireless placement — the AP name and radio, which is operationally useful
	// at a conference and describes infrastructure rather than a client.
	"ap", "srcssid", "channel", "radioband", "signal", "snr",
	// Volume and session accounting.
	"sentbyte", "rcvdbyte", "sentpkt", "rcvdpkt", "duration", "sessionid",
	// NAT translation, so an operator can tie a private source to the public IP.
	"trandisp", "transip", "transport",
	// Reputation scoring when present.
	"crscore", "craction",
	// Device and time context.
	"devname", "vd", "date", "time", "tz", "logid",
}

// fortiOSDetailMaxValueLen bounds any single forwarded value. Nothing in the
// allow-list is legitimately long, so this only ever truncates a malformed or
// hostile record — it keeps a crafted log line from bloating every WebSocket frame.
const fortiOSDetailMaxValueLen = 160

// fortiOSDetail projects a parsed record onto the allow-list. Returns nil (not an
// empty map) when nothing matched, so `omitempty` drops the key from the wire.
func fortiOSDetail(f map[string]string) map[string]string {
	var d map[string]string
	for _, k := range fortiOSDetailFields {
		v := f[k]
		if v == "" || v == "N/A" {
			continue
		}
		if len(v) > fortiOSDetailMaxValueLen {
			v = v[:fortiOSDetailMaxValueLen] + "…"
		}
		if d == nil {
			d = make(map[string]string, len(fortiOSDetailFields))
		}
		d[k] = v
	}
	return d
}

// fortiOSRecordCarriesFlow reports whether a record's own type claims to describe a
// conversation between two endpoints. FortiOS "traffic" (session logs) and "utm"
// (dns/webfilter/ssl inspection of a session) always carry srcip+dstip; "event"
// describes device/radio state and never does. An unrecognized or absent type is
// treated as flow-bearing so a future upstream log type that DOES carry traffic
// surfaces as malformed instead of being silently skipped.
func fortiOSRecordCarriesFlow(f map[string]string) bool {
	return f["type"] != "event"
}

// parseFortiOSFields splits a FortiOS syslog line into key=value pairs.
//
// Values may be bare (srcip=192.168.66.35) or double-quoted, and quoted values may
// contain spaces (srcintf="HOPE 26") — so this is a small state machine rather than
// a whitespace split. The leading syslog priority (`<189>`) and any `date=`-prefixed
// preamble are handled naturally because parsing starts at the first `key=`.
func parseFortiOSFields(line string) map[string]string {
	// Strip a leading syslog priority such as "<189>".
	if strings.HasPrefix(line, "<") {
		if i := strings.IndexByte(line, '>'); i > 0 && i <= 5 {
			line = line[i+1:]
		}
	}

	fields := make(map[string]string, 32)
	i, n := 0, len(line)
	for i < n {
		// Skip separators.
		for i < n && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}

		// Read key up to '='.
		keyStart := i
		for i < n && line[i] != '=' && line[i] != ' ' && line[i] != '\t' {
			i++
		}
		if i >= n || line[i] != '=' {
			// Bare token with no '=' (truncated line or free text) — skip it.
			continue
		}
		key := line[keyStart:i]
		i++ // consume '='
		if key == "" {
			continue
		}

		// Read value: quoted (may contain spaces) or bare (up to next space).
		var val string
		if i < n && line[i] == '"' {
			i++
			var sb strings.Builder
			for i < n {
				c := line[i]
				if c == '\\' && i+1 < n {
					// Preserve escaped characters (e.g. \" inside msg="...").
					sb.WriteByte(line[i+1])
					i += 2
					continue
				}
				if c == '"' {
					i++ // consume closing quote
					break
				}
				sb.WriteByte(c)
				i++
			}
			// An unterminated quote (truncated line) still yields what we read.
			val = sb.String()
		} else {
			valStart := i
			for i < n && line[i] != ' ' && line[i] != '\t' {
				i++
			}
			val = line[valStart:i]
		}
		fields[key] = val
	}
	return fields
}

// fortiOSProtocol maps an IANA protocol number to the pipeline's protocol constant.
func fortiOSProtocol(s string) string {
	switch s {
	case "6":
		return ProtocolTCP
	case "17":
		return ProtocolUDP
	case "1":
		return ProtocolICMP
	default:
		return ProtocolOther
	}
}

// fortiOS eventtime sanity window: reject conversions that land outside a plausible
// range so a unit mis-detection can never emit 1970 or year-56000 timestamps.
var (
	syslogTimeFloorMS = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	syslogTimeCeilMS  = time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
)

// fortiOSTimestampMS derives a Unix-millisecond timestamp, preferring `eventtime`
// (nanoseconds on this device) and falling back to date+time+tz. If nothing sane is
// available it returns the current time so the packet still renders in the live view.
func fortiOSTimestampMS(f map[string]string) int64 {
	if ms, ok := eventTimeToUnixMS(f["eventtime"]); ok {
		return ms
	}
	if ms, ok := fortiOSDateTimeToUnixMS(f["date"], f["time"], f["tz"]); ok {
		return ms
	}
	return time.Now().UnixMilli()
}

// eventTimeToUnixMS converts a FortiOS `eventtime` to Unix milliseconds.
//
// FortiOS emits eventtime in nanoseconds on modern firmware (the HOPE-26 FortiGate
// sends e.g. 1786881289095491228 == 2026-08-16T11:54:49Z) but seconds/µs on others,
// so the unit is detected by magnitude and the result range-checked.
func eventTimeToUnixMS(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v <= 0 {
		return 0, false
	}

	// Try each plausible unit, newest firmware first, and accept the first that lands
	// inside the sanity window.
	for _, div := range []int64{
		1_000_000, // nanoseconds  -> ms
		1_000,     // microseconds -> ms
		1,         // milliseconds -> ms
	} {
		if ms := v / div; ms >= syslogTimeFloorMS && ms <= syslogTimeCeilMS {
			return ms, true
		}
	}
	// Seconds -> ms.
	if ms := v * 1000; ms >= syslogTimeFloorMS && ms <= syslogTimeCeilMS {
		return ms, true
	}
	return 0, false
}

// fortiOSDateTimeToUnixMS parses `date=2026-08-16 time=11:42:13` with an optional
// tz="+0000" offset.
func fortiOSDateTimeToUnixMS(date, tod, tz string) (int64, bool) {
	if date == "" || tod == "" {
		return 0, false
	}
	loc := time.UTC
	if tz != "" {
		if t, err := time.Parse("-0700", tz); err == nil {
			loc = t.Location()
		}
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", date+" "+tod, loc)
	if err != nil {
		return 0, false
	}
	ms := t.UnixMilli()
	if ms < syslogTimeFloorMS || ms > syslogTimeCeilMS {
		return 0, false
	}
	return ms, true
}

func atoiSafe(s string) int {
	if s == "" {
		return 0
	}
	v, err := strconv.Atoi(s)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

// --- PacketCapture adapter (one per WebSocket client) ---

// StreamedSyslogCapture fans in packets from the process-wide SyslogManager.
type StreamedSyslogCapture struct {
	mgr        *SyslogManager
	packetChan chan *Packet
	running    bool
	mu         sync.Mutex
}

// NewStreamedSyslogCapture creates a subscriber capture for streamed syslog mode.
func NewStreamedSyslogCapture() *StreamedSyslogCapture {
	return &StreamedSyslogCapture{
		mgr:        GetSyslogManager(),
		packetChan: make(chan *Packet, 8192),
	}
}

func (h *StreamedSyslogCapture) Start() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.running {
		return fmt.Errorf("syslog capture already running")
	}
	h.mgr.subscribe(h.packetChan)
	h.running = true
	st := h.mgr.Status()
	if st.State == "stopped" {
		log.Printf("🎯 syslog capture subscribed (poller is stopped — start the server with -syslog-enable)")
	} else {
		log.Printf("🎯 syslog capture subscribed (poller %s, cursor %s)", st.State, st.Cursor)
	}
	return nil
}

func (h *StreamedSyslogCapture) Stop() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.running {
		return fmt.Errorf("syslog capture not running")
	}
	h.mgr.unsubscribe(h.packetChan)
	h.running = false
	return nil
}

func (h *StreamedSyslogCapture) GetPacketChannel() <-chan *Packet {
	return h.packetChan
}
