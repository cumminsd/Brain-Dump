//go:build load

package load_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/durability/autosave"
	"github.com/darin/braindump/internal/durability/history"
	"github.com/darin/braindump/internal/durability/trash"
	"github.com/darin/braindump/internal/durability/wal"
	"github.com/darin/braindump/internal/testkit"
)

func TestLoad_ConcurrentDurabilitySubsystems(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mindDir := t.TempDir()

	mindFS, err := localfs.NewSandboxedMindFS(mindDir)
	if err != nil {
		t.Fatalf("NewSandboxedMindFS: %v", err)
	}
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	var savedEvents atomic.Int64
	unsub := bus.Subscribe(autosave.TopicSaved, func(_ any) {
		savedEvents.Add(1)
	})
	defer unsub()

	journal, err := wal.NewJournal(mindFS, clock)
	if err != nil {
		t.Fatalf("wal.NewJournal: %v", err)
	}
	coord, err := autosave.NewCoordinator(autosave.Config{
		FS:       mindFS,
		WAL:      journal,
		Clock:    clock,
		EventBus: bus,
	})
	if err != nil {
		t.Fatalf("autosave.NewCoordinator: %v", err)
	}
	defer func() { _ = coord.Close(ctx) }()

	histSvc, err := history.NewService(mindFS, clock)
	if err != nil {
		t.Fatalf("history.NewService: %v", err)
	}
	trashSvc, err := trash.NewService(mindFS, clock, func(_ context.Context, _ string) (trash.ReferenceCount, error) {
		return trash.ReferenceCount{Events: 1, Notes: 1}, nil
	})
	if err != nil {
		t.Fatalf("trash.NewService: %v", err)
	}

	const workers = 24
	const iterations = 12

	var wg sync.WaitGroup
	errCh := make(chan error, workers*iterations*4)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			relPath := fmt.Sprintf("Notes/worker-%02d/active.md", workerID)
			scratchPath := fmt.Sprintf("Notes/worker-%02d/scratch.md", workerID)

			var finalBody []byte
			for i := 0; i < iterations; i++ {
				finalBody = []byte(fmt.Sprintf("# Worker %d Iteration %d\n- [ ] Task %d [category:: Load]\n", workerID, i, i))
				if err := coord.UpdateBuffer(ctx, relPath, finalBody); err != nil {
					errCh <- fmt.Errorf("UpdateBuffer w=%d i=%d: %w", workerID, i, err)
					return
				}
				if i%3 == 0 {
					if _, _, err := histSvc.CaptureSnapshot(ctx, relPath, finalBody); err != nil {
						errCh <- fmt.Errorf("CaptureSnapshot w=%d i=%d: %w", workerID, i, err)
						return
					}
				}
			}

			if err := coord.FlushFile(ctx, relPath); err != nil {
				errCh <- fmt.Errorf("FlushFile w=%d: %w", workerID, err)
				return
			}

			// Exercise concurrent SoftDelete + Restore on per-worker scratch files.
			if err := coord.UpdateBuffer(ctx, scratchPath, []byte("scratch")); err != nil {
				errCh <- err
				return
			}
			if err := coord.FlushFile(ctx, scratchPath); err != nil {
				errCh <- err
				return
			}
			del, err := trashSvc.SoftDelete(ctx, scratchPath)
			if err != nil {
				errCh <- fmt.Errorf("SoftDelete w=%d: %w", workerID, err)
				return
			}
			if _, err := trashSvc.Restore(ctx, del.Item.ID); err != nil {
				errCh <- fmt.Errorf("Restore w=%d: %w", workerID, err)
				return
			}

			onDisk, err := mindFS.ReadFile(ctx, relPath)
			if err != nil || !bytes.Equal(onDisk, finalBody) {
				errCh <- fmt.Errorf("final content mismatch w=%d: got %q want %q err=%v", workerID, string(onDisk), string(finalBody), err)
				return
			}
		}(w)
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("load failure: %v", err)
	}

	if err := coord.FlushAll(ctx); err != nil {
		t.Fatalf("FlushAll: %v", err)
	}
	if savedEvents.Load() < workers {
		t.Fatalf("expected at least %d saved events, got %d", workers, savedEvents.Load())
	}

	tmpEntries, err := os.ReadDir(filepath.Join(mindDir, ".braindump", "tmp"))
	if err != nil || len(tmpEntries) != 0 {
		t.Fatalf("expected 0 leftover files in .braindump/tmp, got %d (err=%v)", len(tmpEntries), err)
	}
}
