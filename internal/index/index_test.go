package index_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestParseMarkdown_SkipsFencedAndInlineCodeAndExtractsAllEntities(t *testing.T) {
	t.Parallel()

	eventMarkdown := `---
type: event
id: evt_01jdsh82k9
created_at: 2026-11-28T14:30:00-07:00
title: Q4 Architecture Sync
links:
  - "[[Projects/Project-Alpha]]"
  - "[[People/Sarah-Chen|Sarah]]"
tags:
  - architecture
  - q4-planning
audio: "[[assets/audio/2026-11-28T14-30-00.opus]]"
---

# Ignored Because Frontmatter Has Title

Discussed [Go CDK Docs](https://gocloud.dev/howto/blob/) and bare https://golang.org/doc/ for [[Projects/Project-Alpha#Storage|Alpha Storage]].

![Go Cloud Bookmark](https://gocloud.dev)

![[assets/pdfs/alpha-overview.pdf#page=2]]

Inline code spans like ` + "`[[Ignored/CodeLink]]`" + `, ` + "`![[assets/images/ignored.png]]`" + `, ` + "`https://ignored.example.com`" + `, and ` + "`#ignoredtag`" + ` must be skipped!

#security/encryption

- [ ] Finalize ` + "`[category:: RawCodeProp]`" + ` spec [category:: Security] [priority:: High] [due:: 2026-12-05]
- [x] Share S3 IAM policy template [category:: Engineering] [completed:: 2026-11-28]

` + "```markdown" + `
# Fake Heading Inside Fenced Block
[[Ignored/FencedWikiLink]]
![[assets/pdfs/ignored-fenced.pdf]]
[Fake URL](https://fenced.example.com)
![Fake Card](https://fenced-card.example.com)
#fencedtag
- [ ] Fake todo inside fenced code block [category:: Ghost] [due:: 2026-12-01]
` + "```" + `

~~~yaml
- [ ] Another fenced todo inside tildes [category:: Ghost]
[[Ignored/TildeLink]]
~~~
`

	doc, err := index.ParseMarkdown("events/2026-11-28T14-30-00.md", []byte(eventMarkdown))
	if err != nil {
		t.Fatalf("ParseMarkdown failed: %v", err)
	}

	if doc.Title != "Q4 Architecture Sync" {
		t.Fatalf("Title = %q, want %q", doc.Title, "Q4 Architecture Sync")
	}
	if doc.EventMeta == nil {
		t.Fatal("expected non-nil EventMeta")
	}
	if doc.EventMeta.EventID != "evt_01jdsh82k9" {
		t.Fatalf("EventID = %q, want evt_01jdsh82k9", doc.EventMeta.EventID)
	}
	if doc.EventMeta.EventDate != "2026-11-28" {
		t.Fatalf("EventDate = %q, want 2026-11-28", doc.EventMeta.EventDate)
	}
	if doc.EventMeta.AudioAssetPath != "assets/audio/2026-11-28T14-30-00.opus" {
		t.Fatalf("AudioAssetPath = %q, want assets/audio/2026-11-28T14-30-00.opus", doc.EventMeta.AudioAssetPath)
	}

	// Verify internal links: Projects/Project-Alpha.md, People/Sarah-Chen.md, assets/audio/..., assets/pdfs/alpha-overview.pdf
	wantTargets := map[string]bool{
		"Projects/Project-Alpha.md":             false,
		"People/Sarah-Chen.md":                  false,
		"assets/audio/2026-11-28T14-30-00.opus": false,
		"assets/pdfs/alpha-overview.pdf":        true,
	}
	foundTargets := make(map[string]bool)
	for _, l := range doc.Links {
		if l.TargetPath == "Ignored/CodeLink.md" || l.TargetPath == "Ignored/FencedWikiLink.md" || l.TargetPath == "Ignored/TildeLink.md" || l.TargetPath == "assets/images/ignored.png" || l.TargetPath == "assets/pdfs/ignored-fenced.pdf" {
			t.Fatalf("code span/block link leaked into parsed links: %+v", l)
		}
		foundTargets[l.TargetPath] = l.IsEmbed
	}
	for target, wantEmbed := range wantTargets {
		gotEmbed, ok := foundTargets[target]
		if !ok {
			t.Errorf("missing expected internal link target %q (got %+v)", target, doc.Links)
		} else if gotEmbed != wantEmbed {
			t.Errorf("target %q: IsEmbed = %v, want %v", target, gotEmbed, wantEmbed)
		}
	}

	// External links: gocloud.dev/howto/blob/ (inline), golang.org/doc/ (bare), gocloud.dev (bookmark card)
	if len(doc.ExternalLinks) != 3 {
		t.Fatalf("len(ExternalLinks) = %d, want 3: %+v", len(doc.ExternalLinks), doc.ExternalLinks)
	}
	bookmarkCards := 0
	for _, ext := range doc.ExternalLinks {
		if ext.Domain == "ignored.example.com" || ext.Domain == "fenced.example.com" || ext.Domain == "fenced-card.example.com" {
			t.Fatalf("code-wrapped external link leaked: %+v", ext)
		}
		if ext.IsBookmarkCard {
			bookmarkCards++
			if ext.Domain != "gocloud.dev" || ext.Label != "Go Cloud Bookmark" {
				t.Errorf("unexpected bookmark card: %+v", ext)
			}
		}
	}
	if bookmarkCards != 1 {
		t.Fatalf("bookmarkCards = %d, want 1", bookmarkCards)
	}

	// Todos: exactly 2 (fenced todos skipped, inline code inside todo body preserved!)
	if len(doc.Todos) != 2 {
		t.Fatalf("len(Todos) = %d, want 2: %+v", len(doc.Todos), doc.Todos)
	}
	todo0 := doc.Todos[0]
	if todo0.Completed || todo0.Category != "Security" || todo0.DueDate != "2026-12-05" {
		t.Fatalf("unexpected todo[0]: %+v", todo0)
	}
	if todo0.Body != "Finalize `[category:: RawCodeProp]` spec" {
		t.Fatalf("todo[0].Body = %q, want %q", todo0.Body, "Finalize `[category:: RawCodeProp]` spec")
	}
	if todo0.Properties["priority"] != "High" {
		t.Fatalf("todo[0] missing priority=High in Properties: %+v", todo0.Properties)
	}
	if todo0.TodoID == "" || todo0.LineFingerprint == "" {
		t.Fatalf("todo[0] missing TodoID or LineFingerprint: %+v", todo0)
	}

	todo1 := doc.Todos[1]
	if !todo1.Completed || todo1.Category != "Engineering" {
		t.Fatalf("unexpected todo[1]: %+v", todo1)
	}

	// Tags: architecture, q4-planning, security/encryption (no #ignoredtag or #fencedtag)
	tagSet := make(map[string]bool)
	for _, tg := range doc.Tags {
		tagSet[tg] = true
	}
	for _, wantTag := range []string{"architecture", "q4-planning", "security/encryption"} {
		if !tagSet[wantTag] {
			t.Errorf("missing expected tag %q in %v", wantTag, doc.Tags)
		}
	}
	for _, forbiddenTag := range []string{"ignoredtag", "fencedtag"} {
		if tagSet[forbiddenTag] {
			t.Errorf("forbidden code tag %q leaked into %v", forbiddenTag, doc.Tags)
		}
	}
}

