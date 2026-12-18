package assets

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type fakeBufferProvider struct {
	buffers []DirtyBuffer
	err     error
}

func (f *fakeBufferProvider) DirtyBuffers(_ context.Context) ([]DirtyBuffer, error) {
	if f.err != nil {
		return nil, f.err
	}
	return append([]DirtyBuffer(nil), f.buffers...), nil
}

type fakeRecordingProvider struct {
	paths []string
	err   error
}

func (f *fakeRecordingProvider) ActiveRecordingPaths(_ context.Context) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	return append([]string(nil), f.paths...), nil
}

type fakeTicker struct {
	ch      chan time.Time
	stopped bool
	mu      sync.Mutex
}

func newFakeTicker() *fakeTicker {
	return &fakeTicker{ch: make(chan time.Time, 8)}
}

func (t *fakeTicker) C() <-chan time.Time { return t.ch }

func (t *fakeTicker) Stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopped = true
}

func (t *fakeTicker) isStopped() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stopped
}

func TestNewPruner_FailsFastOnNilDeps(t *testing.T) {
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	bufs := &fakeBufferProvider{}
	rec := &fakeRecordingProvider{}
	bus := testkit.NewInMemoryEventBus()

	if _, err := NewPruner(PrunerDeps{Clock: clock, Buffers: bufs, Recorder: rec, EventBus: bus}); !errors.Is(err, ErrNilMindFS) {
		t.Fatalf("want ErrNilMindFS, got %v", err)
	}
	if _, err := NewPruner(PrunerDeps{FS: fs, Buffers: bufs, Recorder: rec, EventBus: bus}); !errors.Is(err, ErrNilClock) {
		t.Fatalf("want ErrNilClock, got %v", err)
	}
	if _, err := NewPruner(PrunerDeps{FS: fs, Clock: clock, Recorder: rec, EventBus: bus}); !errors.Is(err, ErrNilBufferProvider) {
		t.Fatalf("want ErrNilBufferProvider, got %v", err)
	}
	if _, err := NewPruner(PrunerDeps{FS: fs, Clock: clock, Buffers: bufs, EventBus: bus}); !errors.Is(err, ErrNilRecordingProvider) {
		t.Fatalf("want ErrNilRecordingProvider, got %v", err)
	}
}

