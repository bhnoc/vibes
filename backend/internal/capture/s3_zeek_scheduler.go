package capture

import (
	"context"
	"sort"
	"time"
)

const (
	s3ZeekLeadingSpread = 5 * time.Second
	// Measured: unsharded files landed 7-8s after the window closed; the sharded
	// layout (2026-11-12 onward) lands 27-29s after.
	s3ZeekLandingDelay     = 28 * time.Second
	s3ZeekNearPollInterval = 3 * time.Second
	// When the next window lands, the rest of the current one is squeezed into at
	// most this long. In steady state ~28s of rows remain at each landing, so a
	// poll-interval budget (30s) added that whole delay to every window.
	s3ZeekCatchUp = 5 * time.Second
)

type s3ZeekPlaybackRow struct {
	packet *Packet
	offset time.Duration
	due    time.Time
}

func (manager *S3ZeekManager) processObject(ctx context.Context, first s3ZeekObject) error {
	object := first
	for object.Key != "" {
		packets, refreshed, err := manager.readWindow(ctx, object)
		if err != nil {
			return err
		}
		object = refreshed
		rows := placeS3ZeekRows(packets, object)
		next, err := manager.playRows(ctx, object, rows)
		if err != nil {
			return err
		}
		manager.recordSuccess(object, len(packets))
		manager.markSeen(object.Key)
		object = next
	}
	return nil
}

func placeS3ZeekRows(packets []*Packet, object s3ZeekObject) []s3ZeekPlaybackRow {
	windowDuration := object.WindowEnd.Sub(object.WindowStart)
	rows := make([]s3ZeekPlaybackRow, 0, len(packets))
	for _, packet := range packets {
		placement := time.UnixMilli(packet.Timestamp).Add(packet.placementDuration)
		offset := placement.Sub(object.WindowStart)
		if offset < 0 {
			offset = 0
		}
		if offset > windowDuration {
			offset = windowDuration
		}
		rows = append(rows, s3ZeekPlaybackRow{packet: packet, offset: offset})
	}
	sort.SliceStable(rows, func(left, right int) bool {
		return rows[left].offset < rows[right].offset
	})
	leading := 0
	for leading < len(rows) && rows[leading].offset == 0 {
		leading++
	}
	spread := min(s3ZeekLeadingSpread, windowDuration)
	for index := range leading {
		rows[index].offset = spread * time.Duration(index+1) / time.Duration(leading+1)
	}
	sort.SliceStable(rows, func(left, right int) bool {
		return rows[left].offset < rows[right].offset
	})
	return rows
}

func (manager *S3ZeekManager) playRows(ctx context.Context, object s3ZeekObject, rows []s3ZeekPlaybackRow) (next s3ZeekObject, playbackErr error) {
	defer func() {
		if playbackErr != nil {
			manager.clearQueued()
		}
	}()
	playbackStart := manager.cfg.Clock.Now()
	finishAt := playbackStart.Add(object.WindowEnd.Sub(object.WindowStart))
	nextPoll := playbackStart.Add(s3ZeekPollDelay(playbackStart, object, manager.cfg.PollInterval))
	for index := range rows {
		rows[index].due = playbackStart.Add(rows[index].offset)
	}
	rowIndex := 0
	accelerated := false

	for {
		now := manager.cfg.Clock.Now()
		wakeAt := finishAt
		if nextPoll.Before(wakeAt) {
			wakeAt = nextPoll
		}
		if rowIndex < len(rows) && rows[rowIndex].due.Before(wakeAt) {
			wakeAt = rows[rowIndex].due
		}
		if wakeAt.After(now) && !manager.cfg.Clock.Wait(ctx, wakeAt.Sub(now)) {
			return s3ZeekObject{}, ctx.Err()
		}
		now = manager.cfg.Clock.Now()

		if !nextPoll.After(now) {
			landed, err := manager.pollNewest(ctx, object.Key)
			pollCompletedAt := manager.cfg.Clock.Now()
			if err != nil {
				manager.recordError()
				manager.setState("playing")
			} else if landed && !accelerated {
				limit := s3ZeekAccelerationLimit(pollCompletedAt, finishAt, s3ZeekCatchUp)
				finishAt = accelerateS3ZeekRows(rows[rowIndex:], pollCompletedAt, limit)
				accelerated = true
			}
			nextPoll = pollCompletedAt.Add(s3ZeekPollDelay(pollCompletedAt, object, manager.cfg.PollInterval))
			now = pollCompletedAt
		}

		for rowIndex < len(rows) && !rows[rowIndex].due.After(now) {
			row := rows[rowIndex]
			row.packet.Source = CaptureModeS3ZeekConn
			manager.broadcast(row.packet)
			manager.noteDisplayCursor(object.WindowStart.Add(row.offset))
			rowIndex++
		}
		if rowIndex == len(rows) && !finishAt.After(now) {
			return manager.takeQueued(object.Key), nil
		}
	}
}

func s3ZeekPollDelay(now time.Time, object s3ZeekObject, pollInterval time.Duration) time.Duration {
	windowDuration := object.WindowEnd.Sub(object.WindowStart)
	if windowDuration <= 0 {
		return pollInterval
	}
	expectedLanding := object.WindowEnd.Add(windowDuration + s3ZeekLandingDelay)
	if expectedLanding.Sub(now) > pollInterval {
		return pollInterval
	}
	return min(s3ZeekNearPollInterval, pollInterval)
}

func s3ZeekAccelerationLimit(now, naturalCompletion time.Time, pollInterval time.Duration) time.Duration {
	remaining := naturalCompletion.Sub(now)
	if remaining <= 0 {
		return 0
	}
	return min(remaining, pollInterval)
}

func accelerateS3ZeekRows(rows []s3ZeekPlaybackRow, now time.Time, limit time.Duration) time.Time {
	if len(rows) == 0 {
		return now
	}
	for index := range rows {
		rows[index].due = now.Add(limit * time.Duration(index+1) / time.Duration(len(rows)+1))
	}
	return now.Add(limit)
}
