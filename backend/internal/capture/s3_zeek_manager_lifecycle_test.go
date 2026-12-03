package capture

import (
	"context"
	"runtime"
	"testing"
	"time"
)

func TestS3ZeekManager_rejoinBootstrapsNewestWindowAfterWaitingWithoutSubscribers(t *testing.T) {
	// Given
	now := time.Date(2026, 11, 11, 10, 31, 0, 0, time.UTC)
	prefix := "NCAE/2026-11-11/"
	initial := prefix + "conn_20261111_10:25:00-10:30:00+0000.log.gz"
	resumeStale := prefix + "conn_20261111_10:30:00-10:35:00+0000.log.gz"
	resumeNewest := prefix + "conn_20261111_10:35:00-10:40:00+0000.log.gz"
	client := &fakeS3ZeekClient{
		pages: map[string]s3ZeekPage{prefix + "|": {Keys: []string{initial}}},
		objects: map[string][]byte{
			initial:      gzipZeekFixture(t),
			resumeStale:  gzipZeekFixture(t),
			resumeNewest: gzipZeekFixture(t),
		},
	}
	clock := &fakeS3ZeekClock{now: now}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))
	initialSubscriber := make(chan *Packet, 1)
	if err := manager.subscribe(initialSubscriber); err != nil {
		t.Fatalf("subscribe initial viewer: %v", err)
	}
	manager.runOnce(context.Background())

	// When
	manager.unsubscribe(initialSubscriber)
	waitResult := make(chan bool, 1)
	waitCtx, cancelWait := context.WithCancel(context.Background())
	defer cancelWait()
	go func() {
		waitResult <- manager.waitForSubscriber(waitCtx)
	}()
	deadline := time.After(time.Second)
	for manager.Status().State != "waiting" {
		select {
		case <-deadline:
			t.Fatal("manager did not enter waiting state after the last viewer left")
		default:
			runtime.Gosched()
		}
	}
	if !clock.Wait(context.Background(), 10*time.Minute) {
		t.Fatal("advance viewer absence")
	}
	client.pages[prefix+"|"] = s3ZeekPage{Keys: []string{initial, resumeStale, resumeNewest}}
	if err := manager.subscribe(make(chan *Packet, 1)); err != nil {
		t.Fatalf("subscribe returning viewer: %v", err)
	}
	select {
	case ready := <-waitResult:
		if !ready {
			t.Fatal("manager stopped instead of accepting the returning viewer")
		}
	case <-time.After(time.Second):
		t.Fatal("manager did not resume for the returning viewer")
	}
	manager.runOnce(context.Background())

	// Then
	if client.getCalls[resumeStale] != 0 {
		t.Fatalf("stale resume get calls = %d, want 0", client.getCalls[resumeStale])
	}
	if client.getCalls[initial] != 1 || client.getCalls[resumeNewest] != 1 {
		t.Fatalf("initial/newest get calls = %d/%d, want 1/1", client.getCalls[initial], client.getCalls[resumeNewest])
	}
	if !manager.wasSeen(resumeStale) {
		t.Fatal("stale resume candidate was not marked seen")
	}
}

func TestS3ZeekManager_rejoinAtSeenWindowStillProcessesNextWindow(t *testing.T) {
	// Given
	now := time.Date(2026, 11, 11, 10, 31, 0, 0, time.UTC)
	prefix := "NCAE/2026-11-11/"
	current := prefix + "conn_20261111_10:25:00-10:30:00+0000.log.gz"
	next := prefix + "conn_20261111_10:30:00-10:35:00+0000.log.gz"
	client := &fakeS3ZeekClient{
		pages: map[string]s3ZeekPage{prefix + "|": {Keys: []string{current}}},
		objects: map[string][]byte{
			current: gzipZeekFixture(t),
			next:    gzipZeekFixture(t),
		},
	}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, &fakeS3ZeekClock{now: now}))
	initialSubscriber := make(chan *Packet, 1)
	if err := manager.subscribe(initialSubscriber); err != nil {
		t.Fatalf("subscribe initial viewer: %v", err)
	}
	manager.runOnce(context.Background())
	manager.unsubscribe(initialSubscriber)
	waitResult := make(chan bool, 1)
	waitCtx, cancelWait := context.WithCancel(context.Background())
	defer cancelWait()
	go func() {
		waitResult <- manager.waitForSubscriber(waitCtx)
	}()
	deadline := time.After(time.Second)
	for manager.Status().State != "waiting" {
		select {
		case <-deadline:
			t.Fatal("manager did not enter waiting state after the last viewer left")
		default:
			runtime.Gosched()
		}
	}
	returningSubscriber := make(chan *Packet, 1)
	if err := manager.subscribe(returningSubscriber); err != nil {
		t.Fatalf("subscribe returning viewer: %v", err)
	}
	select {
	case ready := <-waitResult:
		if !ready {
			t.Fatal("manager stopped instead of accepting the returning viewer")
		}
	case <-time.After(time.Second):
		t.Fatal("manager did not resume for the returning viewer")
	}

	// When
	manager.runOnce(context.Background())
	client.pages[prefix+"|"] = s3ZeekPage{Keys: []string{current, next}}
	manager.runOnce(context.Background())

	// Then
	if client.getCalls[current] != 1 || client.getCalls[next] != 1 {
		t.Fatalf("current/next get calls = %d/%d, want 1/1", client.getCalls[current], client.getCalls[next])
	}
}