func TestSQLiteIndexer_SchemaQueriesAndWatcher(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), ".braindump", "index.sqlite")

	store, err := index.OpenStore(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenStore failed: %v", err)
	}
	defer store.Close()

	// Verify only derived/rebuildable tables exist (no source-of-truth ledger/trash/history tables).
	requiredTables := []string{
		"files",
		"events",
		"links",
		"external_links",
		"todos",
		"file_tags",
		"files_fts",
	}
	for _, tbl := range requiredTables {
		var name string
		if err := store.DB().QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE name = ?`, tbl).Scan(&name); err != nil {
			t.Errorf("required SQLite table %q missing: %v", tbl, err)
		}
	}
	for _, removedTbl := range []string{"trash_items", "file_history", "sync_ledger"} {
		var name string
		if err := store.DB().QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE name = ?`, removedTbl).Scan(&name); err == nil {
			t.Errorf("unused table %q should not exist in index.sqlite", removedTbl)
		}
	}

	mindFS := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC))

	indexer, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   mindFS,
		Clock:    clock,
		EventBus: bus,
	})
	if err != nil {
		t.Fatalf("NewIndexer failed: %v", err)
	}

	// Seed Notes, Events, and Assets (1 referenced PDF, 1 referenced audio, 1 orphan image).
	_ = mindFS.WriteFileAtomic(ctx, "Projects/Project-Alpha.md", []byte(`# Project Alpha

Quantum storage design with [[People/Sarah-Chen]].

![[assets/pdfs/alpha-spec.pdf]]

- [ ] Review threat model [category:: Security] [due:: 2026-12-10]
`), ports.WriteScopeUser)

	_ = mindFS.WriteFileAtomic(ctx, "events/2026-11-28T09-00-00.md", []byte(`---
type: event
id: evt_morning
created_at: 2026-11-28T09:00:00-07:00
title: Morning Kickoff
links: ["[[Projects/Project-Alpha]]"]
audio: "[[assets/audio/2026-11-28T09-00-00.opus]]"
---
# Morning Kickoff
Discussed roadmap with [[Projects/Project-Alpha]].
- [ ] Draft Q1 OKRs [category:: Planning] [due:: 2026-12-01]
`), ports.WriteScopeEventEngine)

	_ = mindFS.WriteFileAtomic(ctx, "events/2026-11-28T14-30-00.md", []byte(`---
type: event
id: evt_afternoon
created_at: 2026-11-28T14:30:00-07:00
title: Afternoon Deep Dive
---
# Afternoon Deep Dive
Follow-up on [[Projects/Project-Alpha]] encryption.
- [x] Verify nonce uniqueness [category:: Security] [due:: 2026-11-28]
`), ports.WriteScopeEventEngine)

	_ = mindFS.WriteFileAtomic(ctx, "assets/pdfs/alpha-spec.pdf", []byte("%PDF-1.7"), ports.WriteScopeUser)
	_ = mindFS.WriteFileAtomic(ctx, "assets/audio/2026-11-28T09-00-00.opus", []byte("OggS"), ports.WriteScopeUser)
	_ = mindFS.WriteFileAtomic(ctx, "assets/images/orphan-sketch.png", []byte("PNG"), ports.WriteScopeUser)

	stats, err := indexer.IndexAll(ctx)
	if err != nil {
		t.Fatalf("IndexAll failed: %v", err)
	}
	if stats.NotesCount != 1 || stats.EventsCount != 2 || stats.AssetsCount != 3 {
		t.Fatalf("unexpected IndexStats: %+v", stats)
	}

	// 1. SearchFTS
	ftsHits, err := indexer.SearchFTS(ctx, "quantum storage", 10)
	if err != nil {
		t.Fatalf("SearchFTS failed: %v", err)
	}
	if len(ftsHits) != 1 || ftsHits[0].Path != "Projects/Project-Alpha.md" {
		t.Fatalf("unexpected SearchFTS hits: %+v", ftsHits)
	}

	// 2. Outgoing & Incoming links
	outgoing, err := indexer.GetOutgoingLinks(ctx, "Projects/Project-Alpha.md")
	if err != nil {
		t.Fatalf("GetOutgoingLinks failed: %v", err)
	}
	if len(outgoing) != 2 {
		t.Fatalf("len(outgoing) = %d, want 2: %+v", len(outgoing), outgoing)
	}

	incoming, err := indexer.GetIncomingLinks(ctx, "Projects/Project-Alpha")
	if err != nil {
		t.Fatalf("GetIncomingLinks failed: %v", err)
	}
	if len(incoming) < 2 {
		t.Fatalf("expected incoming links from both events, got %+v", incoming)
	}

	// 3. ListEventsByDate (oldest-first for Daily Notes)
	dailyEvents, err := indexer.ListEventsByDate(ctx, "2026-11-28")
	if err != nil {
		t.Fatalf("ListEventsByDate failed: %v", err)
	}
	if len(dailyEvents) != 2 || dailyEvents[0].EventID != "evt_morning" || dailyEvents[1].EventID != "evt_afternoon" {
		t.Fatalf("expected oldest-first Daily Note order [evt_morning, evt_afternoon], got %+v", dailyEvents)
	}

	// 4. ListEventsForNote (newest-first for ## Events footer, deduplicated!)
	noteEvents, err := indexer.ListEventsForNote(ctx, "Projects/Project-Alpha.md")
	if err != nil {
		t.Fatalf("ListEventsForNote failed: %v", err)
	}
	if len(noteEvents) != 2 || noteEvents[0].EventID != "evt_afternoon" || noteEvents[1].EventID != "evt_morning" {
		t.Fatalf("expected newest-first Note Events order [evt_afternoon, evt_morning], got %+v", noteEvents)
	}

	// 5. QueryTodos
	openOnly := false
	secTodos, err := indexer.QueryTodos(ctx, index.TodoFilter{
		Completed: &openOnly,
		Category:  "Security",
	})
	if err != nil {
		t.Fatalf("QueryTodos failed: %v", err)
	}
	if len(secTodos) != 1 || secTodos[0].Body != "Review threat model" {
		t.Fatalf("unexpected QueryTodos result: %+v", secTodos)
	}

	// 6. FindUnreferencedAssets
	orphans, err := indexer.FindUnreferencedAssets(ctx)
	if err != nil {
		t.Fatalf("FindUnreferencedAssets failed: %v", err)
	}
	if len(orphans) != 1 || orphans[0].Path != "assets/images/orphan-sketch.png" {
		t.Fatalf("expected only orphan-sketch.png unreferenced, got %+v", orphans)
	}

	// 7. Incremental Watcher via injectable ChannelWatcher
	fakeWatcher := index.NewChannelWatcher(16)
	deltas := make(chan index.IndexDelta, 8)
	unsub := bus.Subscribe(index.TopicIndexDelta, func(p any) {
		if d, ok := p.(index.IndexDelta); ok {
			deltas <- d
		}
	})
	defer unsub()

	watcherSvc, err := index.NewWatcherService(index.WatcherDeps{
		MindRootDir: "/virtual/mind",
		Indexer:     indexer,
		Watcher:     fakeWatcher,
		EventBus:    bus,
	})
	if err != nil {
		t.Fatalf("NewWatcherService failed: %v", err)
	}
	if err := watcherSvc.Start(ctx); err != nil {
		t.Fatalf("watcherSvc.Start failed: %v", err)
	}
	defer watcherSvc.Close()

	_ = mindFS.WriteFileAtomic(ctx, "People/Sarah-Chen.md", []byte("# Sarah Chen\n\nStaff security engineer.\n"), ports.WriteScopeUser)
	fakeWatcher.Send(index.WatchEvent{RelPath: "People/Sarah-Chen.md", Op: index.FSOpCreate})

	select {
	case d := <-deltas:
		if d.Path != "People/Sarah-Chen.md" || d.Action != index.DeltaUpserted {
			t.Fatalf("unexpected delta: %+v", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for incremental watcher delta event")
	}

	sarahHits, err := indexer.SearchFTS(ctx, "Sarah engineer", 5)
	if err != nil || len(sarahHits) != 1 {
		t.Fatalf("expected Sarah Chen indexed after watch event, got hits=%+v err=%v", sarahHits, err)
	}
}

func TestParseEventFilename(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		path   string
		wantOK bool
		wantD  string
	}{
		{name: "minute precision", path: "events/2026-11-29T16-45.md", wantOK: true, wantD: "2026-11-29"},
		{name: "second precision", path: "events/2026-11-29T16-45-12.md", wantOK: true, wantD: "2026-11-29"},
		{name: "minute with collision suffix", path: "events/2026-11-29T16-45-abc123.md", wantOK: true, wantD: "2026-11-29"},
		{name: "trailing dash rejected", path: "events/2026-11-29T16-45-.md", wantOK: false},
		{name: "invalid suffix char rejected", path: "events/2026-11-29T16-45-bad!id.md", wantOK: false},
		{name: "outside events rejected", path: "notes/2026-11-29T16-45.md", wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dateISO, occurredISO, ok := index.ParseEventFilename(tc.path)
			if ok != tc.wantOK {
				t.Fatalf("ParseEventFilename(%q) ok=%v, want %v", tc.path, ok, tc.wantOK)
			}
			if tc.wantOK && (dateISO != tc.wantD || occurredISO == "") {
				t.Fatalf("unexpected result: date=%q occurred=%q", dateISO, occurredISO)
			}
		})
	}
}

