package bootstrap_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/bootstrap"
	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
)

func newTestWorkspaceContainer(t *testing.T) *bootstrap.Container {
	t.Helper()
	ctx := context.Background()
	appDir := t.TempDir()
	cfg := config.AppConfig{
		AppDataDir:      appDir,
		DefaultMindsDir: appDir + "/Minds",
		LogLevel:        "info",
	}
	fsMap := make(map[string]ports.MindFS)
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 16, 0, 0, 0, time.UTC))
	container, err := bootstrap.BuildContainer(ctx, cfg, bootstrap.Dependencies{
		Clock:         clock,
		SecretStore:   testkit.NewFakeSecretStore(nil),
		EventBus:      testkit.NewInMemoryEventBus(),
		BrowserOpener: testkit.NewFakeBrowserOpener(),
		MindFSFactory: func(rootDir string) (ports.MindFS, error) {
			if existing, ok := fsMap[rootDir]; ok {
				return existing, nil
			}
			fs := testkit.NewInMemoryMindFS()
			fsMap[rootDir] = fs
			return fs, nil
		},
		MindScaffolder:     newFakeDirScaffolder(),
		MindRegistry:       &fakeRegistryStore{},
		GlobalSessionStore: session.NewInMemoryGlobalSessionStore(),
		WindowDriver: session.NewFakeNativeWindowDriver([]session.DisplayBounds{
			{ID: "primary", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
		}),
		WebPageFetcher: fakePageFetcher{},
	})
	if err != nil {
		t.Fatalf("BuildContainer failed: %v", err)
	}
	return container
}

func TestWorkspaceService_LifecycleNotesEventsTodosSearch(t *testing.T) {
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService
	if ws == nil {
		t.Fatal("expected WorkspaceService to be wired in Container")
	}

	// 1. Initial state: no Minds exist yet.
	state, err := ws.GetWorkspaceState(ctx)
	if err != nil {
		t.Fatalf("GetWorkspaceState: %v", err)
	}
	if state.ActiveMind != nil {
		t.Fatalf("expected nil ActiveMind initially, got %+v", state.ActiveMind)
	}

	// 2. Create a Mind and verify it becomes active.
	state, err = ws.CreateMind(ctx, "Personal")
	if err != nil {
		t.Fatalf("CreateMind: %v", err)
	}
	if state.ActiveMind == nil || state.ActiveMind.Name != "Personal" {
		t.Fatalf("expected Personal ActiveMind, got %+v", state.ActiveMind)
	}

	// 3. Create, read, save, and list notes.
	doc, err := ws.CreateNote(ctx, "projects/alpha.md")
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if doc.RelPath != "projects/alpha.md" {
		t.Fatalf("unexpected RelPath: %s", doc.RelPath)
	}

	updatedContent := "# Alpha\n- [ ] Ship Wails bridge [category:: work]\n"
	if err := ws.SaveNote(ctx, "projects/alpha.md", updatedContent); err != nil {
		t.Fatalf("SaveNote: %v", err)
	}

	readBack, err := ws.ReadNote(ctx, "projects/alpha.md")
	if err != nil {
		t.Fatalf("ReadNote: %v", err)
	}
	if readBack.Content != updatedContent {
		t.Fatalf("ReadNote mismatch: got %q, want %q", readBack.Content, updatedContent)
	}

	files, err := ws.ListFiles(ctx)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	foundNote := false
	foundEvents := false
	for _, f := range files {
		if f.Path == "projects/alpha.md" {
			foundNote = true
		}
		if f.Path == "events" && f.IsProtectedEvents {
			foundEvents = true
		}
		if strings.HasPrefix(f.Path, ".braindump") {
			t.Fatalf("unexpected internal .braindump entry in ListFiles: %s", f.Path)
		}
	}
	if !foundNote {
		t.Fatalf("expected projects/alpha.md in ListFiles, got %+v", files)
	}
	if !foundEvents {
		t.Fatalf("expected protected events folder in ListFiles, got %+v", files)
	}

	// 4. QuickCapture creates an event and compiles into DailyNote.
	ev, err := ws.QuickCapture(ctx, "Kickoff meeting with [[projects/alpha]]", []string{"projects/alpha.md"})
	if err != nil {
		t.Fatalf("QuickCapture: %v", err)
	}
	if !strings.HasPrefix(ev.RelPath, "events/") {
		t.Fatalf("expected event in events/, got %s", ev.RelPath)
	}

	daily, err := ws.GetDailyNote(ctx, "2026-11-29")
	if err != nil {
		t.Fatalf("GetDailyNote: %v", err)
	}
	if len(daily.Cards) != 1 {
		t.Fatalf("expected 1 event in DailyNote, got %d", len(daily.Cards))
	}

	// 5. ListTodos and ToggleTodo mutate the underlying Markdown line.
	todoItems, err := ws.ListTodos(ctx, "open")
	if err != nil {
		t.Fatalf("ListTodos: %v", err)
	}
	if len(todoItems) != 1 {
		t.Fatalf("expected 1 open todo, got %d", len(todoItems))
	}
	toggled, err := ws.ToggleTodo(ctx, todoItems[0].SourcePath, todoItems[0].LineNumber, todoItems[0].LineFingerprint, true)
	if err != nil {
		t.Fatalf("ToggleTodo: %v", err)
	}
	if !toggled.Completed {
		t.Fatalf("expected todo to be completed after ToggleTodo")
	}

	// 6. SearchNotes finds matching note by content.
	hits, err := ws.SearchNotes(ctx, "Wails bridge")
	if err != nil {
		t.Fatalf("SearchNotes: %v", err)
	}
	if len(hits) == 0 || hits[0].Path != "projects/alpha.md" {
		t.Fatalf("expected projects/alpha.md in SearchNotes, got %+v", hits)
	}

	// 7. ResolveWikiLink resolves exact path, stem, and frontmatter aliases.
	if _, err := ws.CreateNote(ctx, "people/Jarad Duersch.md"); err != nil {
		t.Fatalf("CreateNote Jarad: %v", err)
	}
	if err := ws.SaveNote(ctx, "people/Jarad Duersch.md", "---\naliases:\n  - Jarad\n---\n\n# Jarad Duersch\n"); err != nil {
		t.Fatalf("SaveNote Jarad: %v", err)
	}
	resolvedAlias, err := ws.ResolveWikiLink(ctx, "Jarad")
	if err != nil {
		t.Fatalf("ResolveWikiLink alias: %v", err)
	}
	if resolvedAlias != "people/Jarad Duersch.md" {
		t.Fatalf("expected people/Jarad Duersch.md, got %q", resolvedAlias)
	}
	resolvedStem, err := ws.ResolveWikiLink(ctx, "alpha")
	if err != nil {
		t.Fatalf("ResolveWikiLink stem: %v", err)
	}
	if resolvedStem != "projects/alpha.md" {
		t.Fatalf("expected projects/alpha.md, got %q", resolvedStem)
	}

	// ListFiles should expose frontmatter aliases for autocomplete.
	filesWithAliases, err := ws.ListFiles(ctx)
	if err != nil {
		t.Fatalf("ListFiles after alias save: %v", err)
	}
	foundJaradAlias := false
	for _, f := range filesWithAliases {
		if f.Path == "people/Jarad Duersch.md" && len(f.Aliases) == 1 && f.Aliases[0] == "Jarad" {
			foundJaradAlias = true
		}
	}
	if !foundJaradAlias {
		t.Fatalf("expected people/Jarad Duersch.md with Aliases=[Jarad] in ListFiles, got %+v", filesWithAliases)
	}
}

