package capture

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestS3ZeekDiscovery_listsUTCYesterdayWhenBackfillCrossesMidnight(t *testing.T) {
	// Given
	clock := &fakeS3ZeekClock{now: time.Date(2026, 11, 11, 0, 5, 0, 0, time.UTC)}
	client := &fakeS3ZeekClient{pages: make(map[string]s3ZeekPage)}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))

	// When
	_, err := manager.discover(context.Background())
	if err != nil {
		t.Fatalf("discover: %v", err)
	}

	// Then
	want := []string{"NCAE/2026-11-11/conn_20261111_|", "NCAE/2026-11-10/conn_20261110_|"}
	if !reflect.DeepEqual(client.listCalls, want) {
		t.Fatalf("list calls = %v, want %v", client.listCalls, want)
	}
}

func TestS3ZeekDiscovery_filtersStrictConnBasenamesAndSortsWindows(t *testing.T) {
	// Given
	now := time.Date(2026, 11, 11, 9, 32, 0, 0, time.UTC)
	prefix := "NCAE/2026-11-11/"
	client := &fakeS3ZeekClient{pages: map[string]s3ZeekPage{
		prefix + "|": {Keys: []string{
			prefix + "conn_20261111_09:30:00-09:35:00+0000.log.gz",
			prefix + "conn_20261111_09:25:00-09:30:00+0000.log.gz",
			prefix + "conn_long_20261111_09:25:00-09:30:00+0000.log.gz",
			prefix + "conn_20261111_09:25:00-09:30:00+0000.log.gz.parquet",
			prefix + "dns_20261111_09:25:00-09:30:00+0000.log.gz",
			prefix + "athena-results/conn_20261111_09:25:00-09:30:00+0000.log.gz",
			prefix + "_watermarks/conn_20261111_09:25:00-09:30:00+0000.log.gz",
			prefix + "conn_20261111_09:20:00-09:25:00+0000.log.gz",
		}},
	}}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, &fakeS3ZeekClock{now: now}))

	// When
	objects, err := manager.discover(context.Background())
	if err != nil {
		t.Fatalf("discover: %v", err)
	}

	// Then
	want := []string{
		prefix + "conn_20261111_09:20:00-09:25:00+0000.log.gz",
		prefix + "conn_20261111_09:25:00-09:30:00+0000.log.gz",
		prefix + "conn_20261111_09:30:00-09:35:00+0000.log.gz",
	}
	got := make([]string, len(objects))
	for index, object := range objects {
		got[index] = object.Key
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("objects = %v, want %v", got, want)
	}
}

func TestS3ZeekDiscovery_followsPagination(t *testing.T) {
	// Given
	prefix := "NCAE/2026-11-11/"
	client := &fakeS3ZeekClient{pages: map[string]s3ZeekPage{
		prefix + "conn_20261111_|":       {Keys: []string{prefix + "conn_20261111_09:20:00-09:25:00+0000.log.gz"}, NextToken: "page-2"},
		prefix + "conn_20261111_|page-2": {Keys: []string{prefix + "conn_20261111_09:25:00-09:30:00+0000.log.gz"}},
	}}
	clock := &fakeS3ZeekClock{now: time.Date(2026, 11, 11, 9, 31, 0, 0, time.UTC)}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, clock))

	// When
	objects, err := manager.discover(context.Background())
	if err != nil {
		t.Fatalf("discover: %v", err)
	}

	// Then
	if len(objects) != 2 || len(client.listCalls) != 2 {
		t.Fatalf("objects/list calls = %d/%v", len(objects), client.listCalls)
	}
}

func TestS3ZeekDiscovery_groupsShardsOfOneWindowUnderTheUnshardedKey(t *testing.T) {
	// Given: the 2026-11-12 layout, seven loggers per window, listed out of order
	now := time.Date(2026, 11, 12, 19, 56, 0, 0, time.UTC)
	prefix := "NCAE/2026-11-12/"
	window := prefix + "conn_20261112_19:50:00-19:55:00+0000"
	client := &fakeS3ZeekClient{pages: map[string]s3ZeekPage{
		prefix + "|": {Keys: []string{
			window + "-10.log.gz", window + "-2.log.gz", window + "-1.log.gz",
			prefix + "conn_20261112_19:45:00-19:50:00+0000.log.gz",
			prefix + "conn_long_20261112_19:50:00-19:55:00+0000-1.log.gz",
		}},
	}}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, &fakeS3ZeekClock{now: now}))

	// When
	objects, err := manager.discover(context.Background())
	if err != nil {
		t.Fatalf("discover: %v", err)
	}

	// Then
	if len(objects) != 2 {
		t.Fatalf("windows = %d, want 2 (one unsharded, one sharded)", len(objects))
	}
	sharded := objects[1]
	if sharded.Key != window+".log.gz" {
		t.Fatalf("logical key = %q", sharded.Key)
	}
	want := []string{window + "-1.log.gz", window + "-2.log.gz", window + "-10.log.gz"}
	if got := sharded.shardKeys(); !reflect.DeepEqual(got, want) {
		t.Fatalf("shards = %v, want %v (numeric order)", got, want)
	}
	if got := objects[0].shardKeys(); len(got) != 1 || got[0] != objects[0].Key {
		t.Fatalf("unsharded window reads %v, want its own key", got)
	}
	if status := manager.Status(); status.UnrecognizedKeys != 0 {
		t.Fatalf("unrecognized = %d, want 0", status.UnrecognizedKeys)
	}
}

