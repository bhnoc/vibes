package capture

import (
	"context"
	"io"
	"strings"
	"time"
)

const (
	CaptureModeS3ZeekConn = "s3_zeek_conn"
	s3ZeekMaxCandidates   = 2048
	s3ZeekMaxPages        = 1000
	s3ZeekMaxSeen         = 4096
	s3ZeekMaxSubscribers  = 1024 // public viewing for a whole competition; 128 was refusing viewers
	s3ZeekSubscriberSize  = 1024
)

type s3ZeekPage struct {
	Keys      []string
	NextToken string
	// Sizes by key when the store reports them (S3 does). Shards are uploaded
	// as small placeholders and overwritten in place, so size is how a reader
	// tells a finished shard from a placeholder.
	Sizes map[string]int64
}

type s3ZeekClient interface {
	ListObjectsV2(ctx context.Context, bucket, prefix, token string) (s3ZeekPage, error)
	GetObject(ctx context.Context, bucket, key string) (io.ReadCloser, error)
}

type s3ZeekClock interface {
	Now() time.Time
	Wait(ctx context.Context, duration time.Duration) bool
}

type s3ZeekObject struct {
	Key         string // logical window key: the unsharded file name
	WindowStart time.Time
	WindowEnd   time.Time
	Shards      []s3ZeekShard
}

type s3ZeekShard struct {
	Key    string
	Number int   // 0 for an unsharded file
	Size   int64 // bytes as last listed (0 if unknown)
}

type S3ZeekConfig struct {
	Bucket       string
	Region       string
	Prefix       string
	PollInterval time.Duration
	Backfill     time.Duration
	Client       s3ZeekClient
	Clock        s3ZeekClock
}

func (config S3ZeekConfig) withDefaults() S3ZeekConfig {
	// Prefix may be empty (date folders at the bucket root); otherwise it must
	// end in "/" because keys are <prefix><YYYY-MM-DD>/conn_....
	if config.Prefix != "" && !strings.HasSuffix(config.Prefix, "/") {
		config.Prefix += "/"
	}
	if config.PollInterval <= 0 {
		config.PollInterval = 30 * time.Second
	}
	if config.Backfill <= 0 {
		config.Backfill = 15 * time.Minute
	}
	if config.Clock == nil {
		config.Clock = realS3ZeekClock{}
	}
	return config
}

type realS3ZeekClock struct{}

func (realS3ZeekClock) Now() time.Time {
	return time.Now()
}

func (realS3ZeekClock) Wait(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type S3ZeekStatus struct {
	State             string  `json:"state"`
	LastObjectKey     string  `json:"lastObjectKey,omitempty"`
	WindowEnd         string  `json:"windowEnd,omitempty"`
	LagSeconds        int64   `json:"lagSeconds"`
	RowsPerMinute     float64 `json:"rowsPerMinute"`
	Errors            uint64  `json:"errors"`
	SubscriberCount   int     `json:"subscribers"`
	DisplayLagSeconds int64   `json:"displayLagSeconds"`
	QueuedObjects     int     `json:"queuedObjects"`
	LastLandedKey     string  `json:"lastLandedKey,omitempty"`
	ShardsInWindow    int     `json:"shardsInWindow"`
	// Conn-like keys that did not match the window pattern in the last listing.
	// Non-zero means the sensor's naming changed and data is being skipped.
	UnrecognizedKeys int `json:"unrecognizedKeys"`
	// End of the newest conn window present in S3, even if older than the
	// backfill; how the UI tells "sensor stopped" from "vibes is behind".
	NewestDataEnd       string `json:"newestDataEnd,omitempty"`
	LastUnrecognizedKey string `json:"lastUnrecognizedKey,omitempty"`
}
