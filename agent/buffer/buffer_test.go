package buffer

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/pulseops/pulseops/agent/collectors"
)

func TestDiskBufferPersistenceAndCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "buf.jsonl")
	b, err := NewDiskBuffer(path, 3, 1024*1024)
	if err != nil {
		t.Fatalf("NewDiskBuffer: %v", err)
	}

	now := time.Now().UTC()
	for i := 1; i <= 5; i++ {
		if err := b.Enqueue(collectors.MetricSample{
			SampleID:    uuid.New(),
			CollectedAt: now.Add(time.Duration(i) * time.Second),
			CPUUsagePct: float64(i * 10),
		}); err != nil {
			t.Fatalf("Enqueue: %v", err)
		}
	}

	if b.Len() != 3 || b.DroppedCount() != 2 {
		t.Fatalf("expected buffer capped at 3 with 2 dropped, got len=%d dropped=%d", b.Len(), b.DroppedCount())
	}

	b2, err := NewDiskBuffer(path, 3, 1024*1024)
	if err != nil {
		t.Fatalf("reload NewDiskBuffer: %v", err)
	}
	batch := b2.PeekBatch(2)
	if len(batch) != 2 || batch[0].CPUUsagePct != 30 || batch[1].CPUUsagePct != 40 {
		t.Fatalf("unexpected reloaded batch: %+v", batch)
	}

	if err := b2.Ack(2); err != nil {
		t.Fatalf("Ack: %v", err)
	}
	if b2.Len() != 1 {
		t.Fatalf("expected 1 remaining item, got %d", b2.Len())
	}
}

func TestDiskBufferByteCapAndCorruptedLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "corrupt.jsonl")
	sampleLine := `{"sample_id":"11111111-1111-1111-1111-111111111111","collected_at":"2026-12-28T00:00:00Z","cpu_usage_pct":12.5}` + "\n"
	content := "{corrupted json\n" + sampleLine + "truncated-line\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}

	b, err := NewDiskBuffer(path, 100, 1024*1024)
	if err != nil {
		t.Fatalf("NewDiskBuffer: %v", err)
	}
	if b.CorruptedCount() != 2 || b.Len() != 1 {
		t.Fatalf("expected 2 corrupted lines and 1 valid sample, got corrupt=%d len=%d", b.CorruptedCount(), b.Len())
	}

	// Enforce small byte cap (250 bytes -> only ~1-2 samples fit)
	bSmall, err := NewDiskBuffer(filepath.Join(t.TempDir(), "small.jsonl"), 100, 220)
	if err != nil {
		t.Fatalf("NewDiskBuffer small: %v", err)
	}
	for i := 0; i < 4; i++ {
		_ = bSmall.Enqueue(collectors.MetricSample{
			SampleID:    uuid.New(),
			CollectedAt: time.Now().UTC(),
			CPUUsagePct: float64(i),
		})
	}
	if bSmall.Bytes() > 220 || bSmall.DroppedCount() == 0 {
		t.Fatalf("expected byte cap enforcement, bytes=%d dropped=%d", bSmall.Bytes(), bSmall.DroppedCount())
	}
}
