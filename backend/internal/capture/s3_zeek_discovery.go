package capture

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A window is one file (`...+0000.log.gz`) or, since 2026-11-12, several shards
// written by parallel loggers (`...+0000-1.log.gz` .. `-7`). Both name the same
// window, so they share one logical key: the unsharded name.
var s3ZeekConnName = regexp.MustCompile(`^conn_(2[0-9]{7})_([0-9]{2}:[0-9]{2}:[0-9]{2})-([0-9]{2}:[0-9]{2}:[0-9]{2})\+0000(?:-([0-9]+))?\.log\.gz$`)

// s3ZeekConnCandidate matches names that look like conn windows but may not parse,
// so a future naming change shows up in status instead of a silent stall.
var s3ZeekConnCandidate = regexp.MustCompile(`^conn_2[0-9]{7}_.*\.log\.gz$`)

func (manager *S3ZeekManager) discover(ctx context.Context) ([]s3ZeekObject, error) {
	now := manager.cfg.Clock.Now().UTC()
	cutoff := now.Add(-manager.cfg.Backfill)
	dates := []time.Time{now}
	if cutoff.Format("2006-01-02") != now.Format("2006-01-02") {
		dates = append(dates, cutoff)
	}
	windows := make(map[string]*s3ZeekObject)
	unrecognized := 0
	lastUnrecognized := ""
	var newest time.Time
	for _, date := range dates {
		prefix := manager.cfg.Prefix + date.Format("2006-01-02") + "/"
		// Only this day's conn files: the folder also holds every other Zeek log,
		// tens of thousands of keys a day once the sensor shards its output.
		listPrefix := prefix + "conn_" + date.Format("20060102") + "_"
		token := ""
		for pageNumber := 0; pageNumber < s3ZeekMaxPages; pageNumber++ {
			page, err := manager.client.ListObjectsV2(ctx, manager.cfg.Bucket, listPrefix, token)
			if err != nil {
				return nil, fmt.Errorf("list conn objects: %w", err)
			}
			for _, key := range page.Keys {
				object, shard, ok := parseS3ZeekObject(prefix, key)
				if !ok {
					if relative := strings.TrimPrefix(key, prefix); s3ZeekConnCandidate.MatchString(relative) {
						unrecognized++
						lastUnrecognized = key
					}
					continue
				}
				if object.WindowEnd.After(newest) {
					newest = object.WindowEnd
				}
				if object.WindowEnd.Before(cutoff) {
					continue
				}
				window, exists := windows[object.Key]
				if !exists {
					window = &object
					windows[object.Key] = window
				}
				window.addShard(key, shard, page.Sizes[key])
			}
			if page.NextToken == "" {
				break
			}
			token = page.NextToken
		}
	}
	manager.noteUnrecognized(unrecognized, lastUnrecognized)
	if newest.IsZero() && len(dates) == 1 {
		// Today's folder is empty (an outage spanning UTC midnight): look back a
		// day so status can still say when data last arrived.
		newest = manager.newestWindowEnd(ctx, now.AddDate(0, 0, -1))
	}
	manager.noteNewestData(newest)

	objects := make([]s3ZeekObject, 0, len(windows))
	for _, window := range windows {
		window.sortShards()
		objects = append(objects, *window)
	}
	sort.Slice(objects, func(left, right int) bool {
		if objects[left].WindowStart.Equal(objects[right].WindowStart) {
			return objects[left].Key < objects[right].Key
		}
		return objects[left].WindowStart.Before(objects[right].WindowStart)
	})
	if len(objects) > s3ZeekMaxCandidates {
		objects = objects[len(objects)-s3ZeekMaxCandidates:]
	}
	return objects, nil
}

// refreshShards re-lists one window right before it is read, so a shard that was
// still uploading when discovery ran is not dropped. A listing error keeps the
// shards already known.
func (manager *S3ZeekManager) refreshShards(ctx context.Context, object s3ZeekObject) s3ZeekObject {
	dayPrefix := object.Key[:strings.LastIndex(object.Key, "/")+1]
	page, err := manager.client.ListObjectsV2(ctx, manager.cfg.Bucket, strings.TrimSuffix(object.Key, ".log.gz"), "")
	if err != nil {
		return object
	}
	refreshed := object
	refreshed.Shards = append([]s3ZeekShard(nil), object.Shards...)
	for _, key := range page.Keys {
		candidate, shard, ok := parseS3ZeekObject(dayPrefix, key)
		if ok && candidate.Key == object.Key {
			refreshed.addShard(key, shard, page.Sizes[key])
		}
	}
	refreshed.sortShards()
	return refreshed
}

