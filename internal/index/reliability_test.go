package index_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

// countingFS reports a stable mtime for every file and counts ReadFile calls per path.
type countingFS struct {
	ports.MindFS
	mu    sync.Mutex
	reads map[string]int
	mtime time.Time
}

func newCountingFS() *countingFS {
	return &countingFS{
		MindFS: testkit.NewInMemoryMindFS(),
		reads:  map[string]int{},
		mtime:  time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC),
	}
}

func (c *countingFS) ReadFile(ctx context.Context, rel string) ([]byte, error) {
	c.mu.Lock()
	c.reads[rel]++
	c.mu.Unlock()
	return c.MindFS.ReadFile(ctx, rel)
}

func (c *countingFS) ListFiles(ctx context.Context) ([]ports.FileEntry, error) {
	entries, err := c.MindFS.ListFiles(ctx)
	for i := range entries {
		entries[i].ModTime = c.mtime
	}
	return entries, err
}

func (c *countingFS) Stat(ctx context.Context, relPath string) (ports.FileEntry, error) {
	if sfs, ok := c.MindFS.(interface {
		Stat(context.Context, string) (ports.FileEntry, error)
	}); ok {
		entry, err := sfs.Stat(ctx, relPath)
		if err == nil {
			entry.ModTime = c.mtime
		}
		return entry, err
	}
	return ports.FileEntry{}, ports.ErrFileNotFound
}

func (c *countingFS) totalReads() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, v := range c.reads {
		n += v
	}
	return n
}

