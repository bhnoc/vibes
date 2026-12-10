package capture

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestS3ZeekManager_readsGzipMapsPacketsAndPacesFiveMinuteWindow(t *testing.T) {
	// Given
	windowStart := time.Date(2026, 11, 11, 9, 25, 0, 0, time.UTC)
	key := "NCAE/2026-11-11/conn_20261111_09:25:00-09:30:00+0000.log.gz"
	client := &fakeS3ZeekClient{objects: map[string][]byte{
		key: gzipZeekFixture(t,
			"1794389160\t10.0.0.1\t50000\t192.0.2.1\t443\tNCAE\tInternet\ttcp\t10\t20",
			"1794389340\t10.0.0.2\t50001\t192.0.2.2\t53\tNCAE\tDNS\tudp\t30\t40",
		),
	}}
	clock := &fakeS3ZeekClock{now: windowStart}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))
	packets := make(chan *Packet, 4)
	if err := manager.subscribe(packets); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	object := s3ZeekObject{Key: key, WindowStart: windowStart, WindowEnd: windowStart.Add(5 * time.Minute)}

	// When
	if err := manager.processObject(context.Background(), object); err != nil {
		t.Fatalf("process object: %v", err)
	}

	// Then
	first := <-packets
	second := <-packets
	if first.Source != CaptureModeS3ZeekConn || second.Source != CaptureModeS3ZeekConn {
		t.Fatalf("sources = %q/%q", first.Source, second.Source)
	}
	if first.Src != "10.0.0.1" || second.Protocol != ProtocolUDP {
		t.Fatalf("packets = %+v / %+v", first, second)
	}
	if got := clock.Now().Sub(windowStart); got != 5*time.Minute {
		t.Fatalf("paced duration = %s, want 5m", got)
	}
	if client.closed != 1 {
		t.Fatalf("closed bodies = %d, want 1", client.closed)
	}
}

func TestS3ZeekManager_dedupesSuccessAndRetriesFailure(t *testing.T) {
	// Given
	now := time.Date(2026, 11, 11, 9, 31, 0, 0, time.UTC)
	prefix := "NCAE/2026-11-11/"
	key := prefix + "conn_20261111_09:25:00-09:30:00+0000.log.gz"
	client := &fakeS3ZeekClient{
		pages:       map[string]s3ZeekPage{prefix + "|": {Keys: []string{key}}},
		objects:     map[string][]byte{key: gzipZeekFixture(t, "1794389160\t10.0.0.1\t50000\t192.0.2.1\t443\tNCAE\tInternet\ttcp\t10\t20")},
		getFailures: map[string]int{key: 1},
	}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, &fakeS3ZeekClock{now: now}))
	if err := manager.subscribe(make(chan *Packet, 2)); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	// When
	manager.runOnce(context.Background())
	manager.runOnce(context.Background())
	manager.runOnce(context.Background())

	// Then
	if client.getCalls[key] != 2 {
		t.Fatalf("get calls = %d, want 2", client.getCalls[key])
	}
	if manager.Status().Errors != 1 {
		t.Fatalf("errors = %d, want 1", manager.Status().Errors)
	}
}

