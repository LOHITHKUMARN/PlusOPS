package buffer

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/pulseops/pulseops/agent/collectors"
)

type bufferedEntry struct {
	Sample collectors.MetricSample
	Bytes  int64
}

// DiskBuffer persists metric samples to a bounded, crash-safe JSONL file.
type DiskBuffer struct {
	mu             sync.Mutex
	path           string
	maxSamples     int
	maxBytes       int64
	currentBytes   int64
	droppedSamples int64
	corruptedLines int64
	items          []bufferedEntry
}

// NewDiskBuffer loads any previously buffered samples from path, enforcing sample & byte caps.
func NewDiskBuffer(path string, maxSamples int, maxBytes int64) (*DiskBuffer, error) {
	if maxSamples <= 0 {
		maxSamples = 2000
	}
	if maxBytes <= 0 {
		maxBytes = 5 * 1024 * 1024
	}
	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
	}

	b := &DiskBuffer{
		path:       path,
		maxSamples: maxSamples,
		maxBytes:   maxBytes,
		items:      make([]bufferedEntry, 0),
	}
	if err := b.load(); err != nil {
		return nil, err
	}
	return b, nil
}

// Enqueue appends samples, evicting oldest entries when maxSamples or maxBytes is exceeded.
func (b *DiskBuffer) Enqueue(samples ...collectors.MetricSample) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	for _, s := range samples {
		raw, err := json.Marshal(s)
		if err != nil {
			continue
		}
		sz := int64(len(raw) + 1)
		b.items = append(b.items, bufferedEntry{Sample: s, Bytes: sz})
		b.currentBytes += sz
	}

	b.evictOverflowLocked()
	return b.persistLocked()
}

func (b *DiskBuffer) evictOverflowLocked() {
	for len(b.items) > 0 && (len(b.items) > b.maxSamples || b.currentBytes > b.maxBytes) {
		oldest := b.items[0]
		b.items = b.items[1:]
		b.currentBytes -= oldest.Bytes
		b.droppedSamples++
	}
}

// PeekBatch returns up to maxBatch samples without removing them yet.
func (b *DiskBuffer) PeekBatch(maxBatch int) []collectors.MetricSample {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.items) == 0 {
		return nil
	}
	n := maxBatch
	if n > len(b.items) {
		n = len(b.items)
	}
	out := make([]collectors.MetricSample, n)
	for i := 0; i < n; i++ {
		out[i] = b.items[i].Sample
	}
	return out
}

// Ack removes the first n acknowledged samples and updates the disk file.
func (b *DiskBuffer) Ack(n int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if n <= 0 || len(b.items) == 0 {
		return nil
	}
	if n > len(b.items) {
		n = len(b.items)
	}
	for i := 0; i < n; i++ {
		b.currentBytes -= b.items[i].Bytes
	}
	b.items = b.items[n:]
	if b.currentBytes < 0 {
		b.currentBytes = 0
	}
	return b.persistLocked()
}

// Len returns the number of buffered samples.
func (b *DiskBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.items)
}

// Bytes returns the current serialized byte size of buffered samples.
func (b *DiskBuffer) Bytes() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.currentBytes
}

// DroppedCount returns total samples evicted due to buffer capacity overflow.
func (b *DiskBuffer) DroppedCount() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.droppedSamples
}

// CorruptedCount returns the number of corrupted lines skipped on load.
func (b *DiskBuffer) CorruptedCount() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.corruptedLines
}

func (b *DiskBuffer) load() error {
	if b.path == "" {
		return nil
	}
	f, err := os.Open(b.path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var s collectors.MetricSample
		if err := json.Unmarshal(line, &s); err != nil || s.CollectedAt.IsZero() {
			b.corruptedLines++
			continue
		}
		sz := int64(len(line) + 1)
		b.items = append(b.items, bufferedEntry{Sample: s, Bytes: sz})
		b.currentBytes += sz
	}
	b.evictOverflowLocked()
	return scanner.Err()
}

func (b *DiskBuffer) persistLocked() error {
	if b.path == "" {
		return nil
	}
	tmpPath := b.path + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}

	w := bufio.NewWriter(f)
	for _, entry := range b.items {
		line, err := json.Marshal(entry.Sample)
		if err != nil {
			continue
		}
		_, _ = w.Write(line)
		_ = w.WriteByte('\n')
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, b.path)
}
