package capture

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeS3ZeekClient struct {
	mu          sync.Mutex
	pages       map[string]s3ZeekPage
	objects     map[string][]byte
	getFailures map[string]int
	listCalls   []string
	getCalls    map[string]int
	onGet       func(string)
	listed      chan struct{}
	closed      int
}

func (client *fakeS3ZeekClient) ListObjectsV2(_ context.Context, _ string, prefix, token string) (s3ZeekPage, error) {
	client.mu.Lock()
	defer client.mu.Unlock()
	client.listCalls = append(client.listCalls, prefix+"|"+token)
	if client.listed != nil {
		select {
		case client.listed <- struct{}{}:
		default:
		}
	}
	page, ok := client.pages[prefix+"|"+token]
	if ok {
		return page, nil
	}
	// Like S3, a narrower prefix returns the matching subset of a broader listing,
	// so fixtures written against the day folder still serve conn-only listings.
	if token == "" {
		var keys []string
		for pageKey, broader := range client.pages {
			pagePrefix, _, _ := strings.Cut(pageKey, "|")
			if pagePrefix == prefix || !strings.HasPrefix(prefix, pagePrefix) {
				continue
			}
			for _, key := range broader.Keys {
				if strings.HasPrefix(key, prefix) {
					keys = append(keys, key)
				}
			}
		}
		sort.Strings(keys)
		return s3ZeekPage{Keys: keys}, nil
	}
	return s3ZeekPage{}, nil
}

func (client *fakeS3ZeekClient) GetObject(_ context.Context, _ string, key string) (io.ReadCloser, error) {
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.getCalls == nil {
		client.getCalls = make(map[string]int)
	}
	client.getCalls[key]++
	if client.onGet != nil {
		client.onGet(key)
	}
	if client.getFailures[key] > 0 {
		client.getFailures[key]--
		return nil, errors.New("get failed")
	}
	body, ok := client.objects[key]
	if !ok {
		return nil, errors.New("missing object")
	}
	return &trackedReadCloser{Reader: bytes.NewReader(body), closed: &client.closed}, nil
}

type trackedReadCloser struct {
	io.Reader
	closed *int
}

func (reader *trackedReadCloser) Close() error {
	(*reader.closed)++
	return nil
}

type fakeS3ZeekClock struct {
	mu        sync.Mutex
	now       time.Time
	waits     []time.Duration
	blocking  bool
	afterWait func(time.Time)
}

func (clock *fakeS3ZeekClock) Now() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.now
}

func (clock *fakeS3ZeekClock) Wait(ctx context.Context, duration time.Duration) bool {
	clock.mu.Lock()
	clock.waits = append(clock.waits, duration)
	blocking := clock.blocking
	if !blocking {
		clock.now = clock.now.Add(duration)
	}
	now := clock.now
	afterWait := clock.afterWait
	clock.mu.Unlock()
	if !blocking {
		if afterWait != nil {
			afterWait(now)
		}
		return ctx.Err() == nil
	}
	<-ctx.Done()
	return false
}

func gzipZeekFixture(t *testing.T, rows ...string) []byte {
	t.Helper()
	return gzipZeekRawFixture(t, standardZeekTSV(rows...))
}

func gzipZeekRawFixture(t *testing.T, contents string) []byte {
	t.Helper()
	var output bytes.Buffer
	writer := gzip.NewWriter(&output)
	if _, err := writer.Write([]byte(contents)); err != nil {
		t.Fatalf("write gzip fixture: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close gzip fixture: %v", err)
	}
	return output.Bytes()
}

func s3ZeekTestConfig(client s3ZeekClient, clock s3ZeekClock) S3ZeekConfig {
	return S3ZeekConfig{
		Bucket:       "capture-test",
		Prefix:       "NCAE/",
		PollInterval: 30 * time.Second,
		Backfill:     15 * time.Minute,
		Client:       client,
		Clock:        clock,
	}
}
