package capture

import (
	"context"
	"testing"
	"time"
)

func TestS3ZeekPlacement_addsDurationAndClampsToKeyWindow(t *testing.T) {
	// Given
	windowStart := time.Date(2026, 11, 11, 9, 25, 0, 0, time.UTC)
	packets := []*Packet{
		{Timestamp: windowStart.Add(10 * time.Second).UnixMilli(), placementDuration: 15 * time.Second},
		{Timestamp: windowStart.Add(3 * time.Minute).UnixMilli(), placementDuration: time.Minute},
	}
	object := s3ZeekObject{WindowStart: windowStart, WindowEnd: windowStart.Add(2 * time.Minute)}

	// When
	rows := placeS3ZeekRows(packets, object)

	// Then
	if rows[0].offset != 25*time.Second || rows[1].offset != 2*time.Minute {
		t.Fatalf("placement offsets = %s/%s, want 25s/2m", rows[0].offset, rows[1].offset)
	}
}

func TestS3ZeekPlacement_stableSortsAndSpreadsRowsClampedAtWindowStart(t *testing.T) {
	// Given
	windowStart := time.Date(2026, 11, 11, 9, 25, 0, 0, time.UTC)
	packets := []*Packet{
		{Src: "first", Timestamp: windowStart.Add(-time.Minute).UnixMilli()},
		{Src: "second", Timestamp: windowStart.Add(-time.Second).UnixMilli()},
		{Src: "third", Timestamp: windowStart.Add(20 * time.Second).UnixMilli()},
	}
	object := s3ZeekObject{WindowStart: windowStart, WindowEnd: windowStart.Add(2 * time.Minute)}

	// When
	rows := placeS3ZeekRows(packets, object)

	// Then
	if len(rows) != 3 || rows[0].packet.Src != "first" || rows[1].packet.Src != "second" || rows[2].packet.Src != "third" {
		t.Fatalf("stable rows = %+v", rows)
	}
	if rows[0].offset <= 0 || rows[1].offset <= rows[0].offset || rows[1].offset > 5*time.Second {
		t.Fatalf("leading offsets = %s/%s, want stable spread within 5s", rows[0].offset, rows[1].offset)
	}
}

func TestS3ZeekManager_pacesKeyDerivedVariableWindow(t *testing.T) {
	// Given
	windowStart := time.Date(2026, 11, 11, 9, 25, 0, 0, time.UTC)
	key := "NCAE/2026-11-11/conn_20261111_09:25:00-09:27:00+0000.log.gz"
	client := &fakeS3ZeekClient{objects: map[string][]byte{key: gzipZeekFixture(t)}}
	clock := &fakeS3ZeekClock{now: windowStart}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))
	object, _, ok := parseS3ZeekObject("NCAE/2026-11-11/", key)
	if !ok {
		t.Fatal("variable-window key did not parse")
	}

	// When
	if err := manager.processObject(context.Background(), object); err != nil {
		t.Fatalf("process object: %v", err)
	}

	// Then
	if elapsed := clock.Now().Sub(windowStart); elapsed != 2*time.Minute {
		t.Fatalf("elapsed = %s, want key-derived 2m", elapsed)
	}
}

func TestS3ZeekScheduler_acceleratesRowsAcrossPollIntervalWithoutBurst(t *testing.T) {
	// Given
	now := time.Date(2026, 11, 11, 9, 25, 30, 0, time.UTC)
	rows := make([]s3ZeekPlaybackRow, 3)

	// When
	finishAt := accelerateS3ZeekRows(rows, now, 30*time.Second)

	// Then
	if !rows[0].due.After(now) || !rows[1].due.After(rows[0].due) || !rows[2].due.After(rows[1].due) {
		t.Fatalf("accelerated deadlines = %v/%v/%v, want distinct ascending times", rows[0].due, rows[1].due, rows[2].due)
	}
	if finishAt.Sub(now) != 30*time.Second || !rows[2].due.Before(finishAt) {
		t.Fatalf("finish/deadline = %s/%s, want rows spread within PollInterval", finishAt.Sub(now), rows[2].due.Sub(now))
	}
}

func TestS3ZeekScheduler_accelerationDoesNotExtendNaturalCompletion(t *testing.T) {
	// Given
	now := time.Date(2026, 11, 11, 9, 29, 55, 0, time.UTC)
	naturalCompletion := now.Add(5 * time.Second)

	// When
	limit := s3ZeekAccelerationLimit(now, naturalCompletion, 30*time.Second)

	// Then
	if limit != 5*time.Second {
		t.Fatalf("acceleration limit = %s, want remaining natural duration 5s", limit)
	}
}

func TestS3ZeekScheduler_steadyStateLandingStartsNextWindowWithinCatchUp(t *testing.T) {
	// Given: measured steady state, ~28s of the current window left when the next lands
	now := time.Date(2026, 11, 12, 20, 15, 28, 0, time.UTC)
	naturalCompletion := now.Add(28 * time.Second)

	// When
	limit := s3ZeekAccelerationLimit(now, naturalCompletion, s3ZeekCatchUp)

	// Then
	if limit != 5*time.Second {
		t.Fatalf("catch-up = %s, want 5s so display lag stays near window + landing delay", limit)
	}
}
