package index_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"path/filepath"
	"strings"
	"sync"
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

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestSyncEmbeddingsWithProgress_LogsWarnOnReadFileError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()

	if err := fs.WriteFileAtomic(ctx, "notes/good.md", []byte("# Good\nValid body.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "notes/missing.md", []byte("# Missing\nWill be deleted.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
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
	// Remove file from FS after indexing so ReadFile fails during embedding sync.
	if err := fs.Remove(ctx, "notes/missing.md", ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	var logBuf syncBuffer
	idx.SetLogger(slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))

	updated, err := idx.SyncEmbeddingsWithProgress(ctx, &parallelCountingEmbedder{}, nil)
	if err != nil {
		t.Fatalf("SyncEmbeddingsWithProgress failed: %v", err)
	}
	if updated != 1 {
		t.Fatalf("expected 1 updated file, got %d", updated)
	}

	logged := logBuf.String()
	if !strings.Contains(logged, `"level":"WARN"`) ||
		!strings.Contains(logged, `"path":"notes/missing.md"`) ||
		!strings.Contains(logged, `"modelId":"parallel-test-v1"`) ||
		!strings.Contains(logged, `"error":`) {
		t.Fatalf("expected WARN log with path, modelId, and error; got:\n%s", logged)
	}

	// Nil logger must be safe and not panic.
	idx.SetLogger(nil)
}

func TestSearchSemantic_LogsWarnOnCorruptVector(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()

	if err := fs.WriteFileAtomic(ctx, "notes/good.md", []byte("# Good\nValid semantic note.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "notes/corrupt.md", []byte("# Corrupt\nCorrupt vector note.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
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
	emb := &parallelCountingEmbedder{}
	if _, err := idx.SyncEmbeddings(ctx, emb); err != nil {
		t.Fatal(err)
	}

	// Corrupt the stored vector blob (invalid length, not multiple of 4 bytes).
	if _, err := store.DB().ExecContext(ctx, `
		UPDATE file_embeddings SET vector = ? WHERE path = 'notes/corrupt.md' AND model_id = ?
	`, []byte{0x01, 0x02, 0x03}, emb.ModelID()); err != nil {
		t.Fatal(err)
	}

	var logBuf syncBuffer
	idx.SetLogger(slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))

	hits, err := idx.SearchSemantic(ctx, emb, "semantic note", 10)
	if err != nil {
		t.Fatalf("SearchSemantic failed: %v", err)
	}
	if len(hits) != 1 || hits[0].Path != "notes/good.md" {
		t.Fatalf("expected 1 valid hit for notes/good.md, got %+v", hits)
	}

	logged := logBuf.String()
	if !strings.Contains(logged, `"level":"WARN"`) ||
		!strings.Contains(logged, `"path":"notes/corrupt.md"`) ||
		!strings.Contains(logged, `"modelId":"parallel-test-v1"`) ||
		!strings.Contains(logged, `"error":`) {
		t.Fatalf("expected WARN log with path, modelId, and error; got:\n%s", logged)
	}
}

type failingEmbedder struct {
	failAfter atomic.Int64
	calls     atomic.Int64
	err       error
}

func (f *failingEmbedder) ModelID() string { return "failing-test-v1" }
func (f *failingEmbedder) Dimensions() int { return 3 }
func (f *failingEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	n := f.calls.Add(1)
	if n > f.failAfter.Load() {
		return nil, f.err
	}
	return []float32{0.6, 0.8, 0}, nil
}

func TestSyncEmbeddings_WorkerErrorPropagation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()

	for i := 0; i < 15; i++ {
		rel := fmt.Sprintf("notes/e-%02d.md", i)
		if err := fs.WriteFileAtomic(ctx, rel, []byte("# Title\nBody\n"), ports.WriteScopeUser); err != nil {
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

	wantErr := errors.New("boom embedder")
	emb := &failingEmbedder{err: wantErr}
	emb.failAfter.Store(3)

	_, err = idx.SyncEmbeddings(ctx, emb)
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected error %v, got %v", wantErr, err)
	}
}

type cancelOnCallEmbedder struct {
	calls  atomic.Int64
	cancel context.CancelFunc
	after  int64
}

func (c *cancelOnCallEmbedder) ModelID() string { return "cancel-test-v1" }
func (c *cancelOnCallEmbedder) Dimensions() int { return 3 }
func (c *cancelOnCallEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	if c.calls.Add(1) == c.after {
		c.cancel()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return []float32{0.6, 0.8, 0}, nil
}

func TestSyncEmbeddings_ExternalContextCancellation(t *testing.T) {
	t.Parallel()
	baseCtx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()

	for i := 0; i < 20; i++ {
		rel := fmt.Sprintf("notes/c-%02d.md", i)
		if err := fs.WriteFileAtomic(baseCtx, rel, []byte("# Title\nBody\n"), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}

	store, err := index.OpenStore(baseCtx, filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	idx, err := index.NewIndexer(index.IndexerDeps{Store: store, MindFS: fs, EventBus: bus, Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idx.IndexAll(baseCtx); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(baseCtx)
	defer cancel()
	emb := &cancelOnCallEmbedder{cancel: cancel, after: 4}

	_, err = idx.SyncEmbeddings(ctx, emb)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestSyncEmbeddings_FlushBatchErrorDrainsWorkers(t *testing.T) {
	t.Parallel()
	baseCtx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()

	// Create 25 files (> commitBatchSize=10) so flushBatch runs mid-stream.
	for i := 0; i < 25; i++ {
		rel := fmt.Sprintf("notes/d-%02d.md", i)
		if err := fs.WriteFileAtomic(baseCtx, rel, []byte("# Title\nBody\n"), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}

	store, err := index.OpenStore(baseCtx, filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	idx, err := index.NewIndexer(index.IndexerDeps{Store: store, MindFS: fs, EventBus: bus, Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idx.IndexAll(baseCtx); err != nil {
		t.Fatal(err)
	}

	// Cancel context after 12 embeds so flushBatch hits ctx.Err() while workers still have items,
	// verifying flushBatch error path cancels and drains results without hanging.
	ctx, cancel := context.WithCancel(baseCtx)
	defer cancel()
	emb := &cancelOnCallEmbedder{cancel: cancel, after: 12}

	done := make(chan error, 1)
	go func() {
		_, syncErr := idx.SyncEmbeddings(ctx, emb)
		done <- syncErr
	}()

	select {
	case syncErr := <-done:
		if syncErr == nil || (!errors.Is(syncErr, context.Canceled) && !strings.Contains(syncErr.Error(), "interrupted")) {
			t.Fatalf("expected context.Canceled or SQLite interrupted error, got %v", syncErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("SyncEmbeddings deadlocked draining workers after flushBatch error")
	}
}

type vectorMapEmbedder struct {
	queryVec []float32
	bySubstr map[string][]float32
}

func (v *vectorMapEmbedder) ModelID() string { return "cutoff-test-v1" }
func (v *vectorMapEmbedder) Dimensions() int { return 2 }
func (v *vectorMapEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	for substr, vec := range v.bySubstr {
		if strings.Contains(text, substr) {
			return vec, nil
		}
	}
	return v.queryVec, nil
}

func vecForCosine(cos float64) []float32 {
	sin := math.Sqrt(1 - cos*cos)
	return []float32{float32(cos), float32(sin)}
}

func TestSearchSemantic_RelevanceCutoffs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()

	notes := map[string]string{
		"notes/top.md":   "# Top\nkey_top\n",
		"notes/mid.md":   "# Mid\nkey_mid\n",
		"notes/low.md":   "# Low\nkey_low\n",
		"notes/below.md": "# Below\nkey_below\n",
	}
	for rel, body := range notes {
		if err := fs.WriteFileAtomic(ctx, rel, []byte(body), ports.WriteScopeUser); err != nil {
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

	// Case 1: 0.75 relative cutoff dominates when top score is 0.90 (0.90*0.75 = 0.675 > 0.36).
	embRel := &vectorMapEmbedder{
		queryVec: []float32{1, 0},
		bySubstr: map[string][]float32{
			"key_top":   vecForCosine(0.90),
			"key_mid":   vecForCosine(0.70), // >= 0.675 -> kept
			"key_low":   vecForCosine(0.60), // >= 0.36 but < 0.675 -> filtered out
			"key_below": vecForCosine(0.20), // < 0.36 -> filtered out
		},
	}
	if _, err := idx.SyncEmbeddings(ctx, embRel); err != nil {
		t.Fatal(err)
	}
	hits, err := idx.SearchSemantic(ctx, embRel, "query", 10)
	if err != nil {
		t.Fatalf("SearchSemantic Case 1: %v", err)
	}
	if len(hits) != 2 || hits[0].Path != "notes/top.md" || hits[1].Path != "notes/mid.md" {
		t.Fatalf("expected [notes/top.md, notes/mid.md] under 0.75 relative cutoff, got %+v", hits)
	}

	// Case 2: 0.36 absolute floor dominates when top score is 0.45 (0.45*0.75 = 0.3375 < 0.36).
	// Force re-embed using a new ModelID by wrapping or deleting embeddings.
	if _, err := store.DB().ExecContext(ctx, `DELETE FROM file_embeddings`); err != nil {
		t.Fatal(err)
	}
	embRel.bySubstr["key_top"] = vecForCosine(0.45)
	embRel.bySubstr["key_mid"] = vecForCosine(0.38)   // >= 0.36 -> kept
	embRel.bySubstr["key_low"] = vecForCosine(0.35)   // >= 0.3375 but < 0.36 -> filtered out
	embRel.bySubstr["key_below"] = vecForCosine(0.20) // < 0.36 -> filtered out
	if _, err := idx.SyncEmbeddings(ctx, embRel); err != nil {
		t.Fatal(err)
	}
	hits2, err := idx.SearchSemantic(ctx, embRel, "query", 10)
	if err != nil {
		t.Fatalf("SearchSemantic Case 2: %v", err)
	}
	if len(hits2) != 2 || hits2[0].Path != "notes/top.md" || hits2[1].Path != "notes/mid.md" {
		t.Fatalf("expected [notes/top.md, notes/mid.md] under 0.36 floor, got %+v", hits2)
	}

	// Case 3: All scores < 0.36 -> empty result.
	if _, err := store.DB().ExecContext(ctx, `DELETE FROM file_embeddings`); err != nil {
		t.Fatal(err)
	}
	embRel.bySubstr["key_top"] = vecForCosine(0.35)
	embRel.bySubstr["key_mid"] = vecForCosine(0.30)
	embRel.bySubstr["key_low"] = vecForCosine(0.25)
	embRel.bySubstr["key_below"] = vecForCosine(0.10)
	if _, err := idx.SyncEmbeddings(ctx, embRel); err != nil {
		t.Fatal(err)
	}
	hits3, err := idx.SearchSemantic(ctx, embRel, "query", 10)
	if err != nil {
		t.Fatalf("SearchSemantic Case 3: %v", err)
	}
	if len(hits3) != 0 {
		t.Fatalf("expected 0 hits when all scores < 0.36, got %+v", hits3)
	}
}

func TestSyncEmbeddingsWithProgress_HandlesEmptyAndUnreadableFilesWithoutStalling(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC))
	baseFS := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()

	for i := 0; i < 3; i++ {
		name := fmt.Sprintf("notes/doc-%d.md", i)
		if err := baseFS.WriteFileAtomic(ctx, name, []byte(fmt.Sprintf("# Doc %d\nBody content %d.\n", i, i)), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}
	// Empty/whitespace-only note (0 chunks)
	if err := baseFS.WriteFileAtomic(ctx, "notes/empty.md", []byte("   \n\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	// Note that will become unreadable during embedding
	if err := baseFS.WriteFileAtomic(ctx, "notes/vanished.md", []byte("# Vanished\nTemp.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	fs := &errOnReadFS{
		MindFS:  baseFS,
		failRel: "notes/vanished.md",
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
	fs.armed = true

	emb := &parallelCountingEmbedder{}
	var lastCompleted, lastTotal int
	if _, err := idx.SyncEmbeddingsWithProgress(ctx, emb, func(completed, total int) {
		lastCompleted = completed
		lastTotal = total
	}); err != nil {
		t.Fatalf("SyncEmbeddingsWithProgress failed: %v", err)
	}
	if lastTotal != 5 || lastCompleted != 5 {
		t.Fatalf("expected final progress 5/5, got %d/%d", lastCompleted, lastTotal)
	}

	// Second pass: empty.md must NOT remain stale (only vanished.md could be retried).
	fs.armed = false
	updated2, err := idx.SyncEmbeddings(ctx, emb)
	if err != nil {
		t.Fatalf("second SyncEmbeddings: %v", err)
	}
	if updated2 != 1 {
		t.Fatalf("expected only vanished.md (1 file) stale on second pass, got %d", updated2)
	}

	// SearchSemantic must skip sentinel rows cleanly.
	hits, err := idx.SearchSemantic(ctx, emb, "Body content", 10)
	if err != nil {
		t.Fatalf("SearchSemantic failed: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected semantic hits for normal docs")
	}
}

type errOnReadFS struct {
	ports.MindFS
	failRel string
	armed   bool
}

func (f *errOnReadFS) ReadFile(ctx context.Context, relPath string) ([]byte, error) {
	if f.armed && relPath == f.failRel {
		return nil, errors.New("simulated read error")
	}
	return f.MindFS.ReadFile(ctx, relPath)
}

func TestSyncEmbeddingsWithProgress_FlushesPartialBatchAndCapsGiantFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 8, 15, 30, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()

	for i := 0; i < 3; i++ {
		if err := fs.WriteFileAtomic(ctx, fmt.Sprintf("notes/fast-%d.md", i), []byte(fmt.Sprintf("# Fast %d\nQuick body %d.\n", i, i)), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}
	// Giant file with > 40 chunks
	var big strings.Builder
	for i := 0; i < 50; i++ {
		fmt.Fprintf(&big, "## Section %d\n%s\n\n", i, strings.Repeat("word ", 120))
	}
	if err := fs.WriteFileAtomic(ctx, "notes/giant.md", []byte(big.String()), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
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

	slowGate := make(chan struct{})
	fastDone := make(chan struct{})
	var fastOnce sync.Once
	emb := &gatedSequentialEmbedder{
		onEmbed: func(text string) {
			if strings.Contains(text, "Section 0") {
				<-slowGate
			}
		},
	}

	var mu sync.Mutex
	var progressHistory [][2]int
	syncDone := make(chan struct{})
	go func() {
		defer close(syncDone)
		_, _ = idx.SyncEmbeddingsWithProgress(ctx, emb, func(completed, total int) {
			mu.Lock()
			progressHistory = append(progressHistory, [2]int{completed, total})
			if completed >= 3 && completed < total {
				fastOnce.Do(func() { close(fastDone) })
			}
			mu.Unlock()
		})
	}()

	select {
	case <-fastDone:
		close(slowGate)
	case <-time.After(2 * time.Second):
		close(slowGate)
		<-syncDone
		mu.Lock()
		histCopy := append([][2]int(nil), progressHistory...)
		mu.Unlock()
		t.Fatalf("expected partial batch progress for fast files before giant file finished; got %+v", histCopy)
	}
	<-syncDone

	// Wait for giant file to finish and check chunk cap (<= 16 chunks for giant.md)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var giantChunks int
		if err := store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM file_embeddings WHERE path = 'notes/giant.md'`).Scan(&giantChunks); err == nil && giantChunks > 0 {
			if giantChunks > 16 {
				t.Fatalf("expected giant.md capped at <= 16 chunks, got %d", giantChunks)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for giant.md embeddings")
}

type gatedSequentialEmbedder struct {
	onEmbed func(text string)
}

func (g *gatedSequentialEmbedder) ModelID() string { return "gated-seq" }
func (g *gatedSequentialEmbedder) Dimensions() int { return 3 }
func (g *gatedSequentialEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	return g.EmbedSequential(ctx, text)
}
func (g *gatedSequentialEmbedder) EmbedSequential(ctx context.Context, text string) ([]float32, error) {
	if g.onEmbed != nil {
		g.onEmbed(text)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return []float32{1, 0, 0}, nil
}

func TestSyncEmbeddingsWithProgress_FlushesCompletedFilesOnCancel(t *testing.T) {
	t.Parallel()
	bg := context.Background()
	fs := testkit.NewInMemoryMindFS()
	for i := 0; i < 6; i++ {
		path := fmt.Sprintf("notes/n%02d.md", i)
		if err := fs.WriteFileAtomic(bg, path, []byte(fmt.Sprintf("# Note %d\n\nContent %d.\n", i, i)), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}
	clock := testkit.NewFixedClock(time.Date(2026, 12, 8, 15, 30, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	store, err := index.OpenStore(bg, filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	idx, err := index.NewIndexer(index.IndexerDeps{Store: store, MindFS: fs, EventBus: bus, Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idx.IndexAll(bg); err != nil {
		t.Fatal(err)
	}

	syncCtx, cancel := context.WithCancel(bg)
	defer cancel()

	var embedded int32
	emb := &gatedSequentialEmbedder{
		onEmbed: func(text string) {
			n := atomic.AddInt32(&embedded, 1)
			if n >= 3 {
				cancel()
			}
		},
	}

	_, err = idx.SyncEmbeddingsWithProgress(syncCtx, emb, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	var count int
	if qErr := store.DB().QueryRowContext(bg, `SELECT COUNT(DISTINCT path) FROM file_embeddings`).Scan(&count); qErr != nil {
		t.Fatal(qErr)
	}
	if count == 0 {
		t.Fatal("expected already-embedded files to be flushed to file_embeddings on cancellation instead of discarded")
	}
}
