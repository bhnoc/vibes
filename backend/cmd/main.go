package main

import (
	"path"
	"io/fs"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net"
	"net/http"
	"os"
	"context"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/c-robinson/iplib"
	"github.com/gorilla/websocket"
	"vibes-network-visualizer/internal/capture"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 60 * time.Second
	pingPeriod     = (pongWait * 9) / 10
	maxMessageSize = 512
)

var (
	addr        = flag.String("addr", ":8080", "http service address")
	brandName   = flag.String("brand-name", "vibes", "site name shown in the header and browser tab")
	iface       = flag.String("iface", "", "network interface to capture (empty for simulated data)")
	pcapFile    = flag.String("pcap", "", "path to PCAP file for replay mode")
	replaySpeed = flag.Float64("speed", 1.0, "replay speed multiplier (1.0 = real-time, 2.0 = 2x speed)")
	storageDir  = flag.String("storage", "/data/pcaps", "directory containing PCAP archives for time window playback")
	useDumpcap  = flag.Bool("dumpcap", false, "use external dumpcap for high-performance capture (requires dumpcap to be running)")
	dumpcapDir  = flag.String("dumpcap-dir", "/data/pcaps", "directory where dumpcap writes PCAP files")
	launchDumpcap = flag.Bool("launch-dumpcap", false, "automatically launch dumpcap process if not running")
	dumpcapFileSizeMB = flag.Int("dumpcap-filesize-mb", 500, "dumpcap ring: size per file in MB")
	dumpcapRingFiles  = flag.Int("dumpcap-ring-files", 20, "dumpcap ring: number of files before overwrite")
	dumpcapBufferMB   = flag.Int("dumpcap-buffer-mb", 1024, "dumpcap kernel buffer size in MB (-B)")
	zeekTCPListen = flag.String("zeek-tcp", "", "default listen address for Zeek conn.log JSON over TCP (e.g. :4777); used when WebSocket connects with zeek_tcp=1")
	corsOrigin    = flag.String("cors-origin", "*", "allowed origin(s) for CORS (default: all, comma-separated list for multiple)")
	lockdownCaptureSources = flag.Bool("lockdown-capture-sources", false,
		"refuse client capture-source selection except curated replay (interface/pcap/zeek_tcp/netflow/dumpcap -> 403). "+
			"Intended for public hosts: prevents a viewer causing live NIC capture of host traffic")
	lockdownAllowOperatorCapture = flag.Bool("lockdown-allow-operator-capture", false,
		"with -lockdown-capture-sources, still serve the operator's own -iface / -pcap / -dumpcap to plain /ws "+
			"(a venue box on a tap). Viewer-supplied selectors stay refused, and capture failure never falls back to simulation")
	syslogEnable    = flag.Bool("syslog-enable", false, "start the streamed FortiOS syslog poller at startup (required for ws?syslog=1)")
	syslogURL       = flag.String("syslog-url", "", "upstream endpoint for streamed FortiOS syslog ingest (required with -syslog-enable)")
	syslogInterval  = flag.Duration("syslog-interval", capture.DefaultSyslogInterval, "upstream poll interval (jittered +/-25%)")
	syslogLimit     = flag.Int("syslog-limit", capture.DefaultSyslogLimit, "records requested per poll (upstream caps at 500)")
	s3RawBucket    = flag.String("s3-raw-bucket", "", "S3 bucket for gzipped raw upstream JSON archives (empty disables)")
	s3ParsedBucket = flag.String("s3-parsed-bucket", "", "S3 bucket for gzipped parsed NDJSON packet archives (empty disables)")
	s3ZeekBucket   = flag.String("s3-zeek-bucket", "", "S3 bucket containing Zeek conn logs; when set, S3 Zeek is the default WebSocket source")
	netflowListen  = flag.String("netflow-listen", "", "start the NetFlow v9 collector at boot on ip:port (e.g. 0.0.0.0:2055) and make it the default WebSocket source; operator-only, works under lockdown")
	s3ZeekPrefix   = flag.String("s3-zeek-prefix", "", "key prefix above the YYYY-MM-DD/ folders in -s3-zeek-bucket (e.g. EVENT/); empty = bucket root")
	s3Prefix       = flag.String("s3-prefix", "", "optional key prefix for S3 archive objects")
	s3Region       = flag.String("s3-region", "", "AWS region for S3 operations (empty: resolve from AWS_REGION / EC2 IMDS)")
	// --- archived-syslog replay (see internal/capture/syslog_replay.go) ---
	//
	// The archive location is OPERATOR-ONLY and deliberately has no client-facing
	// equivalent. A client-supplied path would be an arbitrary server-side file read,
	// and a client-supplied *source* would reintroduce exactly what
	// -lockdown-capture-sources exists to prevent. A viewer can influence only which
	// curated preset to apply and how fast to play it back.
	replayDir            = flag.String("replay-dir", "", "directory of archived FortiOS syslog JSONL[.gz] to make replayable (empty disables replay)")
	replayFile           = flag.String("replay-file", "", "comma-separated archive file(s) to replay; takes precedence over -replay-dir")
	replaySpeedDefault   = flag.Float64("replay-speed", 60.0, "default archive replay speed multiplier (60 = one archive minute per wall second)")
	replayMaxClientSpeed = flag.Float64("replay-max-speed", 500.0, "upper bound a client may request via ws?replay_speed= (server default is unaffected)")
	replayLoopFlag       = flag.Bool("replay-loop", false, "restart the archive from the beginning when exhausted (wall-display mode)")
	hotPatternsFile      = flag.String("hot-patterns", "", "path to hot-patterns.json; enables ws?replay=1&pattern=<id> and /api/replay/patterns")
	upgrader    = websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool {
			if *corsOrigin == "*" {
				return true
			}
			origin := r.Header.Get("Origin")
			if origin == "" {
				return true // Allow same-origin browser requests or non-browser clients without an Origin header
			}
			for _, allowed := range strings.Split(*corsOrigin, ",") {
				if strings.EqualFold(strings.TrimSpace(allowed), origin) {
					return true
				}
			}
			return false
		},
	}
	// Packets dropped when WebSocket send buffer is full (ingest faster than browser/network).
	wsSendDropped atomic.Uint64
	// dumpcapManager is the global launched-and-supervised dumpcap process, set in main()
	// when -dumpcap -launch-dumpcap are both given. nil otherwise (e.g. externally-run dumpcap).
	dumpcapManager *capture.DumpcapManager

	// replayPaths is the resolved, operator-fixed archive file list. Empty means
	// replay is unavailable and ?replay=1 is a 400. Written once in main() before
	// the listener starts, read-only afterwards.
	replayPaths []string
	// hotPatterns is the curated preset menu, loaded once at startup. Presets are
	// validated (unknown filter keys are a hard error) at load time rather than at
	// request time, so a malformed file fails loudly on boot instead of silently
	// widening a viewer's filter later.
	hotPatterns    []capture.HotPattern
	hotPatternByID = map[string]capture.HotPattern{}
	// activeReplay is the most recent replay capture, exposed read-only via
	// /api/replay/status. It intentionally survives disconnect so an operator can
	// read the final counters of a finished run.
	activeReplay atomic.Pointer[capture.SyslogReplayCapture]
	s3ZeekManager *capture.S3ZeekManager
)

func statusBrandName(value string) string {
	characters := []rune(value)
	if len(characters) > 64 {
		return string(characters[:64])
	}
	return value
}

type Client struct {
	conn          *websocket.Conn
	send          chan []byte
	disconnected  chan struct{}
	stopForwarder chan struct{}
}

type ClientManager struct {
	clients            map[*Client]bool
	broadcast          chan []byte
	register           chan *Client
	unregister         chan *Client
	pinningRules       []string
	rulesMutex         sync.RWMutex
	stateMutex         sync.RWMutex
	modeChanged        chan struct{}
	timeWindowProcessor *capture.TimeWindowProcessor
	currentCaptureMode  string
	originalCapture     capture.PacketCapture
}

func (manager *ClientManager) signalModeChangeLocked() {
	if manager.modeChanged != nil {
		close(manager.modeChanged)
	}
	manager.modeChanged = make(chan struct{})
}

