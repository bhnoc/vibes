package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"vibes-network-visualizer/internal/cloudtests"
	"vibes-network-visualizer/internal/otelconn"
)

const cloudWindow = 30 * time.Minute
const maxCloudRecords = 20000

type cloudBatch struct {
	at      time.Time
	digest  string
	records []otelconn.Record
}

type cloudSnapshot struct {
	mu      sync.Mutex
	path    string
	targets map[string]string
	batches []cloudBatch
}

func (s *cloudSnapshot) consume(_ context.Context, batch otelconn.Batch) error {
	records := make([]otelconn.Record, 0)
	for _, record := range batch.Records {
		if cloudtests.Relevant(record) {
			records = append(records, record)
		}
	}
	if len(records) == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	digest := string(batch.Signal) + ":" + string(batch.Digest)
	limit := 0
	for _, saved := range s.batches {
		if len(batch.Digest) != 0 && saved.digest == digest {
			return nil
		}
		limit += len(saved.records)
	}
	batches := append(s.batches, cloudBatch{now, digest, records})
	limit += len(records)
	discard := 0
	for discard < len(batches)-1 && (now.Sub(batches[discard].at) > cloudWindow || limit > maxCloudRecords) {
		limit -= len(batches[discard].records)
		discard++
	}
	window := make([]otelconn.Record, 0, limit)
	for _, saved := range batches[discard:] {
		window = append(window, saved.records...)
	}
	normalized := cloudtests.Map(window, s.targets, 2*time.Minute)
	if err := writeCloudSnapshot(s.path, normalized); err != nil {
		return err
	}
	clear(batches[:discard])
	s.batches = batches[discard:]
	return nil
}

func writeCloudSnapshot(path string, records []cloudtests.CloudTestRecord) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".cloud-tests-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(records)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}

func configuredCloudTargets(path string) (map[string]string, error) {
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var targets map[string]string
	if err := json.Unmarshal(raw, &targets); err != nil {
		return nil, fmt.Errorf("decode cloud targets: %w", err)
	}
	return targets, nil
}
