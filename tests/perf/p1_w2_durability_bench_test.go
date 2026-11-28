//go:build perf

package perf_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/durability/autosave"
	"github.com/darin/braindump/internal/durability/history"
	"github.com/darin/braindump/internal/durability/trash"
	"github.com/darin/braindump/internal/durability/wal"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func BenchmarkWAL_RecordBuffer(b *testing.B) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	journal, err := wal.NewJournal(fs, clock)
	if err != nil {
		b.Fatalf("NewJournal: %v", err)
	}
	payload := []byte(strings.Repeat("# Heading\n- [ ] Action item [category:: Engineering]\n", 64))

	// Warm up manifest entry so benchmark measures steady-state 150ms keystroke WAL updates.
	if _, err := journal.RecordBuffer(ctx, "Projects/Bench.md", payload); err != nil {
		b.Fatalf("warm RecordBuffer: %v", err)
	}

	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := journal.RecordBuffer(ctx, "Projects/Bench.md", payload); err != nil {
			b.Fatalf("RecordBuffer: %v", err)
		}
	}
}

func BenchmarkAutoSave_UpdateBuffer(b *testing.B) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	journal, _ := wal.NewJournal(fs, clock)
	coord, err := autosave.NewCoordinator(autosave.Config{
		FS:       fs,
		WAL:      journal,
		Clock:    clock,
		EventBus: bus,
	})
	if err != nil {
		b.Fatalf("NewCoordinator: %v", err)
	}
	defer func() { _ = coord.Close(ctx) }()

	payload := []byte(strings.Repeat("Keystroke buffer line with [[WikiLink]]\n", 50))
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := coord.UpdateBuffer(ctx, "Projects/Editor.md", payload); err != nil {
			b.Fatalf("UpdateBuffer: %v", err)
		}
	}
}

func BenchmarkHistory_CaptureAndDiffZstd(b *testing.B) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	svc, err := history.NewService(fs, clock)
	if err != nil {
		b.Fatalf("NewService: %v", err)
	}

	baseDoc := strings.Repeat("# Architecture Section\nDetailed markdown paragraph for snapshot compression.\n", 80)
	snap, _, err := svc.CaptureSnapshot(ctx, "Projects/Spec.md", []byte(baseDoc))
	if err != nil {
		b.Fatalf("CaptureSnapshot: %v", err)
	}
	editedDoc := []byte(baseDoc + "\n## Appended Decision\n- [x] Ship zstd history\n")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		variant := append(editedDoc, []byte(fmt.Sprintf("rev-%d\n", i))...)
		if _, _, err := svc.CaptureSnapshot(ctx, "Projects/SpecCopy.md", variant); err != nil {
			b.Fatalf("CaptureSnapshot loop: %v", err)
		}
		if _, err := svc.DiffSnapshot(ctx, snap.ID, variant); err != nil {
			b.Fatalf("DiffSnapshot loop: %v", err)
		}
	}
}

func BenchmarkTrash_SoftDeleteAndRestore(b *testing.B) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	svc, _ := trash.NewService(fs, clock, nil)
	body := []byte("# Temporary Note\n")
	_ = fs.WriteFileAtomic(ctx, "Notes/Scratch.md", body, ports.WriteScopeUser)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		del, err := svc.SoftDelete(ctx, "Notes/Scratch.md")
		if err != nil {
			b.Fatalf("SoftDelete: %v", err)
		}
		if _, err := svc.Restore(ctx, del.Item.ID); err != nil {
			b.Fatalf("Restore: %v", err)
		}
	}
}

func TestDurability_WALLatencyBudgetOnDisk(t *testing.T) {
	ctx := context.Background()
	mindFS, err := localfs.NewSandboxedMindFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewSandboxedMindFS: %v", err)
	}
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	journal, err := wal.NewJournal(mindFS, clock)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	payload := []byte(strings.Repeat("# Live Keystroke Note\n- [ ] Sub-16ms WAL write budget check\n", 32))
	// Prime directory & manifest once.
	if _, err := journal.RecordBuffer(ctx, "Notes/Latency.md", payload); err != nil {
		t.Fatalf("prime RecordBuffer: %v", err)
	}

	const samples = 20
	start := time.Now()
	for i := 0; i < samples; i++ {
		if _, err := journal.RecordBuffer(ctx, "Notes/Latency.md", payload); err != nil {
			t.Fatalf("RecordBuffer sample %d: %v", i, err)
		}
	}
	avg := time.Since(start) / samples
	if avg > 16*time.Millisecond {
		t.Fatalf("average on-disk WAL write %v exceeds 16ms frame budget", avg)
	}
}