func TestWorkspaceService_SecurityGuardsAndValidation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService

	// CreateMind rejects traversal / empty names.
	for _, badName := range []string{"", "   ", ".", "..", "a..b"} {
		if _, err := ws.CreateMind(ctx, badName); err == nil {
			t.Fatalf("expected CreateMind(%q) to fail", badName)
		}
	}

	if _, err := ws.CreateMind(ctx, "Work"); err != nil {
		t.Fatalf("CreateMind(Work): %v", err)
	}

	// Reject .braindump/ and .. traversal across ReadNote, CreateNote, SaveNote, RenameNote, DeleteNote.
	forbidden := []string{".braindump/mind.json", ".braindump/index.sqlite", "../escape.md", "notes/../../escape.md", "image.png"}
	for _, p := range forbidden {
		if _, err := ws.ReadNote(ctx, p); err == nil {
			t.Fatalf("expected ReadNote(%q) to fail", p)
		}
		if _, err := ws.CreateNote(ctx, p); err == nil {
			t.Fatalf("expected CreateNote(%q) to fail", p)
		}
		if err := ws.SaveNote(ctx, p, "evil"); err == nil {
			t.Fatalf("expected SaveNote(%q) to fail", p)
		}
		if err := ws.DeleteNote(ctx, p); err == nil {
			t.Fatalf("expected DeleteNote(%q) to fail", p)
		}
	}

	// Guarded events/ lockbox: CreateNote, non-existent SaveNote, DeleteNote, and RescheduleEvent outside events/ must fail.
	if _, err := ws.CreateNote(ctx, "events/2026-11-29T10-00.md"); err == nil {
		t.Fatal("expected CreateNote in events/ to fail")
	}
	if err := ws.SaveNote(ctx, "events/2026-11-29T10-00.md", "# Fake"); err == nil {
		t.Fatal("expected SaveNote for non-existent event to fail")
	}
	ev, err := ws.QuickCapture(ctx, "Standup", nil)
	if err != nil {
		t.Fatalf("QuickCapture: %v", err)
	}
	if err := ws.DeleteNote(ctx, ev.RelPath); err == nil {
		t.Fatal("expected DeleteNote on event to fail")
	}
	if _, err := ws.RescheduleEvent(ctx, "notes/not-an-event.md", "2026-11-29T11:00:00Z"); err == nil {
		t.Fatal("expected RescheduleEvent outside events/ to fail")
	}

	// Constructor fail-fast check.
	if _, err := bootstrap.NewWorkspaceService(nil, nil, nil, nil, nil, "", nil); err == nil {
		t.Fatal("expected NewWorkspaceService with nil deps to fail fast")
	}
}
