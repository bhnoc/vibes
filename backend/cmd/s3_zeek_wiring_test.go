package main

import (
	"testing"

	"vibes-network-visualizer/internal/capture"
)

type fixedPacketCapture struct {
	packets chan *capture.Packet
}

func (capture *fixedPacketCapture) Start() error { return nil }
func (capture *fixedPacketCapture) Stop() error  { return nil }

func (capture *fixedPacketCapture) GetPacketChannel() <-chan *capture.Packet {
	return capture.packets
}

func TestDefaultCaptureSystem_usesS3Zeek_whenBucketConfigured(t *testing.T) {
	// Given
	originalBucket := *s3ZeekBucket
	originalSyslog := *syslogEnable
	*s3ZeekBucket = "example-bucket"
	*syslogEnable = false
	t.Cleanup(func() {
		*s3ZeekBucket = originalBucket
		*syslogEnable = originalSyslog
	})

	// When
	captureSystem, mode := defaultCaptureSystem()

	// Then
	if _, ok := captureSystem.(*capture.S3ZeekCapture); !ok {
		t.Fatalf("capture = %T, want *capture.S3ZeekCapture", captureSystem)
	}
	if mode != capture.CaptureModeS3ZeekConn {
		t.Fatalf("mode = %q, want %q", mode, capture.CaptureModeS3ZeekConn)
	}
}

func TestDefaultCaptureSystem_preservesSimulation_whenS3Disabled(t *testing.T) {
	// Given
	originalBucket := *s3ZeekBucket
	originalSyslog := *syslogEnable
	*s3ZeekBucket = ""
	*syslogEnable = false
	t.Cleanup(func() {
		*s3ZeekBucket = originalBucket
		*syslogEnable = originalSyslog
	})

	// When
	captureSystem, mode := defaultCaptureSystem()

	// Then
	if _, ok := captureSystem.(*capture.SimulatedCapture); !ok {
		t.Fatalf("capture = %T, want *capture.SimulatedCapture", captureSystem)
	}
	if mode != "simulated" {
		t.Fatalf("mode = %q, want simulated", mode)
	}
}

func TestActiveCaptureChannel_keepsS3ViewerSubscriptionsIsolated(t *testing.T) {
	// Given
	manager := NewClientManager()
	firstCapture := &fixedPacketCapture{packets: make(chan *capture.Packet, 1)}
	secondCapture := &fixedPacketCapture{packets: make(chan *capture.Packet, 1)}

	// When
	first, _, firstMode := manager.getActiveCaptureChannel(firstCapture, capture.CaptureModeS3ZeekConn)
	second, _, secondMode := manager.getActiveCaptureChannel(secondCapture, capture.CaptureModeS3ZeekConn)

	// Then
	if first == second {
		t.Fatal("two S3 viewers resolved the same packet channel")
	}
	if firstMode != capture.CaptureModeS3ZeekConn || secondMode != capture.CaptureModeS3ZeekConn {
		t.Fatalf("modes = %q/%q, want %q", firstMode, secondMode, capture.CaptureModeS3ZeekConn)
	}
}