func TestS3ZeekManager_coldStartAndHiccupAlwaysChooseNewestObject(t *testing.T) {
	// Given
	now := time.Date(2026, 11, 11, 10, 31, 0, 0, time.UTC)
	prefix := "NCAE/2026-11-11/"
	staleOne := prefix + "conn_20261111_10:15:00-10:20:00+0000.log.gz"
	staleTwo := prefix + "conn_20261111_10:20:00-10:25:00+0000.log.gz"
	bootstrap := prefix + "conn_20261111_10:25:00-10:30:00+0000.log.gz"
	laterOne := prefix + "conn_20261111_10:30:00-10:35:00+0000.log.gz"
	laterTwo := prefix + "conn_20261111_10:35:00-10:40:00+0000.log.gz"
	client := &fakeS3ZeekClient{
		pages: map[string]s3ZeekPage{prefix + "|": {Keys: []string{staleOne, staleTwo, bootstrap}}},
		objects: map[string][]byte{
			staleOne:  gzipZeekFixture(t, "1794389160\t10.0.0.1\t50000\t192.0.2.1\t443\tNCAE\tInternet\ttcp\t10\t20"),
			staleTwo:  gzipZeekFixture(t, "1794389160\t10.0.0.2\t50000\t192.0.2.1\t443\tNCAE\tInternet\ttcp\t10\t20"),
			bootstrap: gzipZeekFixture(t, "1794389160\t10.0.0.3\t50000\t192.0.2.1\t443\tNCAE\tInternet\ttcp\t10\t20"),
			laterOne:  gzipZeekFixture(t, "1794389160\t10.0.0.4\t50000\t192.0.2.1\t443\tNCAE\tInternet\ttcp\t10\t20"),
			laterTwo:  gzipZeekFixture(t, "1794389160\t10.0.0.5\t50000\t192.0.2.1\t443\tNCAE\tInternet\ttcp\t10\t20"),
		},
		getFailures: map[string]int{bootstrap: 1},
	}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, &fakeS3ZeekClock{now: now}))
	packets := make(chan *Packet, 8)
	if err := manager.subscribe(packets); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	// When
	manager.runOnce(context.Background())
	client.pages[prefix+"|"] = s3ZeekPage{Keys: []string{staleOne, staleTwo, bootstrap, laterOne, laterTwo}}
	manager.runOnce(context.Background())
	manager.runOnce(context.Background())
	manager.runOnce(context.Background())

	// Then
	if client.getCalls[staleOne] != 0 || client.getCalls[staleTwo] != 0 {
		t.Fatalf("stale get calls = %d/%d, want 0/0", client.getCalls[staleOne], client.getCalls[staleTwo])
	}
	if !manager.wasSeen(staleOne) || !manager.wasSeen(staleTwo) {
		t.Fatal("stale bootstrap candidates were not marked seen")
	}
	if client.getCalls[bootstrap] != 1 || client.getCalls[laterOne] != 0 || client.getCalls[laterTwo] != 1 {
		t.Fatalf("bootstrap/later get calls = %d/%d/%d, want 1/0/1", client.getCalls[bootstrap], client.getCalls[laterOne], client.getCalls[laterTwo])
	}
	if len(packets) != 1 {
		t.Fatalf("packets = %d, want 1", len(packets))
	}
	if packet := <-packets; packet.Src != "10.0.0.5" {
		t.Fatalf("packet source = %q, want newest source", packet.Src)
	}
}

func TestS3ZeekManager_waitsForSubscriberBeforeListing(t *testing.T) {
	// Given
	client := &fakeS3ZeekClient{pages: make(map[string]s3ZeekPage), listed: make(chan struct{}, 1)}
	clock := &fakeS3ZeekClock{now: time.Date(2026, 11, 11, 9, 31, 0, 0, time.UTC), blocking: true}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))
	if err := manager.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !manager.IsRunning() {
		t.Fatal("manager is not running after Start")
	}
	if err := manager.Start(); err != nil {
		t.Fatalf("second Start: %v", err)
	}

	// When
	select {
	case <-client.listed:
		t.Fatal("listed before a subscriber joined")
	default:
	}
	if err := manager.subscribe(make(chan *Packet, 1)); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	// Then
	select {
	case <-client.listed:
	case <-time.After(time.Second):
		t.Fatal("manager did not list after subscriber joined")
	}
	if err := manager.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if manager.IsRunning() {
		t.Fatal("manager is running after Stop")
	}
	if err := manager.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
}

func TestS3ZeekManager_boundedFanoutDoesNotBlockOnSlowSubscriber(t *testing.T) {
	// Given
	manager := NewS3ZeekManager(S3ZeekConfig{})
	slow := make(chan *Packet)
	fast := make(chan *Packet, 1)
	if err := manager.subscribe(slow); err != nil {
		t.Fatalf("subscribe slow: %v", err)
	}
	if err := manager.subscribe(fast); err != nil {
		t.Fatalf("subscribe fast: %v", err)
	}
	packet := &Packet{Src: "10.0.0.1"}

	// When
	manager.broadcast(packet)

	// Then
	select {
	case got := <-fast:
		if got != packet {
			t.Fatalf("packet = %p, want %p", got, packet)
		}
	default:
		t.Fatal("fast subscriber did not receive packet")
	}
}

