//go:build load

package load_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type loadBuffers struct {
	mu   sync.RWMutex
	bufs []assets.DirtyBuffer
}

func (b *loadBuffers) DirtyBuffers(_ context.Context) ([]assets.DirtyBuffer, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return append([]assets.DirtyBuffer(nil), b.bufs...), nil
}

type loadRecorder struct{}

func (loadRecorder) ActiveRecordingPaths(_ context.Context) ([]string, error) { return nil, nil }

func TestPhase3W3_Load_ConcurrentPruneAndHighVolume(t *testing.T) {
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)

	for i := 0; i < 400; i++ {
		assetPath := fmt.Sprintf("assets/images/load-%04d.png", i)
		if err := fs.WriteFileAtomic(ctx, assetPath, []byte("img"), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
		if i < 300 {
			notePath := fmt.Sprintf("notes/n-%04d.md", i)
			if err := fs.WriteFileAtomic(ctx, notePath, []byte("![["+assetPath+"]]"), ports.WriteScopeUser); err != nil {
				t.Fatal(err)
			}
		}
	}
	clock.Advance(31 * time.Minute)

	pruner, err := assets.NewPruner(assets.PrunerDeps{
		FS:       fs,
		Clock:    clock,
		Buffers:  &loadBuffers{},
		Recorder: loadRecorder{},
		EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Run 8 concurrent PruneOnce calls under -race to verify serialization and idempotency.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	totalTrashed := 0
	var mu sync.Mutex

	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := pruner.PruneOnce(ctx)
			if err != nil {
				errs <- err
				return
			}
			mu.Lock()
			totalTrashed += len(res.Trashed)
			mu.Unlock()
		}()
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent PruneOnce error: %v", err)
	}
	if totalTrashed != 100 {
		t.Fatalf("totalTrashed across concurrent runs = %d, want 100", totalTrashed)
	}
}
