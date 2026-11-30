package bootstrap_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gocloud.dev/blob/memblob"

	"github.com/darin/braindump/internal/bootstrap"
	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/sync/remote"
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
		AccessKeyOrToken: "AKIA-TEST",
		SecretKey:        "SECRET-TEST",
		E2EEPassphrase:   "correct-horse-battery",
	})
	if err != nil || status.State != "synced" {
		t.Fatalf("SaveSyncSettings failed: status=%+v err=%v", status, err)
	}

	gotCfg, err := ws.GetSyncSettings(ctx)
	if err != nil || !gotCfg.HasSavedPassphrase || !gotCfg.E2EEEnabled || gotCfg.Provider != "s3" {
		t.Fatalf("unexpected GetSyncSettings: %+v err=%v", gotCfg, err)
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

	// 5. Disable sync -> cleans up tokens and returns disabled.
	offStatus, err := ws.SaveSyncSettings(ctx, bootstrap.SyncSettingsDTO{Provider: ""}, bootstrap.SyncCredentialsDTO{})
	if err != nil || offStatus.State != "disabled" {
		t.Fatalf("expected disabled status, got %+v err=%v", offStatus, err)
	}
}