func TestS3ZeekManager_boundsSubscribersAndSeenKeys(t *testing.T) {
	// Given
	manager := NewS3ZeekManager(S3ZeekConfig{})
	for index := 0; index < s3ZeekMaxSubscribers; index++ {
		if err := manager.subscribe(make(chan *Packet)); err != nil {
			t.Fatalf("subscribe %d: %v", index, err)
		}
	}
	for index := 0; index <= s3ZeekMaxSeen; index++ {
		manager.markSeen(fmt.Sprintf("key-%d", index))
	}

	// When
	err := manager.subscribe(make(chan *Packet))

	// Then
	if err == nil {
		t.Fatal("subscriber beyond limit was accepted")
	}
	if len(manager.seen) != s3ZeekMaxSeen || manager.wasSeen("key-0") {
		t.Fatalf("seen size/oldest = %d/%v", len(manager.seen), manager.wasSeen("key-0"))
	}
}

func TestS3ZeekManager_statusReportsOperationalFieldsWithoutConnectionMaterial(t *testing.T) {
	// Given
	windowEnd := time.Date(2026, 11, 11, 9, 30, 0, 0, time.UTC)
	clock := &fakeS3ZeekClock{now: windowEnd.Add(90 * time.Second)}
	manager := NewS3ZeekManager(s3ZeekTestConfig(&fakeS3ZeekClient{}, clock))
	manager.recordSuccess(s3ZeekObject{Key: "NCAE/example.log.gz", WindowStart: windowEnd.Add(-5 * time.Minute), WindowEnd: windowEnd}, 1122)
	if err := manager.subscribe(make(chan *Packet, 1)); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	// When
	status := manager.Status()
	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatalf("marshal status: %v", err)
	}

	// Then
	if status.LastObjectKey != "NCAE/example.log.gz" || status.WindowEnd != windowEnd.Format(time.RFC3339) || status.LagSeconds != 90 || status.RowsPerMinute != 224.4 || status.SubscriberCount != 1 {
		t.Fatalf("status = %+v", status)
	}
	if status.DisplayLagSeconds != 90 || status.QueuedObjects != 0 || status.LastLandedKey != "NCAE/example.log.gz" {
		t.Fatalf("freshness status = %+v", status)
	}
	for _, field := range []string{"\"displayLagSeconds\"", "\"queuedObjects\"", "\"lastLandedKey\""} {
		if !strings.Contains(string(encoded), field) {
			t.Fatalf("status missing %s: %s", field, encoded)
		}
	}
	for _, forbidden := range []string{"capture-test", "region", "listings", "get failed"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("status contains %q: %s", forbidden, encoded)
		}
	}
}

func TestS3ZeekCapture_subscribesWithoutOwningManagerLifecycle(t *testing.T) {
	// Given
	manager := NewS3ZeekManager(S3ZeekConfig{})
	capture := newS3ZeekCapture(manager)

	// When / Then
	if err := capture.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if manager.IsRunning() {
		t.Fatal("capture Start started manager")
	}
	if manager.Status().SubscriberCount != 1 || capture.GetPacketChannel() == nil {
		t.Fatalf("capture status/channel = %+v/%v", manager.Status(), capture.GetPacketChannel())
	}
	if err := capture.Start(); err == nil {
		t.Fatal("second Start should fail")
	}
	if err := capture.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if manager.Status().SubscriberCount != 0 {
		t.Fatalf("subscribers = %d, want 0", manager.Status().SubscriberCount)
	}
	if err := capture.Stop(); err == nil {
		t.Fatal("second Stop should fail")
	}
}

