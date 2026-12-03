package capture

import (
	"fmt"
	"sync"
)

type S3ZeekCapture struct {
	manager    *S3ZeekManager
	packetChan chan *Packet
	running    bool
	mu         sync.Mutex
}

func NewS3ZeekCapture() *S3ZeekCapture {
	return newS3ZeekCapture(GetS3ZeekManager())
}

func newS3ZeekCapture(manager *S3ZeekManager) *S3ZeekCapture {
	return &S3ZeekCapture{
		manager:    manager,
		packetChan: make(chan *Packet, s3ZeekSubscriberSize),
	}
}

func (capture *S3ZeekCapture) Start() error {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	if capture.running {
		return fmt.Errorf("s3 zeek capture already running")
	}
	if err := capture.manager.subscribe(capture.packetChan); err != nil {
		return err
	}
	capture.running = true
	return nil
}

func (capture *S3ZeekCapture) Stop() error {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	if !capture.running {
		return fmt.Errorf("s3 zeek capture not running")
	}
	capture.manager.unsubscribe(capture.packetChan)
	capture.running = false
	return nil
}

func (capture *S3ZeekCapture) GetPacketChannel() <-chan *Packet {
	return capture.packetChan
}
