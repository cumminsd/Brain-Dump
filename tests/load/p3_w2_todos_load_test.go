//go:build load

package load_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/todos"
)

func TestPhase3W2_Load_ConcurrentTogglesSameFileDifferentLines(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	svc, _ := todos.NewService(fs, clk, bus)

	const total = 40
	var sb strings.Builder
	for i := 0; i < total; i++ {
		fmt.Fprintf(&sb, "- [ ] Parallel item %02d [category:: Load]\n", i)
	}
	notePath := "notes/concurrent.md"
	if err := fs.WriteFileAtomic(ctx, notePath, []byte(sb.String()), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	parsed, err := todos.ParseDocument(notePath, []byte(sb.String()))
	if err != nil || len(parsed) != total {
		t.Fatalf("ParseDocument: %v len=%d", err, len(parsed))
	}

	var wg sync.WaitGroup
	errs := make([]error, total)
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			td := parsed[idx]
			_, errs[idx] = svc.ToggleTodo(ctx, todos.ToggleRequest{
				SourcePath:      notePath,
				TodoID:          td.TodoID,
				LineNumber:      td.LineNumber,
				LineFingerprint: td.LineFingerprint,
				Completed:       true,
			})
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
	}

	doneTodos, err := svc.QueryTodos(ctx, todos.QueryFilter{Completed: todos.FilterDone})
	if err != nil {
		t.Fatal(err)
	}
	if len(doneTodos) != total {
		t.Fatalf("expected %d completed todos, got %d", total, len(doneTodos))
	}
}

func TestPhase3W2_Load_ConcurrentSameLineConflictSafety(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	svc, _ := todos.NewService(fs, clk, bus)

	notePath := "notes/race-same-line.md"
	_ = fs.WriteFileAtomic(ctx, notePath, []byte("- [ ] Contested task [category:: Race]\n"), ports.WriteScopeUser)
	parsed, _ := todos.ParseDocument(notePath, []byte("- [ ] Contested task [category:: Race]\n"))
	target := parsed[0]

	const contenders = 32
	var wg sync.WaitGroup
	var succeeded atomic.Int32
	var conflicted atomic.Int32

	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.ToggleTodo(ctx, todos.ToggleRequest{
				SourcePath:      notePath,
				TodoID:          target.TodoID,
				LineNumber:      target.LineNumber,
				LineFingerprint: target.LineFingerprint,
				Completed:       true,
			})
			switch {
			case err == nil:
				succeeded.Add(1)
			case errors.Is(err, todos.ErrTodoConflict):
				conflicted.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	if succeeded.Load() != 1 || conflicted.Load() != contenders-1 {
		t.Fatalf("expected 1 success and %d conflicts, got success=%d conflict=%d", contenders-1, succeeded.Load(), conflicted.Load())
	}
}