func TestS3ZeekDiscovery_reportsConnKeysThatNoLongerMatch(t *testing.T) {
	// Given: a naming change the window pattern does not know
	now := time.Date(2026, 11, 12, 19, 56, 0, 0, time.UTC)
	prefix := "NCAE/2026-11-12/"
	odd := prefix + "conn_20261112_19:50:00-19:55:00+0000.shard-a.log.gz"
	client := &fakeS3ZeekClient{pages: map[string]s3ZeekPage{
		prefix + "|": {Keys: []string{odd, prefix + "conn_20261112_19:50:00-19:55:00+0000.log.gz.parquet"}},
	}}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, &fakeS3ZeekClock{now: now}))

	// When
	objects, err := manager.discover(context.Background())
	if err != nil {
		t.Fatalf("discover: %v", err)
	}

	// Then
	status := manager.Status()
	if len(objects) != 0 || status.UnrecognizedKeys != 1 || status.LastUnrecognizedKey != odd {
		t.Fatalf("objects=%d unrecognized=%d last=%q, want 0/1/%q", len(objects), status.UnrecognizedKeys, status.LastUnrecognizedKey, odd)
	}
}

func TestS3ZeekDiscovery_reportsNewestDataEvenWhenOlderThanBackfill(t *testing.T) {
	// Given: 2026-11-14, the sensor's export stopped at 01:55Z and vibes restarts at 03:04Z
	now := time.Date(2026, 11, 14, 3, 4, 0, 0, time.UTC)
	prefix := "NCAE/2026-11-14/"
	client := &fakeS3ZeekClient{pages: map[string]s3ZeekPage{
		prefix + "|": {Keys: []string{
			prefix + "conn_20261114_01:45:00-01:50:00+0000-1.log.gz",
			prefix + "conn_20261114_01:50:00-01:55:00+0000-1.log.gz",
		}},
	}}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, &fakeS3ZeekClock{now: now}))

	// When
	objects, err := manager.discover(context.Background())
	if err != nil {
		t.Fatalf("discover: %v", err)
	}

	// Then: nothing recent enough to play, but status still knows when data stopped
	if len(objects) != 0 {
		t.Fatalf("playable windows = %d, want 0 (older than the 15m backfill)", len(objects))
	}
	if got := manager.Status().NewestDataEnd; got != "2026-11-14T01:55:00Z" {
		t.Fatalf("newestDataEnd = %q, want 2026-11-14T01:55:00Z", got)
	}
}

func TestS3ZeekDiscovery_looksBackADayForNewestDataWhenTodayIsEmpty(t *testing.T) {
	// Given: an outage across UTC midnight, today's folder is empty
	now := time.Date(2026, 11, 15, 1, 0, 0, 0, time.UTC)
	yesterday := "NCAE/2026-11-14/"
	client := &fakeS3ZeekClient{pages: map[string]s3ZeekPage{
		yesterday + "|": {Keys: []string{yesterday + "conn_20261114_01:50:00-01:55:00+0000-3.log.gz"}},
	}}
	manager := NewS3ZeekManager(s3ZeekTestConfig(client, &fakeS3ZeekClock{now: now}))

	// When
	if _, err := manager.discover(context.Background()); err != nil {
		t.Fatalf("discover: %v", err)
	}

	// Then
	if got := manager.Status().NewestDataEnd; got != "2026-11-14T01:55:00Z" {
		t.Fatalf("newestDataEnd = %q", got)
	}
}

func TestS3ZeekConfig_prefixIsOptionalAndSlashTerminated(t *testing.T) {
	if got := (S3ZeekConfig{}).withDefaults().Prefix; got != "" {
		t.Fatalf("empty prefix = %q, want bucket root", got)
	}
	if got := (S3ZeekConfig{Prefix: "EVENT"}).withDefaults().Prefix; got != "EVENT/" {
		t.Fatalf("prefix = %q, want EVENT/", got)
	}

	// Bucket-root layout lists <date>/conn_<yyyymmdd>_ directly.
	clock := &fakeS3ZeekClock{now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	client := &fakeS3ZeekClient{pages: make(map[string]s3ZeekPage)}
	config := s3ZeekTestConfig(client, clock)
	config.Prefix = ""
	if _, err := NewS3ZeekManager(config).discover(context.Background()); err != nil {
		t.Fatalf("discover: %v", err)
	}
	if len(client.listCalls) == 0 || client.listCalls[0] != "2026-12-02/conn_20261202_|" {
		t.Fatalf("list calls = %v", client.listCalls)
	}
}
