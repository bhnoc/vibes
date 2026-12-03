package capture

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestS3ZeekManager_cancellationClearsQueuedSuccessor(t *testing.T) {
	// Given / When
	manager, _, active, _ := cancelS3ZeekPlaybackWithQueuedSuccessor(t)

	// Then
	if manager.wasSeen(active) {
		t.Fatal("cancelled active object must remain retryable")
	}
	if status := manager.Status(); status.QueuedObjects != 0 {
		t.Fatalf("queued objects after cancellation = %d, want 0", status.QueuedObjects)
	}
}

func TestS3ZeekManager_restartDoesNotReplayRetainedSuccessorTwice(t *testing.T) {
	// Given
	manager, client, active, successor := cancelS3ZeekPlaybackWithQueuedSuccessor(t)

	// When
	manager.runOnce(context.Background())

	// Then
	if client.getCalls[active] != 1 || client.getCalls[successor] != 1 {
		t.Fatalf("get calls after restart = %v, want active once and successor once", client.getCalls)
	}
	if status := manager.Status(); status.QueuedObjects != 0 {
		t.Fatalf("queued objects after restart = %d, want 0", status.QueuedObjects)
	}
}

func TestS3ZeekManager_newerLandingSupersedesQueuedSuccessorAfterCancellation(t *testing.T) {
	// Given
	manager, client, active, successor := cancelS3ZeekPlaybackWithQueuedSuccessor(t)
	prefix := "NCAE/2026-11-11/"
	newest := prefix + "conn_20261111_10:02:00-10:03:00+0000.log.gz"
	client.mu.Lock()
	client.pages[prefix+"|"] = s3ZeekPage{Keys: []string{active, successor, newest}}
	client.mu.Unlock()

	// When
	manager.runOnce(context.Background())

	// Then
	if client.getCalls[successor] != 0 || client.getCalls[newest] != 1 {
		t.Fatalf("successor/newest get calls = %d/%d, want 0/1", client.getCalls[successor], client.getCalls[newest])
	}
	if status := manager.Status(); status.QueuedObjects != 0 {
		t.Fatalf("queued objects after supersession = %d, want 0", status.QueuedObjects)
	}
}

func TestS3ZeekManager_lastSubscriberLeavingStopsQueuedSuccessor(t *testing.T) {
	// Given
	windowStart := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	prefix := "NCAE/2026-11-11/"
	active := prefix + "conn_20261111_10:00:00-10:01:00+0000.log.gz"
	successor := prefix + "conn_20261111_10:01:00-10:02:00+0000.log.gz"
	clock := &fakeS3ZeekClock{now: windowStart}
	row := fmt.Sprintf("%d\t10.0.0.1\t50000\t192.0.2.1\t443\tNCAE\tInternet\ttcp\t10\t20", windowStart.Add(50*time.Second).Unix())
	client := &fakeS3ZeekClient{
		pages: map[string]s3ZeekPage{prefix + "|": {Keys: []string{active}}},
		objects: map[string][]byte{
			active:    gzipZeekFixture(t, row),
			successor: gzipZeekFixture(t),
		},
	}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))
	subscriber := make(chan *Packet, 1)
	if err := manager.subscribe(subscriber); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	waitCount := 0
	clock.afterWait = func(time.Time) {
		waitCount++
		switch waitCount {
		case 1:
			client.mu.Lock()
			client.pages[prefix+"|"] = s3ZeekPage{Keys: []string{active, successor}}
			client.mu.Unlock()
		case 2:
			manager.unsubscribe(subscriber)
		}
	}
	object, _, ok := parseS3ZeekObject(prefix, active)
	if !ok {
		t.Fatal("active object key did not parse")
	}

	// When
	if err := manager.processObject(context.Background(), object); err != nil {
		t.Fatalf("process object: %v", err)
	}

	// Then
	if client.getCalls[active] != 1 || client.getCalls[successor] != 0 {
		t.Fatalf("get calls = %v, want active once and successor never", client.getCalls)
	}
	if manager.wasSeen(successor) {
		t.Fatal("unplayed successor must remain retryable")
	}
	if status := manager.Status(); status.QueuedObjects != 0 {
		t.Fatalf("queued objects after subscriber left = %d, want 0", status.QueuedObjects)
	}
}

func cancelS3ZeekPlaybackWithQueuedSuccessor(t *testing.T) (*S3ZeekManager, *fakeS3ZeekClient, string, string) {
	t.Helper()
	windowStart := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	prefix := "NCAE/2026-11-11/"
	active := prefix + "conn_20261111_10:00:00-10:01:00+0000.log.gz"
	successor := prefix + "conn_20261111_10:01:00-10:02:00+0000.log.gz"
	newest := prefix + "conn_20261111_10:02:00-10:03:00+0000.log.gz"
	clock := &fakeS3ZeekClock{now: windowStart}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waitCount := 0
	var client *fakeS3ZeekClient
	clock.afterWait = func(time.Time) {
		waitCount++
		switch waitCount {
		case 1:
			client.mu.Lock()
			client.pages[prefix+"|"] = s3ZeekPage{Keys: []string{active, successor}}
			client.mu.Unlock()
		case 2:
			cancel()
		}
	}
	row := fmt.Sprintf("%d\t10.0.0.1\t50000\t192.0.2.1\t443\tNCAE\tInternet\ttcp\t10\t20", windowStart.Add(50*time.Second).Unix())
	client = &fakeS3ZeekClient{
		pages: map[string]s3ZeekPage{prefix + "|": {Keys: []string{active}}},
		objects: map[string][]byte{
			active:    gzipZeekFixture(t, row),
			successor: gzipZeekFixture(t),
			newest:    gzipZeekFixture(t),
		},
	}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))
	object, _, ok := parseS3ZeekObject(prefix, active)
	if !ok {
		t.Fatal("active object key did not parse")
	}

	err := manager.processObject(ctx, object)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("process object error = %v, want context cancellation", err)
	}
	return manager, client, active, successor
}