func newIndexerFor(t *testing.T, fs ports.MindFS) (*index.Indexer, *index.Store) {
	t.Helper()
	ctx := context.Background()
	store, err := index.OpenStore(ctx, filepath.Join(t.TempDir(), ".braindump", "index.sqlite"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	idx, err := index.NewIndexer(index.IndexerDeps{
		Store: store, MindFS: fs, Clock: testkit.NewFixedClock(time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC)),
		EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatalf("NewIndexer: %v", err)
	}
	return idx, store
}

func TestStore_EventsAudioAssetIndexExists(t *testing.T) {
	t.Parallel()
	_, store := newIndexerFor(t, testkit.NewInMemoryMindFS())
	var name string
	err := store.DB().QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name='idx_events_audio'`).Scan(&name)
	if err != nil {
		t.Fatalf("idx_events_audio missing: %v", err)
	}
}

func TestIndexAll_SkipsUnchangedFilesUnlessForced(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := newCountingFS()
	_ = fs.WriteFileAtomic(ctx, "Notes/a.md", []byte("# A\nalpha body\n"), ports.WriteScopeUser)
	_ = fs.WriteFileAtomic(ctx, "Notes/b.md", []byte("# B\nbeta body\n"), ports.WriteScopeUser)
	idx, _ := newIndexerFor(t, fs)

	if _, err := idx.IndexAll(ctx); err != nil {
		t.Fatal(err)
	}
	first := fs.totalReads()
	if first == 0 {
		t.Fatal("first IndexAll should read files")
	}

	stats, err := idx.IndexAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := fs.totalReads(); got != first {
		t.Fatalf("unchanged IndexAll re-read %d files", got-first)
	}
	if stats.FilesSkipped != 2 || stats.FilesIndexed != 0 {
		t.Fatalf("stats = %+v, want 2 skipped / 0 indexed", stats)
	}

	// A size change is detected even though mtime is identical.
	_ = fs.WriteFileAtomic(ctx, "Notes/a.md", []byte("# A\nalpha body with more text\n"), ports.WriteScopeUser)
	stats, err = idx.IndexAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.FilesIndexed != 1 || stats.FilesSkipped != 1 {
		t.Fatalf("after edit stats = %+v, want 1 indexed / 1 skipped", stats)
	}
	hits, err := idx.SearchFTS(ctx, "more text", 5)
	if err != nil || len(hits) != 1 {
		t.Fatalf("edited file not re-indexed: hits=%v err=%v", hits, err)
	}

	before := fs.totalReads()
	stats, err = idx.IndexAllForce(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if fs.totalReads()-before != 2 || stats.FilesSkipped != 0 {
		t.Fatalf("force should re-read all files, reads=%d stats=%+v", fs.totalReads()-before, stats)
	}
}

func TestQueryTodos_ReturnsErrorOnCorruptPropertiesJSON(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	_ = fs.WriteFileAtomic(ctx, "Notes/t.md", []byte("# T\n- [ ] do it [category:: X]\n"), ports.WriteScopeUser)
	idx, store := newIndexerFor(t, fs)
	if _, err := idx.IndexAll(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`UPDATE todos SET properties_json = '{not json'`); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.QueryTodos(ctx, index.TodoFilter{}); err == nil {
		t.Fatal("expected error for corrupt properties_json, got nil")
	}
}

type streamingAssetFS struct {
	ports.MindFS
	opened int
}

func (s *streamingAssetFS) ReadFile(ctx context.Context, rel string) ([]byte, error) {
	if strings.HasPrefix(rel, "assets/") {
		return nil, errors.New("ReadFile must not load binary assets into memory")
	}
	return s.MindFS.ReadFile(ctx, rel)
}

func (s *streamingAssetFS) OpenReader(ctx context.Context, rel string) (io.ReadCloser, error) {
	s.opened++
	data, err := s.MindFS.ReadFile(ctx, rel)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func TestIndexer_AssetsAreStreamHashedViaOpenReader(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	inner := testkit.NewInMemoryMindFS()
	payload := bytes.Repeat([]byte{1, 2, 3}, 1000)
	_ = inner.WriteFileAtomic(ctx, "assets/images/p.png", payload, ports.WriteScopeUser)
	fs := &streamingAssetFS{MindFS: inner}
	idx, store := newIndexerFor(t, fs)

	if _, err := idx.IndexAll(ctx); err != nil {
		t.Fatalf("IndexAll: %v", err)
	}
	var size int64
	var sha string
	if err := store.DB().QueryRow(`SELECT size_bytes, sha256 FROM files WHERE path='assets/images/p.png'`).Scan(&size, &sha); err != nil {
		t.Fatal(err)
	}
	if size != int64(len(payload)) || len(sha) != 64 || fs.opened == 0 {
		t.Fatalf("size=%d sha=%q opened=%d", size, sha, fs.opened)
	}
}

func TestWatcherService_ConcurrentStartAndCloseIsRaceFree(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	idx, _ := newIndexerFor(t, testkit.NewInMemoryMindFS())
	for i := 0; i < 50; i++ {
		svc, err := index.NewWatcherService(index.WatcherDeps{
			MindRootDir: t.TempDir(), Indexer: idx, Watcher: index.NewChannelWatcher(4),
			EventBus: testkit.NewInMemoryEventBus(),
		})
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _ = svc.Start(ctx) }()
		go func() { defer wg.Done(); _ = svc.Close() }()
		wg.Wait()
		_ = svc.Close()
	}
}

func TestFSNotifyWatcher_DebouncesRapidWritesPerPath(t *testing.T) {
	root := t.TempDir()
	w, err := index.NewFSNotifyWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.WatchRoot(root); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(root, "burst.md")
	for i := 0; i < 20; i++ {
		if err := os.WriteFile(target, []byte(strings.Repeat("x", i+1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	count := 0
	deadline := time.After(600 * time.Millisecond)
loop:
	for {
		select {
		case ev := <-w.Events():
			if ev.RelPath == "burst.md" {
				count++
			}
		case <-deadline:
			break loop
		}
	}
	if count < 1 || count > 2 {
		t.Fatalf("got %d events for a 20-write burst, want 1 (or 2 at most)", count)
	}
}

func TestFSNotifyWatcher_SurfacesCatchUpErrors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission-based failure cannot be provoked as root")
	}
	root := t.TempDir()
	staging := t.TempDir()
	w, err := index.NewFSNotifyWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.WatchRoot(root); err != nil {
		t.Fatal(err)
	}

	locked := filepath.Join(staging, "newdir", "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	if err := os.Rename(filepath.Join(staging, "newdir"), filepath.Join(root, "newdir")); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-w.Errors():
		if err == nil {
			t.Fatal("nil error surfaced")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("catch-up walk failure was dropped silently")
	}
}

func TestIndexFile_PreservesModTimeAndSkipsOnSubsequentIndexAll(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := newCountingFS()
	_ = fs.WriteFileAtomic(ctx, "Notes/a.md", []byte("# A\nalpha body\n"), ports.WriteScopeUser)
	idx, _ := newIndexerFor(t, fs)

	if _, err := idx.IndexFile(ctx, "Notes/a.md"); err != nil {
		t.Fatalf("IndexFile: %v", err)
	}
	afterInc := fs.totalReads()
	if afterInc == 0 {
		t.Fatal("IndexFile should read the file once")
	}

	stats, err := idx.IndexAll(ctx)
	if err != nil {
		t.Fatalf("IndexAll: %v", err)
	}
	if stats.FilesSkipped != 1 || stats.FilesIndexed != 0 {
		t.Fatalf("expected IndexAll to skip incrementally indexed file, got stats=%+v", stats)
	}
	if got := fs.totalReads(); got != afterInc {
		t.Fatalf("IndexAll re-read %d files after IndexFile", got-afterInc)
	}
}

func TestStore_SchemaV2_ListIndexedFilesCategoryAndAliases(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	_ = fs.WriteFileAtomic(ctx, "Notes/alpha.md", []byte("---\naliases: [Alpha, ProjA]\n---\n# Alpha Note\nBody.\n"), ports.WriteScopeUser)
	_ = fs.WriteFileAtomic(ctx, "events/2026-11-28T09-00-00.md", []byte("---\ntype: event\ntitle: Sync Meeting\ncategory: meeting\ncreated_at: 2026-11-28T09:00:00Z\n---\n# Sync Meeting\nNotes.\n"), ports.WriteScopeEventEngine)

	idx, _ := newIndexerFor(t, fs)
	if _, err := idx.IndexAll(ctx); err != nil {
		t.Fatalf("IndexAll: %v", err)
	}
	recs, err := idx.ListIndexedFiles(ctx)
	if err != nil {
		t.Fatalf("ListIndexedFiles: %v", err)
	}
	byPath := make(map[string]index.FileRecord, len(recs))
	for _, r := range recs {
		byPath[r.Path] = r
	}
	alpha, ok := byPath["Notes/alpha.md"]
	if !ok {
		t.Fatalf("missing Notes/alpha.md in %+v", byPath)
	}
	if len(alpha.Aliases) != 2 || alpha.Aliases[0] != "Alpha" || alpha.Aliases[1] != "ProjA" {
		t.Fatalf("expected Aliases [Alpha ProjA], got %+v", alpha.Aliases)
	}
	ev, ok := byPath["events/2026-11-28T09-00-00.md"]
	if !ok {
		t.Fatalf("missing event in %+v", byPath)
	}
	if ev.Category != "meeting" {
		t.Fatalf("expected event Category=meeting, got %q", ev.Category)
	}
}
