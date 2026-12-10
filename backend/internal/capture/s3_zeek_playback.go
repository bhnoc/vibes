package capture

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// Shards of one window are not final when they first appear. Black Hat Europe
// 2026 (2026-12-10) uploaded all seven as ~1-2 KB placeholders ~12s after the
// window closed and overwrote each in place with the real ~5 MB file 18-28s
// later, spread over ~9s. Reading at first sight played the placeholders (one
// window: 22 rows instead of ~172,000).
const (
	s3ZeekMinReadAge  = 45 * time.Second // after window end; real shards were in by ~+40s
	s3ZeekSettleStep  = 6 * time.Second
	s3ZeekSettleMax   = 60 * time.Second
	s3ZeekFreshWindow = 2 * time.Minute
)

// readWindow reads every shard of a window into one row set; the scheduler then
// paces the merged rows across the window as if they were one file. A window
// that has only just closed is first settled (see settleShards).
func (manager *S3ZeekManager) readWindow(ctx context.Context, object s3ZeekObject) ([]*Packet, s3ZeekObject, error) {
	object = manager.refreshShards(ctx, object)
	if age := manager.cfg.Clock.Now().Sub(object.WindowEnd); age >= 0 && age < s3ZeekFreshWindow {
		var err error
		if object, err = manager.settleShards(ctx, object); err != nil {
			return nil, object, err
		}
	}
	var packets []*Packet
	for _, key := range object.shardKeys() {
		shardPackets, err := manager.readObject(ctx, key)
		if err != nil {
			return nil, object, err
		}
		packets = append(packets, shardPackets...)
	}
	return packets, object, nil
}

// settleShards waits until the window is old enough for real shards to have
// replaced placeholders, then until a re-list shows the same shard count and
// sizes across one step (or the cap).
func (manager *S3ZeekManager) settleShards(ctx context.Context, object s3ZeekObject) (s3ZeekObject, error) {
	minReady := object.WindowEnd.Add(s3ZeekMinReadAge)
	deadline := manager.cfg.Clock.Now().Add(s3ZeekSettleMax)
	for {
		wait := s3ZeekSettleStep
		if untilReady := minReady.Sub(manager.cfg.Clock.Now()); untilReady > wait {
			wait = untilReady
		}
		if !manager.cfg.Clock.Wait(ctx, wait) {
			return object, ctx.Err()
		}
		beforeCount, beforeBytes := object.shardSignature()
		object = manager.refreshShards(ctx, object)
		afterCount, afterBytes := object.shardSignature()
		now := manager.cfg.Clock.Now()
		stable := beforeCount == afterCount && beforeBytes == afterBytes
		if (stable && !now.Before(minReady)) || !now.Before(deadline) {
			return object, nil
		}
	}
}

func (manager *S3ZeekManager) readObject(ctx context.Context, key string) ([]*Packet, error) {
	body, err := manager.client.GetObject(ctx, manager.cfg.Bucket, key)
	if err != nil {
		return nil, fmt.Errorf("get conn object: %w", err)
	}
	gzipReader, err := gzip.NewReader(body)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open conn gzip: %w", err), body.Close())
	}
	data, readErr := io.ReadAll(gzipReader)
	closeErr := errors.Join(gzipReader.Close(), body.Close())
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, fmt.Errorf("read conn gzip: %w", err)
	}
	return parseZeekConnLog(bytes.NewReader(data)), nil
}
