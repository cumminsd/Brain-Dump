package bootstrap_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gocloud.dev/blob/memblob"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/ai"
	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/bootstrap"
	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/migrate"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/plugins"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/recorder"
	"github.com/darin/braindump/internal/semantic"
	"github.com/darin/braindump/internal/session"
	syncpkg "github.com/darin/braindump/internal/sync"
	"github.com/darin/braindump/internal/sync/remote"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/transcriber"
	"github.com/darin/braindump/internal/weblinks"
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
			if rootDir != "" {
				if err := os.MkdirAll(filepath.Join(rootDir, ".braindump"), 0o750); err != nil {
					return nil, err
				}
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

func TestWorkspaceService_ListFilesIncludesEventTitle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService
	if _, err := ws.CreateMind(ctx, "EventsListMind"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}
	ev, err := ws.CreateEvent(ctx, "Design Review", "2026-12-01T14:30:00Z", nil, "Agenda")
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}
	files, err := ws.ListFiles(ctx)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	found := false
	for _, f := range files {
		if f.Path == ev.RelPath {
			found = true
			if f.Title != "Design Review" {
				t.Fatalf("expected event Title %q, got %q", "Design Review", f.Title)
			}
		}
	}
	if !found {
		t.Fatalf("expected %s in ListFiles, got %+v", ev.RelPath, files)
	}
}

func TestWorkspaceService_DeleteFile_NoteAndEventWithLinks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService
	if _, err := ws.CreateMind(ctx, "DeleteMind"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}
	if _, err := ws.CreateNote(ctx, "notes/target.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/linker.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/linker.md", "# Linker\n\nSee [[notes/target|Target Note]].\n"); err != nil {
		t.Fatal(err)
	}
	ev, err := ws.CreateEvent(ctx, "Sync", "2026-12-01T11:00:00Z", []string{"notes/linker.md"}, "Discuss")
	if err != nil {
		t.Fatal(err)
	}

	// Delete event -> file gone and linker's ## Events footer cleaned
	if err := ws.DeleteFile(ctx, ev.RelPath); err != nil {
		t.Fatalf("DeleteFile(event): %v", err)
	}
	if _, err := ws.ReadNote(ctx, ev.RelPath); err == nil {
		t.Fatalf("expected deleted event to not be readable")
	}
	linkerAfterEv, err := ws.ReadNote(ctx, "notes/linker.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(linkerAfterEv.Content, strings.TrimSuffix(ev.RelPath, ".md")) {
		t.Fatalf("expected event link removed from linker, got:\n%s", linkerAfterEv.Content)
	}

	// Delete note -> file gone and linker's [[notes/target|Target Note]] cleaned
	if err := ws.DeleteFile(ctx, "notes/target.md"); err != nil {
		t.Fatalf("DeleteFile(note): %v", err)
	}
	linkerAfterNote, err := ws.ReadNote(ctx, "notes/linker.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(linkerAfterNote.Content, "[[notes/target") {
		t.Fatalf("expected note link removed from linker, got:\n%s", linkerAfterNote.Content)
	}
}

func TestWorkspaceService_TitleAndFilenameAreIndependent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService
	if _, err := ws.CreateMind(ctx, "IndependentTitleMind"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}
	if _, err := ws.CreateNote(ctx, "notes/Alpha.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/Ref.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/Ref.md", "# Ref\n\nSee [[notes/Alpha]].\n"); err != nil {
		t.Fatal(err)
	}

	// 1. Changing the heading in SaveNote keeps the filename intact
	if err := ws.SaveNote(ctx, "notes/Alpha.md", "# Custom Display Title\n\nUpdated body.\n"); err != nil {
		t.Fatalf("SaveNote: %v", err)
	}
	alphaDoc, err := ws.ReadNote(ctx, "notes/Alpha.md")
	if err != nil {
		t.Fatalf("expected notes/Alpha.md to remain at same path: %v", err)
	}
	if !strings.HasPrefix(alphaDoc.Content, "# Custom Display Title\n") {
		t.Fatalf("unexpected alphaDoc content: %q", alphaDoc.Content)
	}

	// 2. RenameNote renames the file and updates links without overwriting the note's heading
	if err := ws.RenameNote(ctx, "notes/Alpha.md", "notes/Beta.md"); err != nil {
		t.Fatalf("RenameNote: %v", err)
	}
	betaDoc, err := ws.ReadNote(ctx, "notes/Beta.md")
	if err != nil {
		t.Fatalf("ReadNote(notes/Beta.md): %v", err)
	}
	if !strings.HasPrefix(betaDoc.Content, "# Custom Display Title\n") {
		t.Fatalf("expected heading '# Custom Display Title' preserved, got:\n%s", betaDoc.Content)
	}
	refAfterRename, err := ws.ReadNote(ctx, "notes/Ref.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(refAfterRename.Content, "[[notes/Beta]]") {
		t.Fatalf("expected link updated to [[notes/Beta]], got:\n%s", refAfterRename.Content)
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
	if _, err := bootstrap.NewWorkspaceService(nil, nil, nil, nil, nil, nil, nil, nil, "", nil); err == nil {
		t.Fatal("expected NewWorkspaceService with nil deps to fail fast")
	}
}

func TestWorkspaceService_ObsidianMigrationPreviewAndExecute(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService

	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "2026-11-22.md"), []byte("### [[Projects/Beta]] - Sync\n- [ ] Review PR\n\n## Scratch\nNote to keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	preview, err := ws.PreviewObsidianMigration(ctx, vault, "ImportedBeta")
	if err != nil {
		t.Fatalf("PreviewObsidianMigration failed: %v", err)
	}
	if preview.PlannedEventsCount != 1 || len(preview.ScratchItems) != 1 {
		t.Fatalf("unexpected preview: %+v", preview)
	}

	res, err := ws.ExecuteObsidianMigration(ctx, vault, "ImportedBeta", map[string]string{
		preview.ScratchItems[0].ID: "keep_as_note",
	})
	if err != nil {
		t.Fatalf("ExecuteObsidianMigration failed: %v", err)
	}
	if !res.Verification.Passed || res.EventsWritten != 1 {
		t.Fatalf("unexpected execution result: %+v", res)
	}

	state, err := ws.GetWorkspaceState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.ActiveMind == nil || state.ActiveMind.Name != "ImportedBeta" {
		t.Fatalf("expected active mind ImportedBeta, got %+v", state.ActiveMind)
	}

	// Verify migrated files are readable via WorkspaceService.
	keptNote, err := ws.ReadNote(ctx, "Imported/Daily/2026-11-22.md")
	if err != nil {
		t.Fatalf("expected Imported/Daily/2026-11-22.md: %v", err)
	}
	if !strings.Contains(keptNote.Content, "Note to keep") {
		t.Fatalf("expected kept scratch note content, got:\n%s", keptNote.Content)
	}
	betaNote, err := ws.ReadNote(ctx, "Projects/Beta.md")
	if err != nil {
		t.Fatalf("expected Projects/Beta.md: %v", err)
	}
	if !strings.Contains(betaNote.Content, "## Events") {
		t.Fatalf("expected ## Events footer in Projects/Beta.md, got:\n%s", betaNote.Content)
	}

	// Fail fast on invalid scratch action.
	if _, err := ws.ExecuteObsidianMigration(ctx, vault, "BadActionMind", map[string]string{
		preview.ScratchItems[0].ID: "bogus_action",
	}); err == nil {
		t.Fatal("expected ExecuteObsidianMigration to reject invalid scratch action")
	}

	// Roll back active Mind when Execute fails on missing source vault.
	prevMindID := state.ActiveMind.MindID
	if _, err := ws.ExecuteObsidianMigration(ctx, filepath.Join(t.TempDir(), "missing-vault"), "RolledBackMind", nil); err == nil {
		t.Fatal("expected ExecuteObsidianMigration to fail for missing source vault")
	}
	afterState, err := ws.GetWorkspaceState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if afterState.ActiveMind == nil || afterState.ActiveMind.MindID != prevMindID {
		t.Fatalf("expected active mind restored to %s after rollback, got %+v", prevMindID, afterState.ActiveMind)
	}
}

func TestWorkspaceService_ObsidianMigrationTargetsNewMindAndEmitsProgress(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService

	// 1. Create and populate an existing Mind first (must NOT be mutated by migration).
	existingState, err := ws.CreateMind(ctx, "ExistingMind")
	if err != nil {
		t.Fatalf("CreateMind(ExistingMind): %v", err)
	}
	existingID := existingState.ActiveMind.MindID
	if _, err := ws.CreateNote(ctx, "ExistingOnly.md"); err != nil {
		t.Fatalf("CreateNote(ExistingOnly.md): %v", err)
	}

	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "2026-11-22.md"), []byte("### [[Projects/Beta]] - Sync\n- [ ] Review PR\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var progressCount int
	unsub := container.EventBus.Subscribe("migration:progress", func(_ any) {
		progressCount++
	})
	defer unsub()

	res, err := ws.ExecuteObsidianMigration(ctx, vault, "ImportedTarget", nil)
	if err != nil {
		t.Fatalf("ExecuteObsidianMigration failed: %v", err)
	}
	if res.MindID == "" || res.MindID == existingID {
		t.Fatalf("expected distinct new MindID, got %q (existing=%q)", res.MindID, existingID)
	}
	if progressCount == 0 {
		t.Fatal("expected migration:progress events to be emitted")
	}

	// Verify active mind is the newly imported Mind and contains Projects/Beta.md, NOT ExistingOnly.md.
	newState, err := ws.GetWorkspaceState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if newState.ActiveMind == nil || newState.ActiveMind.MindID != res.MindID {
		t.Fatalf("expected active mind %s, got %+v", res.MindID, newState.ActiveMind)
	}
	if _, err := ws.ReadNote(ctx, "Projects/Beta.md"); err != nil {
		t.Fatalf("expected Projects/Beta.md in ImportedTarget: %v", err)
	}
	if _, err := ws.ReadNote(ctx, "ExistingOnly.md"); err == nil {
		t.Fatal("ImportedTarget should not contain ExistingOnly.md")
	}

	// Switch back to ExistingMind and verify it was NOT polluted by the import.
	if _, err := ws.SwitchMind(ctx, existingID); err != nil {
		t.Fatalf("SwitchMind(existingID): %v", err)
	}
	if _, err := ws.ReadNote(ctx, "ExistingOnly.md"); err != nil {
		t.Fatalf("ExistingMind lost ExistingOnly.md: %v", err)
	}
	if _, err := ws.ReadNote(ctx, "Projects/Beta.md"); err == nil {
		t.Fatal("ExistingMind was polluted with Projects/Beta.md from Obsidian import")
	}
}

func TestWorkspaceService_RenameAndDeleteMind(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService

	s1, err := ws.CreateMind(ctx, "FirstMind")
	if err != nil {
		t.Fatal(err)
	}
	firstID := s1.ActiveMind.MindID

	s2, err := ws.CreateMind(ctx, "SecondMind")
	if err != nil {
		t.Fatal(err)
	}
	secondID := s2.ActiveMind.MindID

	renamedState, err := ws.RenameMind(ctx, firstID, "RenamedFirst")
	if err != nil {
		t.Fatalf("RenameMind failed: %v", err)
	}
	var foundRenamed bool
	for _, m := range renamedState.Minds {
		if m.MindID == firstID && m.Name == "RenamedFirst" {
			foundRenamed = true
		}
	}
	if !foundRenamed {
		t.Fatalf("expected RenamedFirst in Minds list, got %+v", renamedState.Minds)
	}

	// Delete the inactive mind (firstID); it must be removed from Minds and no longer switchable.
	afterDel1, err := ws.DeleteMind(ctx, firstID)
	if err != nil {
		t.Fatalf("DeleteMind(firstID) failed: %v", err)
	}
	if len(afterDel1.Minds) != 1 || afterDel1.Minds[0].MindID != secondID {
		t.Fatalf("expected only secondID remaining, got %+v", afterDel1.Minds)
	}
	if _, swErr := ws.SwitchMind(ctx, firstID); swErr == nil {
		t.Fatal("expected SwitchMind on deleted mind to fail")
	}

	// Delete the last remaining active mind.
	afterDel2, err := ws.DeleteMind(ctx, secondID)
	if err != nil {
		t.Fatalf("DeleteMind(secondID) failed: %v", err)
	}
	if afterDel2.ActiveMind != nil || len(afterDel2.Minds) != 0 {
		t.Fatalf("expected no active/remaining minds, got %+v", afterDel2)
	}
}

func TestWorkspaceService_DeleteMindRemovesAllSecretsAndConfig(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService

	state, err := ws.CreateMind(ctx, "SecretMind")
	if err != nil {
		t.Fatal(err)
	}
	mindID := state.ActiveMind.MindID
	rootDir := state.ActiveMind.RootDir

	for _, kv := range [][2]string{
		{"braindump/mind/" + mindID + "/sync_token", "AKIA_TEST_KEY"},
		{"braindump/mind/" + mindID + "/sync_secret", "SECRET_TEST_KEY"},
		{"braindump/mind/" + mindID + "/master_key", "base64-master-key"},
		{"braindump/mind/" + mindID + "/wrapped_key", `{"salt":"abc"}`},
	} {
		if err := container.SecretStore.SetSecret(ctx, kv[0], kv[1]); err != nil {
			t.Fatalf("SetSecret(%s) failed: %v", kv[0], err)
		}
	}
	if err := ws.SaveAISettings(ctx, bootstrap.AISettingsDTO{
		Provider: "openai",
		Model:    "gpt-4o-mini",
	}, "sk-openai-test"); err != nil {
		t.Fatalf("SaveAISettings failed: %v", err)
	}
	if _, err := ws.SaveSTTSettings(ctx, "deepgram", "nova-2", "dg-test-key"); err != nil {
		t.Fatalf("SaveSTTSettings failed: %v", err)
	}

	if _, err := ws.DeleteMind(ctx, mindID); err != nil {
		t.Fatalf("DeleteMind failed: %v", err)
	}

	if _, statErr := os.Stat(rootDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected deleted mind directory %s to be removed, statErr=%v", rootDir, statErr)
	}

	secretKeys := []string{
		"braindump/mind/" + mindID + "/sync_token",
		"braindump/mind/" + mindID + "/sync_secret",
		"braindump/mind/" + mindID + "/master_key",
		"braindump/mind/" + mindID + "/wrapped_key",
		"braindump/mind/" + mindID + "/ai/openai/api_key",
		"braindump/mind/" + mindID + "/ai/deepgram/api_key",
	}
	for _, k := range secretKeys {
		if _, err := container.SecretStore.GetSecret(ctx, k); !errors.Is(err, ports.ErrSecretNotFound) {
			t.Fatalf("expected secret %q to be deleted, got err=%v", k, err)
		}
	}
}

func TestWorkspaceService_DelayedActivityEmitsOnlyWhenThresholdExceeded(t *testing.T) {
	t.Parallel()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService

	type actEv struct {
		active  bool
		message string
	}
	var mu sync.Mutex
	var events []actEv
	unsub := container.EventBus.Subscribe("app:activity", func(p any) {
		if m, ok := p.(map[string]any); ok {
			active, _ := m["active"].(bool)
			msg, _ := m["message"].(string)
			mu.Lock()
			events = append(events, actEv{active: active, message: msg})
			mu.Unlock()
		}
	})
	defer unsub()

	// Fast operation: completes before delay -> no popup event emitted.
	stopFast := ws.BeginDelayedActivity("Fast op", 100*time.Millisecond)
	stopFast()
	time.Sleep(120 * time.Millisecond)

	mu.Lock()
	if len(events) != 0 {
		mu.Unlock()
		t.Fatalf("expected 0 events for fast op, got %+v", events)
	}
	mu.Unlock()

	// Slow operation: exceeds delay -> emits active=true then active=false on stop.
	stopSlow := ws.BeginDelayedActivity("Indexing Mind files...", 20*time.Millisecond)
	time.Sleep(60 * time.Millisecond)
	stopSlow()

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 2 || !events[0].active || events[0].message != "Indexing Mind files..." || events[1].active {
		t.Fatalf("expected [active=true, active=false], got %+v", events)
	}
}

func TestWorkspaceService_ReadNoteRepairsStaleEventFooterAndRebuildsIndex(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService

	if _, err := ws.CreateMind(ctx, "FooterRepairMind"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "Projects/Alpha.md"); err != nil {
		t.Fatal(err)
	}
	ev1, err := ws.CreateEvent(ctx, "First Meeting", "2026-11-29T10:00:00Z", []string{"Projects/Alpha"}, "Body 1")
	if err != nil {
		t.Fatal(err)
	}
	ev2, err := ws.CreateEvent(ctx, "Second Meeting", "2026-11-29T11:00:00Z", []string{"Projects/Alpha"}, "Body 2")
	if err != nil {
		t.Fatal(err)
	}

	// Simulate deleting ev1 directly on disk outside Brain Dump.
	active := container.MindService.ActiveMind()
	if active == nil {
		t.Fatal("expected active mind")
	}
	if err := active.FS.Remove(ctx, ev1.RelPath, ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}

	// Opening Projects/Alpha.md must automatically reconcile/prune the deleted event from its ## Events footer.
	doc, err := ws.ReadNote(ctx, "Projects/Alpha.md")
	if err != nil {
		t.Fatalf("ReadNote failed: %v", err)
	}
	ev1Stem := strings.TrimSuffix(ev1.RelPath, ".md")
	ev2Stem := strings.TrimSuffix(ev2.RelPath, ".md")
	if strings.Contains(doc.Content, ev1Stem) {
		t.Fatalf("expected stale deleted event %q removed from footer, got:\n%s", ev1Stem, doc.Content)
	}
	if !strings.Contains(doc.Content, ev2Stem) {
		t.Fatalf("expected surviving event %q kept in footer, got:\n%s", ev2Stem, doc.Content)
	}

	// SearchNotes must still work accurately via the rebuildable index.
	hits, err := ws.SearchNotes(ctx, "Second Meeting")
	if err != nil {
		t.Fatalf("SearchNotes failed: %v", err)
	}
	if len(hits) == 0 {
		t.Fatalf("expected SearchNotes to find Second Meeting")
	}
}

type fakeWorkspaceEmbedder struct{}

func (fakeWorkspaceEmbedder) ModelID() string { return "fake-minilm" }
func (fakeWorkspaceEmbedder) Dimensions() int { return 3 }
func (fakeWorkspaceEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	lower := strings.ToLower(text)
	if strings.Contains(lower, "performance") || strings.Contains(lower, "caching") || strings.Contains(lower, "sqlite") {
		return []float32{1, 0, 0}, nil
	}
	return []float32{0, 1, 0}, nil
}

func TestWorkspaceService_HybridSemanticSearch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService
	ws.SetEmbeddingProvider(fakeWorkspaceEmbedder{})

	if _, err := ws.CreateMind(ctx, "SemanticMind"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "Caching.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "Caching.md", "# Caching\nWe store SQLite derived indexes locally.\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "Lunch.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "Lunch.md", "# Lunch\nTacos at noon.\n"); err != nil {
		t.Fatal(err)
	}

	hits, err := ws.SearchNotes(ctx, "performance")
	if err != nil {
		t.Fatalf("SearchNotes failed: %v", err)
	}
	if len(hits) == 0 || hits[0].Path != "Caching.md" {
		t.Fatalf("expected Caching.md top hit via semantic search, got %+v", hits)
	}
	if hits[0].MatchType != "semantic" || hits[0].Similarity <= 0 {
		t.Fatalf("expected MatchType=semantic and positive Similarity, got %+v", hits[0])
	}
}

