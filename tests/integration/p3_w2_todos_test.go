//go:build integration

package integration_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/todos"
)

func TestPhase3W2_Integration_TodoRoundTripOnSandboxedMindFSAndSQLiteIndex(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()

	mindFS, err := localfs.NewSandboxedMindFS(root)
	if err != nil {
		t.Fatal(err)
	}
	clk := testkit.NewFixedClock(time.Date(2026, 11, 29, 15, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	noteRel := "notes/security-checklist.md"
	eventRel := "events/2026-11-29T14-00-00.md"

	if err := mindFS.WriteFileAtomic(ctx, noteRel, []byte("# Security\n- [ ] Audit KMS [category:: Security] [due:: 2026-12-05]\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := mindFS.WriteFileAtomic(ctx, eventRel, []byte("---\nevent_id: evt_sec\n---\n- [ ] Share audit notes [category:: Comms] [due:: 2026-12-01]\n"), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}

	svc, err := todos.NewService(mindFS, clk, bus)
	if err != nil {
		t.Fatal(err)
	}

	var received []todos.TodoUpdatedEvent
	unsub := bus.Subscribe(todos.TopicTodoUpdated, func(payload any) {
		if ev, ok := payload.(todos.TodoUpdatedEvent); ok {
			received = append(received, ev)
		}
	})
	defer unsub()

	openTodos, err := svc.QueryTodos(ctx, todos.QueryFilter{Completed: todos.FilterOpen})
	if err != nil {
		t.Fatalf("QueryTodos failed: %v", err)
	}
	if len(openTodos) != 2 {
		t.Fatalf("expected 2 open todos, got %d", len(openTodos))
	}

	// Toggle the event todo on real SandboxedMindFS (verifying WriteScopeEventEngine works)
	var evTodo todos.Todo
	for _, td := range openTodos {
		if td.SourcePath == eventRel {
			evTodo = td
		}
	}
	updated, err := svc.ToggleTodo(ctx, todos.ToggleRequest{
		SourcePath:      evTodo.SourcePath,
		TodoID:          evTodo.TodoID,
		LineNumber:      evTodo.LineNumber,
		LineFingerprint: evTodo.LineFingerprint,
		Completed:       true,
	})
	if err != nil {
		t.Fatalf("ToggleTodo on event failed: %v", err)
	}
	if !updated.Completed || updated.CompletedDate != "2026-11-29" {
		t.Fatalf("unexpected updated todo: %+v", updated)
	}

	// Verify real file on disk
	onDisk, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(eventRel)))
	if err != nil {
		t.Fatal(err)
	}
	expectedDisk := "---\nevent_id: evt_sec\n---\n- [x] Share audit notes [category:: Comms] [due:: 2026-12-01] [completed:: 2026-11-29]\n"
	if string(onDisk) != expectedDisk {
		t.Fatalf("disk mismatch:\ngot:  %q\nwant: %q", string(onDisk), expectedDisk)
	}

	// Verify SQLite Indexer stays in sync with todo IDs and fingerprints
	store, err := index.OpenStore(ctx, filepath.Join(root, ".braindump", "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	idx, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   mindFS,
		Clock:    clk,
		EventBus: bus,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idx.IndexAll(ctx); err != nil {
		t.Fatal(err)
	}
	done := true
	sqlTodos, err := idx.QueryTodos(ctx, index.TodoFilter{Completed: &done})
	if err != nil {
		t.Fatal(err)
	}
	if len(sqlTodos) != 1 || sqlTodos[0].TodoID != updated.TodoID || sqlTodos[0].LineFingerprint != updated.LineFingerprint {
		t.Fatalf("SQLite todo mismatch vs todos.Service: sql=%+v svc=%+v", sqlTodos, updated)
	}
	if len(received) != 1 || received[0].TodoID != updated.TodoID {
		t.Fatalf("expected 1 WindowEventBus event, got %+v", received)
	}
}