func (manager *ClientManager) getActiveCaptureChannel(liveCapture capture.PacketCapture, liveMode string) (<-chan *capture.Packet, <-chan struct{}, string) {
	manager.stateMutex.RLock()
	defer manager.stateMutex.RUnlock()

	modeChanged := manager.modeChanged
	if manager.timeWindowProcessor != nil && manager.currentCaptureMode == "time_window" {
		return manager.timeWindowProcessor.GetPacketChannel(), modeChanged, "time_window"
	}
	if liveCapture != nil {
		return liveCapture.GetPacketChannel(), modeChanged, liveMode
	}
	return nil, modeChanged, ""
}

func NewClientManager() *ClientManager {
	return &ClientManager{
		clients:      make(map[*Client]bool),
		broadcast:    make(chan []byte),
		register:     make(chan *Client),
		unregister:   make(chan *Client),
		pinningRules: make([]string, 0),
		modeChanged:  make(chan struct{}),
	}
}

func NewClient(conn *websocket.Conn) *Client {
	return &Client{
		conn:          conn,
		send:          make(chan []byte, 8192), // large enough for bursty Zeek NDJSON without blocking the capture drain loop
		disconnected:  make(chan struct{}),
		stopForwarder: make(chan struct{}),
	}
}

func (manager *ClientManager) isIPPinned(ipStr string) bool {
	manager.rulesMutex.RLock()
	defer manager.rulesMutex.RUnlock()

	// Fast-path: check exact string matches first (O(1) comparison without IP parsing)
	for _, rule := range manager.pinningRules {
		if rule == ipStr {
			return true
		}
	}

	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}

	for _, rule := range manager.pinningRules {
		rule = strings.TrimSpace(rule)
		if strings.Contains(rule, "/") { // CIDR
			_, ipnet, err := net.ParseCIDR(rule)
			if err == nil && ipnet.Contains(ip) {
				return true
			}
		} else if strings.Contains(rule, "-") { // Range
			parts := strings.Split(rule, "-")
			if len(parts) != 2 {
				continue
			}
			startIPStr, endPart := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])

			startIP := net.ParseIP(startIPStr)
			if startIP == nil {
				continue
			}

			var endIP net.IP
			if strings.Contains(endPart, ".") || strings.Contains(endPart, ":") {
				// Full IP range: startIP-endIP
				endIP = net.ParseIP(endPart)
			} else {
				// Shorthand range: startIP-lastOctet
				baseIPParts := strings.Split(startIPStr, ".")
				if len(baseIPParts) == 4 {
					endIPStr := fmt.Sprintf("%s.%s.%s.%s", baseIPParts[0], baseIPParts[1], baseIPParts[2], endPart)
					endIP = net.ParseIP(endIPStr)
				}
			}

			if endIP != nil {
				// Ensure startIP and endIP are ordered correctly
				if iplib.CompareIPs(startIP, endIP) > 0 {
					startIP, endIP = endIP, startIP
				}
				if iplib.CompareIPs(ip, startIP) >= 0 && iplib.CompareIPs(ip, endIP) <= 0 {
					return true
				}
			}
		}
	}
	return false
}

func (manager *ClientManager) Start() {
	for {
		select {
		case client := <-manager.register:
			manager.clients[client] = true
			log.Printf("Client connected. Total clients: %d", len(manager.clients))
		case client := <-manager.unregister:
			if _, ok := manager.clients[client]; ok {
				delete(manager.clients, client)
				close(client.stopForwarder)
				go func() {
					time.Sleep(50 * time.Millisecond)
					close(client.send)
				}()
				log.Printf("Client disconnected. Total clients: %d", len(manager.clients))
			}
		case message := <-manager.broadcast:
			for client := range manager.clients {
				select {
				case client.send <- message:
				default:
					close(client.send)
					delete(manager.clients, client)
				}
			}
		}
	}
}

// lockedDownCaptureParams are the query parameters that select a capture SOURCE
// other than streamed syslog. Under -lockdown-capture-sources every one of these
// is refused outright.
//
// `interface` is the dangerous one and the reason this exists: it makes the server
// run live packet capture on its OWN NIC and stream the result to whoever is
// connected. On a public, unauthenticated host that broadcasts our VPC/host
// traffic - private IPs, internal flows, anything transiting the interface - to
// anonymous viewers. `pcap`/`storage` read server-side files, `zeek_tcp` and
// `netflow` make the server bind listening ports, and `dumpcap` shells out to an
// external capture process.
//
// Archived-syslog replay is deliberately NOT in this list. Its source is the same
// FortiOS syslog the host already serves, parsed by the same classifier behind the
// same 45-key privacy allow-list — it reads no NIC, binds no port, and spawns no
// process. A viewer can pick a curated preset and a playback speed; it cannot pick
// a file. See replayPathParams below for the part that stays forbidden.
var lockedDownCaptureParams = []string{
	"interface", "pcap", "speed", "zeek_tcp", "netflow", "dumpcap", "storage", "hunt",
}

// replayPathParams are rejected ALWAYS, lockdown or not. No client may name a file
// for the server to read; the archive set is fixed by -replay-dir/-replay-file at
// startup. These names exist here only so that if someone later wires one of them
// into the handler, the request is refused before it reaches the filesystem.
var replayPathParams = []string{
	"replay_dir", "replay_file", "replay_path", "replay_paths", "archive", "archive_dir",
}

// enforceReplayPathLockdown refuses any attempt to name an archive path over the
// wire. Returns true if the request was rejected.
func enforceReplayPathLockdown(w http.ResponseWriter, r *http.Request) bool {
	for key := range r.URL.Query() {
		folded := strings.ToLower(strings.TrimSpace(key))
		for _, blocked := range replayPathParams {
			if folded == blocked {
				log.Printf("🔒 refused client-supplied archive path parameter %q from %s", key, r.RemoteAddr)
				http.Error(w,
					"403 - the replay archive is fixed by the server; clients may select a preset and speed only",
					http.StatusForbidden)
				return true
			}
		}
	}
	return false
}

// enforceCaptureLockdown rejects any request that carries a capture-source
// selector while -lockdown-capture-sources is set. It returns true if the
// request was rejected and the caller must stop.
//
// This deliberately DUPLICATES the reverse proxy's allow-list. The proxy is one
// config edit away from being wrong, and anything that reaches 127.0.0.1:8080
// directly (a future local process, an SSH tunnel, a misconfigured bind) bypasses
// it entirely. The app must refuse on its own so the proxy is never the only
// thing between a public viewer and our NIC traffic.
//
// Matching is case-insensitive on the parameter NAME: Go's url.Values is
// case-sensitive, so a bare Get("interface") would miss "?INTERFACE=eth0". We
// therefore fold every supplied key rather than trusting exact-case lookups.
func enforceCaptureLockdown(w http.ResponseWriter, r *http.Request) bool {
	if !*lockdownCaptureSources {
		return false
	}
	for key := range r.URL.Query() {
		folded := strings.ToLower(strings.TrimSpace(key))
		for _, blocked := range lockedDownCaptureParams {
			if folded == blocked {
				log.Printf("🔒 lockdown: refused capture-source parameter %q from %s", key, r.RemoteAddr)
				http.Error(w,
					"403 - capture source selection is disabled on this host; streamed syslog is the only available source",
					http.StatusForbidden)
				return true
			}
		}
	}
	return false
}