// newestWindowEnd is the end of the newest conn window in one day folder.
func (manager *S3ZeekManager) newestWindowEnd(ctx context.Context, date time.Time) time.Time {
	prefix := manager.cfg.Prefix + date.Format("2006-01-02") + "/"
	listPrefix := prefix + "conn_" + date.Format("20060102") + "_"
	var newest time.Time
	token := ""
	for pageNumber := 0; pageNumber < s3ZeekMaxPages; pageNumber++ {
		page, err := manager.client.ListObjectsV2(ctx, manager.cfg.Bucket, listPrefix, token)
		if err != nil {
			return newest
		}
		for _, key := range page.Keys {
			if object, _, ok := parseS3ZeekObject(prefix, key); ok && object.WindowEnd.After(newest) {
				newest = object.WindowEnd
			}
		}
		if page.NextToken == "" {
			break
		}
		token = page.NextToken
	}
	return newest
}

// noteNewestData records the newest data the sensor has delivered, regardless
// of the backfill cutoff, so status can report a stalled sensor even right
// after a restart (when nothing is recent enough to play).
func (manager *S3ZeekManager) noteNewestData(newest time.Time) {
	if newest.IsZero() {
		return
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if newest.After(manager.newestDataEnd) {
		manager.newestDataEnd = newest
	}
}

func (manager *S3ZeekManager) noteUnrecognized(count int, last string) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if count > 0 && last != manager.lastUnrecognizedKey {
		log.Printf("s3 zeek: %d conn-like keys did not match the window pattern (latest %s); check for a naming change", count, last)
	}
	manager.unrecognizedKeys = count
	if count > 0 {
		manager.lastUnrecognizedKey = last
	}
}

// parseS3ZeekObject returns the window for key (Key = the unsharded logical name)
// and the shard number (0 for an unsharded file).
func parseS3ZeekObject(prefix, key string) (s3ZeekObject, int, bool) {
	relative := strings.TrimPrefix(key, prefix)
	if relative == key || strings.Contains(relative, "/") {
		return s3ZeekObject{}, 0, false
	}
	parts := s3ZeekConnName.FindStringSubmatch(relative)
	if parts == nil {
		return s3ZeekObject{}, 0, false
	}
	start, err := time.Parse("20060102 15:04:05", parts[1]+" "+parts[2])
	if err != nil {
		return s3ZeekObject{}, 0, false
	}
	end, err := time.Parse("20060102 15:04:05", parts[1]+" "+parts[3])
	if err != nil {
		return s3ZeekObject{}, 0, false
	}
	if !end.After(start) {
		end = end.Add(24 * time.Hour)
	}
	shard := 0
	if parts[4] != "" {
		shard, err = strconv.Atoi(parts[4])
		if err != nil {
			return s3ZeekObject{}, 0, false
		}
	}
	logical := prefix + "conn_" + parts[1] + "_" + parts[2] + "-" + parts[3] + "+0000.log.gz"
	return s3ZeekObject{Key: logical, WindowStart: start.UTC(), WindowEnd: end.UTC()}, shard, true
}

func (object *s3ZeekObject) addShard(key string, number int, size int64) {
	for index, existing := range object.Shards {
		if existing.Key == key {
			if size > 0 {
				object.Shards[index].Size = size // overwritten in place
			}
			return
		}
	}
	object.Shards = append(object.Shards, s3ZeekShard{Key: key, Number: number, Size: size})
}

// shardSignature changes when a shard appears or is overwritten.
func (object s3ZeekObject) shardSignature() (int, int64) {
	var total int64
	for _, shard := range object.Shards {
		total += shard.Size
	}
	return len(object.Shards), total
}

func (object *s3ZeekObject) sortShards() {
	sort.SliceStable(object.Shards, func(left, right int) bool {
		return object.Shards[left].Number < object.Shards[right].Number
	})
}

// shardKeys is what to read for this window; an object built by hand (tests,
// older callers) without shards reads its Key.
func (object s3ZeekObject) shardKeys() []string {
	if len(object.Shards) == 0 {
		return []string{object.Key}
	}
	keys := make([]string, len(object.Shards))
	for index, shard := range object.Shards {
		keys[index] = shard.Key
	}
	return keys
}