func TestPruneOnce_ProtectsReferencedAssetsAcrossAllSyntaxes(t *testing.T) {
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	bufs := &fakeBufferProvider{}
	rec := &fakeRecordingProvider{}
	bus := testkit.NewInMemoryEventBus()

	// Create 5 assets at T=10:00.
	assetsToCreate := []string{
		"assets/images/embed.png",
		"assets/pdfs/wikilink.pdf",
		"assets/word/mdlink.docx",
		"assets/audio/frontmatter.opus",
		"assets/other/orphan.zip",
	}
	for _, p := range assetsToCreate {
		if err := fs.WriteFileAtomic(ctx, p, []byte("data-"+p), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}

	// Reference 4 of them in Notes and Events.
	if err := fs.WriteFileAtomic(ctx, "notes/project.md", []byte(
		"# Project\n"+
			"![[assets/images/embed.png]]\n"+
			"See [[assets/pdfs/wikilink.pdf|Spec]]\n"+
			"And [doc](assets/word/mdlink.docx)\n",
	), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "events/2026-11-29T10-00-00.md", []byte(
		"---\ntype: event\naudio: assets/audio/frontmatter.opus\n---\nMeeting notes.\n",
	), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}

	// Advance past 30-minute grace window.
	clock.Advance(31 * time.Minute)

	pruner, err := NewPruner(PrunerDeps{
		FS: fs, Clock: clock, Buffers: bufs, Recorder: rec, EventBus: bus,
	})
	if err != nil {
		t.Fatal(err)
	}

	var events []PrunedEvent
	unsub := bus.Subscribe(TopicAssetsPruned, func(payload any) {
		if ev, ok := payload.(PrunedEvent); ok {
			events = append(events, ev)
		}
	})
	defer unsub()

	res, err := pruner.PruneOnce(ctx)
	if err != nil {
		t.Fatalf("PruneOnce: %v", err)
	}
	if res.ScannedAssets != 5 {
		t.Fatalf("ScannedAssets = %d, want 5", res.ScannedAssets)
	}
	if len(res.Trashed) != 1 || res.Trashed[0].OriginalPath != "assets/other/orphan.zip" {
		t.Fatalf("Trashed = %+v, want only assets/other/orphan.zip", res.Trashed)
	}
	if res.Trashed[0].TrashPath != ".braindump/trash/assets/other/orphan.zip" {
		t.Fatalf("TrashPath = %q", res.Trashed[0].TrashPath)
	}
	if !res.Trashed[0].PurgeAfter.Equal(res.Trashed[0].TrashedAt.Add(7 * 24 * time.Hour)) {
		t.Fatalf("PurgeAfter = %v, want TrashedAt + 7d (%v)", res.Trashed[0].PurgeAfter, res.Trashed[0].TrashedAt.Add(7*24*time.Hour))
	}

	// Verify referenced assets are still on disk.
	for _, p := range assetsToCreate[:4] {
		if _, err := fs.ReadFile(ctx, p); err != nil {
			t.Errorf("referenced asset %s was unexpectedly removed: %v", p, err)
		}
	}
	// Verify orphan moved to trash.
	if _, err := fs.ReadFile(ctx, "assets/other/orphan.zip"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected orphan removed from original path, got %v", err)
	}
	if data, err := fs.ReadFile(ctx, ".braindump/trash/assets/other/orphan.zip"); err != nil || string(data) != "data-assets/other/orphan.zip" {
		t.Fatalf("expected orphan in trash, got %q, %v", data, err)
	}
	if len(events) != 1 || len(events[0].Trashed) != 1 {
		t.Fatalf("expected 1 assets.pruned event, got %+v", events)
	}
}

func TestPruneOnce_SkipsCodeBlocksAndProtectsDirtyBuffersRecordingsAndGraceWindow(t *testing.T) {
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)

	// Old assets created at T=10:00.
	for _, p := range []string{
		"assets/images/in-code-block.png",
		"assets/images/in-dirty-buffer.png",
		"assets/audio/recording.opus",
	} {
		if err := fs.WriteFileAtomic(ctx, p, []byte("old"), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}

	// Note mentions in-code-block.png ONLY inside a fenced code block.
	if err := fs.WriteFileAtomic(ctx, "notes/code.md", []byte(
		"```markdown\n![[assets/images/in-code-block.png]]\n```\n",
	), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	// Advance 31 minutes, then create a fresh asset inside the 30-min grace window.
	clock.Advance(31 * time.Minute)
	if err := fs.WriteFileAtomic(ctx, "assets/images/fresh.png", []byte("fresh"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	bufs := &fakeBufferProvider{
		buffers: []DirtyBuffer{
			{RelPath: "notes/unsaved.md", Content: "Draft ![[assets/images/in-dirty-buffer.png]]"},
		},
	}
	rec := &fakeRecordingProvider{
		paths: []string{"assets/audio/recording.opus"},
	}
	pruner, err := NewPruner(PrunerDeps{
		FS: fs, Clock: clock, Buffers: bufs, Recorder: rec, EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := pruner.PruneOnce(ctx)
	if err != nil {
		t.Fatalf("PruneOnce: %v", err)
	}

	// Only in-code-block.png should be trashed; dirty-buffer, recording, and fresh are protected.
	if len(res.Trashed) != 1 || res.Trashed[0].OriginalPath != "assets/images/in-code-block.png" {
		t.Fatalf("Trashed = %+v, want only in-code-block.png", res.Trashed)
	}
	for _, kept := range []string{
		"assets/images/in-dirty-buffer.png",
		"assets/audio/recording.opus",
		"assets/images/fresh.png",
	} {
		if _, err := fs.ReadFile(ctx, kept); err != nil {
			t.Errorf("protected asset %s should remain, got %v", kept, err)
		}
	}
}

func TestPruneOnce_Stage2PurgesAfterSevenDays(t *testing.T) {
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	if err := fs.WriteFileAtomic(ctx, "assets/pdfs/old.pdf", []byte("pdf"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	clock.Advance(31 * time.Minute)

	pruner, err := NewPruner(PrunerDeps{
		FS:       fs,
		Clock:    clock,
		Buffers:  &fakeBufferProvider{},
		Recorder: &fakeRecordingProvider{},
		EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Stage 1: Trash.
	res1, err := pruner.PruneOnce(ctx)
	if err != nil || len(res1.Trashed) != 1 {
		t.Fatalf("Stage 1 failed: %+v, %v", res1, err)
	}

	// 6 days, 23 hours later: NOT expired yet.
	clock.Advance(7*24*time.Hour - time.Hour)
	res2, err := pruner.PruneOnce(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Purged) != 0 {
		t.Fatalf("expected 0 purged before 7 days, got %+v", res2.Purged)
	}
	if _, err := fs.ReadFile(ctx, ".braindump/trash/assets/pdfs/old.pdf"); err != nil {
		t.Fatalf("expected trashed file still present before 7 days: %v", err)
	}

	// 1 more hour -> exactly 7 days: Stage 2 purges it permanently.
	clock.Advance(time.Hour)
	res3, err := pruner.PruneOnce(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res3.Purged) != 1 || res3.Purged[0] != ".braindump/trash/assets/pdfs/old.pdf" {
		t.Fatalf("expected old.pdf purged at 7 days, got %+v", res3.Purged)
	}
	if _, err := fs.ReadFile(ctx, ".braindump/trash/assets/pdfs/old.pdf"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected purged file deleted from disk, got %v", err)
	}
}

func TestPruneOnce_FailsFastOnProviderErrorWithoutPruning(t *testing.T) {
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	if err := fs.WriteFileAtomic(ctx, "assets/images/safe.png", []byte("x"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	clock.Advance(31 * time.Minute)

	boom := errors.New("buffer store unavailable")
	pruner, err := NewPruner(PrunerDeps{
		FS:       fs,
		Clock:    clock,
		Buffers:  &fakeBufferProvider{err: boom},
		Recorder: &fakeRecordingProvider{},
		EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := pruner.PruneOnce(ctx); !errors.Is(err, boom) {
		t.Fatalf("expected %v, got %v", boom, err)
	}
	if _, err := fs.ReadFile(ctx, "assets/images/safe.png"); err != nil {
		t.Fatalf("asset must not be pruned on provider error: %v", err)
	}
}

func TestStartScheduler_RunsOnTicksAndStopsOnCancel(t *testing.T) {
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	if err := fs.WriteFileAtomic(context.Background(), "assets/other/tick.bin", []byte("bin"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	clock.Advance(31 * time.Minute)

	bus := testkit.NewInMemoryEventBus()
	prunedCh := make(chan PrunedEvent, 4)
	unsub := bus.Subscribe(TopicAssetsPruned, func(payload any) {
		if ev, ok := payload.(PrunedEvent); ok {
			prunedCh <- ev
		}
	})
	defer unsub()

	ft := newFakeTicker()
	pruner, err := NewPruner(PrunerDeps{
		FS:        fs,
		Clock:     clock,
		Buffers:   &fakeBufferProvider{},
		Recorder:  &fakeRecordingProvider{},
		EventBus:  bus,
		NewTicker: func(time.Duration) Ticker { return ft },
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := pruner.StartScheduler(context.Background(), 0); !errors.Is(err, ErrInvalidInterval) {
		t.Fatalf("expected ErrInvalidInterval for 0 interval, got %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- pruner.StartScheduler(ctx, time.Minute)
	}()

	// Trigger one tick and await deterministic EventBus notification (no time.Sleep polling).
	ft.ch <- clock.Now()
	select {
	case ev := <-prunedCh:
		if len(ev.Trashed) != 1 || ev.Trashed[0].OriginalPath != "assets/other/tick.bin" {
			t.Fatalf("unexpected pruned event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for TopicAssetsPruned from scheduler tick")
	}

	if _, err := fs.ReadFile(context.Background(), ".braindump/trash/assets/other/tick.bin"); err != nil {
		t.Fatalf("scheduler tick did not prune asset: %v", err)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("StartScheduler returned unexpected error on cancel: %v", err)
	}
	if !ft.isStopped() {
		t.Fatalf("expected ticker.Stop() to be called on cancel")
	}
}

func TestPruner_RejectsUntrustedTrashMetadataPathAndNilBus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)

	if _, err := NewPruner(PrunerDeps{
		FS:       fs,
		Clock:    clock,
		Buffers:  &fakeBufferProvider{},
		Recorder: &fakeRecordingProvider{},
	}); !errors.Is(err, ErrNilEventBus) {
		t.Fatalf("expected ErrNilEventBus, got %v", err)
	}

	// Seed a protected event and tamper with assets-pruner.json to point at events/.
	if err := fs.WriteFileAtomic(ctx, "events/2026-11-28T09-00-00.md", []byte("# Keep\n"), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}
	tampered := `{"version":1,"items":{"events/2026-11-28T09-00-00.md":{"trashPath":"events/2026-11-28T09-00-00.md","originalPath":"events/2026-11-28T09-00-00.md","purgeAfter":"2020-01-01T00:00:00Z"}}}`
	if err := fs.WriteFileAtomic(ctx, prunerMetaPath, []byte(tampered), ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}

	pruner, err := NewPruner(PrunerDeps{
		FS:       fs,
		Clock:    clock,
		Buffers:  &fakeBufferProvider{},
		Recorder: &fakeRecordingProvider{},
		EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pruner.PruneOnce(ctx); err == nil {
		t.Fatal("expected PruneOnce to reject untrusted trash metadata path")
	}
	if _, err := fs.ReadFile(ctx, "events/2026-11-28T09-00-00.md"); err != nil {
		t.Fatalf("protected event file should not have been deleted: %v", err)
	}
}

type fakeAssetIndexQuerier struct {
	unreferenced []index.FileRecord
	err          error
	calls        int
}

func (f *fakeAssetIndexQuerier) FindUnreferencedAssets(_ context.Context) ([]index.FileRecord, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.unreferenced, nil
}

type mdReadCountingFS struct {
	ports.MindFS
	mdReads int
}

func (c *mdReadCountingFS) ReadFile(ctx context.Context, relPath string) ([]byte, error) {
	if len(relPath) >= 3 && relPath[len(relPath)-3:] == ".md" {
		c.mdReads++
	}
	return c.MindFS.ReadFile(ctx, relPath)
}

func TestPruner_UsesSQLiteIndexQuerierWithoutScanningMarkdownFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	baseFS := testkit.NewInMemoryMindFSWithClock(clock)

	// Seed notes and assets.
	if err := baseFS.WriteFileAtomic(ctx, "notes/a.md", []byte("See ![[assets/images/used.png]]"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := baseFS.WriteFileAtomic(ctx, "assets/images/used.png", []byte("png"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := baseFS.WriteFileAtomic(ctx, "assets/images/orphan.png", []byte("png"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	// Advance past 30-min grace window.
	orphanMod := clock.Now().UTC()
	clock.Advance(45 * time.Minute)

	countingFS := &mdReadCountingFS{MindFS: baseFS}
	querier := &fakeAssetIndexQuerier{
		unreferenced: []index.FileRecord{
			{
				Path:          "assets/images/orphan.png",
				Kind:          index.KindAsset,
				AssetCategory: "images",
				MtimeUnixNs:   orphanMod.UnixNano(),
				SizeBytes:     3,
			},
		},
	}

	pruner, err := NewPruner(PrunerDeps{
		FS:           countingFS,
		Clock:        clock,
		Buffers:      &fakeBufferProvider{},
		Recorder:     &fakeRecordingProvider{},
		EventBus:     testkit.NewInMemoryEventBus(),
		IndexQuerier: querier,
	})
	if err != nil {
		t.Fatalf("NewPruner: %v", err)
	}

	res, err := pruner.PruneOnce(ctx)
	if err != nil {
		t.Fatalf("PruneOnce: %v", err)
	}
	if querier.calls != 1 {
		t.Fatalf("expected FindUnreferencedAssets called once, got %d", querier.calls)
	}
	if countingFS.mdReads != 0 {
		t.Fatalf("expected 0 markdown file reads when IndexQuerier is injected, got %d", countingFS.mdReads)
	}
	if len(res.Trashed) != 1 || res.Trashed[0].OriginalPath != "assets/images/orphan.png" {
		t.Fatalf("expected orphan.png trashed, got %+v", res.Trashed)
	}
}

type syncLogBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncLogBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncLogBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestPruner_LogsErrorsWithStructuredSlog(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	baseFS := testkit.NewInMemoryMindFSWithClock(clock)
	bus := testkit.NewInMemoryEventBus()
	tickCh := make(chan time.Time, 1)
	var logOut syncLogBuf

	pruner, err := NewPruner(PrunerDeps{
		FS:           baseFS,
		Clock:        clock,
		Buffers:      &fakeBufferProvider{},
		Recorder:     &fakeRecordingProvider{},
		EventBus:     bus,
		IndexQuerier: &fakeAssetIndexQuerier{err: errors.New("sqlite locked")},
		NewTicker:    func(time.Duration) Ticker { return &fakeTicker{ch: tickCh} },
		Logger:       slog.New(slog.NewJSONHandler(&logOut, nil)),
	})
	if err != nil {
		t.Fatalf("NewPruner: %v", err)
	}

	errCh := make(chan any, 1)
	unsub := bus.Subscribe(TopicAssetsPrunerError, func(p any) { errCh <- p })
	defer unsub()

	done := make(chan error, 1)
	go func() { done <- pruner.StartScheduler(ctx, time.Minute) }()
	tickCh <- clock.Now()

	select {
	case <-errCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected TopicAssetsPrunerError")
	}
	cancel()
	<-done

	if !strings.Contains(logOut.String(), "sqlite locked") {
		t.Fatalf("expected structured slog error, got: %s", logOut.String())
	}
}

func TestPruner_PauseBlocksPruneOnceUntilResume(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	baseFS := testkit.NewInMemoryMindFSWithClock(clock)

	if err := baseFS.WriteFileAtomic(ctx, "assets/images/orphan.png", []byte("png"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	clock.Advance(45 * time.Minute)

	pruner, err := NewPruner(PrunerDeps{
		FS:       baseFS,
		Clock:    clock,
		Buffers:  &fakeBufferProvider{},
		Recorder: &fakeRecordingProvider{},
		EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatalf("NewPruner: %v", err)
	}

	pruner.Pause()
	if !pruner.IsPaused() {
		t.Fatal("expected IsPaused() == true after Pause()")
	}
	resPaused, err := pruner.PruneOnce(ctx)
	if err != nil {
		t.Fatalf("PruneOnce while paused: %v", err)
	}
	if len(resPaused.Trashed) != 0 {
		t.Fatalf("expected 0 trashed assets while paused, got %+v", resPaused.Trashed)
	}
	if _, err := baseFS.ReadFile(ctx, "assets/images/orphan.png"); err != nil {
		t.Fatalf("expected orphan.png to remain untouched while paused: %v", err)
	}

	pruner.Resume()
	if pruner.IsPaused() {
		t.Fatal("expected IsPaused() == false after Resume()")
	}
	resResumed, err := pruner.PruneOnce(ctx)
	if err != nil {
		t.Fatalf("PruneOnce after resume: %v", err)
	}
	if len(resResumed.Trashed) != 1 {
		t.Fatalf("expected 1 trashed asset after resume, got %+v", resResumed.Trashed)
	}
}