// buildReplayCapture constructs an archived-syslog replay source for this request.
// It returns nil after writing an HTTP error if the request cannot be served.
//
// The split of authority here is the whole point:
//   - PATHS come from replayPaths, resolved at startup from -replay-dir/-replay-file.
//     Nothing in r can influence them.
//   - FILTER comes from a curated preset looked up by id in hotPatternByID. An unknown
//     id is a 404, never an empty filter — falling through to "no filter" on a typo
//     would replay the entire archive when the viewer asked for one narrow pattern.
//   - SPEED is the only free-form number a client supplies, clamped to
//     [replayMinSpeed, -replay-max-speed] by us and again by the capture itself.
func buildReplayCapture(w http.ResponseWriter, r *http.Request) capture.PacketCapture {
	if len(replayPaths) == 0 {
		http.Error(w,
			"replay=1 requires the server to be started with -replay-dir or -replay-file",
			http.StatusBadRequest)
		return nil
	}

	cfg := capture.ReplayConfig{
		Paths: replayPaths,
		Speed: *replaySpeedDefault,
		Loop:  *replayLoopFlag,
	}

	patternID := strings.TrimSpace(r.URL.Query().Get("pattern"))
	if patternID != "" {
		p, ok := hotPatternByID[patternID]
		if !ok {
			http.Error(w, "unknown replay pattern id; see /api/replay/patterns", http.StatusNotFound)
			return nil
		}
		filter, err := p.ToFilter()
		if err != nil {
			// Presets are validated at startup, so reaching here means the loaded set
			// and the converter disagree — a server bug, not client input.
			log.Printf("❌ hot pattern %q failed to convert at request time: %v", patternID, err)
			http.Error(w, "replay pattern is not usable on this server", http.StatusInternalServerError)
			return nil
		}
		cfg.Filter = filter
		log.Printf("🎞️ replay: pattern %q (%s) requested by %s", p.ID, p.Title, r.RemoteAddr)
	}

	if sp := strings.TrimSpace(r.URL.Query().Get("replay_speed")); sp != "" {
		v, err := strconv.ParseFloat(sp, 64)
		if err != nil || v <= 0 {
			http.Error(w, "replay_speed must be a positive number", http.StatusBadRequest)
			return nil
		}
		maxSpeed := *replayMaxClientSpeed
		if maxSpeed <= 0 {
			maxSpeed = 1.0
		}
		if v > maxSpeed {
			v = maxSpeed
		}
		cfg.Speed = v
	}

	rc := capture.NewSyslogReplayCapture(cfg)
	activeReplay.Store(rc)
	return rc
}

// lockdownOperatorSources applies the second lockdown gate. Viewer selectors were
// already refused by enforceCaptureLockdown, so the interface / pcap / dumpcap
// values reaching here come from the operator's own flags. By default lockdown
// clears them (a cloud host's NIC carries the host's own traffic). With
// allowOperator (a venue box on a tap) they are the point, so they are kept.
// zeek_tcp is only ever a viewer selector and stays refused.
func lockdownOperatorSources(allowOperator bool, iface, pcap, zeekAddr string, dumpcap bool) (string, string, bool) {
	if allowOperator {
		return iface, pcap, zeekAddr != ""
	}
	return "", "", zeekAddr != "" || dumpcap
}

// simulatedFallbackAllowed: under lockdown every source is the operator's
// choice, so a failure is shown as a failure, never quietly replaced with
// synthetic traffic on a public screen.
func simulatedFallbackAllowed(lockdown bool, captureMode string) bool {
	return !lockdown
}

