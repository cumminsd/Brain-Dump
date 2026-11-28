//go:build load

package load_test

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestLoad_ConcurrentIncrementalIndexingAndQueries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store, err := index.OpenStore(ctx, filepath.Join(t.TempDir(), "load.sqlite"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	mindFS := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 17, 0, 0, 0, time.UTC))

	indexer, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   mindFS,
		Clock:    clock,
		EventBus: bus,
	})
	if err != nil {
		t.Fatalf("NewIndexer: %v", err)
	}

	const writers = 16
	const filesPerWriter = 25
	const readers = 8

	var wg sync.WaitGroup
	errCh := make(chan error, writers*filesPerWriter+readers*50)

	// Concurrent writers indexing Notes and Events while readers hammer FTS5, Graph, and Todo queries.
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := 0; i < filesPerWriter; i++ {
				rel := fmt.Sprintf("Notes/w%02d/note-%03d.md", workerID, i)
				body := []byte(fmt.Sprintf("# Worker %d Note %d\n\nConcurrent SQLite WAL load test [[Projects/Hub]].\n- [ ] Task %d-%d [category:: Load] [due:: 2026-12-31]\n", workerID, i, workerID, i))
				if err := mindFS.WriteFileAtomic(ctx, rel, body, ports.WriteScopeUser); err != nil {
					errCh <- err
					return
				}
				if _, err := indexer.IndexFile(ctx, rel); err != nil {
					errCh <- err
					return
				}
			}
		}(w)
	}

	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				if _, err := indexer.SearchFTS(ctx, "Concurrent SQLite", 10); err != nil {
					errCh <- err
					return
				}
				if _, err := indexer.GetIncomingLinks(ctx, "Projects/Hub.md"); err != nil {
					errCh <- err
					return
				}
				if _, err := indexer.QueryTodos(ctx, index.TodoFilter{Category: "Load"}); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent load failure: %v", err)
	}

	todos, err := indexer.QueryTodos(ctx, index.TodoFilter{Category: "Load"})
	if err != nil {
		t.Fatalf("final QueryTodos failed: %v", err)
	}
	wantTodos := writers * filesPerWriter
	if len(todos) != wantTodos {
		t.Fatalf("len(todos) = %d, want %d", len(todos), wantTodos)
	}

	incoming, err := indexer.GetIncomingLinks(ctx, "Projects/Hub.md")
	if err != nil || len(incoming) != wantTodos {
		t.Fatalf("len(incoming) = %d, want %d (err=%v)", len(incoming), wantTodos, err)
	}
}