type fakeEmbedder struct {
	calls int
}

func (f *fakeEmbedder) ModelID() string { return "fake-embed-v1" }
func (f *fakeEmbedder) Dimensions() int { return 3 }
func (f *fakeEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	f.calls++
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "caching") || strings.Contains(lower, "sqlite"):
		return []float32{1, 0, 0}, nil
	case strings.Contains(lower, "gardening"):
		return []float32{0, 1, 0}, nil
	default:
		return []float32{0, 0, 1}, nil
	}
}

func TestIndexer_SyncEmbeddingsAndSearchSemantic(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	if err := fs.WriteFileAtomic(ctx, "Arch.md", []byte("# Architecture\nSQLite caching design.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "Garden.md", []byte("# Garden\nTomatoes and gardening tips.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	store, err := index.OpenStore(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	idx, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   fs,
		Clock:    testkit.NewFixedClock(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)),
		EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idx.IndexAll(ctx); err != nil {
		t.Fatal(err)
	}

	emb := &fakeEmbedder{}
	updated, err := idx.SyncEmbeddings(ctx, emb)
	if err != nil {
		t.Fatalf("SyncEmbeddings: %v", err)
	}
	if updated != 2 {
		t.Fatalf("expected 2 files embedded, got %d", updated)
	}
	firstCalls := emb.calls

	// Second SyncEmbeddings with unchanged sha256 must do zero embedding work.
	updated2, err := idx.SyncEmbeddings(ctx, emb)
	if err != nil {
		t.Fatalf("second SyncEmbeddings: %v", err)
	}
	if updated2 != 0 || emb.calls != firstCalls {
		t.Fatalf("expected cached embeddings (0 updates, %d calls), got %d updates, %d calls", firstCalls, updated2, emb.calls)
	}

	hits, err := idx.SearchSemantic(ctx, emb, "caching", 5)
	if err != nil {
		t.Fatalf("SearchSemantic: %v", err)
	}
	if len(hits) != 1 || hits[0].Path != "Arch.md" {
		t.Fatalf("expected only relevant Arch.md semantic hit (unrelated docs filtered), got %+v", hits)
	}
}

type fakeFSWatcherForLog struct {
	events chan index.WatchEvent
	errs   chan error
}

func (f *fakeFSWatcherForLog) WatchRoot(string) error          { return nil }
func (f *fakeFSWatcherForLog) Events() <-chan index.WatchEvent { return f.events }
func (f *fakeFSWatcherForLog) Errors() <-chan error            { return f.errs }
func (f *fakeFSWatcherForLog) Close() error                    { return nil }

type syncIndexLogBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncIndexLogBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncIndexLogBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestWatcherService_LogsWatcherAndIndexErrors(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	fs := testkit.NewInMemoryMindFS()
	store, err := index.OpenStore(ctx, filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	bus := testkit.NewInMemoryEventBus()
	idx, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   fs,
		Clock:    testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)),
		EventBus: bus,
	})
	if err != nil {
		t.Fatal(err)
	}

	w := &fakeFSWatcherForLog{
		events: make(chan index.WatchEvent, 4),
		errs:   make(chan error, 4),
	}
	var logOut syncIndexLogBuf
	ws, err := index.NewWatcherService(index.WatcherDeps{
		MindRootDir: "/mind/test",
		Indexer:     idx,
		Watcher:     w,
		EventBus:    bus,
		Logger:      slog.New(slog.NewJSONHandler(&logOut, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	errCh := make(chan any, 2)
	unsub := bus.Subscribe(index.TopicWatcherError, func(p any) { errCh <- p })
	defer unsub()

	if err := ws.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	w.errs <- errors.New("watch overflow")
	select {
	case <-errCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected TopicWatcherError")
	}

	logged := logOut.String()
	if !strings.Contains(logged, "watch overflow") || !strings.Contains(logged, "/mind/test") {
		t.Fatalf("expected structured log with mindId and err, got: %s", logged)
	}
}

func TestWatcherService_PauseDrainsEventsWithoutIndexingUntilResume(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	_ = fs.WriteFileAtomic(ctx, "Paused.md", []byte("# Paused\n"), ports.WriteScopeUser)
	_ = fs.WriteFileAtomic(ctx, "Resumed.md", []byte("# Resumed\n"), ports.WriteScopeUser)

	store, err := index.OpenStore(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	bus := testkit.NewInMemoryEventBus()
	idx, err := index.NewIndexer(index.IndexerDeps{
		MindFS:   fs,
		Store:    store,
		Clock:    testkit.NewFixedClock(time.Date(2026, 12, 14, 9, 45, 0, 0, time.UTC)),
		EventBus: bus,
	})
	if err != nil {
		t.Fatal(err)
	}
	w := index.NewChannelWatcher(8)
	ws, err := index.NewWatcherService(index.WatcherDeps{
		MindRootDir: "/mind/pause-test",
		Indexer:     idx,
		Watcher:     w,
		EventBus:    bus,
	})
	if err != nil {
		t.Fatal(err)
	}

	deltaCh := make(chan index.IndexDelta, 8)
	unsub := bus.Subscribe(index.TopicIndexDelta, func(p any) {
		if d, ok := p.(index.IndexDelta); ok {
			deltaCh <- d
		}
	})
	defer unsub()

	if err := ws.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	ws.Pause()
	w.Send(index.WatchEvent{RelPath: "Paused.md", Op: index.FSOpCreate})
	time.Sleep(25 * time.Millisecond)

	// Send a sentinel after Resume so we know the paused event was already drained.
	ws.Resume()
	w.Send(index.WatchEvent{RelPath: "Resumed.md", Op: index.FSOpCreate})

	select {
	case d := <-deltaCh:
		if d.Path != "Resumed.md" {
			t.Fatalf("expected only Resumed.md indexed, got %+v", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Resumed.md IndexDelta")
	}

	hits, err := idx.SearchFTS(ctx, "Paused", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 {
		t.Fatalf("expected Paused.md not to be indexed while watcher was paused, got %+v", hits)
	}
}

type statReadCountingFS struct {
	*testkit.InMemoryMindFS
	reads int
}

func (s *statReadCountingFS) Stat(ctx context.Context, relPath string) (ports.FileEntry, error) {
	entries, err := s.InMemoryMindFS.ListFiles(ctx)
	if err != nil {
		return ports.FileEntry{}, err
	}
	for _, e := range entries {
		if e.RelPath == relPath {
			return e, nil
		}
	}
	return ports.FileEntry{}, ports.ErrFileNotFound
}

func (s *statReadCountingFS) ReadFile(ctx context.Context, relPath string) ([]byte, error) {
	s.reads++
	return s.InMemoryMindFS.ReadFile(ctx, relPath)
}

func TestIndexer_IndexFileSkipsUnchangedMtimeAndSize(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC))
	sfs := &statReadCountingFS{InMemoryMindFS: testkit.NewInMemoryMindFSWithClock(clk)}
	if err := sfs.WriteFileAtomic(ctx, "Note.md", []byte("# Note\nHello\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	store, err := index.OpenStore(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	idx, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   sfs,
		Clock:    clk,
		EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}

	delta1, err := idx.IndexFile(ctx, "Note.md")
	if err != nil || delta1 == nil {
		t.Fatalf("first IndexFile failed: delta=%+v err=%v", delta1, err)
	}
	readsAfterFirst := sfs.reads

	// Second IndexFile (e.g., from FSNotifyWatcher 50ms after SaveNote) with identical mtime & size must skip reading/writing.
	delta2, err := idx.IndexFile(ctx, "Note.md")
	if err != nil {
		t.Fatalf("second IndexFile failed: %v", err)
	}
	if delta2 != nil {
		t.Fatalf("expected nil delta on unchanged IndexFile, got %+v", delta2)
	}
	if sfs.reads != readsAfterFirst {
		t.Fatalf("expected 0 extra ReadFile calls on unchanged IndexFile, got %d", sfs.reads-readsAfterFirst)
	}
}

func TestIndexer_SkipsOfficeLockFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 15, 13, 45, 0, 0, time.UTC))
	sfs := &statReadCountingFS{InMemoryMindFS: testkit.NewInMemoryMindFSWithClock(clk)}
	_ = sfs.WriteFileAtomic(ctx, "assets/powerpoint/~$Deck.pptx", []byte("locked"), ports.WriteScopeUser)

	store, err := index.OpenStore(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	idx, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   sfs,
		Clock:    clk,
		EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if delta, err := idx.IndexFile(ctx, "assets/powerpoint/~$Deck.pptx"); err != nil || delta != nil {
		t.Fatalf("expected nil delta and nil err for Office lock file, got delta=%+v err=%v", delta, err)
	}
	if sfs.reads != 0 {
		t.Fatalf("expected 0 ReadFile calls for Office lock file, got %d", sfs.reads)
	}
}

func TestSearchUnresolvedLinkTargets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC))
	memFS := testkit.NewInMemoryMindFSWithClock(clk)
	_ = memFS.WriteFileAtomic(ctx, "notes/existing.md", []byte("# Existing\n"), ports.WriteScopeUser)
	_ = memFS.WriteFileAtomic(ctx, "events/2026-12-16T09-00-00.md", []byte("---\ntype: event\nid: e1\ncreated_at: 2026-12-16T09:00:00Z\n---\n# Standup\n\nSee [[notes/existing]], [[Virtual Topic]], and ![[assets/images/pic.png]]\n"), ports.WriteScopeEventEngine)

	store, err := index.OpenStore(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	idx, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   memFS,
		Clock:    clk,
		EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idx.IndexFile(ctx, "notes/existing.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.IndexFile(ctx, "events/2026-12-16T09-00-00.md"); err != nil {
		t.Fatal(err)
	}

	all, err := idx.SearchUnresolvedLinkTargets(ctx, "", 50)
	if err != nil {
		t.Fatalf("SearchUnresolvedLinkTargets all: %v", err)
	}
	if len(all) != 1 || all[0] != "Virtual Topic.md" {
		t.Fatalf("expected [Virtual Topic.md], got %v", all)
	}

	filtered, err := idx.SearchUnresolvedLinkTargets(ctx, "topic", 50)
	if err != nil {
		t.Fatalf("SearchUnresolvedLinkTargets filtered: %v", err)
	}
	if len(filtered) != 1 || filtered[0] != "Virtual Topic.md" {
		t.Fatalf("expected [Virtual Topic.md] for 'topic', got %v", filtered)
	}

	none, err := idx.SearchUnresolvedLinkTargets(ctx, "missing", 50)
	if err != nil {
		t.Fatalf("SearchUnresolvedLinkTargets none: %v", err)
	}
	if len(none) != 0 {
		t.Fatalf("expected [], got %v", none)
	}
}

func TestIndexer_ListNotePathsAndUnresolvedLinkRefs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clk)
	if err := fs.WriteFileAtomic(ctx, "people/Keith.md", []byte("# Keith\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "events/2026-12-16T09-00-00.md", []byte("---\ntype: event\nid: e1\ncreated_at: 2026-12-16T09:00:00Z\n---\n# Standup\nMet [[Keith]] and [[people/Keith]]\n"), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "notes/Plan.md", []byte("# Plan\nAsk [[Keith]]\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	store, err := index.OpenStore(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	idx, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   fs,
		Clock:    clk,
		EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idx.IndexAll(ctx); err != nil {
		t.Fatalf("IndexAll: %v", err)
	}

	notePaths, err := idx.ListNotePaths(ctx)
	if err != nil {
		t.Fatalf("ListNotePaths: %v", err)
	}
	if len(notePaths) != 2 || notePaths[0] != "notes/Plan.md" || notePaths[1] != "people/Keith.md" {
		t.Fatalf("unexpected notePaths: %v", notePaths)
	}

	refs, err := idx.ListUnresolvedLinkRefs(ctx)
	if err != nil {
		t.Fatalf("ListUnresolvedLinkRefs: %v", err)
	}
	if len(refs) != 1 || refs[0].TargetPath != "Keith.md" || refs[0].Count != 2 {
		t.Fatalf("unexpected unresolved refs: %+v", refs)
	}
	if len(refs[0].SamplePaths) != 2 {
		t.Fatalf("expected 2 sample paths, got %+v", refs[0].SamplePaths)
	}
}