// spaHandler serves real files from the built frontend and index.html for any
// other path (client-side routing). The request path is resolved inside an
// fs.FS with fs.ValidPath, so no request can name a file outside it, or even
// learn whether one exists.
func spaHandler(public fs.FS) http.HandlerFunc {
	files := http.FileServer(http.FS(public))
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" && fs.ValidPath(name) {
			if fi, err := fs.Stat(public, name); err == nil && !fi.IsDir() {
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(public, "index.html")
		if err != nil {
			http.Error(w, "frontend not built", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	}
}

// parseNetflowListen splits "ip:port" (or ":port") for -netflow-listen. Ports
// below 1024 are refused so the collector never needs root.
func parseNetflowListen(value string) (string, int, error) {
	host, portText, err := net.SplitHostPort(strings.TrimSpace(value))
	if err != nil {
		return "", 0, fmt.Errorf("want ip:port, got %q: %w", value, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1024 || port > 65535 {
		return "", 0, fmt.Errorf("port must be 1024-65535, got %q", portText)
	}
	if host == "" {
		host = "0.0.0.0"
	}
	if net.ParseIP(host) == nil {
		return "", 0, fmt.Errorf("bind address must be an IP, got %q", host)
	}
	return host, port, nil
}

func defaultCaptureSystem() (capture.PacketCapture, string) {
	if *s3ZeekBucket != "" {
		return capture.NewS3ZeekCapture(), capture.CaptureModeS3ZeekConn
	}
	if *syslogEnable {
		return capture.NewStreamedSyslogCapture(), capture.CaptureModeStreamedSyslog
	}
	// The collector is the default once it is listening: started at boot with
	// -netflow-listen, or (unlocked hosts only) from the Settings panel.
	if *netflowListen != "" || capture.GetNetFlowManager().IsListening() {
		return capture.NewNetFlowV9Capture(), "netflow_v9"
	}
	return capture.NewSimulatedCapture(), "simulated"
}

func (manager *ClientManager) HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	// FIRST, before any selector is parsed: refuse capture-source selection when
	// the host is locked down. Everything below this line is unreachable for a
	// locked-down request carrying a source selector.
	if enforceCaptureLockdown(w, r) {
		return
	}
	// Unconditional: an archive path is never a client input, on any host.
	if enforceReplayPathLockdown(w, r) {
		return
	}

	ifaceName := r.URL.Query().Get("interface")
	pcapParam := r.URL.Query().Get("pcap")
	speedParam := r.URL.Query().Get("speed")

	var captureSystem capture.PacketCapture
	captureMode := "simulated"
	
	selectedPcapFile := *pcapFile
	selectedReplaySpeed := *replaySpeed
	selectedInterface := *iface

	if pcapParam != "" {
		// Sanitize pcap path to prevent path traversal while allowing valid subdirectories
		cleanStorage := filepath.Clean(*storageDir)
		targetPath := filepath.Clean(filepath.Join(cleanStorage, pcapParam))
		rel, err := filepath.Rel(cleanStorage, targetPath)
		if err != nil || strings.HasPrefix(rel, "..") || targetPath == cleanStorage {
			http.Error(w, "Invalid pcap path: access denied outside storage directory", http.StatusForbidden)
			return
		}
		selectedPcapFile = targetPath
	}
	if speedParam != "" {
		if speed, err := strconv.ParseFloat(speedParam, 64); err == nil && speed > 0 {
			selectedReplaySpeed = speed
		}
	}
	if ifaceName != "" {
		selectedInterface = ifaceName
	}

	zeekParam := r.URL.Query().Get("zeek_tcp")
	var zeekAddr string
	if zeekParam != "" {
		if zeekParam == "1" || zeekParam == "true" {
			if *zeekTCPListen == "" {
				http.Error(w, "zeek_tcp=1 requires -zeek-tcp (e.g. -zeek-tcp :4777)", http.StatusBadRequest)
				return
			}
			zeekAddr = *zeekTCPListen
		} else {
			// Validate zeekAddr to prevent arbitrary port binding
			portStr := zeekParam
			if strings.Contains(portStr, ":") {
				portStr = portStr[strings.LastIndex(portStr, ":")+1:]
			} else {
				zeekParam = ":" + zeekParam
			}
			port, err := strconv.Atoi(portStr)
			if err != nil || port < 1024 || port > 65535 {
				http.Error(w, "Invalid zeek_tcp address: port must be between 1024 and 65535", http.StatusBadRequest)
				return
			}
			zeekAddr = zeekParam
		}
	}

	netflowParam := r.URL.Query().Get("netflow")
	wantNetflow := netflowParam == "1" || netflowParam == "true" || strings.EqualFold(netflowParam, "v9")

	// The selector is `syslog=1` (aliases: "true", "syslog"). The legacy "hope"
	// alias is dropped along with the old `hunt` parameter name.
	syslogParam := r.URL.Query().Get("syslog")
	wantSyslog := syslogParam == "1" || syslogParam == "true" || strings.EqualFold(syslogParam, "syslog")

	// A stale `?hunt=1` URL must FAIL LOUDLY rather than fall through to the
	// -syslog-enable default-source branch (or worse, simulated data) and let a
	// viewer mistake synthetic traffic for live conference traffic. `hunt` is now
	// reserved for a possible future search/query feature.
	if r.URL.Query().Has("hunt") {
		http.Error(w, "the 'hunt' parameter was renamed: use /ws?syslog=1", http.StatusBadRequest)
		return
	}

	// Archived replay. Separate selector from `syslog` so a viewer (and the mode
	// message they receive) can never confuse history with the live feed.
	replayParam := r.URL.Query().Get("replay")
	wantReplay := replayParam == "1" || replayParam == "true" || strings.EqualFold(replayParam, "replay")

	// A pattern without replay=1 is a mistake worth failing on: silently ignoring it
	// would connect the viewer to whatever the default source is and show them
	// unfiltered traffic they would reasonably read as the pattern they picked.
	if !wantReplay && r.URL.Query().Get("pattern") != "" {
		http.Error(w, "pattern= requires replay=1", http.StatusBadRequest)
		return
	}
	if wantReplay && wantSyslog {
		http.Error(w, "choose one source: replay=1 (archive) or syslog=1 (live)", http.StatusBadRequest)
		return
	}

	if wantSyslog && !*syslogEnable {
		// The poller is a server-side facility started by -syslog-enable. A remote
		// caller must never be able to spin up outbound polling, so this is a hard
		// error rather than an implicit start.
		http.Error(w, "syslog=1 requires the server to be started with -syslog-enable", http.StatusBadRequest)
		return
	}

	// SECOND lockdown gate, immediately before the selection chain constructs any
	// capture system. enforceCaptureLockdown() above already rejected client-supplied
	// selectors; this closes the remaining hole, which comes from SERVER-SIDE flags:
	// -iface / -pcap / -dumpcap / -zeek-tcp seed selectedInterface, selectedPcapFile
	// etc. before we get here, so a locked-down host started with -iface eth0 would
	// otherwise still build a RealCapture for a plain /ws with no query at all.
	//
	// This runs BEFORE construction on purpose: we must never call NewRealCapture()
	// and then error out, because that risks opening a pcap handle on the NIC even
	// briefly. Under lockdown the only reachable sources are operator-configured
	// streams, curated replay, and simulation - never host capture.
	if *lockdownCaptureSources {
		var refused bool
		selectedInterface, selectedPcapFile, refused = lockdownOperatorSources(
			*lockdownAllowOperatorCapture, selectedInterface, selectedPcapFile, zeekAddr, *useDumpcap)
		if refused {
			log.Printf("🔒 lockdown: refusing non-syslog capture source (zeek=%q dumpcap=%v) from %s",
				zeekAddr, *useDumpcap, r.RemoteAddr)
			http.Error(w,
				"403 - capture source selection is disabled on this host; only operator-configured sources are available",
				http.StatusForbidden)
			return
		}
	}

	if wantReplay {
		captureSystem = buildReplayCapture(w, r)
		if captureSystem == nil {
			return // buildReplayCapture already wrote the error
		}
		captureMode = capture.CaptureModeSyslogReplay
	} else if selectedPcapFile != "" {
		config := capture.PCAPReplayConfig{
			FilePath:    selectedPcapFile,
			ReplaySpeed: selectedReplaySpeed,
		}
		captureSystem = capture.NewPCAPReplayCapture(config)
		captureMode = "pcap_replay"
	} else if wantSyslog {
		captureSystem = capture.NewStreamedSyslogCapture()
		captureMode = capture.CaptureModeStreamedSyslog
	} else if zeekAddr != "" {
		captureSystem = capture.NewZeekConnJSONCapture(zeekAddr)
		captureMode = "zeek_conn"
	} else if wantNetflow {
		captureSystem = capture.NewNetFlowV9Capture()
		captureMode = "netflow_v9"
	} else if *useDumpcap {
		captureSystem = capture.NewDumpcapTailer(*dumpcapDir)
		captureMode = "dumpcap"
	} else if selectedInterface != "" {
		captureSystem = capture.NewRealCapture(selectedInterface)
		captureMode = "real"
	} else {
		captureSystem, captureMode = defaultCaptureSystem()
	}

	// Try to start the capture with fallback handling
	captureFailed := false
	captureErrorMsg := ""
	originalMode := captureMode
	
	if err := captureSystem.Start(); err != nil && captureMode == "dumpcap" {
		// dumpcap mode must never silently fall back to simulated data: the operator
		// asked for real packets, and a silent switch to sim would hide a broken capture.
		log.Printf("❌ dumpcap capture start failed: %v", err)
		http.Error(w, fmt.Sprintf("dumpcap capture failed: %v", err), http.StatusInternalServerError)
		return
	} else if err != nil && captureMode == capture.CaptureModeSyslogReplay {
		// Same reasoning, and it matters more here: someone replaying the conference
		// archive is looking at history to draw conclusions from it. Falling back to
		// synthetic traffic would hand them fabricated data labelled as a real capture.
		log.Printf("❌ syslog replay start failed: %v", err)
		http.Error(w, fmt.Sprintf("archive replay failed: %v", err), http.StatusInternalServerError)
		return
	} else if err != nil && captureMode == capture.CaptureModeS3ZeekConn {
		log.Printf("S3 Zeek capture start failed: %v", err)
		http.Error(w, fmt.Sprintf("S3 Zeek capture failed: %v", err), http.StatusInternalServerError)
		return
	} else if err != nil && !simulatedFallbackAllowed(*lockdownCaptureSources, captureMode) {
		// A public screen fed by a tap must show "capture failed", never synthetic
		// traffic that looks live.
		log.Printf("❌ %s capture start failed under lockdown: %v", captureMode, err)
		http.Error(w, fmt.Sprintf("%s capture failed: %v", captureMode, err), http.StatusInternalServerError)
		return
	} else if err != nil {
		log.Printf("Failed to start %s capture: %v", captureMode, err)
		captureFailed = true
		captureErrorMsg = err.Error()

		// Fall back to simulation
		log.Printf("Falling back to simulated capture")
		captureSystem = capture.NewSimulatedCapture()
		if err := captureSystem.Start(); err != nil {
			http.Error(w, "Failed to start capture: "+err.Error(), http.StatusInternalServerError)
			return
		}
		captureMode = "simulated"
		log.Printf("*** FALLBACK TO SIMULATION (%s failed) ***", originalMode)
	} else {
		// Log success based on mode
		switch captureMode {
		case "real":
			log.Printf("*** 📡 REAL CAPTURE ACTIVE on interface %s ***", selectedInterface)
		case "dumpcap":
			log.Printf("*** 🚀 DUMPCAP MONITORING ACTIVE: %s (interface: %s) ***", *dumpcapDir, selectedInterface)
		case "pcap_replay":
			log.Printf("*** 🔥 PCAP REPLAY ACTIVE: %s (%.2fx speed) ***", selectedPcapFile, selectedReplaySpeed)
		case "zeek_conn":
			log.Printf("*** 🦅 ZEEK CONN JSON (TCP) ACTIVE: ingest %s ***", zeekAddr)
		case "netflow_v9":
			st := capture.GetNetFlowManager().Status()
			log.Printf("*** 🌊 NETFLOW V9 ACTIVE (listener %s on %s) ***", st.State, st.ListenAddr)
		case capture.CaptureModeStreamedSyslog:
			st := capture.GetSyslogManager().Status()
			log.Printf("*** 🎯 STREAMED SYSLOG (FortiOS) ACTIVE (poller %s, cursor %s) ***", st.State, st.Cursor)
		case capture.CaptureModeSyslogReplay:
			if rc := activeReplay.Load(); rc != nil {
				st := rc.Status()
				log.Printf("*** 🎞️ SYSLOG ARCHIVE REPLAY ACTIVE (%d file(s), %.4gx, filtered=%v) ***",
					st.Files, st.Speed, st.Filtered)
			}
		case capture.CaptureModeS3ZeekConn:
			st := s3ZeekManager.Status()
			log.Printf("S3 Zeek conn ingest active (state=%s lag=%ds errors=%d subscribers=%d)",
				st.State, st.LagSeconds, st.Errors, st.SubscriberCount)
		case "simulated":
			log.Printf("*** 🎮 SIMULATION ACTIVE (synthetic traffic) ***")
		}
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Println(err)
		captureSystem.Stop()
		return
	}

	client := NewClient(conn)
	manager.register <- client
	
	// Store original capture for live mode switching
	manager.stateMutex.Lock()
	manager.originalCapture = captureSystem
	manager.currentCaptureMode = captureMode
	manager.stateMutex.Unlock()

	// Send mode information to the client
	var modeMessage []byte
	nfStatus := capture.GetNetFlowManager().Status()

	// In replay mode, selectedReplaySpeed is the PCAP -speed flag (default 1.0) and
	// has nothing to do with archive playback. Reporting it would tell a viewer "1x"
	// while the archive actually runs at 200x, so the UI's clock and progress would
	// both be wrong. Report the replay capture's own speed, plus the preset it is
	// playing, so the client can label the view honestly as history rather than live.
	replayInfo := map[string]interface{}{}
	if captureMode == capture.CaptureModeSyslogReplay {
		if rc := activeReplay.Load(); rc != nil {
			st := rc.Status()
			selectedReplaySpeed = st.Speed
			replayInfo["speed"] = st.Speed
			replayInfo["files"] = st.Files
			replayInfo["filtered"] = st.Filtered
			replayInfo["archive_start"] = st.ArchiveStart
			replayInfo["loop"] = *replayLoopFlag
			if id := strings.TrimSpace(r.URL.Query().Get("pattern")); id != "" {
				if p, ok := hotPatternByID[id]; ok {
					replayInfo["pattern_id"] = p.ID
					replayInfo["pattern_title"] = p.Title
					replayInfo["pattern_severity"] = p.Severity
				}
			}
		}
	}
	if captureFailed {
		// Send error message with fallback info
		modeMessage, _ = json.Marshal(map[string]interface{}{
			"type": "mode",
			"mode": captureMode,
			"interface": selectedInterface,
			"pcapFile": selectedPcapFile,
			"replaySpeed": selectedReplaySpeed,
			"zeek_tcp": zeekAddr,
			"netflow": nfStatus,
			"replay": replayInfo,
			"error": true,
			"errorMsg": captureErrorMsg,
			"requestedMode": originalMode,
		})
	} else {
		// Normal mode message
		modeMessage, _ = json.Marshal(map[string]interface{}{
			"type": "mode",
			"mode": captureMode,
			"interface": selectedInterface,
			"pcapFile": selectedPcapFile,
			"replaySpeed": selectedReplaySpeed,
			"zeek_tcp": zeekAddr,
			"netflow": nfStatus,
			"replay": replayInfo,
		})
	}
	client.send <- modeMessage

	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("Packet forwarder recovered from panic: %v", r)
			}
			log.Printf("Packet forwarder exiting for %s", client.conn.RemoteAddr())
		}()
		
		for {
			select {
			case <-client.stopForwarder:
				return
			default:
			}
			
			var packet *capture.Packet
			var packetReceived bool
			
			packetChan, modeChanged, activeMode := manager.getActiveCaptureChannel(captureSystem, captureMode)
			if packetChan == nil {
				time.Sleep(10 * time.Millisecond)
				continue
			}

			select {
			case packet = <-packetChan:
				packetReceived = true
			case <-modeChanged:
				continue
			case <-client.stopForwarder:
				return
			}
			
			if packetReceived && packet != nil {
				// Sampling exists to protect slow clients from live-interface /
				// pcap-replay rates, which can run orders of magnitude above what a
				// browser canvas can draw. streamed_syslog is the opposite problem:
				// upstream delivers ~300 records every ~18-21s, so the pacer is
				// already starved between bursts and dropping 1-in-10 only widens
				// the dead windows. Send everything in this mode; the saturation
				// `default:` branch below still protects against a genuinely slow
				// client, so removing the cap cannot block the forwarder.
				sampled := activeMode == capture.CaptureModeStreamedSyslog ||
					activeMode == capture.CaptureModeS3ZeekConn ||
					rand.Intn(10) < 9 // other modes: send 90%
				if manager.isIPPinned(packet.Src) || manager.isIPPinned(packet.Dst) || sampled {
					if packetJSON, err := packet.ToJSON(); err == nil {
						select {
						case client.send <- packetJSON:
						case <-client.stopForwarder:
							return
						default:
							// Never block the forwarder: if the WS queue is full, drop and keep draining ingest.
							n := wsSendDropped.Add(1)
							if n == 1 || n%10000 == 0 {
								log.Printf("WebSocket send saturated: dropped %d packets (slow client vs ingest); graph may sample", n)
							}
						}
					}
				}
			}
		}
	}()

	go client.writePump(manager)
	go client.readPump(manager)

	<-client.disconnected
	captureSystem.Stop()
}

