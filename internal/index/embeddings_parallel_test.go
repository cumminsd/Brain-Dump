package index_test

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type parallelCountingEmbedder struct {
	calls atomic.Int64
}

func (p *parallelCountingEmbedder) ModelID() string { return "parallel-test-v1" }
func (p *parallelCountingEmbedder) Dimensions() int { return 3 }
func (p *parallelCountingEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	return p.EmbedSequential(ctx, text)
}

func (p *parallelCountingEmbedder) EmbedSequential(ctx context.Context, text string) ([]float32, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	p.calls.Add(1)
	return []float32{0.6, 0.8, 0}, nil
}

func TestSyncEmbeddings_ParallelWorkersAndBatchedCommits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()

	const totalFiles = 60
	for i := 0; i < totalFiles; i++ {
		rel := fmt.Sprintf("notes/note-%03d.md", i)
		body := fmt.Sprintf("# Note %d\n\nParagraph about distributed indexing and search %d.\n", i, i)
		if err := fs.WriteFileAtomic(ctx, rel, []byte(body), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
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

	emb := &parallelCountingEmbedder{}
	updated, err := idx.SyncEmbeddings(ctx, emb)
	if err != nil {
		t.Fatalf("SyncEmbeddings failed: %v", err)
	}
	if updated != totalFiles {
		t.Fatalf("expected %d updated files, got %d", totalFiles, updated)
	}
	if got := emb.calls.Load(); got < totalFiles {
		t.Fatalf("expected at least %d embed calls, got %d", totalFiles, got)
	}

	// Second call should skip all unchanged files.
	before := emb.calls.Load()
	updated2, err := idx.SyncEmbeddings(ctx, emb)
	if err != nil {
		t.Fatalf("second SyncEmbeddings failed: %v", err)
	}
	if updated2 != 0 || emb.calls.Load() != before {
		t.Fatalf("expected 0 re-embeds on second pass, got updated=%d extraCalls=%d", updated2, emb.calls.Load()-before)
	}
}

func TestSyncEmbeddingsWithProgress_ReportsTotalAndCompleted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()

	const totalFiles = 30
	for i := 0; i < totalFiles; i++ {
		rel := fmt.Sprintf("notes/p-%03d.md", i)
		if err := fs.WriteFileAtomic(ctx, rel, []byte("# Title\nBody text\n"), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}

	store, err := index.OpenStore(ctx, filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	idx, err := index.NewIndexer(index.IndexerDeps{Store: store, MindFS: fs, EventBus: bus, Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idx.IndexAll(ctx); err != nil {
		t.Fatal(err)
	}

	type progressSnap struct{ completed, total int }
	var updates []progressSnap
	updated, err := idx.SyncEmbeddingsWithProgress(ctx, &parallelCountingEmbedder{}, func(completed, total int) {
		updates = append(updates, progressSnap{completed, total})
	})
	if err != nil {
		t.Fatalf("SyncEmbeddingsWithProgress failed: %v", err)
	}
	if updated != totalFiles {
		t.Fatalf("expected %d updated, got %d", totalFiles, updated)
	}
	if len(updates) < 2 {
		t.Fatalf("expected initial and completion progress updates, got %+v", updates)
	}
	if updates[0].completed != 0 || updates[0].total != totalFiles {
		t.Fatalf("expected initial (0, %d), got %+v", totalFiles, updates[0])
	}
	last := updates[len(updates)-1]
	if last.completed != totalFiles || last.total != totalFiles {
		t.Fatalf("expected final (%d, %d), got %+v", totalFiles, totalFiles, last)
	}

	// Add 10 more files and verify resume progress starts at (30, 40) and ends at (40, 40).
	const extraFiles = 10
	for i := totalFiles; i < totalFiles+extraFiles; i++ {
		rel := fmt.Sprintf("notes/p-%03d.md", i)
		if err := fs.WriteFileAtomic(ctx, rel, []byte("# Title\nExtra body\n"), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := idx.IndexAll(ctx); err != nil {
		t.Fatal(err)
	}
	var resumeUpdates []progressSnap
	updated2, err := idx.SyncEmbeddingsWithProgress(ctx, &parallelCountingEmbedder{}, func(completed, total int) {
		resumeUpdates = append(resumeUpdates, progressSnap{completed, total})
	})
	if err != nil {
		t.Fatalf("resume SyncEmbeddingsWithProgress failed: %v", err)
	}
	if updated2 != extraFiles {
		t.Fatalf("expected %d updated on resume, got %d", extraFiles, updated2)
	}
	if len(resumeUpdates) < 2 ||
		resumeUpdates[0].completed != totalFiles || resumeUpdates[0].total != totalFiles+extraFiles {
		t.Fatalf("expected initial resume (%d, %d), got %+v", totalFiles, totalFiles+extraFiles, resumeUpdates)
	}
	lastResume := resumeUpdates[len(resumeUpdates)-1]
	if lastResume.completed != totalFiles+extraFiles || lastResume.total != totalFiles+extraFiles {
		t.Fatalf("expected final resume (%d, %d), got %+v", totalFiles+extraFiles, totalFiles+extraFiles, lastResume)
	}
}
