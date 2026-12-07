package bootstrap

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
)

func TestSystemService_HealthStatus_IncludesActiveMindSQLiteAndSyncDetails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	appDir := t.TempDir()
	cfg := config.AppConfig{
		AppDataDir:      appDir,
		DefaultMindsDir: filepath.Join(appDir, "Minds"),
		LogLevel:        "info",
	}
	fsMap := make(map[string]ports.MindFS)
	c, err := BuildContainer(ctx, cfg, Dependencies{
		Clock:         testkit.NewFixedClock(time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)),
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
		MindScaffolder:     &inMemScaffolder{},
		MindRegistry:       &inMemRegistry{},
		GlobalSessionStore: session.NewInMemoryGlobalSessionStore(),
		WindowDriver: session.NewFakeNativeWindowDriver([]session.DisplayBounds{
			{ID: "primary", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
		}),
		WebPageFetcher: &stubPageFetcher{},
	})
	if err != nil {
		t.Fatalf("BuildContainer: %v", err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })

	// 1. Before any Mind is active: Ready=true, ActiveMindID empty.
	initial := c.SystemService.HealthStatus()
	if !initial.Ready || initial.ActiveMindID != "" {
		t.Fatalf("unexpected initial health status: %+v", initial)
	}

	// 2. Create an active Mind: ActiveMindID, SQLiteOK=true, SyncState="disabled".
	state, err := c.WorkspaceService.CreateMind(ctx, "Health Mind")
	if err != nil {
		t.Fatalf("CreateMind: %v", err)
	}
	withMind := c.SystemService.HealthStatus()
	if !withMind.Ready {
		t.Fatalf("expected Ready=true with active Mind, got %+v", withMind)
	}
	if withMind.ActiveMindID != state.ActiveMind.MindID {
		t.Fatalf("ActiveMindID = %q, want %q", withMind.ActiveMindID, state.ActiveMind.MindID)
	}
	if withMind.SQLiteOK == nil || !*withMind.SQLiteOK {
		t.Fatalf("expected SQLiteOK=true, got %+v", withMind.SQLiteOK)
	}
	if withMind.SyncState != "disabled" {
		t.Fatalf("SyncState = %q, want disabled", withMind.SyncState)
	}

	// 3. Enable sync: SyncState reflects enabled.
	if _, err := c.MindService.UpdateSyncConfig(ctx, &mind.SyncConfig{
		Enabled:  true,
		Provider: mind.SyncProviderS3,
		Target:   `{"bucketOrRepo":"s3://b"}`,
	}); err != nil {
		t.Fatalf("UpdateSyncConfig: %v", err)
	}
	withSync := c.SystemService.HealthStatus()
	if withSync.SyncState != "enabled" {
		t.Fatalf("SyncState = %q, want enabled", withSync.SyncState)
	}
}

func TestWorkspaceService_LogsErrorsOnDocumentAndAssetMutations(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws, logBuf := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, nil)

	// Document mutation error: deleting a nonexistent note.
	if err := ws.DeleteNote(ctx, "does-not-exist.md"); err == nil {
		t.Fatal("expected DeleteNote on missing note to fail")
	}
	// Asset mutation error: importing a nonexistent local path.
	if _, err := ws.ImportLocalFiles(ctx, []string{filepath.Join(t.TempDir(), "missing.png")}); err == nil {
		t.Fatal("expected ImportLocalFiles on missing file to fail")
	}

	logs := logBuf.String()
	if !strings.Contains(logs, "level=ERROR") {
		t.Fatalf("expected ERROR logs for failed mutations, got: %s", logs)
	}
	if !strings.Contains(logs, "does-not-exist.md") {
		t.Fatalf("expected document mutation error log to include path, got: %s", logs)
	}
	if !strings.Contains(logs, "missing.png") {
		t.Fatalf("expected asset mutation error log to include filename, got: %s", logs)
	}
}

var _ = bytes.Buffer{}
var _ = slog.LevelDebug
