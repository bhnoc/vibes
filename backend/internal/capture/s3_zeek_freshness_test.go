package capture

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestS3ZeekManager_startupBacklogBeginsNewestWithinPollInterval(t *testing.T) {
	// Given
	now := time.Date(2026, 11, 11, 10, 31, 0, 0, time.UTC)
	prefix := "NCAE/2026-11-11/"
	keys := []string{
		prefix + "conn_20261111_10:15:00-10:20:00+0000.log.gz",
		prefix + "conn_20261111_10:20:00-10:25:00+0000.log.gz",
		prefix + "conn_20261111_10:25:00-10:30:00+0000.log.gz",
	}
	clock := &fakeS3ZeekClock{now: now}
	startedAt := make(map[string]time.Time)
	client := &fakeS3ZeekClient{
		pages: map[string]s3ZeekPage{prefix + "|": {Keys: keys}},
		objects: map[string][]byte{
			keys[0]: gzipZeekFixture(t),
			keys[1]: gzipZeekFixture(t),
			keys[2]: gzipZeekFixture(t),
		},
		onGet: func(key string) { startedAt[key] = clock.Now() },
	}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))
	if err := manager.subscribe(make(chan *Packet, 1)); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	// When
	manager.runOnce(context.Background())

	// Then
	newestStart, started := startedAt[keys[2]]
	if !started {
		t.Fatal("newest object never started")
	}
	if delay := newestStart.Sub(now); delay > 30*time.Second {
		t.Fatalf("newest start delay = %s, want <=30s", delay)
	}
	if client.getCalls[keys[0]] != 0 || client.getCalls[keys[1]] != 0 || client.getCalls[keys[2]] != 1 {
		t.Fatalf("get calls = %v, want only newest", client.getCalls)
	}
}

func TestS3ZeekManager_earlyLandingAcceleratesRemainingRowsWithoutBurst(t *testing.T) {
	// Given
	windowStart := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	prefix := "NCAE/2026-11-11/"
	active := prefix + "conn_20261111_10:00:00-10:10:00+0000.log.gz"
	next := prefix + "conn_20261111_10:10:00-10:12:00+0000.log.gz"
	clock := &fakeS3ZeekClock{now: windowStart}
	var client *fakeS3ZeekClient
	clock.afterWait = func(now time.Time) {
		if now.Before(windowStart.Add(30 * time.Second)) {
			return
		}
		client.mu.Lock()
		client.pages[prefix+"|"] = s3ZeekPage{Keys: []string{active, next}}
		client.mu.Unlock()
	}
	startedAt := make(map[string]time.Time)
	client = &fakeS3ZeekClient{
		pages: map[string]s3ZeekPage{prefix + "|": {Keys: []string{active}}},
		objects: map[string][]byte{
			active: gzipZeekFixture(t,
				"1794391260\t10.0.0.1\t50000\t192.0.2.1\t443\tNCAE\tInternet\ttcp\t10\t20",
				"1794391680\t10.0.0.2\t50001\t192.0.2.2\t443\tNCAE\tInternet\ttcp\t10\t20",
				"1794391740\t10.0.0.3\t50002\t192.0.2.3\t443\tNCAE\tInternet\ttcp\t10\t20",
			),
			next: gzipZeekFixture(t),
		},
		onGet: func(key string) { startedAt[key] = clock.Now() },
	}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))
	if err := manager.subscribe(make(chan *Packet, 8)); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	// When
	manager.runOnce(context.Background())

	// Then
	activeStart, activeStarted := startedAt[active]
	nextStart, nextStarted := startedAt[next]
	if !activeStarted || !nextStarted {
		t.Fatalf("object starts = %v, want active and next", startedAt)
	}
	if delay := nextStart.Sub(activeStart); delay > time.Minute {
		t.Fatalf("next object began after %s, want accelerated transition <=1m", delay)
	}
	clock.mu.Lock()
	waits := append([]time.Duration(nil), clock.waits...)
	clock.mu.Unlock()
	for _, wait := range waits {
		if wait <= 0 || wait > 30*time.Second {
			t.Fatalf("wait schedule = %v, want positive waits bounded by PollInterval", waits)
		}
	}
	if lag := manager.Status().DisplayLagSeconds; lag > int64((10*time.Minute + time.Minute).Seconds()) {
		t.Fatalf("display lag = %ds, want <= window+60s", lag)
	}
}

func TestS3ZeekManager_lateLandingHoldsAndNeverReplaysCompletedKey(t *testing.T) {
	// Given
	windowStart := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	prefix := "NCAE/2026-11-11/"
	active := prefix + "conn_20261111_10:00:00-10:01:00+0000.log.gz"
	next := prefix + "conn_20261111_10:01:00-10:02:00+0000.log.gz"
	client := &fakeS3ZeekClient{
		pages:   map[string]s3ZeekPage{prefix + "|": {Keys: []string{active}}},
		objects: map[string][]byte{active: gzipZeekFixture(t), next: gzipZeekFixture(t)},
	}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, &fakeS3ZeekClock{now: windowStart}))
	if err := manager.subscribe(make(chan *Packet, 2)); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	// When
	manager.runOnce(context.Background())
	client.pages[prefix+"|"] = s3ZeekPage{Keys: []string{active, next}}
	manager.runOnce(context.Background())
	manager.runOnce(context.Background())

	// Then
	if client.getCalls[active] != 1 || client.getCalls[next] != 1 {
		t.Fatalf("get calls = %v, want each key once", client.getCalls)
	}
}