func TestS3ZeekManager_mergesShardsIntoOneWindowIncludingALateShard(t *testing.T) {
	// Given: discovery saw shard 1; shard 2 finished uploading before the read
	windowStart := time.Date(2026, 11, 12, 19, 50, 0, 0, time.UTC)
	prefix := "NCAE/2026-11-12/"
	window := prefix + "conn_20261112_19:50:00-19:55:00+0000"
	shard1, shard2 := window+"-1.log.gz", window+"-2.log.gz"
	client := &fakeS3ZeekClient{
		pages: map[string]s3ZeekPage{window + "|": {Keys: []string{shard1, shard2}}},
		objects: map[string][]byte{
			shard1: gzipZeekFixture(t, "1794513300\t10.0.0.1\t50000\t192.0.2.1\t443\tteam-1-lan\tWAN\ttcp\t10\t20"),
			shard2: gzipZeekFixture(t, "1794513360\t10.0.0.2\t50001\t192.0.2.2\t53\tteam-2-lan\tWAN\tudp\t30\t40"),
		},
	}
	clock := &fakeS3ZeekClock{now: windowStart}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))
	packets := make(chan *Packet, 4)
	if err := manager.subscribe(packets); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	object := s3ZeekObject{Key: window + ".log.gz", WindowStart: windowStart, WindowEnd: windowStart.Add(5 * time.Minute),
		Shards: []s3ZeekShard{{Key: shard1, Number: 1}}}

	// When
	if err := manager.processObject(context.Background(), object); err != nil {
		t.Fatalf("process object: %v", err)
	}

	// Then: both shards' rows, paced over one window (not one window per shard)
	first, second := <-packets, <-packets
	if first.Src != "10.0.0.1" || second.Src != "10.0.0.2" {
		t.Fatalf("packets = %s / %s, want rows from both shards in time order", first.Src, second.Src)
	}
	if got := clock.Now().Sub(windowStart); got != 5*time.Minute {
		t.Fatalf("paced duration = %s, want 5m for the whole window", got)
	}
	if client.getCalls[shard1] != 1 || client.getCalls[shard2] != 1 {
		t.Fatalf("get calls = %v, want each shard read once", client.getCalls)
	}
	status := manager.Status()
	if status.ShardsInWindow != 2 || status.LastObjectKey != window+".log.gz" {
		t.Fatalf("status shards=%d key=%q", status.ShardsInWindow, status.LastObjectKey)
	}
}

// Black Hat Europe 2026, 15:10Z: the window's shards landed over ~9s and the big
// ones last. Reading at first sight kept 4 of 7. A just-closed window must be
// re-listed until no new shards appear.
func TestS3ZeekManager_waitsForLateShardsOfAJustClosedWindow(t *testing.T) {
	windowStart := time.Date(2026, 12, 10, 15, 10, 0, 0, time.UTC)
	windowEnd := windowStart.Add(5 * time.Minute)
	prefix := "NCAE/2026-12-10/"
	window := prefix + "conn_20261210_15:10:00-15:15:00+0000"
	shard := func(n int) string { return fmt.Sprintf("%s-%d.log.gz", window, n) }
	objects := map[string][]byte{}
	for n := 1; n <= 7; n++ {
		objects[shard(n)] = gzipZeekFixture(t, fmt.Sprintf("%d\t10.0.0.%d\t50000\t192.0.2.1\t443\tteam-1-lan\tWAN\ttcp\t10\t20", windowStart.Unix()+int64(n), n))
	}
	early := []string{shard(1), shard(2), shard(3), shard(4)}
	client := &fakeS3ZeekClient{pages: map[string]s3ZeekPage{window + "|": {Keys: early}}, objects: objects}
	clock := &fakeS3ZeekClock{now: windowEnd.Add(28 * time.Second)} // first shards just landed
	clock.afterWait = func(now time.Time) {
		client.mu.Lock()
		client.pages[window+"|"] = s3ZeekPage{Keys: append(append([]string{}, early...), shard(5), shard(6), shard(7))}
		client.mu.Unlock()
	}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))
	object := s3ZeekObject{Key: window + ".log.gz", WindowStart: windowStart, WindowEnd: windowEnd}
	for _, k := range early {
		object.addShard(k, 0, 0)
	}

	_, settled, err := manager.readWindow(context.Background(), object)
	if err != nil {
		t.Fatalf("readWindow: %v", err)
	}

	if got := len(settled.shardKeys()); got != 7 {
		t.Fatalf("shards read = %d, want all 7 (late shards must not be dropped)", got)
	}
	for n := 1; n <= 7; n++ {
		if client.getCalls[shard(n)] != 1 {
			t.Fatalf("shard %d read %d times", n, client.getCalls[shard(n)])
		}
	}
}

