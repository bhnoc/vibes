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

// readWindow reads every shard of a window into one row set; the scheduler then
// paces the merged rows across the window as if they were one file.
// Shards of one window do not land together: Black Hat Europe 2026 spread them
// over ~9s (15:10:27 to 15:10:36Z), and reading at the first sight of a window
// kept the early shards and silently dropped the rest (up to 99% of a window).
const (
	s3ZeekSettleStep  = 6 * time.Second
	s3ZeekSettleMax   = 30 * time.Second
	s3ZeekFreshWindow = 2 * time.Minute
)

// readWindow reads every shard of a window into one row set; the scheduler then
// paces the merged rows across the window as if they were one file. A window
// that has only just closed is re-listed until its shard count stops growing.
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

// settleShards waits in steps until a re-list finds no new shards (or the cap).
func (manager *S3ZeekManager) settleShards(ctx context.Context, object s3ZeekObject) (s3ZeekObject, error) {
	deadline := manager.cfg.Clock.Now().Add(s3ZeekSettleMax)
	for {
		if !manager.cfg.Clock.Wait(ctx, s3ZeekSettleStep) {
			return object, ctx.Err()
		}
		refreshed := manager.refreshShards(ctx, object)
		grew := len(refreshed.Shards) > len(object.Shards)
		object = refreshed
		if !grew || !manager.cfg.Clock.Now().Before(deadline) {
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