func (c *Client) writePump(manager *ClientManager) {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		c.conn.Close()
	}()

	for {
		select {
		case message, ok := <-c.send:
			if !ok {
				c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.TextMessage, message); err != nil {
				return
			}
		case <-ticker.C:
			c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (c *Client) readPump(manager *ClientManager) {
	defer func() {
		manager.unregister <- c
		c.conn.Close()
		close(c.disconnected)
	}()

	c.conn.SetReadLimit(maxMessageSize)
	c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error { 
		c.conn.SetReadDeadline(time.Now().Add(pongWait)); 
		return nil 
	})

	for {
		_, message, err := c.conn.ReadMessage()
		if err != nil {
			break
		}
		
		var msg map[string]interface{}
		if err := json.Unmarshal(message, &msg); err != nil {
			continue
		}

		msgType, ok := msg["type"].(string)
		if !ok {
			continue
		}

		manager.rulesMutex.Lock()
		switch msgType {
		case "pinRule":
			if rule, ok := msg["rule"].(string); ok {
				manager.pinningRules = append(manager.pinningRules, rule)
				log.Printf("Added pinning rule: %s", rule)
			}
		case "unpinRule":
			if rule, ok := msg["rule"].(string); ok {
				var newRules []string
				for _, r := range manager.pinningRules {
					if r != rule {
						newRules = append(newRules, r)
					}
				}
				manager.pinningRules = newRules
				log.Printf("Removed pinning rule: %s", rule)
			}
		case "clearAllPins":
			manager.pinningRules = make([]string, 0)
			log.Printf("Cleared all pinning rules")
		case "select_time_window":
			manager.rulesMutex.Unlock() // Unlock before time window operations
			manager.handleTimeWindowCommand(msg, c)
			continue
		case "switch_to_live":
			manager.rulesMutex.Unlock()
			manager.handleSwitchToLive(c)
			continue
		case "seek_to_time":
			manager.rulesMutex.Unlock()
			manager.handleSeekToTime(msg, c)
			continue
		}
		manager.rulesMutex.Unlock()
	}
}

func (manager *ClientManager) handleTimeWindowCommand(msg map[string]interface{}, client *Client) {
	startTimeStr, startOk := msg["start_time"].(string)
	endTimeStr, endOk := msg["end_time"].(string)
	speed, speedOk := msg["speed"].(float64)
	
	if !startOk || !endOk {
		log.Printf("Invalid time window command: missing start_time or end_time")
		return
	}
	
	startTime, err := time.Parse(time.RFC3339, startTimeStr)
	if err != nil {
		log.Printf("Invalid start_time format: %v", err)
		return
	}
	
	endTime, err := time.Parse(time.RFC3339, endTimeStr)
	if err != nil {
		log.Printf("Invalid end_time format: %v", err)
		return
	}
	
	replaySpeed := 1.0
	if speedOk && speed > 0 {
		replaySpeed = speed
	}
	
	log.Printf("🕰️ Time Window Request: %s to %s (%.2fx speed)", startTime.Format("15:04:05"), endTime.Format("15:04:05"), replaySpeed)
	
	// Create time window processor
	config := capture.TimeWindowConfig{
		StorageDir:   *storageDir,
		StartTime:    startTime,
		EndTime:      endTime,
		ReplaySpeed:  replaySpeed,
		SamplingRate: 10, // Default sampling rate
	}
	processor := capture.NewTimeWindowProcessor(config)
	
	manager.stateMutex.Lock()
	// Stop current capture if running
	if manager.originalCapture != nil {
		manager.originalCapture.Stop()
	}
	
	// Start time window playback
	if err := processor.Start(); err != nil {
		if manager.originalCapture != nil {
			_ = manager.originalCapture.Start()
		}
		manager.stateMutex.Unlock()
		log.Printf("Failed to start time window playback: %v", err)
		response, _ := json.Marshal(map[string]interface{}{
			"type": "time_window_error",
			"error": err.Error(),
		})
		client.send <- response
		return
	}
	
	manager.timeWindowProcessor = processor
	manager.currentCaptureMode = "time_window"
	manager.signalModeChangeLocked()
	manager.stateMutex.Unlock()
	
	// Send success response
	response, _ := json.Marshal(map[string]interface{}{
		"type": "time_window_active",
		"start_time": startTimeStr,
		"end_time": endTimeStr,
		"speed": replaySpeed,
	})
	client.send <- response
	
	log.Printf("⚡ Time window playback activated!")
}

func (manager *ClientManager) handleSwitchToLive(client *Client) {
	log.Printf("🔄 Switching back to live mode...")
	
	manager.stateMutex.Lock()
	prev := manager.timeWindowProcessor
	if prev != nil {
		prev.Stop()
	}
	
	// Restart original capture
	if manager.originalCapture != nil {
		if err := manager.originalCapture.Start(); err != nil {
			if prev != nil {
				manager.timeWindowProcessor = prev
				_ = prev.Start()
				// leave currentCaptureMode as time_window
			}
			manager.stateMutex.Unlock()
			log.Printf("Failed to restart live capture: %v", err)
			response, _ := json.Marshal(map[string]interface{}{
				"type": "switch_to_live_error",
				"error": err.Error(),
			})
			client.send <- response
			return
		}
	}
	
	manager.timeWindowProcessor = nil
	manager.currentCaptureMode = "live"
	manager.signalModeChangeLocked()
	manager.stateMutex.Unlock()
	
	// Send success response
	response, _ := json.Marshal(map[string]interface{}{
		"type": "live_mode_active",
	})
	client.send <- response
	
	log.Printf("📡 Live mode reactivated!")
}

func (manager *ClientManager) handleSeekToTime(msg map[string]interface{}, client *Client) {
	timeStr, ok := msg["time"].(string)
	if !ok {
		log.Printf("Invalid seek command: missing time")
		return
	}
	
	seekTime, err := time.Parse(time.RFC3339, timeStr)
	if err != nil {
		log.Printf("Invalid seek time format: %v", err)
		return
	}
	
	manager.stateMutex.RLock()
	twp := manager.timeWindowProcessor
	manager.stateMutex.RUnlock()
	if twp == nil {
		log.Printf("No time window processor active for seeking")
		response, _ := json.Marshal(map[string]interface{}{
			"type": "seek_error",
			"error": "No time window active",
		})
		client.send <- response
		return
	}
	
	log.Printf("⏰ Seeking to time: %s", seekTime.Format("15:04:05"))
	
	if err := twp.SeekToTime(seekTime); err != nil {
		log.Printf("Failed to seek to time: %v", err)
		response, _ := json.Marshal(map[string]interface{}{
			"type": "seek_error",
			"error": err.Error(),
		})
		client.send <- response
		return
	}
	
	// Send success response
	response, _ := json.Marshal(map[string]interface{}{
		"type": "seek_complete",
		"time": timeStr,
	})
	client.send <- response
	
	log.Printf("🎯 Seek complete!")
}

// startSyslogIngest wires up the HOPE NOC FortiOS syslog poller and its optional S3
// archiver, then starts polling. Every failure here is non-fatal: archiving is
// best-effort and the visualization must keep working without AWS (which is also how
// this runs locally, where there are no S3 credentials at all).
func startSyslogIngest() {
	var archiver *capture.S3Archiver
	if *s3RawBucket != "" || *s3ParsedBucket != "" {
		uploader, err := capture.NewAWSS3Uploader(context.Background(), *s3Region)
		if err != nil {
			// No credentials/region (e.g. local dev) — degrade to no archiving.
			log.Printf("⚠️ S3 archiving unavailable (%v) — continuing without archiving", err)
		} else {
			archiver = capture.NewS3Archiver(capture.S3ArchiveConfig{
				RawBucket:    *s3RawBucket,
				ParsedBucket: *s3ParsedBucket,
				Prefix:       *s3Prefix,
				Uploader:     uploader,
			})
			if err := archiver.Start(); err != nil {
				log.Printf("⚠️ S3 archiver start failed (%v) — continuing without archiving", err)
				archiver = nil
			}
		}
	}

	if strings.TrimSpace(*syslogURL) == "" {
		log.Fatalf("-syslog-enable needs -syslog-url (your event's NOC API endpoint)")
	}
	mgr := capture.ConfigureSyslogManager(capture.SyslogConfig{
		URL:      *syslogURL,
		Interval: *syslogInterval,
		Limit:    *syslogLimit,
		Archiver: archiver,
	})
	if err := mgr.Start(); err != nil {
		log.Printf("⚠️ syslog ingest start failed: %v", err)
		return
	}
	log.Printf("🎯 streamed syslog ingest enabled (connect WebSocket with ?syslog=1; status at /api/syslog/status)")
}

// replayCORS mirrors main()'s local CORS closure. It is duplicated rather than
// shared because registerReplayEndpoints must be callable from a test with its own
// mux, and main()'s closure is not reachable from there.
func replayCORS(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
}

// registerReplayEndpoints installs the two read-only replay routes on mux.
//
// Both are served even under -lockdown-capture-sources: neither can start, stop, or
// reconfigure anything, and together they expose only preset metadata and counters.
// There is deliberately no POST counterpart — the archive set, the loop flag, and
// the preset file are server flags, and remote reconfiguration of a public host is
// exactly what the lockdown exists to prevent.
func registerReplayEndpoints(mux *http.ServeMux) {
	// The hot-pattern menu. Preset ids, titles, and the measured record counts from
	// the offline analysis. The Filter maps are included so the UI can show what a
	// preset actually selects rather than asking the viewer to trust a label, but
	// they are only ever interpreted server-side.
	mux.HandleFunc("/api/replay/patterns", func(w http.ResponseWriter, r *http.Request) {
		replayCORS(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// Content-Type must be explicit. Without it Go sniffs the body and sends
		// text/plain, and because this host also sends X-Content-Type-Options:
		// nosniff, a browser fetch().json() can refuse to parse its own 200.
		w.Header().Set("Content-Type", "application/json")
		// Never nil: an absent menu must marshal as [] so a UI iterating the list
		// renders "no presets" instead of crashing on a null.
		out := hotPatterns
		if out == nil {
			out = []capture.HotPattern{}
		}
		json.NewEncoder(w).Encode(map[string]interface{}{
			"available":     len(replayPaths) > 0,
			"archive_files": len(replayPaths),
			"default_speed": *replaySpeedDefault,
			"max_speed":     *replayMaxClientSpeed,
			"patterns":      out,
		})
	})

	// Replay progress. Deliberately omits archive file PATHS — a public viewer has no
	// business learning the server's directory layout — and reports only counters,
	// speed, and the archive-relative clock.
	mux.HandleFunc("/api/replay/status", func(w http.ResponseWriter, r *http.Request) {
		replayCORS(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]interface{}{
			"available":     len(replayPaths) > 0,
			"archive_files": len(replayPaths),
		}
		if rc := activeReplay.Load(); rc != nil {
			st := rc.Status()
			st.CurrentFile = filepath.Base(st.CurrentFile) // strip the directory
			resp["status"] = st
		}
		json.NewEncoder(w).Encode(resp)
	})
}

// resolveReplaySources turns -replay-file / -replay-dir and -hot-patterns into the
// process-wide replayPaths and hotPatterns. Any error is fatal at boot on purpose:
// an operator who typed a wrong archive directory should find out immediately, not
// when the first viewer clicks a preset.
func resolveReplaySources() error {
	switch {
	case *replayFile != "":
		// -replay-file wins over -replay-dir so an operator can pin one window
		// without moving files around.
		for _, part := range strings.Split(*replayFile, ",") {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			replayPaths = append(replayPaths, p)
		}
		if len(replayPaths) == 0 {
			return fmt.Errorf("-replay-file was given but listed no usable paths")
		}
	case *replayDir != "":
		found, err := capture.DiscoverArchives(*replayDir)
		if err != nil {
			return err
		}
		replayPaths = found
	}

	if *hotPatternsFile != "" {
		pats, err := capture.LoadHotPatterns(*hotPatternsFile)
		if err != nil {
			return err
		}
		// Convert every preset now. ToFilter() rejects unknown filter keys, and a key
		// we silently ignored would WIDEN the filter — a viewer asking for one
		// suspicious host would get the whole archive and have no way to tell.
		for _, p := range pats {
			if _, err := p.ToFilter(); err != nil {
				return fmt.Errorf("hot pattern %q: %w", p.ID, err)
			}
		}
		hotPatterns = pats
		for _, p := range pats {
			hotPatternByID[p.ID] = p
		}
	}

	switch {
	case len(replayPaths) > 0:
		log.Printf("🎞️ archive replay enabled: %d file(s), default %.4gx (connect ws?replay=1; status at /api/replay/status)",
			len(replayPaths), *replaySpeedDefault)
		if len(hotPatterns) > 0 {
			log.Printf("🎯 %d hot pattern(s) loaded (ws?replay=1&pattern=<id>; menu at /api/replay/patterns)", len(hotPatterns))
		} else {
			log.Printf("ℹ️ no -hot-patterns file: replay works unfiltered, but the preset menu is empty")
		}
	case len(hotPatterns) > 0:
		// Presets with nothing to replay is almost certainly a missing flag, and a
		// UI would show a full menu whose every entry 400s.
		log.Printf("⚠️ -hot-patterns loaded (%d) but no -replay-dir/-replay-file: ?replay=1 will be refused", len(hotPatterns))
	}
	return nil
}

func statusHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	dumpcapStatus := map[string]interface{}{
		"mode_enabled":   *useDumpcap,
		"launch_enabled": *launchDumpcap,
	}
	if dumpcapManager != nil {
		s := dumpcapManager.Status()
		dumpcapStatus["running"] = s.Running
		dumpcapStatus["pid"] = s.PID
		dumpcapStatus["restarts"] = s.Restarts
		dumpcapStatus["last_error"] = s.LastError
	}
	replayStatus := map[string]interface{}{
		"available":     len(replayPaths) > 0,
		"archive_files": len(replayPaths),
		"patterns":      len(hotPatterns),
	}
	if rc := activeReplay.Load(); rc != nil {
		st := rc.Status()
		st.CurrentFile = filepath.Base(st.CurrentFile)
		replayStatus["status"] = st
	}
	s3ZeekStatus := map[string]interface{}{"enabled": s3ZeekManager != nil}
	if s3ZeekManager != nil {
		s3ZeekStatus["status"] = s3ZeekManager.Status()
	}
	json.NewEncoder(w).Encode(map[string]interface{}{
		"brand_name": statusBrandName(*brandName),
		// Lets the UI hide controls the server would refuse anyway (UX only; the
		// server is the enforcement).
		"capture_lockdown": *lockdownCaptureSources,
		"dumpcap":    dumpcapStatus,
		"netflow":    capture.GetNetFlowManager().Status(),
		"syslog":     capture.GetSyslogManager().Status(),
		"replay":     replayStatus,
		"s3_zeek":    s3ZeekStatus,
	})
}

func main() {
	flag.Parse()

	// Show usage information if help is requested
	if len(flag.Args()) > 0 && (flag.Args()[0] == "help" || flag.Args()[0] == "-help" || flag.Args()[0] == "--help") {
		fmt.Println("VIBES Network Visualizer Backend")
		fmt.Println("================================")
		fmt.Println()
		fmt.Println("Usage examples:")
		fmt.Println("  Simulated mode:     go run main.go")
		fmt.Println("  Real capture:       sudo go run main.go -iface eth0")
		fmt.Println("  Dumpcap mode:       go run main.go -dumpcap -dumpcap-dir /data/pcaps -iface en1")
		fmt.Println("  Auto-launch:        go run main.go -dumpcap -launch-dumpcap -iface en1")
		fmt.Println("  PCAP replay:        go run main.go -pcap /path/to/file.pcap")
		fmt.Println("  PCAP replay 2x:     go run main.go -pcap /path/to/file.pcap -speed 2.0")
		fmt.Println("  Zeek conn JSON:     go run main.go -zeek-tcp :4777   # then ws://.../ws?zeek_tcp=1")
		fmt.Println("  Streamed syslog:    go run main.go -syslog-enable  # then ws://.../ws?syslog=1")
		fmt.Println("  Archive replay:     go run main.go -replay-dir /data/archive -hot-patterns hot-patterns.json")
		fmt.Println("                      # then ws://.../ws?replay=1  or  ws?replay=1&pattern=<id>&replay_speed=120")
		fmt.Println("  Custom port:        go run main.go -addr :9090")
		fmt.Println("  Time windows:       go run main.go -storage /data/pcaps")
		fmt.Println()
		fmt.Println("URL Parameters (override command line):")
		fmt.Println("  ws://localhost:8080/ws?pcap=/path/file.pcap&speed=2.0")
		fmt.Println("  ws://localhost:8080/ws?interface=eth0")
		fmt.Println("  ws://localhost:8080/ws?zeek_tcp=:4777")
		fmt.Println("  ws://localhost:8080/ws?zeek_tcp=1   (uses -zeek-tcp address)")
		fmt.Println()
		fmt.Println("WebSocket Commands:")
		fmt.Println("  Time Window: {\"type\":\"select_time_window\",\"start_time\":\"2023-01-01T10:00:00Z\",\"end_time\":\"2023-01-01T11:00:00Z\",\"speed\":2.0}")
		fmt.Println("  Switch Live: {\"type\":\"switch_to_live\"}")
		fmt.Println("  Seek Time:   {\"type\":\"seek_to_time\",\"time\":\"2023-01-01T10:30:00Z\"}")
		fmt.Println()
		fmt.Printf("Available flags:\n")
		flag.PrintDefaults()
		return
	}

	log.Printf("🔥 Starting VIBES Backend Server")

	if *netflowListen != "" {
		bindIP, port, err := parseNetflowListen(*netflowListen)
		if err != nil {
			log.Fatalf("-netflow-listen: %v", err)
		}
		if err := capture.GetNetFlowManager().Start(bindIP, port); err != nil {
			log.Fatalf("NetFlow v9 collector startup failed: %v", err)
		}
		log.Printf("NetFlow v9 collector listening on %s (default WebSocket source)", *netflowListen)
	}

	if *s3ZeekBucket != "" {
		s3ZeekManager = capture.ConfigureS3ZeekManager(capture.S3ZeekConfig{
			Bucket: *s3ZeekBucket,
			Prefix: *s3ZeekPrefix,
			Region: *s3Region,
		})
		if err := s3ZeekManager.Start(); err != nil {
			log.Fatalf("S3 Zeek ingest startup failed: %v", err)
		}
		log.Printf("S3 Zeek ingest started (state=%s)", s3ZeekManager.Status().State)
	}

	// -syslog-enable starts the upstream FortiOS poller. This must stay next to the
	// replay resolve below, not be replaced by it: replay reads the archive on disk,
	// the poller feeds the live stream and the S3 archiver that produces that archive.
	// They are independent sources and a host serving both needs both started.
	if *syslogEnable {
		startSyslogIngest()
	}

	// Resolve the replay archive ONCE, here, before the listener accepts anything.
	// Doing it at startup rather than per-request means (a) a bad path is a loud boot
	// failure instead of a runtime 500 discovered by a viewer, and (b) replayPaths is
	// immutable for the process lifetime, so no request can grow the file set.
	if err := resolveReplaySources(); err != nil {
		log.Fatalf("❌ replay archive unusable: %v", err)
	}

	if *zeekTCPListen != "" {
		if err := capture.EnsureZeekListener(*zeekTCPListen); err != nil {
			log.Printf("⚠️ Zeek TCP listen (optional startup): %v — listener will start when a WebSocket connects in Zeek mode", err)
		}
	}

	// If asked to launch+supervise dumpcap ourselves, start it now (once, for the process
	// lifetime) rather than per-WebSocket-connection. A launch failure here is fatal and loud:
	// the operator asked for real packets and Preflight already tells them exactly what's wrong
	// (e.g. missing ChmodBPF), so there is nothing useful to fall back to.
	if *useDumpcap && *launchDumpcap {
		// F4: an empty -iface here means Preflight falls back to its weaker
		// enumerate-only (-D) probe, which passes trivially, and dumpcap is
		// then launched with `-i ""` — which fails and crash-loops forever
		// under supervision instead of failing loudly once at startup.
		if *iface == "" {
			log.Fatalf("❌ -launch-dumpcap requires -iface <interface> (e.g. -iface en0)")
		}
		dumpcapManager = capture.NewDumpcapManager(capture.DumpcapManagerConfig{
			Iface:      *iface,
			OutputDir:  *dumpcapDir,
			FileSizeMB: *dumpcapFileSizeMB,
			RingFiles:  *dumpcapRingFiles,
			BufferMB:   *dumpcapBufferMB,
		})
		if err := dumpcapManager.Start(); err != nil {
			log.Fatalf("❌ dumpcap launch failed: %v", err)
		}
		// Note: no `defer dumpcapManager.Stop()` here — every exit path below
		// (log.Fatalf elsewhere, the signal handler's os.Exit(0)) bypasses
		// deferred calls, so a defer here would never run. Shutdown is handled
		// entirely by the signal handler below.

		// http.ListenAndServe below blocks forever with no other exit path, so without this
		// handler SIGINT/SIGTERM (Ctrl-C, systemd stop, deploy restart) would kill the process
		// without ever stopping the supervised dumpcap child, orphaning it.
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		go func() {
			<-sigCh
			// F6: stop listening for further signals immediately so a second
			// SIGINT during the ~6s Stop() shutdown window hits the default
			// handler and force-quits, instead of being silently swallowed by
			// this now-unread channel.
			signal.Stop(sigCh)
			log.Printf("🛑 shutting down: stopping dumpcap manager")
			dumpcapManager.Stop()
			os.Exit(0)
		}()
	}

	// Log the current configuration
	if *pcapFile != "" {
		log.Printf("📼 PCAP Replay Mode: %s (speed: %.2fx)", *pcapFile, *replaySpeed)
	} else if *useDumpcap {
		log.Printf("🚀 Dumpcap Monitor Mode: %s (interface: %s)", *dumpcapDir, *iface)
	} else if *iface != "" {
		log.Printf("📡 Real Capture Mode: interface %s", *iface)
	} else if *zeekTCPListen != "" {
		log.Printf("🦅 Zeek TCP ingest default: %s (connect WebSocket with ?zeek_tcp=1 or ?zeek_tcp=%s)", *zeekTCPListen, *zeekTCPListen)
	} else if *s3ZeekBucket != "" {
		log.Printf("S3 Zeek conn ingest is the default WebSocket source")
	} else {
		log.Printf("🎮 Simulation Mode: generating synthetic traffic")
	}

	manager := NewClientManager()
	go manager.Start()

	http.HandleFunc("/ws", manager.HandleWebSocket)

	// Capture-control REST plane. Under -lockdown-capture-sources these routes are
	// replaced with a flat 403 and their real handlers are NEVER REGISTERED, so the
	// code that would enumerate NICs or bind a socket is unreachable rather than
	// merely guarded.
	//
	// Why these specifically:
	//   /api/netflow/start      -> net.ListenUDP on a CALLER-CHOSEN bind IP + port.
	//                              A public caller could open a UDP socket on this host.
	//   /api/interfaces         -> enumerates local NIC names.
	//   /api/netflow/addresses  -> enumerates local IPs (internal VPC addressing).
	//
	// A reverse-proxy deny is not sufficient: it does not protect anything that
	// reaches 127.0.0.1:8080 directly, and it is one config edit away from being
	// wrong. The refusal below happens before any work, so no socket is bound and
	// no addressing is read even for a request that gets this far.
	if *lockdownCaptureSources {
		denied := func(w http.ResponseWriter, r *http.Request) {
			log.Printf("🔒 lockdown: refused capture-control endpoint %s from %s", r.URL.Path, r.RemoteAddr)
			http.Error(w,
				"403 - capture control is disabled on this host; only operator-configured sources are available",
				http.StatusForbidden)
		}
		for _, p := range []string{
			"/api/interfaces",
			"/api/netflow/addresses",
			"/api/netflow/start",
			"/api/netflow/stop",
		} {
			http.HandleFunc(p, denied)
		}
		log.Printf("🔒 capture-source lockdown ACTIVE: only operator-configured sources are available; " +
			"interface/pcap/zeek_tcp/netflow/dumpcap selection and the NetFlow control plane are refused")
	}

	registerIfUnlocked := func(pattern string, h func(http.ResponseWriter, *http.Request)) {
		if *lockdownCaptureSources {
			return // already served by the flat 403 above
		}
		http.HandleFunc(pattern, h)
	}

	registerIfUnlocked("/api/interfaces", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		interfaces, err := capture.ListInterfaces()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		json.NewEncoder(w).Encode(interfaces)
	})

	writeCORS := func(w http.ResponseWriter) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	}

	registerIfUnlocked("/api/netflow/addresses", func(w http.ResponseWriter, r *http.Request) {
		writeCORS(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		addrs, err := capture.ListHostAddresses()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		json.NewEncoder(w).Encode(addrs)
	})

	http.HandleFunc("/api/netflow/status", func(w http.ResponseWriter, r *http.Request) {
		writeCORS(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		json.NewEncoder(w).Encode(capture.GetNetFlowManager().Status())
	})

	// Read-only syslog ingest status. This server is public and unauthenticated, so there
	// is deliberately NO start/stop/reconfigure counterpart: the poller is controlled
	// only by the -syslog-enable server flag. SyslogStatus also omits the upstream URL and
	// all request headers, so nothing connection-related is echoed to callers.
	http.HandleFunc("/api/syslog/status", func(w http.ResponseWriter, r *http.Request) {
		writeCORS(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		st := capture.GetSyslogManager().Status()
		json.NewEncoder(w).Encode(map[string]interface{}{
			"enabled": *syslogEnable,
			"status":  st,
		})
	})

	registerReplayEndpoints(http.DefaultServeMux)

	registerIfUnlocked("/api/netflow/start", func(w http.ResponseWriter, r *http.Request) {
		writeCORS(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			IP   string `json:"ip"`
			Port int    `json:"port"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid JSON body (need ip, port)", http.StatusBadRequest)
			return
		}
		if req.Port == 0 {
			req.Port = 2055
		}
		if err := capture.GetNetFlowManager().Start(req.IP, req.Port); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":  err.Error(),
				"status": capture.GetNetFlowManager().Status(),
			})
			return
		}
		json.NewEncoder(w).Encode(capture.GetNetFlowManager().Status())
	})

	registerIfUnlocked("/api/netflow/stop", func(w http.ResponseWriter, r *http.Request) {
		writeCORS(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		_ = capture.GetNetFlowManager().Stop()
		json.NewEncoder(w).Encode(capture.GetNetFlowManager().Status())
	})

	http.HandleFunc("/api/status", statusHandler)

	// Serve the built frontend from ./public with SPA fallback: real asset
	// files (JS/CSS/favicon) are served directly; any other path returns
	// index.html so client-side routing works.
	http.HandleFunc("/", spaHandler(os.DirFS("public")))

	srv := &http.Server{
		Addr:              *addr,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("Starting server on %s", *addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("ListenAndServe error: %v", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	<-ctx.Done()
	log.Println("Shutting down server gracefully...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("Server forced to shutdown: %v", err)
	}

	manager.stateMutex.Lock()
	if manager.originalCapture != nil {
		manager.originalCapture.Stop()
	}
	if manager.timeWindowProcessor != nil {
		manager.timeWindowProcessor.Stop()
	}
	manager.stateMutex.Unlock()

	_ = capture.GetNetFlowManager().Stop()
	if s3ZeekManager != nil {
		_ = s3ZeekManager.Stop()
	}

	log.Println("Server exited cleanly")
}
