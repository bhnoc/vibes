package otelconn

import (
	"context"
	"fmt"
	"regexp"
	"sync"

	"google.golang.org/protobuf/proto"
)

// Consumer receives one decoded batch.
// Return a non-nil error when this batch could not be applied.
// The error text is discarded. The connector reports only the consumer name,
// so a consumer must not rely on the exporter seeing the error text.
// A consumer with a side effect treats Batch.Signal plus Batch.Digest as an
// idempotency key. The same export can be delivered again.
type Consumer func(context.Context, Batch) error

type subscription struct {
	name string
	fn   Consumer
}

// Connector is the in-process fan-out.
// Create one, register every consumer, then publish each accepted export.
type Connector struct {
	mu    sync.Mutex
	next  int
	items map[int]subscription
}

var consumerName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// New returns a connector with no consumers.
func New() *Connector {
	return &Connector{items: map[int]subscription{}}
}

// Use registers a consumer. The name identifies it in errors and must match
// ^[a-z0-9][a-z0-9-]{0,62}$. The returned function removes the consumer.
// Register before the first export. A consumer registered later does not
// see batches that were already published. Call the unsubscribe function
// once; a second call does nothing.
func (c *Connector) Use(name string, fn Consumer) (func(), error) {
	if fn == nil {
		return nil, fmt.Errorf("consumer function required")
	}
	if !consumerName.MatchString(name) {
		return nil, fmt.Errorf("consumer name must match %s", consumerName.String())
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next++
	id := c.next
	c.items[id] = subscription{name: name, fn: fn}
	return func() {
		c.mu.Lock()
		delete(c.items, id)
		c.mu.Unlock()
	}, nil
}

// Publish decodes msg and calls every consumer registered at this moment.
// Consumers run in registration order. One failure does not skip the rest.
// A panic in a consumer is reported as a failure of that consumer and does
// not stop the others. The returned error lists consumer names only.
func (c *Connector) Publish(ctx context.Context, signal Signal, digest []byte, msg proto.Message) error {
	records, err := Decode(signal, msg)
	if err != nil && len(records) == 0 {
		return err
	}
	batch := Batch{Signal: signal, Digest: append([]byte(nil), digest...), Records: records}
	c.mu.Lock()
	list := make([]subscription, 0, len(c.items))
	for i := 1; i <= c.next; i++ {
		if item, ok := c.items[i]; ok {
			list = append(list, item)
		}
	}
	c.mu.Unlock()

	var failed []string
	for _, item := range list {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		func() {
			defer func() {
				if recover() != nil {
					failed = append(failed, item.name)
				}
			}()
			if callErr := item.fn(ctx, batch); callErr != nil {
				failed = append(failed, item.name)
			}
		}()
	}
	if err != nil {
		return err
	}
	if len(failed) > 0 {
		return fmt.Errorf("consumers failed: %s", joinNames(failed))
	}
	return nil
}

func joinNames(names []string) string {
	out := names[0]
	for _, name := range names[1:] {
		out += ", " + name
	}
	return out
}

var (
	regMu sync.Mutex
	regs  []subscription
)

// Register adds a consumer that Attach will bind.
// Call it from an init function in the feature package. The name rules are
// the same as Use. A second registration of the same name fails.
// The receiver process does not see the consumer until its main calls Attach
// and that package is imported by the binary.
func Register(name string, fn Consumer) error {
	if fn == nil {
		return fmt.Errorf("consumer function required")
	}
	if !consumerName.MatchString(name) {
		return fmt.Errorf("consumer name must match %s", consumerName.String())
	}
	regMu.Lock()
	defer regMu.Unlock()
	for _, item := range regs {
		if item.name == name {
			return fmt.Errorf("consumer %s already registered", name)
		}
	}
	regs = append(regs, subscription{name: name, fn: fn})
	return nil
}

// Attach binds every consumer passed to Register.
// Call it once, after Register calls have run and before the first export.
func Attach(c *Connector) error {
	regMu.Lock()
	list := append([]subscription(nil), regs...)
	regMu.Unlock()
	for _, item := range list {
		if _, err := c.Use(item.name, item.fn); err != nil {
			return err
		}
	}
	return nil
}