// Old windows (catch-up after a restart) are complete already: no waiting.
func TestS3ZeekManager_doesNotWaitForAnOldWindow(t *testing.T) {
	windowStart := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	key := "NCAE/2026-12-10/conn_20261210_14:00:00-14:05:00+0000.log.gz"
	client := &fakeS3ZeekClient{objects: map[string][]byte{key: gzipZeekFixture(t)}}
	clock := &fakeS3ZeekClock{now: windowStart.Add(20 * time.Minute)}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))
	before := clock.Now()
	if _, _, err := manager.readWindow(context.Background(), s3ZeekObject{Key: key, WindowStart: windowStart, WindowEnd: windowStart.Add(5 * time.Minute)}); err != nil {
		t.Fatalf("readWindow: %v", err)
	}
	if waited := clock.Now().Sub(before); waited != 0 {
		t.Fatalf("waited %s on an old window", waited)
	}
}

// 2026-12-10 15:40Z, watched live: all seven shards appeared as ~1-2 KB
// placeholders at +12s and were overwritten in place with ~5 MB files at
// +30..+40s. Count never changed, so only size and age can tell.
func TestS3ZeekManager_readsOverwrittenShardsNotPlaceholders(t *testing.T) {
	windowStart := time.Date(2026, 12, 10, 15, 35, 0, 0, time.UTC)
	windowEnd := windowStart.Add(5 * time.Minute)
	prefix := "NCAE/2026-12-10/"
	window := prefix + "conn_20261210_15:35:00-15:40:00+0000"
	shard := func(n int) string { return fmt.Sprintf("%s-%d.log.gz", window, n) }
	keys := []string{shard(1), shard(2)}
	placeholder := gzipZeekRawFixture(t, standardZeekTSV())
	full := func(n int) []byte {
		return gzipZeekFixture(t, fmt.Sprintf("%d\t10.0.0.%d\t50000\t192.0.2.1\t443\tteam-1-lan\tWAN\ttcp\t10\t20", windowStart.Unix()+int64(n), n))
	}
	client := &fakeS3ZeekClient{
		pages:   map[string]s3ZeekPage{window + "|": {Keys: keys, Sizes: map[string]int64{shard(1): 900, shard(2): 950}}},
		objects: map[string][]byte{shard(1): placeholder, shard(2): placeholder},
	}
	clock := &fakeS3ZeekClock{now: windowEnd.Add(12 * time.Second)}
	clock.afterWait = func(now time.Time) {
		if now.Before(windowEnd.Add(35 * time.Second)) {
			return
		}
		client.mu.Lock()
		client.pages[window+"|"] = s3ZeekPage{Keys: keys, Sizes: map[string]int64{shard(1): 5_300_000, shard(2): 5_350_000}}
		client.objects[shard(1)], client.objects[shard(2)] = full(1), full(2)
		client.mu.Unlock()
	}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))
	object := s3ZeekObject{Key: window + ".log.gz", WindowStart: windowStart, WindowEnd: windowEnd}
	object.addShard(shard(1), 1, 900)
	object.addShard(shard(2), 2, 950)

	packets, _, err := manager.readWindow(context.Background(), object)
	if err != nil {
		t.Fatalf("readWindow: %v", err)
	}
	if len(packets) != 2 {
		t.Fatalf("packets = %d, want 2 from the overwritten shards (placeholders have none)", len(packets))
	}
	if read := clock.Now().Sub(windowEnd); read < s3ZeekMinReadAge {
		t.Fatalf("read at +%s, want >= +%s", read, s3ZeekMinReadAge)
	}
}
