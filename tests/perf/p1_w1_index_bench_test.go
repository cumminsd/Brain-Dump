//go:build perf

package perf_test

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func BenchmarkParseMarkdown_ComplexEvent(b *testing.B) {
	payload := []byte(`---
type: event
id: evt_bench_01
created_at: 2026-11-28T14:30:00Z
title: Performance Benchmark Architecture Sync
links:
  - "[[Projects/Alpha]]"
  - "[[Projects/Beta]]"
tags: [perf, sqlite, fts5]
audio: "[[assets/audio/2026-11-28T14-30-00.opus]]"
---
# Performance Benchmark Architecture Sync

Reviewed [SQLite FTS5](https://www.sqlite.org/fts5.html) with [[People/Alice]] and ![[assets/pdfs/spec.pdf]].
- [ ] Optimize batch prepared statements [category:: Performance] [due:: 2026-12-05]
- [x] Benchmark zero-CGo SQLite queries [category:: Database] [due:: 2026-11-28]
`)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := index.ParseMarkdown("events/2026-11-28T14-30-00.md", payload); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSQLiteSearchFTSAndQueryTodos(b *testing.B) {
	ctx := context.Background()
	store, err := index.OpenStore(ctx, filepath.Join(b.TempDir(), "bench.sqlite"))
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()

	mindFS := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 16, 0, 0, 0, time.UTC))

	indexer, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   mindFS,
		Clock:    clock,
		EventBus: bus,
	})
	if err != nil {
		b.Fatal(err)
	}

	for i := 0; i < 500; i++ {
		notePath := fmt.Sprintf("Notes/Note-%04d.md", i)
		body := fmt.Sprintf("# Note %d\n\nDistributed consensus raft quorum token-%d [[Notes/Note-%04d]].\n- [ ] Task %d [category:: Infra] [due:: 2026-12-15]\n", i, i%25, (i+1)%500, i)
		_ = mindFS.WriteFileAtomic(ctx, notePath, []byte(body), ports.WriteScopeUser)
	}
	if _, err := indexer.IndexAll(ctx); err != nil {
		b.Fatal(err)
	}

	openOnly := false
	b.Run("SearchFTS", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			hits, err := indexer.SearchFTS(ctx, "distributed quorum", 20)
			if err != nil || len(hits) == 0 {
				b.Fatalf("hits=%d err=%v", len(hits), err)
			}
		}
	})

	b.Run("QueryTodos", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			todos, err := indexer.QueryTodos(ctx, index.TodoFilter{Completed: &openOnly, Category: "Infra"})
			if err != nil || len(todos) != 500 {
				b.Fatalf("todos=%d err=%v", len(todos), err)
			}
		}
	})
}

func TestPerf_QueryLatencyBudgetUnder25ms(t *testing.T) {
	ctx := context.Background()
	store, err := index.OpenStore(ctx, filepath.Join(t.TempDir(), "latency.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mindFS := testkit.NewInMemoryMindFS()
	indexer, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   mindFS,
		Clock:    testkit.NewFixedClock(time.Now()),
		EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 1000; i++ {
		_ = mindFS.WriteFileAtomic(ctx, fmt.Sprintf("Notes/N-%04d.md", i), []byte(fmt.Sprintf("# Note %d\n\nCryptography key rotation merkle tree.\n- [ ] Check %d [category:: Security] [due:: 2026-12-05]\n", i, i)), ports.WriteScopeUser)
	}
	if _, err := indexer.IndexAll(ctx); err != nil {
		t.Fatal(err)
	}

	startFTS := time.Now()
	hits, err := indexer.SearchFTS(ctx, "cryptography merkle", 25)
	ftsElapsed := time.Since(startFTS)
	if err != nil || len(hits) == 0 {
		t.Fatalf("SearchFTS failed: len=%d err=%v", len(hits), err)
	}
	if ftsElapsed > 25*time.Millisecond {
		t.Fatalf("SearchFTS took %v, exceeds 25ms latency budget", ftsElapsed)
	}

	openOnly := false
	startTodo := time.Now()
	todos, err := indexer.QueryTodos(ctx, index.TodoFilter{Completed: &openOnly, Category: "Security"})
	todoElapsed := time.Since(startTodo)
	if err != nil || len(todos) != 1000 {
		t.Fatalf("QueryTodos failed: len=%d err=%v", len(todos), err)
	}
	if todoElapsed > 25*time.Millisecond {
		t.Fatalf("QueryTodos took %v, exceeds 25ms latency budget", todoElapsed)
	}
}
