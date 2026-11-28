//go:build load

package load_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestLoad_ConcurrentAtomicWritesAndEventBus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mindFS, err := localfs.NewSandboxedMindFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewSandboxedMindFS: %v", err)
	}
	bus := testkit.NewInMemoryEventBus()

	var delivered atomic.Int64
	unsub := bus.Subscribe("file.saved", func(_ any) {
		delivered.Add(1)
	})
	defer unsub()

	const workers = 32
	const writesPerWorker = 25

	var wg sync.WaitGroup
	errCh := make(chan error, workers*writesPerWorker)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := 0; i < writesPerWorker; i++ {
				rel := fmt.Sprintf("Notes/worker-%02d/note-%03d.md", workerID, i)
				body := []byte(fmt.Sprintf("# Worker %d Note %d\n", workerID, i))
				if err := mindFS.WriteFileAtomic(ctx, rel, body, ports.WriteScopeUser); err != nil {
					errCh <- err
					return
				}
				bus.Emit("file.saved", rel)
			}
		}(w)
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent atomic write error: %v", err)
	}

	wantTotal := int64(workers * writesPerWorker)
	if got := delivered.Load(); got != wantTotal {
		t.Fatalf("delivered %d events, want %d", got, wantTotal)
	}
}
