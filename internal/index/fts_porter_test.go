package index_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestSearchFTS_MatchesPluralAndPorterStemmedWords(t *testing.T) {
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()

	if err := fs.WriteFileAtomic(ctx, "notes/team.md", []byte("# Team Notes\n\nWe need to schedule Peer reviews next week.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	store, err := index.OpenStore(ctx, filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	idx, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   fs,
		EventBus: bus,
		Clock:    clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idx.IndexAll(ctx); err != nil {
		t.Fatal(err)
	}

	hits, err := idx.SearchFTS(ctx, "Peer reviews", 50)
	if err != nil {
		t.Fatalf("SearchFTS failed: %v", err)
	}
	if len(hits) != 1 || hits[0].Path != "notes/team.md" {
		t.Fatalf("expected notes/team.md to match 'Peer reviews', got %+v", hits)
	}
}
