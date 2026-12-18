package bootstrap

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/adapters/system"
	"github.com/darin/braindump/internal/durability/wal"
	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/semantic"
	"github.com/darin/braindump/internal/testkit"
)

func TestSelectSemanticModel_RejectsTraversalAndUnknownModels(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	modelsDir := t.TempDir()
	// Even if a directory with a non-catalog name exists on disk, it must be rejected.
	unknownDir := filepath.Join(modelsDir, "custom-untrusted-model")
	if err := os.MkdirAll(unknownDir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"model.safetensors", "tokenizer.json", "config.json"} {
		if err := os.WriteFile(filepath.Join(unknownDir, f), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	ws := &WorkspaceService{
		search: newSearchDelegate(system.NewRealClock(), system.NewInProcessEventBus(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))),
	}
	ws.ConfigureSemanticModels(modelsDir, nil, nil)

	for _, badID := range []string{"../evil", "foo/bar", `foo\bar`, "custom-untrusted-model"} {
		if _, err := ws.SelectSemanticModel(ctx, badID); err == nil {
			t.Fatalf("expected SelectSemanticModel(%q) to fail, got nil", badID)
		}
	}
}

func TestImportLocalFiles_RejectsNonRegularAndOversizedFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws, _ := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, nil)
	tmp := t.TempDir()

	// 1. Directory must be rejected.
	subDir := filepath.Join(tmp, "subdir")
	if err := os.MkdirAll(subDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.ImportLocalFiles(ctx, []string{subDir}); err == nil {
		t.Fatal("expected ImportLocalFiles to reject directory")
	}

	// 2. Symlink must be rejected.
	target := filepath.Join(tmp, "real.png")
	if err := os.WriteFile(target, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(tmp, "link.png")
	if err := os.Symlink(target, linkPath); err == nil {
		if _, err := ws.ImportLocalFiles(ctx, []string{linkPath}); err == nil {
			t.Fatal("expected ImportLocalFiles to reject symlink")
		}
	}

	// 3. Oversized sparse file (> 100 MiB) must be rejected without reading into memory.
	bigFile := filepath.Join(tmp, "huge.bin")
	f, err := os.Create(bigFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate((100 << 20) + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := ws.ImportLocalFiles(ctx, []string{bigFile}); err == nil {
		t.Fatal("expected ImportLocalFiles to reject file > 100 MiB")
	}
}

type stubEmbeddingProvider struct {
	id string
}

func (s *stubEmbeddingProvider) ModelID() string { return s.id }
func (s *stubEmbeddingProvider) Dimensions() int { return 384 }
func (s *stubEmbeddingProvider) Embed(_ context.Context, _ string) ([]float32, error) {
	return nil, nil
}

var _ semantic.EmbeddingProvider = (*stubEmbeddingProvider)(nil)

func TestTriggerBackgroundEmbeddingSync_EmitsErrorAndLogsOnFailure(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	bus := testkit.NewInMemoryEventBus()
	var emittedStates []string
	unsub := bus.Subscribe("semantic:index", func(payload any) {
		if m, ok := payload.(map[string]any); ok {
			if st, ok := m["state"].(string); ok {
				emittedStates = append(emittedStates, st)
			}
		}
	})
	defer unsub()
	d := newSearchDelegate(system.NewRealClock(), bus, logger)
	d.embeddingProvider = &stubEmbeddingProvider{id: "test-model"}

	fs, err := localfs.NewSandboxedMindFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	missingRoot := filepath.Join(t.TempDir(), "does-not-exist")
	m := &mind.Mind{
		RootDir:  missingRoot,
		Manifest: mind.Manifest{MindID: "mind_err_test"},
		FS:       fs,
	}

	done := d.triggerBackgroundEmbeddingSync(m)
	if done == nil {
		t.Fatal("expected non-nil done channel")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for background embedding sync")
	}

	logs := logBuf.String()
	if !strings.Contains(logs, "mind_err_test") || !strings.Contains(logs, "test-model") {
		t.Fatalf("expected WARN log with mindId and modelId, got: %s", logs)
	}

	foundError := false
	for _, st := range emittedStates {
		if st == "error" {
			foundError = true
		}
	}
	if !foundError {
		t.Fatalf("expected semantic:index event with state=error, got states: %+v", emittedStates)
	}
}

func TestStopAssetPruner_WaitsForSchedulerGoroutine(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws, _ := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, nil)
	active, err := ws.mindSvc.OpenMind(ctx, ws.mindSvc.ActiveMind().RootDir)
	if err != nil {
		t.Fatal(err)
	}
	ws.syncAssetPruner(active)
	ws.stopAssetPruner()

	// After stopPruner returns, prunerWg.Wait() must return immediately (goroutine exited).
	waited := make(chan struct{})
	go func() {
		ws.assets.prunerWg.Wait()
		close(waited)
	}()
	select {
	case <-waited:
	case <-time.After(2 * time.Second):
		t.Fatal("expected prunerWg to be 0 after stopAssetPruner")
	}
}

func TestSearchDelegate_ConcurrentEnsureIndexerAndCloseAll_NoPanicOrDuplicateInit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	root := t.TempDir()
	fs, err := localfs.NewSandboxedMindFS(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "Notes/hello.md", []byte("# Hello\nWorld\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	m := &mind.Mind{
		RootDir:  root,
		Manifest: mind.Manifest{MindID: "mind_concurrent"},
		FS:       fs,
	}

	d := newSearchDelegate(system.NewRealClock(), testkit.NewInMemoryEventBus(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	defer func() { _ = d.closeAll() }()

	// Concurrent ensureIndexer + closeAll must not panic (nil map) or race,
	// and concurrent callers in the same epoch must receive the same *index.Indexer.
	const workers = 12
	var wg sync.WaitGroup
	ptrs := make([]any, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			idx, err := d.ensureIndexer(ctx, m)
			if err == nil {
				ptrs[slot] = idx
			}
		}(i)
	}
	wg.Wait()

	var first any
	for _, p := range ptrs {
		if p == nil {
			t.Fatal("expected non-nil indexer")
		}
		if first == nil {
			first = p
		} else if p != first {
			t.Fatalf("concurrent ensureIndexer returned distinct instances: %p vs %p", first, p)
		}
	}

	// Now interleave closeAll and ensureIndexer repeatedly.
	for round := 0; round < 5; round++ {
		var rwg sync.WaitGroup
		for i := 0; i < 6; i++ {
			rwg.Add(1)
			go func(idx int) {
				defer rwg.Done()
				if idx == 0 {
					_ = d.closeAll()
					return
				}
				_, _ = d.ensureIndexer(ctx, m)
			}(i)
		}
		rwg.Wait()
	}

	// Delegate must still be usable after closeAll (e.g., after SetMindsDir).
	if idx, err := d.ensureIndexer(ctx, m); err != nil || idx == nil {
		t.Fatalf("expected ensureIndexer to succeed after closeAll, got idx=%v err=%v", idx, err)
	}
}

func TestWorkspaceService_SwitchMindClosesPreviousIndexer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws, _ := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, nil)
	m1 := ws.mindSvc.ActiveMind().Manifest.MindID
	if _, err := ws.GetWorkspaceState(ctx); err != nil {
		t.Fatal(err)
	}
	m2, err := ws.CreateMind(ctx, "MindTwo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.SwitchMind(ctx, m2.ActiveMind.MindID); err != nil {
		t.Fatal(err)
	}

	ws.search.mu.Lock()
	_, m1Open := ws.search.indexers[m1]
	ws.search.mu.Unlock()
	if m1Open {
		t.Fatalf("expected SwitchMind to close previous mind %s indexer", m1)
	}
}

func TestSearchDelegate_EnsureIndexer_RecoversUncommittedWALBeforeIndexing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	root := t.TempDir()
	fs, err := localfs.NewSandboxedMindFS(root)
	if err != nil {
		t.Fatal(err)
	}
	clock := system.NewRealClock()
	journal, err := wal.NewJournal(fs, clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := journal.RecordBuffer(ctx, "Notes/CrashRecovered.md", []byte("# CrashRecovered\nRecoveredWALToken_999\n")); err != nil {
		t.Fatal(err)
	}

	m := &mind.Mind{
		RootDir:  root,
		Manifest: mind.Manifest{MindID: "mind_wal_recover"},
		FS:       fs,
	}
	d := newSearchDelegate(clock, testkit.NewInMemoryEventBus(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	defer func() { _ = d.closeAll() }()

	idx, err := d.ensureIndexer(ctx, m)
	if err != nil {
		t.Fatalf("ensureIndexer: %v", err)
	}
	raw, err := fs.ReadFile(ctx, "Notes/CrashRecovered.md")
	if err != nil {
		t.Fatalf("expected WAL entry replayed to disk, got %v", err)
	}
	if !strings.Contains(string(raw), "RecoveredWALToken_999") {
		t.Fatalf("unexpected recovered content: %s", string(raw))
	}
	hits, err := idx.SearchFTS(ctx, "RecoveredWALToken_999", 10)
	if err != nil || len(hits) == 0 {
		t.Fatalf("expected WAL-recovered note indexed in SQLite, hits=%+v err=%v", hits, err)
	}
}

func TestNewTrustedHTTPClient_UsesEnvironmentProxy(t *testing.T) {
	t.Parallel()
	client := newTrustedHTTPClient(5 * time.Second)
	tr, ok := client.Transport.(*http.Transport)
	if !ok || tr == nil {
		t.Fatalf("expected *http.Transport, got %T", client.Transport)
	}
	if tr.Proxy == nil {
		t.Fatal("expected trusted HTTP client to configure Proxy (http.ProxyFromEnvironment)")
	}
}

type stubFSWatcher struct {
	events chan index.WatchEvent
	errs   chan error
	closed bool
}

func newStubFSWatcher() *stubFSWatcher {
	return &stubFSWatcher{
		events: make(chan index.WatchEvent, 1),
		errs:   make(chan error, 1),
	}
}

func (s *stubFSWatcher) WatchRoot(string) error          { return nil }
func (s *stubFSWatcher) Events() <-chan index.WatchEvent { return s.events }
func (s *stubFSWatcher) Errors() <-chan error            { return s.errs }
func (s *stubFSWatcher) Close() error {
	if !s.closed {
		s.closed = true
		close(s.events)
		close(s.errs)
	}
	return nil
}

func TestSearchDelegate_EnsureIndexer_StartsAndClosesWatcherService(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	root := t.TempDir()
	fs, err := localfs.NewSandboxedMindFS(root)
	if err != nil {
		t.Fatal(err)
	}
	m := &mind.Mind{
		RootDir:  root,
		Manifest: mind.Manifest{MindID: "mind_watcher_test"},
		FS:       fs,
	}
	d := newSearchDelegate(system.NewRealClock(), testkit.NewInMemoryEventBus(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	stubW := newStubFSWatcher()
	d.watcherFactory = func() (index.FSWatcher, error) { return stubW, nil }
	defer func() { _ = d.closeAll() }()

	if _, err := d.ensureIndexer(ctx, m); err != nil {
		t.Fatalf("ensureIndexer: %v", err)
	}
	d.mu.Lock()
	w := d.watchers[m.Manifest.MindID]
	d.mu.Unlock()
	if w == nil {
		t.Fatal("expected WatcherService to be started for disk-backed Mind")
	}

	d.closeIndexer(m.Manifest.MindID)
	d.mu.Lock()
	wAfter := d.watchers[m.Manifest.MindID]
	d.mu.Unlock()
	if wAfter != nil {
		t.Fatal("expected WatcherService to be removed on closeIndexer")
	}
}

func TestSearchDelegate_GetSemanticSearchStatus_OnlyIndexingWhenEmbeddingStaleFiles(t *testing.T) {
	t.Parallel()
	d := newSearchDelegate(system.NewRealClock(), testkit.NewInMemoryEventBus(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	d.mu.Lock()
	d.embeddingProvider = &stubEmbeddingProvider{id: "test-model"}
	d.mu.Unlock()

	// While syncRunning is only checking index/staleness (syncEmbedding not yet true),
	// getSemanticSearchStatus must report Indexing=false so UI doesn't flash "Indexing" with no progress.
	d.syncMu.Lock()
	d.syncRunning = map[string]chan struct{}{"m1": make(chan struct{})}
	d.syncMu.Unlock()
	if st := d.getSemanticSearchStatus(); st.Indexing {
		t.Fatal("expected Indexing=false while checking for stale files")
	}

	// Once onProgress fires for actual stale files, Indexing=true.
	d.syncMu.Lock()
	if d.syncEmbedding == nil {
		d.syncEmbedding = make(map[string]bool)
	}
	d.syncEmbedding["m1"] = true
	d.syncMu.Unlock()
	if st := d.getSemanticSearchStatus(); !st.Indexing {
		t.Fatal("expected Indexing=true while embedding stale files")
	}
}

type blockingEmbeddingProvider struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingEmbeddingProvider) ModelID() string { return "blocking-embed-v1" }
func (b *blockingEmbeddingProvider) Dimensions() int { return 3 }
func (b *blockingEmbeddingProvider) Embed(_ context.Context, _ string) ([]float32, error) {
	b.once.Do(func() { close(b.entered) })
	<-b.release
	return []float32{0.1, 0.2, 0.3}, nil
}

func TestSearchDelegate_CloseBoundsBlockedEmbeddingSyncAndPreservesIndexResume(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	fs, err := localfs.NewSandboxedMindFS(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "notes/alpha.md", []byte("# Alpha\nFirst note.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "notes/beta.md", []byte("# Beta\nSecond note.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	m := &mind.Mind{
		RootDir:  root,
		Manifest: mind.Manifest{MindID: "mind_bounded_close"},
		FS:       fs,
	}

	d := newSearchDelegate(system.NewRealClock(), testkit.NewInMemoryEventBus(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	blocker := &blockingEmbeddingProvider{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	d.mu.Lock()
	d.embeddingProvider = blocker
	d.mu.Unlock()

	if _, err := d.ensureIndexer(ctx, m); err != nil {
		t.Fatal(err)
	}
	d.triggerBackgroundEmbeddingSync(m)

	select {
	case <-blocker.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for background embedding sync to start")
	}

	closeCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := d.closeAllContext(closeCtx); err != nil {
		t.Fatalf("closeAllContext returned error: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 600*time.Millisecond {
		t.Fatalf("expected closeAllContext to return promptly on bounded timeout, took %v", elapsed)
	}

	close(blocker.release)

	// Simulate next startup: reopen store/indexer and verify resume indexes all notes cleanly.
	d2 := newSearchDelegate(system.NewRealClock(), testkit.NewInMemoryEventBus(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	defer func() { _ = d2.closeAll() }()
	resumedProvider := &blockingEmbeddingProvider{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	close(resumedProvider.release)
	d2.mu.Lock()
	d2.embeddingProvider = resumedProvider
	d2.mu.Unlock()

	done := d2.triggerBackgroundEmbeddingSync(m)
	if done == nil {
		t.Fatal("expected triggerBackgroundEmbeddingSync to resume on startup")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for resumed embedding sync")
	}

	idx, err := d2.ensureIndexer(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	hits, err := idx.SearchSemantic(ctx, resumedProvider, "Alpha", 5)
	if err != nil || len(hits) == 0 {
		t.Fatalf("expected resumed semantic index to contain Alpha, hits=%+v err=%v", hits, err)
	}
}

type blockingListMindFS struct {
	ports.MindFS
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingListMindFS) ListFiles(ctx context.Context) ([]ports.FileEntry, error) {
	b.once.Do(func() { close(b.entered) })
	select {
	case <-b.release:
		return b.MindFS.ListFiles(ctx)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestSearchDelegate_CloseCancelsWarmupAndBoundsTeardown(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	baseFS := testkit.NewInMemoryMindFS()
	bfs := &blockingListMindFS{
		MindFS:  baseFS,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	m := &mind.Mind{
		RootDir:  "",
		Manifest: mind.Manifest{MindID: "mind_warmup_cancel"},
		FS:       bfs,
	}

	d := newSearchDelegate(system.NewRealClock(), testkit.NewInMemoryEventBus(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	d.warmupIndexer(m)

	select {
	case <-bfs.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for warmupIndexer to start")
	}

	closeCtx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := d.closeAllContext(closeCtx); err != nil {
		t.Fatalf("closeAllContext failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 600*time.Millisecond {
		t.Fatalf("expected closeAllContext to cancel warmupIndexer promptly, took %v", elapsed)
	}
}

type ctxAwareBlockingEmbeddingProvider struct {
	entered chan struct{}
	once    sync.Once
}

func (c *ctxAwareBlockingEmbeddingProvider) ModelID() string { return "ctx-blocking-embed-v1" }
func (c *ctxAwareBlockingEmbeddingProvider) Dimensions() int { return 3 }
func (c *ctxAwareBlockingEmbeddingProvider) Embed(ctx context.Context, _ string) ([]float32, error) {
	c.once.Do(func() { close(c.entered) })
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(10 * time.Millisecond):
		return []float32{0.1, 0.2, 0.3}, nil
	}
}

func TestSearchDelegate_ResumeIndexingResumesPausedSemanticSyncWithoutRemoteChanges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	if err := fs.WriteFileAtomic(ctx, "note1.md", []byte("# Note 1\n\nAlpha content.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "note2.md", []byte("# Note 2\n\nBeta content.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	m := &mind.Mind{
		RootDir:  "",
		Manifest: mind.Manifest{MindID: "mind_resume_paused_embed"},
		FS:       fs,
	}

	bus := testkit.NewInMemoryEventBus()
	d := newSearchDelegate(system.NewRealClock(), bus, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	defer d.closeAll()

	prov := &ctxAwareBlockingEmbeddingProvider{
		entered: make(chan struct{}),
	}
	d.setEmbeddingProvider(prov, m)

	select {
	case <-prov.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial background embedding to enter Embed")
	}

	// Simulate an auto-sync tick pausing indexing, completing with no remote changes, and resuming.
	d.pauseIndexing(m.Manifest.MindID)
	d.resumeIndexing(ctx, m, false)

	// Wait for the resumed background embedding sync to finish both files.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d.syncMu.Lock()
		running := d.syncRunning[m.Manifest.MindID]
		d.syncMu.Unlock()
		if running == nil {
			break
		}
		<-running
	}

	idx, err := d.ensureIndexer(ctx, m)
	if err != nil {
		t.Fatalf("ensureIndexer failed: %v", err)
	}
	hits, err := idx.SearchSemantic(ctx, prov, "Alpha", 5)
	if err != nil {
		t.Fatalf("SearchSemantic failed: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected resumed background embedding sync to index notes even when sync reported changed=false")
	}
}

func TestSearchDelegate_PauseIndexingDoesNotEmitIndexedState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	if err := fs.WriteFileAtomic(ctx, "note1.md", []byte("# Note 1\n\nAlpha content.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	m := &mind.Mind{
		RootDir:  "",
		Manifest: mind.Manifest{MindID: "mind_pause_keeps_indexing_state"},
		FS:       fs,
	}

	bus := testkit.NewInMemoryEventBus()
	var mu sync.Mutex
	var states []string
	unsub := bus.Subscribe("semantic:index", func(payload any) {
		if mp, ok := payload.(map[string]any); ok {
			if st, ok := mp["state"].(string); ok {
				mu.Lock()
				states = append(states, st)
				mu.Unlock()
			}
		}
	})
	defer unsub()

	d := newSearchDelegate(system.NewRealClock(), bus, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	defer d.closeAll()

	prov := &ctxAwareBlockingEmbeddingProvider{
		entered: make(chan struct{}),
	}
	d.setEmbeddingProvider(prov, m)

	select {
	case <-prov.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial background embedding to enter Embed")
	}

	d.pauseIndexing(m.Manifest.MindID)

	mu.Lock()
	pausedStates := append([]string(nil), states...)
	mu.Unlock()
	for _, st := range pausedStates {
		if st == "indexed" {
			t.Fatalf("expected pauseIndexing not to emit \"indexed\" state while paused, got %v", pausedStates)
		}
	}
	if st := d.getSemanticSearchStatus(); !st.Indexing {
		t.Fatalf("expected GetSemanticSearchStatus().Indexing == true while paused, got %+v", st)
	}

	d.resumeIndexing(ctx, m, false)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d.syncMu.Lock()
		running := d.syncRunning[m.Manifest.MindID]
		d.syncMu.Unlock()
		if running == nil {
			break
		}
		<-running
	}

	mu.Lock()
	finalStates := append([]string(nil), states...)
	mu.Unlock()
	if len(finalStates) == 0 || finalStates[len(finalStates)-1] != "indexed" {
		t.Fatalf("expected final state \"indexed\" after resume completes, got %v", finalStates)
	}
}

func TestSearchDelegate_ResyncsWhenTriggeredWhileRunningWithRefreshFalse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	if err := fs.WriteFileAtomic(ctx, "note1.md", []byte("# Note 1\n\nAlpha content.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	m := &mind.Mind{
		RootDir:  "",
		Manifest: mind.Manifest{MindID: "mind_resync_while_running"},
		FS:       fs,
	}

	d := newSearchDelegate(system.NewRealClock(), testkit.NewInMemoryEventBus(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	defer d.closeAll()

	prov := &ctxAwareBlockingEmbeddingProvider{
		entered: make(chan struct{}),
	}
	d.setEmbeddingProvider(prov, m)

	select {
	case <-prov.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial background embedding to enter Embed")
	}

	d.triggerBackgroundEmbeddingSyncWithOptions(m, false)
	d.syncMu.Lock()
	resync := d.syncResync[m.Manifest.MindID]
	d.syncMu.Unlock()
	if !resync {
		t.Fatal("expected syncResync to be set when triggerBackgroundEmbeddingSyncWithOptions(..., false) is called while already running")
	}
}

func TestSearchDelegate_ResumeIndexingSkipsClosedMind(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	if err := fs.WriteFileAtomic(ctx, "note1.md", []byte("# Note 1\n\nAlpha content.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	m := &mind.Mind{
		RootDir:  "",
		Manifest: mind.Manifest{MindID: "mind_closed_no_resurrect"},
		FS:       fs,
	}

	d := newSearchDelegate(system.NewRealClock(), testkit.NewInMemoryEventBus(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	defer d.closeAll()

	d.pauseIndexing(m.Manifest.MindID)
	d.closeIndexer(m.Manifest.MindID)
	d.resumeIndexing(ctx, m, true)

	if idx := d.getCachedIndexer(m.Manifest.MindID); idx != nil {
		t.Fatal("expected resumeIndexing not to resurrect indexer for a closed Mind")
	}
}

func TestSearchDelegate_TriggerWhileSyncPausedDefersUntilResume(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	if err := fs.WriteFileAtomic(ctx, "note1.md", []byte("# Note 1\n\nAlpha content.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	m := &mind.Mind{
		RootDir:  "",
		Manifest: mind.Manifest{MindID: "mind_trigger_while_paused"},
		FS:       fs,
	}

	bus := testkit.NewInMemoryEventBus()
	var mu sync.Mutex
	var states []string
	unsub := bus.Subscribe("semantic:index", func(payload any) {
		if mp, ok := payload.(map[string]any); ok {
			if st, ok := mp["state"].(string); ok {
				mu.Lock()
				states = append(states, st)
				mu.Unlock()
			}
		}
	})
	defer unsub()

	d := newSearchDelegate(system.NewRealClock(), bus, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	defer d.closeAll()

	prov := &ctxAwareBlockingEmbeddingProvider{
		entered: make(chan struct{}),
	}
	d.setEmbeddingProvider(prov, m)

	select {
	case <-prov.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial background embedding to enter Embed")
	}

	d.pauseIndexing(m.Manifest.MindID)

	if ch := d.triggerBackgroundEmbeddingSyncWithOptions(m, false); ch != nil {
		t.Fatal("expected triggerBackgroundEmbeddingSyncWithOptions to return nil while syncPaused is true")
	}
	d.syncMu.Lock()
	runningWhilePaused := d.syncRunning[m.Manifest.MindID]
	d.syncMu.Unlock()
	if runningWhilePaused != nil {
		t.Fatal("expected no background embedding sync to run while syncPaused is true")
	}

	d.resumeIndexing(ctx, m, false)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d.syncMu.Lock()
		running := d.syncRunning[m.Manifest.MindID]
		d.syncMu.Unlock()
		if running == nil {
			break
		}
		<-running
	}

	mu.Lock()
	finalStates := append([]string(nil), states...)
	mu.Unlock()
	if len(finalStates) == 0 || finalStates[len(finalStates)-1] != "indexed" {
		t.Fatalf("expected final state \"indexed\" after resume completes, got %v", finalStates)
	}
}

func TestSearchDelegate_SyncWatcherPauseDoesNotCancelEmbedding(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	if err := fs.WriteFileAtomic(ctx, "note1.md", []byte("# Note 1\n\nAlpha content.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	m := &mind.Mind{
		RootDir:  "",
		Manifest: mind.Manifest{MindID: "mind_sync_watcher_no_cancel"},
		FS:       fs,
	}

	d := newSearchDelegate(system.NewRealClock(), testkit.NewInMemoryEventBus(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	defer d.closeAll()

	prov := &ctxAwareBlockingEmbeddingProvider{
		entered: make(chan struct{}),
	}
	d.setEmbeddingProvider(prov, m)

	select {
	case <-prov.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial background embedding to enter Embed")
	}

	d.syncMu.Lock()
	initialRun := d.syncRunning[m.Manifest.MindID]
	d.syncMu.Unlock()
	if initialRun == nil {
		t.Fatal("expected initial background embedding run to be active")
	}

	// Pausing/resuming for a sync tick with no remote changes must not cancel the in-flight embedding run.
	d.pauseWatcherForSync(m.Manifest.MindID)
	d.syncMu.Lock()
	stillSameRun := d.syncRunning[m.Manifest.MindID]
	d.syncMu.Unlock()
	if stillSameRun != initialRun {
		t.Fatal("expected pauseWatcherForSync not to cancel or replace the in-flight embedding run")
	}
	d.resumeWatcherForSync(ctx, m, false)

	// Resuming with remote changes should mark syncResync without killing the current run.
	d.resumeWatcherForSync(ctx, m, true)
	d.syncMu.Lock()
	resyncSet := d.syncResync[m.Manifest.MindID]
	d.syncMu.Unlock()
	if !resyncSet {
		t.Fatal("expected resumeWatcherForSync(..., true) to set syncResync while embedding is running")
	}
}

var _ ports.MindFS = (ports.MindFS)(nil)