type recordingEmbedder struct {
	mu      sync.Mutex
	inputs  []string
	freshCh chan struct{}
	once    sync.Once
}

func (r *recordingEmbedder) ModelID() string { return "fake-embed-v1" }
func (r *recordingEmbedder) Dimensions() int { return 3 }
func (r *recordingEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	r.mu.Lock()
	r.inputs = append(r.inputs, text)
	r.mu.Unlock()
	if r.freshCh != nil && strings.Contains(text, "Fresh") {
		r.once.Do(func() { close(r.freshCh) })
	}
	return (fakeWorkspaceEmbedder{}).Embed(ctx, text)
}

func TestWorkspaceService_ResumesEmbeddingSyncOnWorkspaceLoad(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService
	rec := &recordingEmbedder{freshCh: make(chan struct{})}
	// Simulate SetEmbeddingProvider called at startup before any Mind is opened (as in main.go).
	ws.SetEmbeddingProvider(rec)

	if _, err := ws.CreateMind(ctx, "ResumeMind"); err != nil {
		t.Fatal(err)
	}
	active := container.MindService.ActiveMind()
	if err := active.FS.WriteFileAtomic(ctx, "FreshOnDisk.md", []byte("# Fresh\nWe store SQLite derived indexes locally.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	if _, err := ws.GetWorkspaceState(ctx); err != nil {
		t.Fatal(err)
	}

	select {
	case <-rec.freshCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected GetWorkspaceState to resume/trigger background embedding sync for FreshOnDisk.md")
	}
}

func TestWorkspaceService_SyncSettingsAndE2EESync(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService
	ws.SetRemoteStoreFactory(func(_ context.Context, mindID, _ string, _ mind.SyncConfig, _ ports.SecretStore) (remote.RemoteStore, func() error, error) {
		store, sErr := remote.NewBlobSyncAdapter(bucket, mindID)
		return store, nil, sErr
	})

	if _, err := ws.CreateMind(ctx, "SyncMind"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/hello.md"); err != nil {
		t.Fatal(err)
	}

	// 1. Disabled by default.
	res0, err := ws.TriggerSync(ctx)
	if err != nil || res0.Status.State != "disabled" {
		t.Fatalf("expected disabled sync initially, got res=%+v err=%v", res0, err)
	}

	// 2. Reject short E2EE passphrase and invalid URL scheme.
	if _, err := ws.SaveSyncSettings(ctx, bootstrap.SyncSettingsDTO{
		Provider:     "s3",
		BucketOrRepo: "file:///etc/passwd",
	}, bootstrap.SyncCredentialsDTO{}); err == nil {
		t.Fatal("expected file:// bucket URL to be rejected")
	}
	if _, err := ws.SaveSyncSettings(ctx, bootstrap.SyncSettingsDTO{
		Provider:     "s3",
		BucketOrRepo: "my-bucket",
		E2EEEnabled:  true,
	}, bootstrap.SyncCredentialsDTO{E2EEPassphrase: "short"}); err == nil {
		t.Fatal("expected short E2EE passphrase to be rejected")
	}

	// 3. Save valid S3 + E2EE settings, test connection, and TriggerSync.
	status, err := ws.SaveSyncSettings(ctx, bootstrap.SyncSettingsDTO{
		Provider:       "s3",
		BucketOrRepo:   "my-bucket",
		RegionOrBranch: "us-west-2",
		Prefix:         "vault",
		E2EEEnabled:    true,
	}, bootstrap.SyncCredentialsDTO{
		AccessKeyOrToken: "AKIA1234567890EXAMPLE",
		SecretKey:        "secret-key-0987654321",
		E2EEPassphrase:   "correct-horse-battery",
	})
	if err != nil || status.State != "synced" {
		t.Fatalf("SaveSyncSettings failed: status=%+v err=%v", status, err)
	}

	gotCfg, err := ws.GetSyncSettings(ctx)
	if err != nil || !gotCfg.HasSavedPassphrase || !gotCfg.E2EEEnabled || gotCfg.Provider != "s3" {
		t.Fatalf("unexpected GetSyncSettings: %+v err=%v", gotCfg, err)
	}
	if gotCfg.MaskedAccessKey != "********MPLE" || gotCfg.MaskedSecretKey != "********4321" {
		t.Fatalf("unexpected masked keys: access=%q secret=%q", gotCfg.MaskedAccessKey, gotCfg.MaskedSecretKey)
	}

	testRes, err := ws.TestSyncConnection(ctx, gotCfg, bootstrap.SyncCredentialsDTO{})
	if err != nil || !testRes.OK {
		t.Fatalf("TestSyncConnection failed: %+v err=%v", testRes, err)
	}

	syncRes, err := ws.TriggerSync(ctx)
	if err != nil || syncRes.Status.State != "synced" || syncRes.Uploaded == 0 {
		t.Fatalf("TriggerSync failed: %+v err=%v", syncRes, err)
	}

	// 4. Reject invalid conflict resolution.
	if _, err := ws.ResolveSyncConflicts(ctx, map[string]string{"notes/hello.md": "invalid"}); err == nil {
		t.Fatal("expected invalid conflict resolution to fail fast")
	}

	// 5. Disable sync -> cleans up ALL sync tokens, E2EE keys, and config.
	offStatus, err := ws.SaveSyncSettings(ctx, bootstrap.SyncSettingsDTO{Provider: ""}, bootstrap.SyncCredentialsDTO{})
	if err != nil || offStatus.State != "disabled" {
		t.Fatalf("expected disabled status, got %+v err=%v", offStatus, err)
	}
	afterOffCfg, err := ws.GetSyncSettings(ctx)
	if err != nil || afterOffCfg.HasSavedPassphrase || afterOffCfg.Provider != "" {
		t.Fatalf("expected all sync settings & passphrase cleared, got %+v err=%v", afterOffCfg, err)
	}
}

func TestWorkspaceService_SaveSyncSettings_UnwrapsRemoteKeyOnSecondDevice(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	sharedBucket := memblob.OpenBucket(nil)
	defer sharedBucket.Close()
	sharedFactory := func(_ context.Context, _, _ string, _ mind.SyncConfig, _ ports.SecretStore) (remote.RemoteStore, func() error, error) {
		adapter, err := remote.NewBlobSyncAdapter(sharedBucket, "BrainDump/SharedMind")
		if err != nil {
			return nil, nil, err
		}
		return adapter, nil, nil
	}

	ws1 := newTestWorkspaceContainer(t).WorkspaceService
	ws1.SetRemoteStoreFactory(sharedFactory)
	if _, err := ws1.CreateMind(ctx, "SharedMind"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws1.SaveSyncSettings(ctx, bootstrap.SyncSettingsDTO{
		Provider:       "s3",
		BucketOrRepo:   "other.darin",
		RegionOrBranch: "us-west-2",
		Prefix:         "BrainDump/SharedMind",
		E2EEEnabled:    true,
	}, bootstrap.SyncCredentialsDTO{
		AccessKeyOrToken: "AKIA-A",
		SecretKey:        "SECRET-A",
		E2EEPassphrase:   "shared-passphrase-123",
	}); err != nil {
		t.Fatalf("ws1 SaveSyncSettings: %v", err)
	}
	if _, err := ws1.CreateNote(ctx, "notes/from-a.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws1.SaveNote(ctx, "notes/from-a.md", "# From Device A\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws1.TriggerSync(ctx); err != nil {
		t.Fatalf("ws1 TriggerSync: %v", err)
	}

	// Device B starts with empty local SecretStore and joins using only the E2EE passphrase.
	ws2 := newTestWorkspaceContainer(t).WorkspaceService
	ws2.SetRemoteStoreFactory(sharedFactory)
	if _, err := ws2.CreateMind(ctx, "LocalAlias"); err != nil {
		t.Fatal(err)
	}

	// Wrong passphrase must fail fast.
	if _, err := ws2.SaveSyncSettings(ctx, bootstrap.SyncSettingsDTO{
		Provider:       "s3",
		BucketOrRepo:   "other.darin",
		RegionOrBranch: "us-west-2",
		Prefix:         "BrainDump/SharedMind",
		E2EEEnabled:    true,
	}, bootstrap.SyncCredentialsDTO{
		AccessKeyOrToken: "AKIA-B",
		SecretKey:        "SECRET-B",
		E2EEPassphrase:   "wrong-passphrase-999",
	}); err == nil {
		t.Fatal("expected wrong E2EE passphrase to fail fast")
	}

	// Correct passphrase unwraps Device A's master key and syncs down notes/from-a.md.
	if _, err := ws2.SaveSyncSettings(ctx, bootstrap.SyncSettingsDTO{
		Provider:       "s3",
		BucketOrRepo:   "other.darin",
		RegionOrBranch: "us-west-2",
		Prefix:         "BrainDump/SharedMind",
		E2EEEnabled:    true,
	}, bootstrap.SyncCredentialsDTO{
		AccessKeyOrToken: "AKIA-B",
		SecretKey:        "SECRET-B",
		E2EEPassphrase:   "shared-passphrase-123",
	}); err != nil {
		t.Fatalf("ws2 SaveSyncSettings: %v", err)
	}
	syncRes, err := ws2.TriggerSync(ctx)
	if err != nil {
		t.Fatalf("ws2 TriggerSync: %v", err)
	}
	if syncRes.Downloaded == 0 {
		t.Fatalf("expected Device B to download encrypted note, got %+v", syncRes)
	}
	note, err := ws2.ReadNote(ctx, "notes/from-a.md")
	if err != nil {
		t.Fatalf("ws2 ReadNote: %v", err)
	}
	if note.Content != "# From Device A\n" {
		t.Fatalf("unexpected note content on Device B: %q", note.Content)
	}
}

func TestDetectS3BucketRegion_ReadsHeaderAndFailsFast(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var requestedPath string
	var requestedMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedMethod = r.Method
		requestedPath = r.URL.Path
		if r.URL.Path == "/other.darin" {
			w.Header().Set("X-Amz-Bucket-Region", "us-west-2")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	c := newTestWorkspaceContainer(t)
	migrateSvc, err := migrate.NewService(c.EventService, c.Clock)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := bootstrap.NewWorkspaceServiceWithMedia(
		c.MindService,
		c.EventService,
		c.RefactorService,
		migrateSvc,
		c.SecretStore,
		nil,
		c.Clock,
		c.EventBus,
		c.Config.DefaultMindsDir,
		c.Logger,
		bootstrap.MediaDeps{
			S3RegionEndpoint: srv.URL,
			S3RegionClient:   srv.Client(),
		},
	)
	if err != nil {
		t.Fatalf("NewWorkspaceServiceWithMedia: %v", err)
	}

	region, err := ws.DetectS3BucketRegion(ctx, "other.darin")
	if err != nil {
		t.Fatalf("DetectS3BucketRegion: %v", err)
	}
	if region != "us-west-2" {
		t.Fatalf("region = %q, want %q", region, "us-west-2")
	}
	if requestedMethod != http.MethodHead || requestedPath != "/other.darin" {
		t.Fatalf("unexpected request: %s %s", requestedMethod, requestedPath)
	}

	if _, err := ws.DetectS3BucketRegion(ctx, "missing-header-bucket"); err == nil {
		t.Fatal("expected error when x-amz-bucket-region header is absent")
	}
	if _, err := ws.DetectS3BucketRegion(ctx, "file:///etc/passwd"); err == nil {
		t.Fatal("expected invalid bucket URL to fail fast")
	}
}

func TestWorkspaceService_SyncsOnSwitchMindAndClose(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	sharedBucket := memblob.OpenBucket(nil)
	defer sharedBucket.Close()
	factory := func(_ context.Context, mindID, _ string, _ mind.SyncConfig, _ ports.SecretStore) (remote.RemoteStore, func() error, error) {
		adapter, err := remote.NewBlobSyncAdapter(sharedBucket, "BrainDump/"+mindID)
		return adapter, nil, err
	}

	c := newTestWorkspaceContainer(t)
	ws := c.WorkspaceService
	ws.SetRemoteStoreFactory(factory)

	syncDone := make(chan syncpkg.StatusEvent, 16)
	unsub := c.EventBus.Subscribe("sync:status", func(payload any) {
		if st, ok := payload.(syncpkg.StatusEvent); ok {
			syncDone <- st
		}
	})
	defer unsub()

	stateA, err := ws.CreateMind(ctx, "MindA")
	if err != nil {
		t.Fatal(err)
	}
	mindAID := stateA.ActiveMind.MindID
	if _, err := ws.SaveSyncSettings(ctx, bootstrap.SyncSettingsDTO{
		Provider:       "s3",
		BucketOrRepo:   "other.darin",
		RegionOrBranch: "us-west-2",
		Prefix:         "BrainDump/" + mindAID,
	}, bootstrap.SyncCredentialsDTO{AccessKeyOrToken: "AKIA", SecretKey: "SEC"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/from-a.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/from-a.md", "# A\n"); err != nil {
		t.Fatal(err)
	}

	stateB, err := ws.CreateMind(ctx, "MindB")
	if err != nil {
		t.Fatal(err)
	}
	mindBID := stateB.ActiveMind.MindID
	if _, err := ws.SaveSyncSettings(ctx, bootstrap.SyncSettingsDTO{
		Provider:       "s3",
		BucketOrRepo:   "other.darin",
		RegionOrBranch: "us-west-2",
		Prefix:         "BrainDump/" + mindBID,
	}, bootstrap.SyncCredentialsDTO{AccessKeyOrToken: "AKIA", SecretKey: "SEC"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/from-b.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/from-b.md", "# B\n"); err != nil {
		t.Fatal(err)
	}

	// Switching away from MindB must trigger MindB's sync asynchronously without blocking SwitchMind.
	if _, err := ws.SwitchMind(ctx, mindAID); err != nil {
		t.Fatalf("SwitchMind: %v", err)
	}
	deadline := time.After(3 * time.Second)
	for {
		select {
		case st := <-syncDone:
			if st.MindID == mindBID && st.State == syncpkg.StateSynced {
				goto syncedB
			}
		case <-deadline:
			t.Fatalf("timed out waiting for background pre-switch sync of %s", mindBID)
		}
	}
syncedB:
	storeB, _ := remote.NewBlobSyncAdapter(sharedBucket, "BrainDump/"+mindBID)
	manifestB, _, err := storeB.GetManifest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := manifestB.Files["notes/from-b.md"]; !ok {
		t.Fatalf("expected notes/from-b.md synced on SwitchMind, manifest=%+v", manifestB.Files)
	}

	// Closing WorkspaceService must sync the currently active Mind (MindA) to remote.
	if err := ws.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	storeA, _ := remote.NewBlobSyncAdapter(sharedBucket, "BrainDump/"+mindAID)
	manifestA, _, err := storeA.GetManifest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := manifestA.Files["notes/from-a.md"]; !ok {
		t.Fatalf("expected notes/from-a.md synced on Close, manifest=%+v", manifestA.Files)
	}
}

func TestWorkspaceService_SwitchMind_NonBlocking(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	c := newTestWorkspaceContainer(t)
	ws := c.WorkspaceService
	syncEntered := make(chan struct{})
	releaseSync := make(chan struct{})
	ws.SetRemoteStoreFactory(func(_ context.Context, _ string, _ string, _ mind.SyncConfig, _ ports.SecretStore) (remote.RemoteStore, func() error, error) {
		close(syncEntered)
		<-releaseSync
		return nil, nil, errors.New("aborted for test")
	})

	stateA, err := ws.CreateMind(ctx, "NonBlockA")
	if err != nil {
		t.Fatal(err)
	}
	stateB, err := ws.CreateMind(ctx, "NonBlockB")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.SaveSyncSettings(ctx, bootstrap.SyncSettingsDTO{
		Provider:     "s3",
		BucketOrRepo: "bucket-b",
	}, bootstrap.SyncCredentialsDTO{AccessKeyOrToken: "AKIA", SecretKey: "SEC"}); err != nil {
		t.Fatal(err)
	}

	// SwitchMind must return immediately even while background sync is blocked.
	switched, err := ws.SwitchMind(ctx, stateA.ActiveMind.MindID)
	if err != nil {
		t.Fatalf("SwitchMind failed: %v", err)
	}
	if switched.ActiveMind.MindID != stateA.ActiveMind.MindID {
		t.Fatalf("expected active mind %s, got %s", stateA.ActiveMind.MindID, switched.ActiveMind.MindID)
	}
	select {
	case <-syncEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("expected background pre-switch sync to start")
	}
	_ = stateB
	close(releaseSync)
	_ = ws.Close(ctx)
}

func TestTestSyncConnection_UsesUnsavedCredentialsWithoutPersisting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService
	var seenAccess, seenSecret string
	ws.SetRemoteStoreFactory(func(ctx context.Context, mindID, _ string, _ mind.SyncConfig, secrets ports.SecretStore) (remote.RemoteStore, func() error, error) {
		var err error
		seenAccess, err = secrets.GetSecret(ctx, "braindump/mind/"+mindID+"/sync_token")
		if err != nil {
			return nil, nil, err
		}
		seenSecret, err = secrets.GetSecret(ctx, "braindump/mind/"+mindID+"/sync_secret")
		if err != nil {
			return nil, nil, err
		}
		adapter, aErr := remote.NewBlobSyncAdapter(bucket, "BrainDump/"+mindID)
		return adapter, nil, aErr
	})

	state, err := ws.CreateMind(ctx, "UnsavedCredsMind")
	if err != nil {
		t.Fatal(err)
	}
	mindID := state.ActiveMind.MindID

	res, err := ws.TestSyncConnection(ctx, bootstrap.SyncSettingsDTO{
		Provider:       "s3",
		BucketOrRepo:   "other.darin",
		RegionOrBranch: "us-west-2",
		Prefix:         "BrainDump/" + mindID,
	}, bootstrap.SyncCredentialsDTO{
		AccessKeyOrToken: "AKIA-UNSAVED",
		SecretKey:        "SECRET-UNSAVED",
	})
	if err != nil || !res.OK {
		t.Fatalf("TestSyncConnection failed: res=%+v err=%v", res, err)
	}
	if seenAccess != "AKIA-UNSAVED" || seenSecret != "SECRET-UNSAVED" {
		t.Fatalf("expected unsaved creds passed to factory, got access=%q secret=%q", seenAccess, seenSecret)
	}
}

type fakeCaptureSession struct{}

func (fakeCaptureSession) Stop() ([]int16, []int16, error) {
	return []int16{100, -100, 50}, []int16{25, -25, 10}, nil
}

type fakeCaptureDriver struct{}

func (fakeCaptureDriver) StartCapture(_ context.Context, _ int) (recorder.CaptureSession, error) {
	return fakeCaptureSession{}, nil
}

type fakeTranscriber struct{}

func (fakeTranscriber) Transcribe(_ context.Context, _ string, _ []byte) (transcriber.TranscriptResult, error) {
	return transcriber.TranscriptResult{
		Text:     "Hello team",
		Provider: "whisper.cpp",
		Model:    "base.en",
		Segments: []transcriber.Segment{{StartSec: 0, EndSec: 2, Text: "Hello team"}},
	}, nil
}

type fakeAIProvider struct{}

func (fakeAIProvider) Complete(_ context.Context, req ai.CompletionRequest) (ai.CompletionResponse, error) {
	if strings.Contains(strings.ToLower(req.SystemPrompt+req.UserPrompt), "summarize") {
		return ai.CompletionResponse{Text: "- Point one\n- [ ] Follow up with Alice"}, nil
	}
	return ai.CompletionResponse{Text: "Improved text"}, nil
}

func TestWorkspaceService_RecorderTranscriberAndAI(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService
	ws.SetCaptureDriver(fakeCaptureDriver{})
	ws.SetTranscriberFactory(func(_ context.Context, _ ports.SecretStore) (transcriber.Transcriber, error) {
		return fakeTranscriber{}, nil
	})
	ws.SetAIProviderFactory(func(_ context.Context, _ bootstrap.AISettingsDTO, _ ports.SecretStore) (ai.AIProvider, error) {
		return fakeAIProvider{}, nil
	})

	if _, err := ws.CreateMind(ctx, "MediaMind"); err != nil {
		t.Fatal(err)
	}
	ev, err := ws.QuickCapture(ctx, "Standup", nil)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Recorder lifecycle + transcription
	st, err := ws.StartRecording(ctx, ev.RelPath)
	if err != nil || !st.Active {
		t.Fatalf("StartRecording failed: st=%+v err=%v", st, err)
	}
	recRes, err := ws.StopRecording(ctx)
	if err != nil || recRes.AssetPath == "" {
		t.Fatalf("StopRecording failed: res=%+v err=%v", recRes, err)
	}
	trRes, err := ws.TranscribeRecording(ctx, recRes.AssetPath, ev.RelPath)
	if err != nil || !strings.Contains(trRes.Text, "Hello team") {
		t.Fatalf("TranscribeRecording failed: res=%+v err=%v", trRes, err)
	}

	// DeleteEventRecording removes both the audio file and its Event frontmatter link.
	if err := ws.DeleteEventRecording(ctx, recRes.AssetPath, ev.RelPath); err != nil {
		t.Fatalf("DeleteEventRecording failed: %v", err)
	}
	if _, err := ws.ReadNote(ctx, ev.RelPath); err != nil {
		t.Fatalf("ReadNote after DeleteEventRecording failed: %v", err)
	} else {
		doc, _ := ws.ReadNote(ctx, ev.RelPath)
		if strings.Contains(doc.Content, recRes.AssetPath) {
			t.Fatalf("expected audio link removed from event frontmatter, got:\n%s", doc.Content)
		}
	}
	noteDoc, err := ws.ReadNote(ctx, ev.RelPath)
	if err != nil || !strings.Contains(noteDoc.Content, "Hello team") {
		t.Fatalf("expected transcript appended to event, got:\n%s", noteDoc.Content)
	}

	// 2. AI Settings + Rewrite + Summarize + Research
	if err := ws.SaveAISettings(ctx, bootstrap.AISettingsDTO{
		Provider: "openai",
		Model:    "gpt-4o-mini",
	}, "sk-test-secret"); err != nil {
		t.Fatal(err)
	}
	aiCfg, err := ws.GetAISettings(ctx)
	if err != nil || !aiCfg.HasSavedAPIKey || aiCfg.Provider != "openai" {
		t.Fatalf("unexpected GetAISettings: %+v err=%v", aiCfg, err)
	}

	rw, err := ws.AIRewrite(ctx, "old text", "make clear")
	if err != nil || rw.Rewritten != "Improved text" {
		t.Fatalf("AIRewrite failed: %+v err=%v", rw, err)
	}
	sum, err := ws.AISummarize(ctx, "long meeting notes", true)
	if err != nil || len(sum.SuggestedTodos) != 1 {
		t.Fatalf("AISummarize failed: %+v err=%v", sum, err)
	}
	res, err := ws.AIResearch(ctx, "summarize findings", "research/out.md", nil)
	if err != nil || res.TargetNotePath != "research/out.md" {
		t.Fatalf("AIResearch failed: %+v err=%v", res, err)
	}
}

type fakeMediaHTTPDoer struct {
	handler func(req *http.Request) (*http.Response, error)
}

func (f *fakeMediaHTTPDoer) Do(req *http.Request) (*http.Response, error) {
	return f.handler(req)
}

type fakeWebPageFetcher struct{}

func (fakeWebPageFetcher) Fetch(_ context.Context, rawURL string) (weblinks.Page, error) {
	return weblinks.Page{FinalURL: rawURL, HTML: []byte("Fetched context for " + rawURL)}, nil
}

func TestWorkspaceService_MediaDefaultsValidationAndShutdown(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	defer c.Close(ctx)

	httpDoer := &fakeMediaHTTPDoer{
		handler: func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Host, "openai.com") && strings.Contains(req.URL.Path, "audio/transcriptions") {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"text":"Cloud STT transcript"}`)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(strings.NewReader(`{
					"model": "gpt-4o-mini",
					"choices": [{"message": {"content": "Synthesized with [[notes/indexed.md]]"}}],
					"usage": {"prompt_tokens": 10, "completion_tokens": 5}
				}`)),
			}, nil
		},
	}

	migrateSvc, err := migrate.NewService(c.EventService, c.Clock)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := bootstrap.NewWorkspaceServiceWithMedia(
		c.MindService,
		c.EventService,
		c.RefactorService,
		migrateSvc,
		c.SecretStore,
		nil,
		c.Clock,
		c.EventBus,
		c.Config.DefaultMindsDir,
		c.Logger,
		bootstrap.MediaDeps{
			CaptureDriver: fakeCaptureDriver{},
			HTTPClient:    httpDoer,
			WebFetcher:    fakeWebPageFetcher{},
		},
	)
	if err != nil {
		t.Fatalf("NewWorkspaceServiceWithMedia() error = %v", err)
	}

	// StopRecording when idle must return recorder.ErrNotRecording.
	if _, err := ws.StopRecording(ctx); !errors.Is(err, recorder.ErrNotRecording) {
		t.Fatalf("StopRecording(idle) = %v, want recorder.ErrNotRecording", err)
	}
	if st := ws.GetRecordingStatus(ctx); st.Active {
		t.Fatalf("expected GetRecordingStatus().Active == false")
	}

	if _, err := ws.CreateMind(ctx, "MediaMindOne"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/indexed.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/indexed.md", "# Indexed\n\nGo concurrency notes"); err != nil {
		t.Fatal(err)
	}

	// Unconfigured Mind: GetAISettings returns defaults, but AIRewrite fails fast.
	defCfg, err := ws.GetAISettings(ctx)
	if err != nil || defCfg.Provider != ai.ProviderOllama {
		t.Fatalf("expected default ollama UI config, got %+v err=%v", defCfg, err)
	}
	if _, err := ws.AIRewrite(ctx, "hello", "polish"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected ErrFileNotFound when AI settings not configured, got %v", err)
	}

	// Reject arbitrary whisper binary path and insecure http:// cloud AI endpoint.
	if err := ws.SaveAISettings(ctx, bootstrap.AISettingsDTO{
		Provider:   "openai",
		Model:      "gpt-4o-mini",
		WhisperBin: "/bin/sh",
	}, "sk-test"); err == nil {
		t.Fatalf("expected SaveAISettings to reject /bin/sh")
	}
	if err := ws.SaveAISettings(ctx, bootstrap.AISettingsDTO{
		Provider: "openai",
		Endpoint: "http://api.openai.com/v1",
		Model:    "gpt-4o-mini",
	}, "sk-test"); err == nil {
		t.Fatalf("expected SaveAISettings to reject http:// for openai")
	}

	// Valid cloud AI + Cloud STT settings -> exercise default HTTPProvider, WebFetcher, and CloudSTTAdapter!
	if err := ws.SaveAISettings(ctx, bootstrap.AISettingsDTO{
		Provider:    "openai",
		Model:       "gpt-4o-mini",
		STTProvider: "openai",
	}, "sk-test-key"); err != nil {
		t.Fatalf("SaveAISettings() error = %v", err)
	}

	ev, err := ws.QuickCapture(ctx, "Standup", nil)
	if err != nil {
		t.Fatal(err)
	}
	st, err := ws.StartRecording(ctx, ev.RelPath)
	if err != nil {
		t.Fatal(err)
	}
	if !ws.GetRecordingStatus(ctx).Active {
		t.Fatalf("expected GetRecordingStatus().Active == true")
	}

	// Mind switch while recording is active must be rejected.
	if _, err := ws.CreateMind(ctx, "MediaMindTwo"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.StartRecording(ctx, ""); !errors.Is(err, recorder.ErrRecordingActive) {
		t.Fatalf("expected ErrRecordingActive across Mind switch, got %v", err)
	}

	// Close stops active recording cleanly on shutdown.
	if err := ws.Close(ctx); err != nil {
		t.Fatalf("ws.Close() error = %v", err)
	}
	if ws.GetRecordingStatus(ctx).Active {
		t.Fatalf("expected recording stopped after ws.Close()")
	}

	// Switch back to MediaMindOne and exercise default CloudSTT + default AIResearch with WebURLs!
	state, err := ws.GetWorkspaceState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range state.Minds {
		if m.Name == "MediaMindOne" {
			if _, err := ws.SwitchMind(ctx, m.MindID); err != nil {
				t.Fatal(err)
			}
			break
		}
	}

	trRes, err := ws.TranscribeRecording(ctx, st.AssetPath, ev.RelPath)
	if err != nil || !strings.Contains(trRes.Text, "Cloud STT transcript") {
		t.Fatalf("TranscribeRecording(default cloud) failed: %+v err=%v", trRes, err)
	}

	res, err := ws.AIResearch(ctx, "concurrency", "research/concurrency.md", []string{"https://example.com/go"})
	if err != nil {
		t.Fatalf("AIResearch(default HTTPProvider + WebFetcher) failed: %v", err)
	}
	if len(res.WebSources) != 1 || res.InputTokens != 10 || res.OutputTokens != 5 {
		t.Fatalf("unexpected AIResearch result: %+v", res)
	}
}

func TestWorkspaceService_PluginSandboxLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	defer c.Close(ctx)

	ws := c.WorkspaceService

	// Fail-fast when no active Mind is open.
	if _, err := ws.ListPlugins(ctx); err == nil {
		t.Fatalf("expected ListPlugins to fail when no Mind is open")
	}
	if _, err := ws.InvokePlugin(ctx, "echo", "run", ""); err == nil {
		t.Fatalf("expected InvokePlugin to fail when no Mind is open")
	}

	if _, err := ws.CreateMind(ctx, "PluginMind"); err != nil {
		t.Fatal(err)
	}
	active := c.MindService.ActiveMind()
	if active == nil {
		t.Fatal("expected active Mind")
	}
	if _, err := ws.CreateNote(ctx, "notes/search.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/search.md", "# Searchable\n\nwazero plugin test"); err != nil {
		t.Fatal(err)
	}

	// Minimal echo WASM module: alloc(i32)->i32(1024), run(ptr,len)->(ptr<<32|len).
	echoWASM := []byte{
		0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00,
		0x01, 0x0c, 0x02, 0x60, 0x01, 0x7f, 0x01, 0x7f, 0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7e,
		0x03, 0x03, 0x02, 0x00, 0x01,
		0x05, 0x03, 0x01, 0x00, 0x01,
		0x07, 0x18, 0x03,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x05, 'a', 'l', 'l', 'o', 'c', 0x00, 0x00,
		0x03, 'r', 'u', 'n', 0x00, 0x01,
		0x0a, 0x14, 0x02,
		0x05, 0x00, 0x41, 0x80, 0x08, 0x0b,
		0x0c, 0x00, 0x20, 0x00, 0xad, 0x42, 0x20, 0x86, 0x20, 0x01, 0xad, 0x84, 0x0b,
	}
	if err := active.FS.WriteFileAtomic(ctx, ".braindump/plugins/echo/plugin.json", []byte(`{
		"id": "echo",
		"name": "Echo",
		"version": "1.0.0",
		"entrypoint": "plugin.wasm",
		"capabilities": ["mind:read", "search:fts"]
	}`), ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}
	if err := active.FS.WriteFileAtomic(ctx, ".braindump/plugins/echo/plugin.wasm", echoWASM, ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}

	list, err := ws.ListPlugins(ctx)
	if err != nil || len(list) != 1 || list[0].Enabled {
		t.Fatalf("unexpected ListPlugins: %+v err=%v", list, err)
	}
	if err := ws.SetPluginEnabled(ctx, "echo", true); err != nil {
		t.Fatal(err)
	}
	if err := ws.GrantPluginCapabilities(ctx, "echo", []plugins.Capability{plugins.CapMindRead, plugins.CapSearchFTS}); err != nil {
		t.Fatal(err)
	}
	res, err := ws.InvokePlugin(ctx, "echo", "run", "phase7-ok")
	if err != nil || res.Output != "phase7-ok" {
		t.Fatalf("InvokePlugin() = %+v err=%v", res, err)
	}

	// Switch to a second Mind -> plugin list must be isolated (empty).
	state2, err := ws.CreateMind(ctx, "EmptyPluginMind")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range state2.Minds {
		if m.Name == "EmptyPluginMind" {
			if _, err := ws.SwitchMind(ctx, m.MindID); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	list2, err := ws.ListPlugins(ctx)
	if err != nil || len(list2) != 0 {
		t.Fatalf("expected isolated empty plugin list on second Mind, got %+v err=%v", list2, err)
	}
}

func TestSaveNote_EventReconcilesTitleAndWikiLinks(t *testing.T) {
	c := newTestWorkspaceContainer(t)
	ws := c.WorkspaceService
	ctx := context.Background()
	if _, err := ws.CreateMind(ctx, "TestMind"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}
	if _, err := ws.CreateNote(ctx, "projects/alpha.md"); err != nil {
		t.Fatalf("CreateNote alpha: %v", err)
	}

	ev, err := ws.CreateEvent(ctx, "New Event", "2026-12-01T12:00:00Z", nil, "")
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}

	updated := strings.Replace(ev.RawMarkdown, "# New Event", "# Architecture Sync", 1) + "\nLinked to [[alpha]]\n"
	if err := ws.SaveNote(ctx, ev.RelPath, updated); err != nil {
		t.Fatalf("SaveNote event: %v", err)
	}

	evLink := strings.TrimSuffix(ev.RelPath, ".md")
	alphaDoc, err := ws.ReadNote(ctx, "projects/alpha.md")
	if err != nil {
		t.Fatalf("ReadNote alpha: %v", err)
	}
	if !strings.Contains(alphaDoc.Content, "Architecture Sync") || !strings.Contains(alphaDoc.Content, evLink) {
		t.Fatalf("expected projects/alpha.md footer to contain updated event, got:\n%s", alphaDoc.Content)
	}

	daily, err := ws.GetDailyNote(ctx, "2026-12-01")
	if err != nil {
		t.Fatalf("GetDailyNote: %v", err)
	}
	if len(daily.Cards) != 1 || daily.Cards[0].Title != "Architecture Sync" {
		t.Fatalf("expected DailyNote card title 'Architecture Sync', got %+v", daily.Cards)
	}

	removedLink := strings.Replace(updated, "[[alpha]]", "", 1)
	if err := ws.SaveNote(ctx, ev.RelPath, removedLink); err != nil {
		t.Fatalf("SaveNote remove link: %v", err)
	}

	alphaAfter, err := ws.ReadNote(ctx, "projects/alpha.md")
	if err != nil {
		t.Fatalf("ReadNote alpha after remove: %v", err)
	}
	if strings.Contains(alphaAfter.Content, evLink) {
		t.Fatalf("expected event removed from projects/alpha.md footer, got:\n%s", alphaAfter.Content)
	}
}

func TestWorkspaceService_ImportAndReadAsset(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService
	if _, err := ws.CreateMind(ctx, "Work"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}

	pngBytes := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	b64 := "iVBORw0KGgo="
	res, err := ws.ImportAsset(ctx, "diagram.png", b64)
	if err != nil {
		t.Fatalf("ImportAsset png: %v", err)
	}
	if res.RelPath != "assets/images/diagram.png" {
		t.Fatalf("expected assets/images/diagram.png, got %q", res.RelPath)
	}
	if res.Category != "images" || !res.Created || res.LinkMarkdown != "[[assets/images/diagram.png]]" {
		t.Fatalf("unexpected ImportedAssetDTO: %+v", res)
	}

	readB64, err := ws.ReadAssetBase64(ctx, res.RelPath)
	if err != nil {
		t.Fatalf("ReadAssetBase64: %v", err)
	}
	if readB64 != b64 {
		t.Fatalf("expected %q, got %q (raw len=%d)", b64, readB64, len(pngBytes))
	}

	pdfRes, err := ws.ImportAsset(ctx, "Spec.pdf", "JVBERi0xLjQK")
	if err != nil {
		t.Fatalf("ImportAsset pdf: %v", err)
	}
	if pdfRes.RelPath != "assets/pdfs/Spec.pdf" {
		t.Fatalf("expected assets/pdfs/Spec.pdf, got %q", pdfRes.RelPath)
	}
}

func TestWorkspaceService_ImportLocalFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService
	if _, err := ws.CreateMind(ctx, "Work"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}

	tmpDir := t.TempDir()
	imgFile := filepath.Join(tmpDir, "snapshot.png")
	if err := os.WriteFile(imgFile, []byte{0x89, 0x50, 0x4e, 0x47}, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	results, err := ws.ImportLocalFiles(ctx, []string{imgFile})
	if err != nil {
		t.Fatalf("ImportLocalFiles: %v", err)
	}
	if len(results) != 1 || results[0].RelPath != "assets/images/snapshot.png" || results[0].LinkMarkdown != "[[assets/images/snapshot.png]]" {
		t.Fatalf("unexpected ImportLocalFiles result: %+v", results)
	}
}

func TestWorkspaceService_PrunesOrphanAssetsAfterGraceWindow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	appDir := t.TempDir()
	clock := testkit.NewFixedClock(time.Now().UTC())
	fsMap := make(map[string]ports.MindFS)
	container, err := bootstrap.BuildContainer(ctx, config.AppConfig{
		AppDataDir:      appDir,
		DefaultMindsDir: appDir + "/Minds",
		LogLevel:        "info",
	}, bootstrap.Dependencies{
		Clock:         clock,
		SecretStore:   testkit.NewFakeSecretStore(nil),
		EventBus:      testkit.NewInMemoryEventBus(),
		BrowserOpener: testkit.NewFakeBrowserOpener(),
		MindFSFactory: func(rootDir string) (ports.MindFS, error) {
			if existing, ok := fsMap[rootDir]; ok {
				return existing, nil
			}
			mfs := testkit.NewInMemoryMindFS()
			fsMap[rootDir] = mfs
			return mfs, nil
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
		t.Fatalf("BuildContainer: %v", err)
	}
	defer container.Close(ctx)

	ws := container.WorkspaceService
	if _, err := ws.CreateMind(ctx, "PruneMind"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}

	asset, err := ws.ImportAsset(ctx, "photo.png", "iVBORw0KGgo=")
	if err != nil {
		t.Fatalf("ImportAsset: %v", err)
	}

	if _, err := ws.CreateNote(ctx, "notes/doc.md"); err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if err := ws.SaveNote(ctx, "notes/doc.md", "# Doc\n\nSee "+asset.LinkMarkdown+"\n"); err != nil {
		t.Fatalf("SaveNote with link: %v", err)
	}

	// Referenced asset must not be pruned even after advancing past grace window.
	clock.Advance(31 * time.Minute)
	res1, err := ws.PruneAssetsNow(ctx)
	if err != nil {
		t.Fatalf("PruneAssetsNow (referenced): %v", err)
	}
	if len(res1.Trashed) != 0 {
		t.Fatalf("expected 0 trashed while referenced, got %+v", res1.Trashed)
	}

	// Remove the link and prune -> should move to .braindump/trash/assets/.
	if err := ws.SaveNote(ctx, "notes/doc.md", "# Doc\n\nNo link anymore.\n"); err != nil {
		t.Fatalf("SaveNote without link: %v", err)
	}
	res2, err := ws.PruneAssetsNow(ctx)
	if err != nil {
		t.Fatalf("PruneAssetsNow (unreferenced): %v", err)
	}
	if len(res2.Trashed) != 1 || res2.Trashed[0].OriginalPath != asset.RelPath {
		t.Fatalf("expected %s to be trashed, got %+v", asset.RelPath, res2.Trashed)
	}
	if _, err := ws.ReadAssetBase64(ctx, asset.RelPath); err == nil {
		t.Fatalf("expected %s to no longer exist at original path after trashing", asset.RelPath)
	}
}

type blockingChunkEmbedder struct {
	release chan struct{}
}

func (b *blockingChunkEmbedder) ModelID() string { return "blocking-test" }
func (b *blockingChunkEmbedder) Dimensions() int { return 4 }
func (b *blockingChunkEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	if len(text) > 20 {
		select {
		case <-b.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return []float32{1, 0, 0, 0}, nil
}

func TestWorkspaceService_SearchNotesDoesNotBlockOnEmbeddingSync(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	defer c.Close(ctx)

	ws := c.WorkspaceService
	if _, err := ws.CreateMind(ctx, "SearchMind"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}
	if _, err := ws.CreateNote(ctx, "notes/outage.md"); err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if err := ws.SaveNote(ctx, "notes/outage.md", "# Outage\n\nKubernetes cluster pods restarted due to memory limit.\n"); err != nil {
		t.Fatalf("SaveNote: %v", err)
	}

	release := make(chan struct{})
	defer close(release)
	ws.SetEmbeddingProvider(&blockingChunkEmbedder{release: release})

	searchCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start := time.Now()
	hits, err := ws.SearchNotes(searchCtx, "Kubernetes")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("SearchNotes blocked or failed: %v", err)
	}
	if elapsed >= 900*time.Millisecond {
		t.Fatalf("SearchNotes blocked for %v on embedding sync; expected non-blocking return <900ms", elapsed)
	}
	if len(hits) == 0 || hits[0].Path != "notes/outage.md" {
		t.Fatalf("expected immediate FTS hit for notes/outage.md, got %+v", hits)
	}
}

func TestWorkspaceService_EmitsSemanticIndexStatusEvents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	defer c.Close(ctx)

	ws := c.WorkspaceService
	if _, err := ws.CreateMind(ctx, "IndexEventsMind"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}
	if _, err := ws.CreateNote(ctx, "notes/a.md"); err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if err := ws.SaveNote(ctx, "notes/a.md", "# Note A\n\nSome content for embedding.\n"); err != nil {
		t.Fatalf("SaveNote: %v", err)
	}

	var mu sync.Mutex
	var states []string
	done := make(chan struct{})
	unsub := c.EventBus.Subscribe("semantic:index", func(payload any) {
		m, ok := payload.(map[string]any)
		if !ok {
			return
		}
		state, _ := m["state"].(string)
		mu.Lock()
		states = append(states, state)
		if state == "indexed" {
			select {
			case <-done:
			default:
				close(done)
			}
		}
		mu.Unlock()
	})
	defer unsub()

	ws.SetEmbeddingProvider(fakeWorkspaceEmbedder{})

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for semantic:index indexed event; got %v", states)
	}
	mu.Lock()
	if len(states) < 2 || states[0] != "indexing" || states[len(states)-1] != "indexed" {
		mu.Unlock()
		t.Fatalf("expected [indexing ... indexed] states, got %v", states)
	}
	states = nil
	mu.Unlock()

	// Searching when nothing is stale must NOT flash an "indexing" event.
	if _, err := ws.SearchNotes(ctx, "Note A"); err != nil {
		t.Fatalf("SearchNotes failed: %v", err)
	}
	if err := ws.Close(ctx); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, st := range states {
		if st == "indexing" {
			t.Fatalf("unexpected spurious indexing event when no files were stale: %v", states)
		}
	}
}

func TestWorkspaceService_CreateMoveDeleteFolder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService

	if _, err := ws.CreateMind(ctx, "FolderMind"); err != nil {
		t.Fatal(err)
	}

	// 1. Create empty folder and verify it appears in ListFiles.
	if err := ws.CreateFolder(ctx, "Projects/Archive"); err != nil {
		t.Fatalf("CreateFolder failed: %v", err)
	}
	files, err := ws.ListFiles(ctx)
	if err != nil {
		t.Fatalf("ListFiles failed: %v", err)
	}
	var hasProjects, hasArchive bool
	for _, f := range files {
		if f.Path == "Projects" && f.IsDir {
			hasProjects = true
		}
		if f.Path == "Projects/Archive" && f.IsDir {
			hasArchive = true
		}
	}
	if !hasProjects || !hasArchive {
		t.Fatalf("expected Projects and Projects/Archive dirs in ListFiles, got %+v", files)
	}

	// Protected / traversal folder names must fail.
	for _, bad := range []string{"", ".", "events", "events/sub", ".braindump", "../escape"} {
		if err := ws.CreateFolder(ctx, bad); err == nil {
			t.Fatalf("expected CreateFolder(%q) to fail", bad)
		}
	}

	// 2. Move a note into the folder and verify incoming links update.
	if _, err := ws.CreateNote(ctx, "notes/Alpha.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/Ref.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/Ref.md", "# Ref\n\nSee [[notes/Alpha]].\n"); err != nil {
		t.Fatal(err)
	}
	if err := ws.MoveFile(ctx, "notes/Alpha.md", "Projects/Archive/Alpha.md"); err != nil {
		t.Fatalf("MoveFile failed: %v", err)
	}
	refDoc, err := ws.ReadNote(ctx, "notes/Ref.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(refDoc.Content, "[[Projects/Archive/Alpha]]") {
		t.Fatalf("expected link updated to [[Projects/Archive/Alpha]], got:\n%s", refDoc.Content)
	}

	// 3. DeleteFolder removes the folder, its files, and cleans up incoming links.
	if err := ws.DeleteFolder(ctx, "Projects/Archive"); err != nil {
		t.Fatalf("DeleteFolder failed: %v", err)
	}
	if _, err := ws.ReadNote(ctx, "Projects/Archive/Alpha.md"); err == nil {
		t.Fatal("expected deleted note inside folder to be gone")
	}
	filesAfterDelete, err := ws.ListFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range filesAfterDelete {
		if f.Path == "Projects/Archive" {
			t.Fatalf("expected Projects/Archive to be deleted from ListFiles, got %+v", filesAfterDelete)
		}
	}

	// Protected folders cannot be deleted.
	for _, bad := range []string{"", ".", "events", ".braindump", "../escape"} {
		if err := ws.DeleteFolder(ctx, bad); err == nil {
			t.Fatalf("expected DeleteFolder(%q) to fail", bad)
		}
	}
}

type orderTrackingCaptureSession struct {
	onStop func()
}

func (s orderTrackingCaptureSession) Stop() ([]int16, []int16, error) {
	if s.onStop != nil {
		s.onStop()
	}
	return []int16{1, -1}, []int16{2, -2}, nil
}

type orderTrackingCaptureDriver struct {
	onStop func()
}

func (d orderTrackingCaptureDriver) StartCapture(_ context.Context, _ int) (recorder.CaptureSession, error) {
	return orderTrackingCaptureSession{onStop: d.onStop}, nil
}

func TestWorkspaceService_Close_StopsRecordingBeforeSlowSync(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var events []string
	ws := newTestWorkspaceContainer(t).WorkspaceService
	ws.SetCaptureDriver(orderTrackingCaptureDriver{
		onStop: func() {
			events = append(events, "stop_recording")
		},
	})
	ws.SetRemoteStoreFactory(func(syncCtx context.Context, _ string, _ string, _ mind.SyncConfig, _ ports.SecretStore) (remote.RemoteStore, func() error, error) {
		events = append(events, "sync_start")
		// Simulate a slow/stalled network sync that waits until context cancellation.
		<-syncCtx.Done()
		return nil, nil, syncCtx.Err()
	})

	if _, err := ws.CreateMind(ctx, "SlowSyncMind"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.SaveSyncSettings(ctx, bootstrap.SyncSettingsDTO{
		Provider:       "s3",
		BucketOrRepo:   "bucket",
		RegionOrBranch: "us-west-2",
		Prefix:         "BrainDump/SlowSyncMind",
	}, bootstrap.SyncCredentialsDTO{AccessKeyOrToken: "AKIA", SecretKey: "SEC"}); err != nil {
		t.Fatal(err)
	}
	ev, err := ws.QuickCapture(ctx, "Standup", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.StartRecording(ctx, ev.RelPath); err != nil {
		t.Fatal(err)
	}

	shutdownCtx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()

	if err := ws.Close(shutdownCtx); err != nil {
		t.Fatalf("ws.Close() should not fail local teardown on slow sync, got: %v", err)
	}
	if ws.GetRecordingStatus(ctx).Active {
		t.Fatal("expected active recording to be stopped before slow sync timed out")
	}
	if len(events) < 2 || events[0] != "stop_recording" || events[1] != "sync_start" {
		t.Fatalf("expected stop_recording before sync_start, got order: %v", events)
	}
}

func TestWorkspaceService_SelectSemanticModel_PropagatesWriteErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws := newTestWorkspaceContainer(t).WorkspaceService
	// Point modelsDir under a regular file so os.MkdirAll / os.WriteFile fail deterministically.
	blockerFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blockerFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws.SetAppSettingsStore(config.NewAppSettingsStore(blockerFile))
	ws.ConfigureSemanticModels(filepath.Join(blockerFile, "models"), nil, nil)

	if _, err := ws.SelectSemanticModel(ctx, ""); err == nil {
		t.Fatal("expected SelectSemanticModel to propagate active.txt/MkdirAll write error")
	}
}

func TestWorkspaceService_DirtyBuffers_TracksAndClearsDirtyNotes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws := newTestWorkspaceContainer(t).WorkspaceService
	if _, err := ws.CreateMind(ctx, "DirtyMind"); err != nil {
		t.Fatal(err)
	}

	initial, err := ws.DirtyBuffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(initial) != 0 {
		t.Fatalf("expected 0 initial dirty buffers, got %+v", initial)
	}

	if err := ws.SetDirtyBuffer(ctx, "notes/draft.md", "unsaved ![[assets/images/pic.png]]", true); err != nil {
		t.Fatalf("SetDirtyBuffer(dirty=true) error: %v", err)
	}
	dirty, err := ws.DirtyBuffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(dirty) != 1 || dirty[0].RelPath != "notes/draft.md" || dirty[0].Content != "unsaved ![[assets/images/pic.png]]" {
		t.Fatalf("unexpected dirty buffers: %+v", dirty)
	}

	if err := ws.SetDirtyBuffer(ctx, "notes/draft.md", "", false); err != nil {
		t.Fatalf("SetDirtyBuffer(dirty=false) error: %v", err)
	}
	cleared, err := ws.DirtyBuffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(cleared) != 0 {
		t.Fatalf("expected 0 dirty buffers after clear, got %+v", cleared)
	}
}

func TestWorkspaceService_ResolveSyncConflictsWithMerge(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	sharedBucket := memblob.OpenBucket(nil)
	defer sharedBucket.Close()
	factory := func(_ context.Context, mindID, _ string, _ mind.SyncConfig, _ ports.SecretStore) (remote.RemoteStore, func() error, error) {
		adapter, err := remote.NewBlobSyncAdapter(sharedBucket, "BrainDump/"+mindID)
		return adapter, nil, err
	}

	ws1 := newTestWorkspaceContainer(t).WorkspaceService
	ws1.SetRemoteStoreFactory(factory)
	ws2 := newTestWorkspaceContainer(t).WorkspaceService
	ws2.SetRemoteStoreFactory(factory)

	// Invalid resolution and missing merged content fail fast.
	if _, err := ws1.ResolveSyncConflictsWithMerge(ctx, map[string]string{
		"notes/a.md": "invalid_choice",
	}, nil); err == nil {
		t.Fatal("expected error for invalid conflict resolution")
	}
	if _, err := ws1.ResolveSyncConflictsWithMerge(ctx, map[string]string{
		"notes/a.md": "use_merged",
	}, nil); err == nil {
		t.Fatal("expected error when use_merged is missing merged content")
	}

	// Create a real conflict between two workspaces sharing the same MindID/remote prefix.
	st1, err := ws1.CreateMind(ctx, "MergeMind")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws1.SaveSyncSettings(ctx, bootstrap.SyncSettingsDTO{
		Provider:     "s3",
		BucketOrRepo: "bucket-merge",
		Prefix:       "BrainDump/shared-merge",
	}, bootstrap.SyncCredentialsDTO{AccessKeyOrToken: "AKIA", SecretKey: "SEC"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ws1.CreateNote(ctx, "notes/conflict.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws1.SaveNote(ctx, "notes/conflict.md", "# Shared\nRemote version\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws1.TriggerSync(ctx); err != nil {
		t.Fatalf("ws1 TriggerSync: %v", err)
	}

	// Second workspace uses the same remote prefix via a different MindID? No, use the same MindID?
	// SyncSettings on ws2 with same prefix/bucket works when ws2 has its own MindID if factory ignores MindID:
	ws2.SetRemoteStoreFactory(func(_ context.Context, _, _ string, _ mind.SyncConfig, _ ports.SecretStore) (remote.RemoteStore, func() error, error) {
		adapter, err := remote.NewBlobSyncAdapter(sharedBucket, "BrainDump/"+st1.ActiveMind.MindID)
		return adapter, nil, err
	})
	if _, err := ws2.CreateMind(ctx, "MergeMind2"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws2.SaveSyncSettings(ctx, bootstrap.SyncSettingsDTO{
		Provider:     "s3",
		BucketOrRepo: "bucket-merge",
		Prefix:       "BrainDump/" + st1.ActiveMind.MindID,
	}, bootstrap.SyncCredentialsDTO{AccessKeyOrToken: "AKIA", SecretKey: "SEC"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ws2.CreateNote(ctx, "notes/conflict.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws2.SaveNote(ctx, "notes/conflict.md", "# Shared\nLocal version\n"); err != nil {
		t.Fatal(err)
	}

	conflictRes, err := ws2.TriggerSync(ctx)
	if err != nil {
		t.Fatalf("ws2 TriggerSync: %v", err)
	}
	if len(conflictRes.Conflicts) != 1 || conflictRes.Conflicts[0].Path != "notes/conflict.md" {
		t.Fatalf("expected 1 conflict on notes/conflict.md, got %+v", conflictRes)
	}

	resolved, err := ws2.ResolveSyncConflictsWithMerge(ctx,
		map[string]string{"notes/conflict.md": "use_merged"},
		map[string]string{"notes/conflict.md": "# Shared\nMerged both\n"},
	)
	if err != nil {
		t.Fatalf("ResolveSyncConflictsWithMerge failed: %v", err)
	}
	if resolved.Status.State != string(syncpkg.StateSynced) || resolved.Uploaded != 1 {
		t.Fatalf("unexpected resolved result: %+v", resolved)
	}
	noteContent, err := ws2.ReadNote(ctx, "notes/conflict.md")
	if err != nil {
		t.Fatal(err)
	}
	if noteContent.Content != "# Shared\nMerged both\n" {
		t.Fatalf("unexpected merged note content: %q", noteContent.Content)
	}
}

func TestWorkspaceService_GetBacklinksAndFileHistoryRestore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	ws := c.WorkspaceService

	if _, err := ws.CreateMind(ctx, "Work"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}
	if _, err := ws.CreateNote(ctx, "notes/Target.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/Target.md", "# Target\n\nVersion 1.\n"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/Target.md", "# Target\n\nVersion 2.\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := ws.CreateNote(ctx, "notes/Source.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/Source.md", "# Source\n\nReference to [[notes/Target|Target]].\n"); err != nil {
		t.Fatal(err)
	}

	// Ensure SQLite index is up to date (e.g. via SearchNotes or EnsureIndexer)
	if _, err := ws.SearchNotes(ctx, "Target"); err != nil {
		t.Fatal(err)
	}

	backlinks, err := ws.GetBacklinks(ctx, "notes/Target.md")
	if err != nil {
		t.Fatalf("GetBacklinks: %v", err)
	}
	if len(backlinks) != 1 || backlinks[0].SourcePath != "notes/Source.md" || backlinks[0].LineNumber != 3 {
		t.Fatalf("expected 1 backlink from notes/Source.md:3, got %+v", backlinks)
	}
	if !strings.Contains(backlinks[0].Snippet, "[[notes/Target") {
		t.Fatalf("expected snippet to contain link, got %q", backlinks[0].Snippet)
	}

	snaps, err := ws.ListFileHistory(ctx, "notes/Target.md")
	if err != nil {
		t.Fatalf("ListFileHistory: %v", err)
	}
	if len(snaps) < 2 {
		t.Fatalf("expected at least 2 history snapshots for notes/Target.md, got %d", len(snaps))
	}

	// Oldest snapshot is Version 1 (snaps are newest-first)
	oldest := snaps[len(snaps)-1]
	restored, err := ws.RestoreFileHistory(ctx, "notes/Target.md", oldest.SnapshotID)
	if err != nil {
		t.Fatalf("RestoreFileHistory: %v", err)
	}
	if restored != "# Target\n\nVersion 1.\n" {
		t.Fatalf("expected Version 1 restored, got %q", restored)
	}
	readBack, err := ws.ReadNote(ctx, "notes/Target.md")
	if err != nil {
		t.Fatal(err)
	}
	if readBack.Content != "# Target\n\nVersion 1.\n" {
		t.Fatalf("expected file on disk updated to Version 1, got %q", readBack.Content)
	}
}

func TestWorkspaceService_EmitsNoteSavedAndFilesChangedEvents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	ws := c.WorkspaceService

	var savedEvents []bootstrap.NoteSavedEvent
	var filesChangedCount int
	unsubSaved := c.EventBus.Subscribe(bootstrap.TopicNoteSaved, func(p any) {
		if ev, ok := p.(bootstrap.NoteSavedEvent); ok {
			savedEvents = append(savedEvents, ev)
		}
	})
	defer unsubSaved()
	unsubFiles := c.EventBus.Subscribe(bootstrap.TopicFilesChanged, func(any) {
		filesChangedCount++
	})
	defer unsubFiles()

	if _, err := ws.CreateMind(ctx, "Sync"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/Live.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/Live.md", "# Live\n\nSynced across windows.\n"); err != nil {
		t.Fatal(err)
	}

	if len(savedEvents) != 1 || savedEvents[0].RelPath != "notes/Live.md" || savedEvents[0].Content != "# Live\n\nSynced across windows.\n" {
		t.Fatalf("expected 1 NoteSavedEvent for notes/Live.md, got %+v", savedEvents)
	}
	if filesChangedCount < 1 {
		t.Fatalf("expected TopicFilesChanged emitted on CreateNote, got %d", filesChangedCount)
	}
}

func TestWorkspaceService_DeleteMovesToTrashAndRestoreRecoversFile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	ws := c.WorkspaceService

	if _, err := ws.CreateMind(ctx, "Trash"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/RecoverMe.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/RecoverMe.md", "# Recover Me\n\nImportant text.\n"); err != nil {
		t.Fatal(err)
	}
	if err := ws.DeleteFile(ctx, "notes/RecoverMe.md"); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	if _, err := ws.ReadNote(ctx, "notes/RecoverMe.md"); err == nil {
		t.Fatal("expected deleted note to be unreadable before restore")
	}

	items, err := ws.ListTrash(ctx)
	if err != nil {
		t.Fatalf("ListTrash: %v", err)
	}
	if len(items) != 1 || items[0].OriginalPath != "notes/RecoverMe.md" {
		t.Fatalf("expected 1 trash item for notes/RecoverMe.md, got %+v", items)
	}

	restoredPath, err := ws.RestoreFromTrash(ctx, items[0].ID)
	if err != nil {
		t.Fatalf("RestoreFromTrash: %v", err)
	}
	if restoredPath != "notes/RecoverMe.md" {
		t.Fatalf("expected restored path notes/RecoverMe.md, got %q", restoredPath)
	}
	doc, err := ws.ReadNote(ctx, "notes/RecoverMe.md")
	if err != nil {
		t.Fatalf("ReadNote after restore: %v", err)
	}
	if doc.Content != "# Recover Me\n\nImportant text.\n" {
		t.Fatalf("unexpected restored content: %q", doc.Content)
	}
}

type fakeTierEmbedder struct{}

func (f *fakeTierEmbedder) ModelID() string { return "fake-tier" }
func (f *fakeTierEmbedder) Dimensions() int { return 2 }
func (f *fakeTierEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	lower := strings.ToLower(text)
	if strings.Contains(lower, "alpha beta") || strings.Contains(lower, "conceptual") || strings.Contains(lower, "alpha") {
		return []float32{1, 0}, nil
	}
	return []float32{0, 1}, nil
}

func TestWorkspaceService_SearchNotesRanksExactThenKeywordThenSemantic(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	defer c.Close(ctx)

	ws := c.WorkspaceService
	if _, err := ws.CreateMind(ctx, "TierMind"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/semantic-only.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/semantic-only.md", "# Concept\n\nPurely conceptual overlap without the literal terms.\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/keyword-only.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/keyword-only.md", "# Keyword\n\nalpha appears first, then many unrelated words before beta appears here.\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/exact.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/exact.md", "# Exact\n\nContains the exact phrase alpha beta right here.\n"); err != nil {
		t.Fatal(err)
	}

	indexed := make(chan struct{})
	unsub := c.EventBus.Subscribe("semantic:index", func(payload any) {
		if m, ok := payload.(map[string]any); ok && m["state"] == "indexed" {
			select {
			case <-indexed:
			default:
				close(indexed)
			}
		}
	})
	defer unsub()

	ws.SetEmbeddingProvider(&fakeTierEmbedder{})
	if _, err := ws.SearchNotes(ctx, "alpha"); err != nil {
		t.Fatalf("warmup SearchNotes: %v", err)
	}
	select {
	case <-indexed:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for semantic:index indexed state")
	}

	hits, err := ws.SearchNotes(ctx, "alpha beta")
	if err != nil {
		t.Fatalf("SearchNotes: %v", err)
	}
	if len(hits) < 3 {
		t.Fatalf("expected at least 3 hits (exact, keyword, semantic), got %+v", hits)
	}
	if hits[0].Path != "notes/exact.md" || hits[0].MatchType != "exact" {
		t.Fatalf("expected hits[0] to be notes/exact.md with MatchType=exact, got %+v", hits[0])
	}
	if hits[1].Path != "notes/keyword-only.md" || (hits[1].MatchType != "hybrid" && hits[1].MatchType != "lexical") {
		t.Fatalf("expected hits[1] to be notes/keyword-only.md with keyword/hybrid MatchType, got %+v", hits[1])
	}
	if hits[2].Path != "notes/semantic-only.md" || hits[2].MatchType != "semantic" {
		t.Fatalf("expected hits[2] to be notes/semantic-only.md with MatchType=semantic, got %+v", hits[2])
	}
}

func TestWorkspaceService_RemoveSemanticModelAndRebuildIndex(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	defer c.Close(ctx)

	ws := c.WorkspaceService
	if _, err := ws.CreateMind(ctx, "ModelMgmtMind"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/alpha.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/alpha.md", "# Alpha\n\nSemantic test body.\n"); err != nil {
		t.Fatal(err)
	}

	modelsDir := t.TempDir()
	spec := semantic.ModelSpec{
		ID:          "bge-small-en-v1.5",
		Name:        "bge-small-en-v1.5",
		Description: "Test model",
		Dimensions:  2,
		SizeMB:      1,
		BaseURL:     "https://example.invalid/bge",
	}
	modelDir := filepath.Join(modelsDir, spec.ID)
	if err := os.MkdirAll(modelDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modelDir, "vocab.txt"), []byte("[PAD]\n[UNK]\n[CLS]\n[SEP]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modelDir, "config.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modelDir, "model.safetensors"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws.ConfigureSemanticModels(modelsDir, nil, []semantic.ModelSpec{spec})
	ws.SetEmbeddingProvider(&fakeTierEmbedder{})

	// RebuildSemanticIndex clears cached embeddings and re-triggers background indexing.
	rebuilt, err := ws.RebuildSemanticIndex(ctx)
	if err != nil {
		t.Fatalf("RebuildSemanticIndex: %v", err)
	}
	if rebuilt.ActiveModelID == "" {
		t.Fatalf("expected active model after rebuild, got %+v", rebuilt)
	}

	// RemoveSemanticModel deletes the model directory from disk and clears active model if it matches.
	afterRemove, err := ws.RemoveSemanticModel(ctx, spec.ID)
	if err != nil {
		t.Fatalf("RemoveSemanticModel: %v", err)
	}
	if _, statErr := os.Stat(modelDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected %s to be removed from disk, stat err=%v", modelDir, statErr)
	}
	if len(afterRemove.Models) != 1 || afterRemove.Models[0].Installed {
		t.Fatalf("expected model to report Installed=false after removal, got %+v", afterRemove.Models)
	}
}

func TestWorkspaceService_SetMindsDirMoveAndLocate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	appDir := filepath.Join(tmp, "appdata")
	defaultDir := filepath.Join(tmp, "BrainDump")
	movedDir := filepath.Join(tmp, "CustomBrainDump")
	externalMovedDir := filepath.Join(tmp, "MovedOutside")

	reg, err := mind.NewFileRegistryStore(appDir)
	if err != nil {
		t.Fatalf("NewFileRegistryStore: %v", err)
	}
	c, err := bootstrap.BuildContainer(ctx, config.AppConfig{
		AppDataDir:      appDir,
		DefaultMindsDir: defaultDir,
		LogLevel:        "info",
	}, bootstrap.Dependencies{
		Clock:              testkit.NewFixedClock(time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)),
		SecretStore:        testkit.NewFakeSecretStore(nil),
		EventBus:           testkit.NewInMemoryEventBus(),
		BrowserOpener:      testkit.NewFakeBrowserOpener(),
		MindFSFactory:      localfs.NewSandboxedMindFS,
		MindScaffolder:     mind.NewOSDirScaffolder(),
		MindRegistry:       reg,
		GlobalSessionStore: session.NewInMemoryGlobalSessionStore(),
		WindowDriver: session.NewFakeNativeWindowDriver([]session.DisplayBounds{
			{ID: "primary", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
		}),
		WebPageFetcher: fakePageFetcher{},
	})
	if err != nil {
		t.Fatalf("BuildContainer: %v", err)
	}
	defer func() { _ = c.Close(ctx) }()

	ws := c.WorkspaceService
	state, err := ws.GetWorkspaceState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.MindsDir != defaultDir || state.MindsDirMissing {
		t.Fatalf("expected initial MindsDir=%q missing=false, got (%q, %v)", defaultDir, state.MindsDir, state.MindsDirMissing)
	}

	// Create a Mind and a note inside it.
	created, err := ws.CreateMind(ctx, "Work")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/hello.md"); err != nil {
		t.Fatal(err)
	}
	if created.ActiveMind == nil || created.ActiveMind.RootDir != filepath.Join(defaultDir, "Work") {
		t.Fatalf("unexpected created ActiveMind: %+v", created.ActiveMind)
	}

	// Move existing Minds into movedDir.
	relocated, err := ws.SetMindsDir(ctx, movedDir, true)
	if err != nil {
		t.Fatalf("SetMindsDir(move=true): %v", err)
	}
	if relocated.MindsDir != movedDir {
		t.Fatalf("expected MindsDir=%q, got %q", movedDir, relocated.MindsDir)
	}
	if relocated.ActiveMind == nil || relocated.ActiveMind.RootDir != filepath.Join(movedDir, "Work") {
		t.Fatalf("expected ActiveMind moved to %s, got %+v", filepath.Join(movedDir, "Work"), relocated.ActiveMind)
	}
	if _, statErr := os.Stat(filepath.Join(movedDir, "Work", "notes", "hello.md")); statErr != nil {
		t.Fatalf("expected moved note on disk, stat err=%v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(defaultDir, "Work")); !os.IsNotExist(statErr) {
		t.Fatalf("expected old Mind dir removed, stat err=%v", statErr)
	}
	if doc, readErr := ws.ReadNote(ctx, "notes/hello.md"); readErr != nil || doc.RelPath != "notes/hello.md" {
		t.Fatalf("expected ReadNote to succeed immediately after move, got (%+v, err=%v)", doc, readErr)
	}
	if files, listErr := ws.ListFiles(ctx); listErr != nil || len(files) == 0 {
		t.Fatalf("expected ListFiles to succeed immediately after move, got (%+v, err=%v)", files, listErr)
	}

	// Simulate external move outside Brain Dump.
	if err := ws.Close(ctx); err != nil {
		t.Logf("ws.Close: %v", err)
	}
	if err := os.Rename(movedDir, externalMovedDir); err != nil {
		t.Fatalf("os.Rename: %v", err)
	}
	missingState, err := ws.GetWorkspaceState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !missingState.MindsDirMissing {
		t.Fatalf("expected MindsDirMissing=true after external move, got %+v", missingState)
	}

	// Locate the externally moved folder.
	locatedState, err := ws.LocateMindsDir(ctx, externalMovedDir)
	if err != nil {
		t.Fatalf("LocateMindsDir: %v", err)
	}
	if locatedState.MindsDir != externalMovedDir || locatedState.MindsDirMissing {
		t.Fatalf("expected located MindsDir=%q missing=false, got (%q, %v)", externalMovedDir, locatedState.MindsDir, locatedState.MindsDirMissing)
	}
	if locatedState.ActiveMind == nil || locatedState.ActiveMind.RootDir != filepath.Join(externalMovedDir, "Work") {
		t.Fatalf("expected rediscovered ActiveMind in %s, got %+v", externalMovedDir, locatedState.ActiveMind)
	}
}

func TestWorkspaceService_IncrementalIndexingAndSearch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	container := newTestWorkspaceContainer(t)
	ws := container.WorkspaceService

	if _, err := ws.CreateMind(ctx, "IncMind"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "Notes/Alpha.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "Notes/Alpha.md", "---\naliases: [AlphaAlias]\n---\n# Alpha\nUniqueToken_xyz123\n- [ ] Ship Phase A\n"); err != nil {
		t.Fatal(err)
	}

	// SearchNotes must find the newly saved mid-word token and line number immediately.
	hits, err := ws.SearchNotes(ctx, "Token_xyz")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 || hits[0].Path != "Notes/Alpha.md" || hits[0].LineNumber != 5 {
		t.Fatalf("expected SearchNotes to find Notes/Alpha.md line 5, got %+v", hits)
	}

	// ListFiles must return aliases from the index.
	files, err := ws.ListFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var foundAlpha bool
	for _, f := range files {
		if f.Path == "Notes/Alpha.md" {
			foundAlpha = true
			if len(f.Aliases) != 1 || f.Aliases[0] != "AlphaAlias" {
				t.Fatalf("expected Aliases=[AlphaAlias], got %+v", f.Aliases)
			}
		}
	}
	if !foundAlpha {
		t.Fatal("expected Notes/Alpha.md in ListFiles")
	}

	// RenameNote must remove the old path from SQLite and index the new path.
	if err := ws.RenameNote(ctx, "Notes/Alpha.md", "Notes/Beta.md"); err != nil {
		t.Fatal(err)
	}
	hitsOld, err := ws.SearchNotes(ctx, "Alpha.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hitsOld {
		if h.Path == "Notes/Alpha.md" {
			t.Fatalf("expected Notes/Alpha.md removed from search after RenameNote, got %+v", hitsOld)
		}
	}
	hitsNew, err := ws.SearchNotes(ctx, "Token_xyz")
	if err != nil {
		t.Fatal(err)
	}
	if len(hitsNew) == 0 || hitsNew[0].Path != "Notes/Beta.md" {
		t.Fatalf("expected Notes/Beta.md in search after RenameNote, got %+v", hitsNew)
	}
}

func TestWorkspaceService_STTStatusAndCloudSettings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws := newTestWorkspaceContainer(t).WorkspaceService
	if _, err := ws.CreateMind(ctx, "STTMind"); err != nil {
		t.Fatalf("CreateMind failed: %v", err)
	}
	modelsDir := t.TempDir()
	ws.ConfigureSemanticModels(modelsDir, nil, nil)

	status, err := ws.GetSTTStatus(ctx)
	if err != nil {
		t.Fatalf("GetSTTStatus failed: %v", err)
	}
	if status.ModelsDir == "" || len(status.Models) < 3 {
		t.Fatalf("unexpected STTStatus: %+v", status)
	}

	if _, err := ws.SaveSTTSettings(ctx, "deepgram", "dg-secret-key", "nova-3"); err != nil {
		t.Fatalf("SaveSTTSettings(deepgram) failed: %v", err)
	}
	updated, err := ws.GetSTTStatus(ctx)
	if err != nil {
		t.Fatalf("GetSTTStatus after SaveSTTSettings: %v", err)
	}
	if updated.STTProvider != "deepgram" || !updated.HasSavedAPIKey || updated.STTModel != "nova-3" {
		t.Fatalf("unexpected updated STTStatus: %+v", updated)
	}

	if _, err := ws.SaveSTTSettings(ctx, "gemini", "", ""); err != nil {
		t.Fatalf("SaveSTTSettings(gemini) failed: %v", err)
	}
	geminiStatus, err := ws.GetSTTStatus(ctx)
	if err != nil {
		t.Fatalf("GetSTTStatus after switching to gemini: %v", err)
	}
	if geminiStatus.STTProvider != "gemini" || geminiStatus.STTModel != "" || geminiStatus.DefaultSTTModel != "gemini-3.5-flash-lite" {
		t.Fatalf("expected provider switch to reset custom model and expose gemini-3.5-flash-lite default, got %+v", geminiStatus)
	}
}

func TestWorkspaceService_AudioSettingsPersistenceAndDefaults(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws := newTestWorkspaceContainer(t).WorkspaceService
	if _, err := ws.CreateMind(ctx, "AudioSettingsMind"); err != nil {
		t.Fatalf("CreateMind failed: %v", err)
	}

	// Defaults: both echo cancellation and residual echo suppression enabled.
	def, err := ws.GetAudioSettings(ctx)
	if err != nil {
		t.Fatalf("GetAudioSettings failed: %v", err)
	}
	if !def.EchoCancellation || !def.ResidualEchoSuppression {
		t.Fatalf("expected both audio toggles enabled by default, got %+v", def)
	}

	// Save STT settings first, then toggle audio settings; neither should clobber the other.
	if _, err := ws.SaveSTTSettings(ctx, "deepgram", "dg-key", ""); err != nil {
		t.Fatalf("SaveSTTSettings failed: %v", err)
	}
	saved, err := ws.SaveAudioSettings(ctx, recorder.ProcessingOptions{
		EchoCancellation:        true,
		ResidualEchoSuppression: false,
	})
	if err != nil {
		t.Fatalf("SaveAudioSettings failed: %v", err)
	}
	if !saved.EchoCancellation || saved.ResidualEchoSuppression {
		t.Fatalf("unexpected saved audio settings: %+v", saved)
	}

	got, err := ws.GetAudioSettings(ctx)
	if err != nil {
		t.Fatalf("GetAudioSettings after save failed: %v", err)
	}
	if !got.EchoCancellation || got.ResidualEchoSuppression {
		t.Fatalf("unexpected GetAudioSettings after save: %+v", got)
	}

	// Verify STT settings were preserved.
	stt, err := ws.GetSTTStatus(ctx)
	if err != nil {
		t.Fatalf("GetSTTStatus after SaveAudioSettings failed: %v", err)
	}
	if stt.STTProvider != "deepgram" || !stt.HasSavedAPIKey {
		t.Fatalf("SaveAudioSettings clobbered STT settings: %+v", stt)
	}
}

func TestWorkspaceService_AppSettingsUnifiedStorageAndNoAbsoluteWhisperPaths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	appDir := t.TempDir()
	modelsDir := filepath.Join(appDir, "models")
	ws := newTestWorkspaceContainer(t).WorkspaceService
	ws.SetAppSettingsStore(config.NewAppSettingsStore(appDir))
	ws.ConfigureSemanticModels(modelsDir, nil, nil)

	if _, err := ws.CreateMind(ctx, "UnifiedSettingsMind"); err != nil {
		t.Fatalf("CreateMind failed: %v", err)
	}

	// Save UI preferences & last PDF export dir into <AppDataDir>/settings.json.
	savedPrefs, err := ws.SaveUIPreferences(ctx, config.UIPreferences{
		EventTimeRounding:   15,
		TimeFormat:          "12h",
		NoteEventsSortOrder: "newest",
		DailyNoteSortOrder:  "oldest",
		EventCardMaxLines:   25,
		ShowLineNumbers:     true,
		ThemeMode:           "light",
		LinkColor:           "#56b6c2",
	})
	if err != nil {
		t.Fatalf("SaveUIPreferences failed: %v", err)
	}
	if savedPrefs.Preferences == nil || savedPrefs.Preferences.ThemeMode != "light" || !savedPrefs.Preferences.ShowLineNumbers {
		t.Fatalf("unexpected savedPrefs: %+v", savedPrefs)
	}

	exportDir := t.TempDir()
	if _, err := ws.SaveLastPDFExportDir(ctx, exportDir); err != nil {
		t.Fatalf("SaveLastPDFExportDir failed: %v", err)
	}

	// Seed an installed whisper model and select it.
	whisperDir := filepath.Join(modelsDir, "whisper")
	if err := os.MkdirAll(whisperDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(whisperDir, "ggml-base.en.bin"), []byte("ggml-stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	stt, err := ws.SelectWhisperModel(ctx, "base.en")
	if err != nil {
		t.Fatalf("SelectWhisperModel failed: %v", err)
	}
	if stt.WhisperModel == "" {
		t.Fatal("expected resolved WhisperModel path in STTStatus")
	}

	// Verify active.txt was NOT created inside models/whisper/ and settings.json holds WhisperModelID.
	if _, err := os.Stat(filepath.Join(whisperDir, "active.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected no active.txt inside models/whisper/, got err=%v", err)
	}
	appCfg, err := ws.GetAppSettings(ctx)
	if err != nil {
		t.Fatalf("GetAppSettings failed: %v", err)
	}
	if appCfg.WhisperModelID != "base.en" || appCfg.LastPDFExportDir != exportDir || appCfg.Preferences == nil {
		t.Fatalf("unexpected GetAppSettings: %+v", appCfg)
	}

	// Verify per-Mind ai-settings.json does NOT persist host-specific absolute WhisperModel paths.
	aiCfg, err := ws.GetAISettings(ctx)
	if err != nil {
		t.Fatalf("GetAISettings failed: %v", err)
	}
	if aiCfg.WhisperModel != "" {
		t.Fatalf("expected per-Mind ai-settings.json WhisperModel to stay empty (portable), got %q", aiCfg.WhisperModel)
	}
}

type fakeExternalFileOpener struct {
	opened []string
	apps   []string
}

func (f *fakeExternalFileOpener) OpenFile(_ context.Context, relPath string) error {
	f.opened = append(f.opened, relPath)
	f.apps = append(f.apps, "")
	return nil
}

func (f *fakeExternalFileOpener) OpenFileWithApp(_ context.Context, relPath, appPath string) error {
	f.opened = append(f.opened, relPath)
	f.apps = append(f.apps, appPath)
	return nil
}

func TestWorkspaceService_OpenAssetInExternalApp(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ws := newTestWorkspaceContainer(t).WorkspaceService
	ws.SetAppSettingsStore(config.NewAppSettingsStore(t.TempDir()))
	opener := &fakeExternalFileOpener{}
	ws.SetExternalFileOpenerFactory(func(string) (assets.ExternalFileOpener, error) {
		return opener, nil
	})

	if _, err := ws.CreateMind(ctx, "ExtAppMind"); err != nil {
		t.Fatal(err)
	}
	imported, err := ws.ImportAsset(ctx, "deck.pptx", "UEsDBBQ=")
	if err != nil {
		t.Fatalf("ImportAsset failed: %v", err)
	}
	if err := ws.OpenAssetInExternalApp(ctx, imported.RelPath); err != nil {
		t.Fatalf("OpenAssetInExternalApp failed: %v", err)
	}
	if len(opener.opened) != 1 || opener.opened[0] != imported.RelPath || opener.apps[0] != "" {
		t.Fatalf("expected [%s] with default app, got opened=%+v apps=%+v", imported.RelPath, opener.opened, opener.apps)
	}

	// Configure machine-local custom app override for powerpoint and verify it is used.
	if _, err := ws.SaveUIPreferences(ctx, config.UIPreferences{
		ExternalAppOverrides: map[string]string{
			"powerpoint": "/usr/bin/libreoffice",
		},
	}); err != nil {
		t.Fatalf("SaveUIPreferences failed: %v", err)
	}
	if err := ws.OpenAssetInExternalApp(ctx, imported.RelPath); err != nil {
		t.Fatalf("OpenAssetInExternalApp with override failed: %v", err)
	}
	if len(opener.apps) != 2 || opener.apps[1] != "/usr/bin/libreoffice" {
		t.Fatalf("expected custom app /usr/bin/libreoffice, got %+v", opener.apps)
	}

	// Non-allowlisted executable extension must be rejected.
	if err := ws.OpenAssetInExternalApp(ctx, "assets/other/run.sh"); err == nil {
		t.Fatal("expected non-allowlisted extension to fail")
	}
}

func TestVirtualNotes_ReadSearchAndMaterialize(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ws := newTestWorkspaceContainer(t).WorkspaceService
	if _, err := ws.CreateMind(ctx, "Virtual Mind"); err != nil {
		t.Fatal(err)
	}

	ev, err := ws.QuickCapture(ctx, "Discuss [[Roadmap Topic]]", nil)
	if err != nil {
		t.Fatalf("QuickCapture: %v", err)
	}

	// Reading an uncreated note with no incoming links still fails.
	if _, err := ws.ReadNote(ctx, "Unlinked Note.md"); err == nil {
		t.Fatal("expected ReadNote on unlinked missing note to fail")
	}

	// Reading an uncreated note that IS linked returns a virtual NoteDocument with its linked events.
	vDoc, err := ws.ReadNote(ctx, "Roadmap Topic.md")
	if err != nil {
		t.Fatalf("ReadNote virtual note: %v", err)
	}
	if !vDoc.IsVirtual || vDoc.RelPath != "Roadmap Topic.md" || vDoc.Title != "Roadmap Topic" {
		t.Fatalf("unexpected virtual NoteDocument: %+v", vDoc)
	}
	if !strings.Contains(vDoc.Content, "# Roadmap Topic") || !strings.Contains(vDoc.Content, strings.TrimSuffix(ev.RelPath, ".md")) {
		t.Fatalf("expected virtual note content to include heading and event link %q, got:\n%s", ev.RelPath, vDoc.Content)
	}

	// SearchNotes and ListVirtualNotes surface the virtual note.
	vList, err := ws.ListVirtualNotes(ctx)
	if err != nil {
		t.Fatalf("ListVirtualNotes: %v", err)
	}
	if len(vList) != 1 || vList[0] != "Roadmap Topic.md" {
		t.Fatalf("expected [Roadmap Topic.md], got %v", vList)
	}

	hits, err := ws.SearchNotes(ctx, "Roadmap")
	if err != nil {
		t.Fatalf("SearchNotes: %v", err)
	}
	foundVirtual := false
	for _, h := range hits {
		if h.Path == "Roadmap Topic.md" && h.MatchType == "virtual" {
			foundVirtual = true
		}
	}
	if !foundVirtual {
		t.Fatalf("expected virtual SearchHit for Roadmap Topic.md, got %+v", hits)
	}

	// Saving body content materializes the note on disk and removes it from virtual notes.
	if err := ws.SaveNote(ctx, "Roadmap Topic.md", "# Roadmap Topic\n\nReal notes here.\n"); err != nil {
		t.Fatalf("SaveNote materialize: %v", err)
	}
	vListAfter, err := ws.ListVirtualNotes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(vListAfter) != 0 {
		t.Fatalf("expected 0 virtual notes after materialize, got %v", vListAfter)
	}
	realDoc, err := ws.ReadNote(ctx, "Roadmap Topic.md")
	if err != nil {
		t.Fatal(err)
	}
	if realDoc.IsVirtual {
		t.Fatalf("expected IsVirtual=false after materializing, got %+v", realDoc)
	}
}

func TestWorkspaceService_MergeNotes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ws := newTestWorkspaceContainer(t).WorkspaceService
	if _, err := ws.CreateMind(ctx, "Merge Mind"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "brad.md", "# brad\n\nNotes from root.\n"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "people/brad.md", "# Brad\n\nNotes in folder.\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.QuickCapture(ctx, "Call with [[brad]]", nil); err != nil {
		t.Fatal(err)
	}

	if err := ws.MergeNotes(ctx, "brad.md", "people/brad.md"); err != nil {
		t.Fatalf("MergeNotes: %v", err)
	}
	if _, err := ws.ReadNote(ctx, "brad.md"); err == nil {
		t.Fatal("expected brad.md to be gone after merge")
	}
	doc, err := ws.ReadNote(ctx, "people/brad.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc.Content, "Notes in folder.") || !strings.Contains(doc.Content, "Notes from root.") {
		t.Fatalf("expected merged body in people/brad.md, got:\n%s", doc.Content)
	}
	if !strings.Contains(doc.Content, "## Events") {
		t.Fatalf("expected reconciled ## Events footer on people/brad.md, got:\n%s", doc.Content)
	}
}

func TestWorkspaceService_RunMindHealthChecksAndRewriteLinkTarget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ws := newTestWorkspaceContainer(t).WorkspaceService
	if _, err := ws.CreateMind(ctx, "Health Mind"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "people/Keith.md", "# Keith\n"); err != nil {
		t.Fatal(err)
	}
	ev, err := ws.QuickCapture(ctx, "Met with [[Keith]]", nil)
	if err != nil {
		t.Fatal(err)
	}

	report, err := ws.RunMindHealthChecks(ctx)
	if err != nil {
		t.Fatalf("RunMindHealthChecks: %v", err)
	}
	if len(report.Issues) != 1 || report.Issues[0].CheckID != "unresolved_matching_links" {
		t.Fatalf("expected unresolved_matching_links issue, got %+v", report.Issues)
	}

	if err := ws.RewriteLinkTarget(ctx, "Keith.md", "people/Keith.md"); err != nil {
		t.Fatalf("RewriteLinkTarget: %v", err)
	}

	updatedEv, err := ws.ReadNote(ctx, ev.RelPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(updatedEv.Content, "[[people/Keith]]") || strings.Contains(updatedEv.Content, "[[Keith]]") {
		t.Fatalf("expected event link rewritten to [[people/Keith]], got:\n%s", updatedEv.Content)
	}

	afterReport, err := ws.RunMindHealthChecks(ctx)
	if err != nil {
		t.Fatalf("RunMindHealthChecks after fix: %v", err)
	}
	if len(afterReport.Issues) != 0 {
		t.Fatalf("expected 0 health issues after rewrite, got %+v", afterReport.Issues)
	}
}

func TestWorkspaceService_CreateStandaloneTodoAndUpdateProperties(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ws := newTestWorkspaceContainer(t).WorkspaceService
	if _, err := ws.CreateMind(ctx, "Todo Mind"); err != nil {
		t.Fatal(err)
	}

	created, err := ws.CreateStandaloneTodo(ctx, "Buy milk", "errands", "high", "2026-12-20")
	if err != nil {
		t.Fatalf("CreateStandaloneTodo: %v", err)
	}
	if created.SourcePath != "todos.md" || created.Category != "errands" || created.Priority != "high" || created.DueDate != "2026-12-20" {
		t.Fatalf("unexpected created todo: %+v", created)
	}

	updated, err := ws.UpdateTodoProperties(
		ctx,
		created.SourcePath,
		created.LineNumber,
		created.LineFingerprint,
		map[string]string{"priority": "low", "category": "home"},
		[]string{"due"},
	)
	if err != nil {
		t.Fatalf("UpdateTodoProperties: %v", err)
	}
	if updated.Priority != "low" || updated.Category != "home" || updated.DueDate != "" {
		t.Fatalf("unexpected updated todo: %+v", updated)
	}

	list, err := ws.ListTodos(ctx, "open")
	if err != nil {
		t.Fatalf("ListTodos: %v", err)
	}
	if len(list) != 1 || list[0].Priority != "low" || list[0].Category != "home" || list[0].DueDate != "" {
		t.Fatalf("expected persisted todo updates in ListTodos, got %+v", list)
	}
}

func TestWorkspaceService_BeginDelayedActivityRefCounted(t *testing.T) {
	t.Parallel()
	c := newTestWorkspaceContainer(t)
	ws := c.WorkspaceService

	var mu sync.Mutex
	var events []map[string]any
	unsub := c.EventBus.Subscribe("app:activity", func(payload any) {
		if m, ok := payload.(map[string]any); ok {
			mu.Lock()
			events = append(events, m)
			mu.Unlock()
		}
	})
	defer unsub()

	stop1 := ws.BeginDelayedActivity("Op 1", 5*time.Millisecond)
	stop2 := ws.BeginDelayedActivity("Op 2", 5*time.Millisecond)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(events)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	stop1()
	mu.Lock()
	afterStop1 := append([]map[string]any(nil), events...)
	mu.Unlock()
	if len(afterStop1) == 0 || afterStop1[len(afterStop1)-1]["active"] != true {
		t.Fatalf("expected activity to remain active while Op 2 is still running, got %+v", afterStop1)
	}

	stop2()
	mu.Lock()
	afterStop2 := append([]map[string]any(nil), events...)
	mu.Unlock()
	if len(afterStop2) == 0 || afterStop2[len(afterStop2)-1]["active"] != false {
		t.Fatalf("expected activity to become inactive after both ops stop, got %+v", afterStop2)
	}
}

func TestWorkspaceService_GlobalAIProfilesAndMindSelection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ws := newTestWorkspaceContainer(t).WorkspaceService
	appDir := t.TempDir()
	ws.SetAppSettingsStore(config.NewAppSettingsStore(appDir))

	// Create two Gemini profiles (Work & Personal) and a Claude profile.
	workGem, err := ws.SaveAIProfile(ctx, config.AIProfile{
		Name:     "Work Gemini",
		Provider: "gemini",
		Model:    "gemini-2.5-pro",
	}, "work-gem-key")
	if err != nil {
		t.Fatalf("SaveAIProfile work gemini: %v", err)
	}
	if workGem.ID == "" || !workGem.HasSavedAPIKey {
		t.Fatalf("expected generated ID and HasSavedAPIKey=true, got %+v", workGem)
	}

	personalGem, err := ws.SaveAIProfile(ctx, config.AIProfile{
		Name:     "Personal Gemini",
		Provider: "gemini",
		Model:    "gemini-3.5-flash-lite",
	}, "personal-gem-key")
	if err != nil {
		t.Fatalf("SaveAIProfile personal gemini: %v", err)
	}
	if personalGem.ID == "" || personalGem.ID == workGem.ID {
		t.Fatalf("expected distinct profile IDs, got %q and %q", workGem.ID, personalGem.ID)
	}

	profiles, err := ws.ListAIProfiles(ctx)
	if err != nil {
		t.Fatalf("ListAIProfiles: %v", err)
	}
	if len(profiles) != 2 {
		t.Fatalf("expected 2 profiles, got %d", len(profiles))
	}

	// Create two Minds and assign different profiles to each.
	workMind, err := ws.CreateMind(ctx, "WorkMind")
	if err != nil {
		t.Fatalf("CreateMind WorkMind: %v", err)
	}
	if err := ws.SelectMindAIProfile(ctx, workGem.ID); err != nil {
		t.Fatalf("SelectMindAIProfile work: %v", err)
	}

	if _, err := ws.CreateMind(ctx, "PersonalMind"); err != nil {
		t.Fatalf("CreateMind PersonalMind: %v", err)
	}
	if err := ws.SelectMindAIProfile(ctx, personalGem.ID); err != nil {
		t.Fatalf("SelectMindAIProfile personal: %v", err)
	}

	// Verify AI provider factory receives PersonalMind's selected profile.
	var usedModel string
	ws.SetAIProviderFactory(func(_ context.Context, cfg bootstrap.AISettingsDTO, _ ports.SecretStore) (ai.AIProvider, error) {
		usedModel = cfg.Model
		return &fakeAIProvider{}, nil
	})
	if _, err := ws.AIRewrite(ctx, "hello", "polish"); err != nil {
		t.Fatalf("AIRewrite on PersonalMind: %v", err)
	}
	if usedModel != "gemini-3.5-flash-lite" {
		t.Fatalf("expected PersonalMind to use gemini-3.5-flash-lite, got %q", usedModel)
	}

	// Switch back to WorkMind and verify it uses Work Gemini.
	if _, err := ws.SwitchMind(ctx, workMind.ActiveMind.MindID); err != nil {
		t.Fatalf("SwitchMind WorkMind: %v", err)
	}
	if _, err := ws.AIRewrite(ctx, "hello", "polish"); err != nil {
		t.Fatalf("AIRewrite on WorkMind: %v", err)
	}
	if usedModel != "gemini-2.5-pro" {
		t.Fatalf("expected WorkMind to use gemini-2.5-pro, got %q", usedModel)
	}

	// Deleting a profile removes it from ListAIProfiles.
	if err := ws.DeleteAIProfile(ctx, personalGem.ID); err != nil {
		t.Fatalf("DeleteAIProfile: %v", err)
	}
	profilesAfter, err := ws.ListAIProfiles(ctx)
	if err != nil {
		t.Fatalf("ListAIProfiles after delete: %v", err)
	}
	if len(profilesAfter) != 1 || profilesAfter[0].ID != workGem.ID {
		t.Fatalf("unexpected profiles after delete: %+v", profilesAfter)
	}
}

func TestWorkspaceService_PerMindPreferencesAndGlobalTheme(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ws := newTestWorkspaceContainer(t).WorkspaceService
	appDir := t.TempDir()
	ws.SetAppSettingsStore(config.NewAppSettingsStore(appDir))

	// Save global theme mode.
	appCfg, err := ws.SaveThemeMode(ctx, "light")
	if err != nil {
		t.Fatalf("SaveThemeMode: %v", err)
	}
	if appCfg.ThemeMode != "light" {
		t.Fatalf("expected ThemeMode=light, got %q", appCfg.ThemeMode)
	}

	// Create two Minds with distinct per-Mind preferences (including Accent Color / LinkColor).
	mind1, err := ws.CreateMind(ctx, "MindOne")
	if err != nil {
		t.Fatalf("CreateMind MindOne: %v", err)
	}
	if _, err := ws.SaveMindPreferences(ctx, config.UIPreferences{
		LinkColor:           "#a882ff",
		EventTimeRounding:   15,
		TimeFormat:          "12h",
		NoteEventsSortOrder: "oldest",
		DailyNoteSortOrder:  "newest",
		EventCardMaxLines:   12,
		ShowLineNumbers:     true,
	}); err != nil {
		t.Fatalf("SaveMindPreferences MindOne: %v", err)
	}

	if _, err := ws.CreateMind(ctx, "MindTwo"); err != nil {
		t.Fatalf("CreateMind MindTwo: %v", err)
	}
	if _, err := ws.SaveMindPreferences(ctx, config.UIPreferences{
		LinkColor:         "#98c379",
		EventTimeRounding: 5,
		TimeFormat:        "24h",
		ShowLineNumbers:   false,
	}); err != nil {
		t.Fatalf("SaveMindPreferences MindTwo: %v", err)
	}

	got2, err := ws.GetMindPreferences(ctx)
	if err != nil {
		t.Fatalf("GetMindPreferences MindTwo: %v", err)
	}
	if got2.LinkColor != "#98c379" || got2.EventTimeRounding != 5 || got2.ShowLineNumbers {
		t.Fatalf("unexpected MindTwo preferences: %+v", got2)
	}

	if _, err := ws.SwitchMind(ctx, mind1.ActiveMind.MindID); err != nil {
		t.Fatalf("SwitchMind MindOne: %v", err)
	}
	got1, err := ws.GetMindPreferences(ctx)
	if err != nil {
		t.Fatalf("GetMindPreferences MindOne: %v", err)
	}
	if got1.LinkColor != "#a882ff" || got1.EventTimeRounding != 15 || !got1.ShowLineNumbers {
		t.Fatalf("unexpected MindOne preferences: %+v", got1)
	}
}

func TestWorkspaceService_MigratesLegacyMindAIConfigToGlobalProfiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ws := newTestWorkspaceContainer(t).WorkspaceService
	appDir := t.TempDir()
	ws.SetAppSettingsStore(config.NewAppSettingsStore(appDir))

	// Create a Mind and configure it using the legacy per-Mind SaveAISettings path (no AIProfileID).
	if _, err := ws.CreateMind(ctx, "LegacyWork"); err != nil {
		t.Fatalf("CreateMind LegacyWork: %v", err)
	}
	if err := ws.SaveAISettings(ctx, bootstrap.AISettingsDTO{
		Provider: "gemini",
		Model:    "gemini-2.5-pro",
	}, "legacy-secret-key"); err != nil {
		t.Fatalf("SaveAISettings legacy: %v", err)
	}

	// Listing global AI profiles should automatically pull in the legacy Mind AI config.
	profiles, err := ws.ListAIProfiles(ctx)
	if err != nil {
		t.Fatalf("ListAIProfiles: %v", err)
	}
	if len(profiles) != 1 {
		t.Fatalf("expected 1 migrated AI profile, got %d (%+v)", len(profiles), profiles)
	}
	if profiles[0].Provider != "gemini" || profiles[0].Model != "gemini-2.5-pro" || !profiles[0].HasSavedAPIKey {
		t.Fatalf("unexpected migrated profile: %+v", profiles[0])
	}

	// Active Mind should now be bound to the migrated profile ID, and AI calls should work.
	aiCfg, err := ws.GetAISettings(ctx)
	if err != nil {
		t.Fatalf("GetAISettings: %v", err)
	}
	if aiCfg.AIProfileID != profiles[0].ID || !aiCfg.HasSavedAPIKey {
		t.Fatalf("expected Mind to be bound to migrated profile %q with saved key, got %+v", profiles[0].ID, aiCfg)
	}

	// Calling ListAIProfiles again should be idempotent (no duplicate profiles).
	profilesAgain, err := ws.ListAIProfiles(ctx)
	if err != nil {
		t.Fatalf("ListAIProfiles second call: %v", err)
	}
	if len(profilesAgain) != 1 {
		t.Fatalf("expected idempotent migration (1 profile), got %d", len(profilesAgain))
	}
}

func TestWorkspaceService_ReadAudioAssetBytes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	ws := c.WorkspaceService

	state, err := ws.CreateMind(ctx, "Audio Mind")
	if err != nil {
		t.Fatalf("CreateMind: %v", err)
	}
	if state.ActiveMind == nil {
		t.Fatal("expected active mind")
	}

	want := []byte("fLaC-fake-audio-payload")
	active := c.MindService.ActiveMind()
	if err := active.FS.WriteFileAtomic(ctx, "assets/audio/rec.flac", want, ports.WriteScopeUser); err != nil {
		t.Fatalf("WriteFileAtomic: %v", err)
	}
	if _, err := ws.CreateNote(ctx, "notes/secret.md"); err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	got, err := ws.ReadAudioAssetBytes(ctx, "assets/audio/rec.flac")
	if err != nil {
		t.Fatalf("ReadAudioAssetBytes: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	if _, err := ws.ReadAudioAssetBytes(ctx, "notes/secret.md"); err == nil {
		t.Fatal("expected error for non-audio extension")
	}
	if _, err := ws.ReadAudioAssetBytes(ctx, "../outside.flac"); err == nil {
		t.Fatal("expected error for path outside mind")
	}
}
