package capture

import (
	"context"
	"time"
)

func (manager *S3ZeekManager) Status() S3ZeekStatus {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	status := S3ZeekStatus{
		State:           manager.state,
		LastObjectKey:   manager.lastObjectKey,
		RowsPerMinute:   manager.rowsPerMinute,
		Errors:          manager.errors.Load(),
		SubscriberCount: len(manager.subscribers),
		LastLandedKey:   manager.lastLandedKey,

		ShardsInWindow:      manager.shards,
		UnrecognizedKeys:    manager.unrecognizedKeys,
		LastUnrecognizedKey: manager.lastUnrecognizedKey,
	}
	if manager.queued.Key != "" {
		status.QueuedObjects = 1
	}
	if !manager.newestDataEnd.IsZero() {
		status.NewestDataEnd = manager.newestDataEnd.UTC().Format(time.RFC3339)
	}
	if !manager.windowEnd.IsZero() {
		status.WindowEnd = manager.windowEnd.UTC().Format(time.RFC3339)
		lag := manager.cfg.Clock.Now().Sub(manager.windowEnd)
		if lag > 0 {
			status.LagSeconds = int64(lag.Seconds())
		}
	}
	displayCursor := manager.displayCursor
	if displayCursor.IsZero() {
		displayCursor = manager.windowEnd
	}
	if lag := manager.cfg.Clock.Now().Sub(displayCursor); lag > 0 && !displayCursor.IsZero() {
		status.DisplayLagSeconds = int64(lag.Seconds())
	}
	return status
}

func (manager *S3ZeekManager) setState(state string) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	manager.state = state
}

func (manager *S3ZeekManager) recordError() {
	manager.errors.Add(1)
	manager.setState("error")
}

func (manager *S3ZeekManager) recordSuccess(object s3ZeekObject, rows int) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	manager.lastObjectKey = object.Key
	manager.shards = len(object.shardKeys())
	if manager.lastLandedKey == "" {
		manager.lastLandedKey = object.Key
		manager.lastLanded = object
	}
	manager.windowEnd = object.WindowEnd
	duration := object.WindowEnd.Sub(object.WindowStart)
	if duration > 0 {
		manager.rowsPerMinute = float64(rows) * float64(time.Minute) / float64(duration)
	}
}

func (manager *S3ZeekManager) selectNewest(objects []s3ZeekObject, activeKey string) (s3ZeekObject, bool) {
	if len(objects) > 0 {
		latest := objects[len(objects)-1]
		manager.mu.Lock()
		manager.lastLandedKey = latest.Key
		manager.lastLanded = latest
		manager.mu.Unlock()
	}
	newestIndex := -1
	for index, object := range objects {
		if object.Key != activeKey && !manager.wasSeen(object.Key) {
			newestIndex = index
		}
	}
	if newestIndex < 0 {
		return s3ZeekObject{}, false
	}
	for index, object := range objects {
		if index != newestIndex && object.Key != activeKey && !manager.wasSeen(object.Key) {
			manager.markSeen(object.Key)
		}
	}
	return objects[newestIndex], true
}

func (manager *S3ZeekManager) nextPollDelay(now time.Time) time.Duration {
	manager.mu.Lock()
	lastLanded := manager.lastLanded
	manager.mu.Unlock()
	return s3ZeekPollDelay(now, lastLanded, manager.cfg.PollInterval)
}

func (manager *S3ZeekManager) pollNewest(ctx context.Context, activeKey string) (bool, error) {
	objects, err := manager.discover(ctx)
	if err != nil {
		return false, err
	}
	newest, ok := manager.selectNewest(objects, activeKey)
	if !ok {
		return false, nil
	}
	manager.mu.Lock()
	if manager.queued.Key != "" && manager.queued.Key != newest.Key {
		manager.markSeenLocked(manager.queued.Key)
	}
	manager.queued = newest
	manager.mu.Unlock()
	return true, nil
}

func (manager *S3ZeekManager) takeQueued(activeKey string) s3ZeekObject {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if len(manager.subscribers) == 0 {
		manager.queued = s3ZeekObject{}
		return s3ZeekObject{}
	}
	queued := manager.queued
	manager.queued = s3ZeekObject{}
	if queued.Key == activeKey {
		return s3ZeekObject{}
	}
	return queued
}

func (manager *S3ZeekManager) clearQueued() {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	manager.queued = s3ZeekObject{}
}

func (manager *S3ZeekManager) noteDisplayCursor(cursor time.Time) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if cursor.After(manager.displayCursor) {
		manager.displayCursor = cursor
	}
}

func (manager *S3ZeekManager) wasSeen(key string) bool {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	_, ok := manager.seen[key]
	return ok
}

func (manager *S3ZeekManager) markSeen(key string) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	manager.markSeenLocked(key)
}

func (manager *S3ZeekManager) markSeenLocked(key string) {
	if _, ok := manager.seen[key]; ok {
		return
	}
	if len(manager.seenOrder) == s3ZeekMaxSeen {
		delete(manager.seen, manager.seenOrder[0])
		copy(manager.seenOrder, manager.seenOrder[1:])
		manager.seenOrder = manager.seenOrder[:len(manager.seenOrder)-1]
	}
	manager.seen[key] = struct{}{}
	manager.seenOrder = append(manager.seenOrder, key)
}
