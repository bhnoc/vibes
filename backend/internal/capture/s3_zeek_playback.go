package capture

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
)

// readWindow reads every shard of a window into one row set; the scheduler then
// paces the merged rows across the window as if they were one file.
func (manager *S3ZeekManager) readWindow(ctx context.Context, object s3ZeekObject) ([]*Packet, s3ZeekObject, error) {
	object = manager.refreshShards(ctx, object)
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
