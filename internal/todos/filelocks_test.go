package todos

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestService_FileLocksEvictedAfterRelease(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	if err := fs.WriteFileAtomic(ctx, "notes/one.md", []byte("- [ ] Task A\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "notes/two.md", []byte("- [ ] Task B\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	svc, err := NewService(fs, clock, bus)
	if err != nil {
		t.Fatal(err)
	}

	items, err := svc.QueryTodos(ctx, QueryFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 todos, got %d", len(items))
	}

	for _, item := range items {
		if _, err := svc.ToggleTodo(ctx, ToggleRequest{
			SourcePath:      item.SourcePath,
			LineNumber:      item.LineNumber,
			LineFingerprint: item.LineFingerprint,
			Completed:       true,
		}); err != nil {
			t.Fatalf("ToggleTodo(%s): %v", item.SourcePath, err)
		}
	}

	svc.fileMu.Lock()
	remaining := len(svc.fileLocks)
	svc.fileMu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected fileLocks map to be evicted to 0 entries, got %d", remaining)
	}

	// Concurrent lockPath on the same path must keep the entry alive until all waiters finish.
	unlock1 := svc.lockPath("notes/one.md")
	entered2 := make(chan struct{})
	done2 := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		close(entered2)
		unlock2 := svc.lockPath("notes/one.md")
		close(done2)
		unlock2()
	}()
	<-entered2
	select {
	case <-done2:
		t.Fatal("second lockPath acquired while first was still held")
	case <-time.After(15 * time.Millisecond):
	}
	unlock1()
	wg.Wait()

	svc.fileMu.Lock()
	remaining = len(svc.fileLocks)
	svc.fileMu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected fileLocks map to be evicted to 0 after concurrent release, got %d", remaining)
	}
}
