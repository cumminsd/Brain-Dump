//go:build regression

package regression_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestPhase1W1_MarkdownEdgeCasesAndCollisionRegression(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store, err := index.OpenStore(ctx, filepath.Join(t.TempDir(), "regression.sqlite"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	mindFS := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 16, 0, 0, 0, time.UTC))

	var alerts []index.DiagnosticAlert
	unsub := bus.Subscribe(index.TopicIndexDiagnostic, func(p any) {
		if a, ok := p.(index.DiagnosticAlert); ok {
			alerts = append(alerts, a)
		}
	})
	defer unsub()

	indexer, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   mindFS,
		Clock:    clock,
		EventBus: bus,
	})
	if err != nil {
		t.Fatalf("NewIndexer: %v", err)
	}

	// Regression 1: Nested 4-backtick outer fence wrapping 3-backtick inner fence,
	// todos inside blockquotes (SHOULD index) vs fenced code blocks (MUST NOT index),
	// Unicode & spaces in WikiLinks, duplicate identical Todo lines in one file,
	// parentheses in Wikipedia URLs, and trailing punctuation on bare URLs.
	trickyNote := `# Architecture & Unicode Notes

Link with spaces, unicode, heading, and alias: [[People/Renée O'Connor#Bio Notes|Renée]].

> - [ ] Todo inside blockquote must be indexed [category:: Legal] [due:: 2026-12-01]
- [ ] Duplicate todo text [category:: Ops]
- [ ] Duplicate todo text [category:: Ops]

See [Markdown Spec](https://en.wikipedia.org/wiki/Markdown_(markup)) and bare (https://example.com/docs/v1.0?mode=fast).

` + "````markdown" + `
Nested snippet quoting a 3-backtick Go block:
` + "```go" + `
// [[MustNotIndex/InnerFence]]
` + "```" + `
Still inside the 4-backtick outer block!
- [ ] Must NOT index todo after inner 3-backtick close [category:: Trap]
[[MustNotIndex/AfterInnerClose]]
` + "````" + `
`
	_ = mindFS.WriteFileAtomic(ctx, "People/Renée O'Connor.md", []byte("# Renée O'Connor\n"), ports.WriteScopeUser)
	_ = mindFS.WriteFileAtomic(ctx, "Notes/Tricky.md", []byte(trickyNote), ports.WriteScopeUser)

	// Regression 2: Same-second colliding events (YYYY-MM-DDTHH-mm-ss-<short-id>.md) + stray malformed file in events/.
	_ = mindFS.WriteFileAtomic(ctx, "events/2026-11-28T10-00-00-a1.md", []byte("---\ntype: event\nid: evt_a1\ntitle: First Collision\nlinks: [\"[[People/Renée O'Connor]]\"]\n---\n"), ports.WriteScopeEventEngine)
	_ = mindFS.WriteFileAtomic(ctx, "events/2026-11-28T10-00-00-b2.md", []byte("---\ntype: event\nid: evt_b2\ntitle: Second Collision\nlinks: [\"[[People/Renée O'Connor]]\"]\n---\n"), ports.WriteScopeEventEngine)
	_ = mindFS.WriteFileAtomic(ctx, "events/stray-unmanaged-note.md", []byte("# Stray File\n"), ports.WriteScopeEventEngine)

	if _, err := indexer.IndexAll(ctx); err != nil {
		t.Fatalf("IndexAll failed: %v", err)
	}

	// Stray file in events/ must emit explicit diagnostic alert rather than silently indexing as valid event.
	if len(alerts) != 1 || alerts[0].Path != "events/stray-unmanaged-note.md" {
		t.Fatalf("expected 1 diagnostic alert for stray file in events/, got %+v", alerts)
	}

	// Verify 4-backtick fence prevented Trap todo and inner links from leaking, while blockquote + duplicate todos succeeded!
	todos, err := indexer.QueryTodos(ctx, index.TodoFilter{SourcePath: "Notes/Tricky.md"})
	if err != nil {
		t.Fatalf("QueryTodos failed: %v", err)
	}
	if len(todos) != 3 {
		t.Fatalf("expected 3 todos (1 blockquote + 2 distinct duplicate occurrences), got %d: %+v", len(todos), todos)
	}
	if todos[1].TodoID == todos[2].TodoID {
		t.Fatalf("duplicate todo lines produced colliding TodoID %q", todos[1].TodoID)
	}

	outgoing, err := indexer.GetOutgoingLinks(ctx, "Notes/Tricky.md")
	if err != nil {
		t.Fatalf("GetOutgoingLinks: %v", err)
	}
	if len(outgoing) != 1 || outgoing[0].TargetPath != "People/Renée O'Connor.md" || !outgoing[0].TargetExists {
		t.Fatalf("unexpected outgoing links: %+v", outgoing)
	}

	extLinks, err := indexer.GetExternalLinks(ctx, "Notes/Tricky.md")
	if err != nil || len(extLinks) != 2 {
		t.Fatalf("expected 2 external links, got %+v (err=%v)", extLinks, err)
	}
	if extLinks[0].URL != "https://en.wikipedia.org/wiki/Markdown_(markup)" {
		t.Fatalf("parentheses URL truncated: %q", extLinks[0].URL)
	}
	if extLinks[1].URL != "https://example.com/docs/v1.0?mode=fast" {
		t.Fatalf("trailing punctuation not stripped cleanly: %q", extLinks[1].URL)
	}

	// Same-second colliding events must both appear in deterministic order.
	byDate, err := indexer.ListEventsByDate(ctx, "2026-11-28")
	if err != nil || len(byDate) != 2 || byDate[0].EventID != "evt_a1" || byDate[1].EventID != "evt_b2" {
		t.Fatalf("unexpected same-second ListEventsByDate order: %+v (err=%v)", byDate, err)
	}
	forNote, err := indexer.ListEventsForNote(ctx, "People/Renée O'Connor.md")
	if err != nil || len(forNote) != 2 || forNote[0].EventID != "evt_b2" || forNote[1].EventID != "evt_a1" {
		t.Fatalf("unexpected same-second ListEventsForNote order: %+v (err=%v)", forNote, err)
	}

	// FTS5 punctuation-heavy query must never fail with syntax error.
	if _, err := indexer.SearchFTS(ctx, `C++ "unclosed [category:: Ops] foo-bar/baz?`, 10); err != nil {
		t.Fatalf("SearchFTS failed on punctuation query: %v", err)
	}
}