func TestS3ZeekManager_lateLandingUsesNearCadenceDuringAndAfterPlayback(t *testing.T) {
	// Given
	windowStart := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	windowDuration := 20 * time.Second
	expectedLanding := windowStart.Add(2*windowDuration + s3ZeekLandingDelay)
	playbackStart := expectedLanding.Add(-25 * time.Second)
	prefix := "NCAE/2026-11-11/"
	current := prefix + "conn_20261111_10:00:00-10:00:20+0000.log.gz"
	next := prefix + "conn_20261111_10:00:20-10:00:40+0000.log.gz"
	clock := &fakeS3ZeekClock{now: playbackStart}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	startedAt := make(map[string]time.Time)
	var client *fakeS3ZeekClient
	clock.afterWait = func(now time.Time) {
		if now.Before(expectedLanding) {
			return
		}
		client.mu.Lock()
		client.pages[prefix+"|"] = s3ZeekPage{Keys: []string{current, next}}
		client.mu.Unlock()
	}
	client = &fakeS3ZeekClient{
		pages:   map[string]s3ZeekPage{prefix + "|": {Keys: []string{current}}},
		objects: map[string][]byte{current: gzipZeekFixture(t), next: gzipZeekFixture(t)},
		onGet: func(key string) {
			startedAt[key] = clock.Now()
			if key == next {
				cancel()
			}
		},
	}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))
	if err := manager.subscribe(make(chan *Packet, 1)); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	manager.wg.Add(1)

	// When
	manager.run(ctx)

	// Then
	nextStart, started := startedAt[next]
	if !started {
		t.Fatal("late successor never started")
	}
	// Both windows have just closed, so each settles first (placeholders are
	// replaced in place). The successor may not start before its own minimum
	// read age; from then (or from the current window finishing, if later) it
	// must start within two near polls plus one settle step.
	playbackComplete := startedAt[current].Add(windowDuration)
	nextReady := windowStart.Add(2*windowDuration + s3ZeekMinReadAge)
	earliest := playbackComplete
	if nextReady.After(earliest) {
		earliest = nextReady
	}
	if delay := nextStart.Sub(earliest); delay < 0 || delay > 2*s3ZeekNearPollInterval+s3ZeekSettleStep {
		t.Fatalf("successor start delay = %s after %s, want within two near polls plus one shard-settle step", delay, earliest.Sub(windowStart))
	}
	if client.getCalls[current] != 1 || client.getCalls[next] != 1 {
		t.Fatalf("get calls = %v, want each key once", client.getCalls)
	}
	clock.mu.Lock()
	waits := append([]time.Duration(nil), clock.waits...)
	clock.mu.Unlock()
	// A just-closed window settles first (until its minimum read age), then
	// playback polls at the near cadence.
	if len(waits) < 2 || waits[0] < s3ZeekSettleStep || waits[1] != 3*time.Second {
		t.Fatalf("waits = %v, want a shard-settle wait then near cadence during playback", waits)
	}
	for _, wait := range waits {
		if wait <= 0 || wait > 30*time.Second {
			t.Fatalf("wait schedule = %v, want positive waits bounded by PollInterval", waits)
		}
	}
}

func TestS3ZeekManager_statusTracksDisplayCursorAndBoundedQueue(t *testing.T) {
	// Given
	windowEnd := time.Date(2026, 11, 11, 10, 5, 0, 0, time.UTC)
	manager := NewS3ZeekManager(s3ZeekTestConfig(&fakeS3ZeekClient{}, &fakeS3ZeekClock{now: windowEnd.Add(45 * time.Second)}))
	manager.mu.Lock()
	manager.displayCursor = windowEnd
	manager.lastLandedKey = "NCAE/latest.log.gz"
	manager.queued = s3ZeekObject{Key: "NCAE/queued.log.gz"}
	manager.mu.Unlock()

	// When
	status := manager.Status()

	// Then
	if status.DisplayLagSeconds != 45 || status.QueuedObjects != 1 || status.LastLandedKey != "NCAE/latest.log.gz" {
		t.Fatalf("freshness status = %+v", status)
	}
}

func TestS3ZeekManager_concurrentStatusReadIsSafeDuringFreshnessUpdates(t *testing.T) {
	// Given
	manager := NewS3ZeekManager(S3ZeekConfig{})
	var waitGroup sync.WaitGroup
	waitGroup.Add(2)

	// When
	go func() {
		defer waitGroup.Done()
		for range 100 {
			manager.Status()
		}
	}()
	go func() {
		defer waitGroup.Done()
		for index := range 100 {
			manager.noteDisplayCursor(time.Unix(int64(index), 0))
		}
	}()
	waitGroup.Wait()

	// Then
	if manager.Status().DisplayLagSeconds < 0 {
		t.Fatal("display lag must be non-negative")
	}
}
