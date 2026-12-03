package capture

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

type S3ZeekManager struct {
	cfg    S3ZeekConfig
	client s3ZeekClient

	mu            sync.Mutex
	state         string
	lastObjectKey string
	windowEnd     time.Time
	rowsPerMinute float64
	displayCursor time.Time
	lastLandedKey string
	lastLanded    s3ZeekObject
	shards        int

	unrecognizedKeys    int
	newestDataEnd       time.Time
	lastUnrecognizedKey string
	queued              s3ZeekObject
	subscribers         map[chan *Packet]struct{}
	seen                map[string]struct{}
	seenOrder           []string
	ready               chan struct{}
	errors              atomic.Uint64

	startMu sync.Mutex
	running bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

var (
	globalS3ZeekOnce sync.Once
	globalS3Zeek     *S3ZeekManager
)

func GetS3ZeekManager() *S3ZeekManager {
	globalS3ZeekOnce.Do(func() {
		globalS3Zeek = NewS3ZeekManager(S3ZeekConfig{})
	})
	return globalS3Zeek
}

func ConfigureS3ZeekManager(config S3ZeekConfig) *S3ZeekManager {
	globalS3ZeekOnce.Do(func() {
		globalS3Zeek = NewS3ZeekManager(config)
	})
	return globalS3Zeek
}

func NewS3ZeekManager(config S3ZeekConfig) *S3ZeekManager {
	config = config.withDefaults()
	return &S3ZeekManager{
		cfg:         config,
		client:      config.Client,
		state:       "stopped",
		subscribers: make(map[chan *Packet]struct{}),
		seen:        make(map[string]struct{}),
		ready:       make(chan struct{}, 1),
	}
}

func (manager *S3ZeekManager) Start() error {
	manager.startMu.Lock()
	defer manager.startMu.Unlock()
	if manager.running {
		return nil
	}
	if manager.cfg.Bucket == "" {
		return fmt.Errorf("s3 zeek bucket is required")
	}
	if manager.client == nil {
		client, err := newAWSS3ZeekClient(context.Background(), manager.cfg.Region)
		if err != nil {
			return fmt.Errorf("create s3 zeek client: %w", err)
		}
		manager.client = client
	}
	ctx, cancel := context.WithCancel(context.Background())
	manager.cancel = cancel
	manager.running = true
	manager.setState("waiting")
	manager.wg.Add(1)
	go manager.run(ctx)
	return nil
}

func (manager *S3ZeekManager) Stop() error {
	manager.startMu.Lock()
	cancel := manager.cancel
	wasRunning := manager.running
	manager.running = false
	manager.cancel = nil
	manager.startMu.Unlock()
	if !wasRunning {
		return nil
	}
	cancel()
	manager.wg.Wait()
	manager.setState("stopped")
	return nil
}

func (manager *S3ZeekManager) IsRunning() bool {
	manager.startMu.Lock()
	defer manager.startMu.Unlock()
	return manager.running
}

func (manager *S3ZeekManager) run(ctx context.Context) {
	defer manager.wg.Done()
	for {
		if !manager.waitForSubscriber(ctx) {
			return
		}
		manager.runOnce(ctx)
		delay := manager.nextPollDelay(manager.cfg.Clock.Now())
		if !manager.cfg.Clock.Wait(ctx, delay) {
			return
		}
	}
}

func (manager *S3ZeekManager) runOnce(ctx context.Context) {
	manager.setState("polling")
	objects, err := manager.discover(ctx)
	if err != nil {
		manager.recordError()
		return
	}
	object, ok := manager.selectNewest(objects, "")
	if !ok {
		manager.setState("polling")
		return
	}
	manager.setState("playing")
	if err := manager.processObject(ctx, object); err != nil {
		manager.recordError()
		return
	}
	manager.setState("polling")
}

func (manager *S3ZeekManager) waitForSubscriber(ctx context.Context) bool {
	for {
		manager.mu.Lock()
		hasSubscriber := len(manager.subscribers) > 0
		manager.mu.Unlock()
		if hasSubscriber {
			return true
		}
		manager.setState("waiting")
		select {
		case <-ctx.Done():
			return false
		case <-manager.ready:
		}
	}
}

func (manager *S3ZeekManager) subscribe(channel chan *Packet) error {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if len(manager.subscribers) >= s3ZeekMaxSubscribers {
		return fmt.Errorf("s3 zeek subscriber limit reached")
	}
	manager.subscribers[channel] = struct{}{}
	select {
	case manager.ready <- struct{}{}:
	default:
	}
	return nil
}

func (manager *S3ZeekManager) unsubscribe(channel chan *Packet) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	delete(manager.subscribers, channel)
}

func (manager *S3ZeekManager) broadcast(packet *Packet) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	for channel := range manager.subscribers {
		select {
		case channel <- packet:
		default:
		}
	}
}
