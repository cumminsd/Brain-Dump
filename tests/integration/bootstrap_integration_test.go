//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/bootstrap"
	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
)

func TestPhase0And1_ContainerAndLocalMindFS_Integration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	rootDir := t.TempDir()
	appDataDir := filepath.Join(rootDir, "appdata")
	mindsDir := filepath.Join(rootDir, "minds")
	workMindDir := filepath.Join(mindsDir, "work")

	cfg := config.AppConfig{
		AppDataDir:      appDataDir,
		DefaultMindsDir: mindsDir,
		LogLevel:        "info",
	}

	registry, err := mind.NewFileRegistryStore(appDataDir)
	if err != nil {
		t.Fatalf("NewFileRegistryStore: %v", err)
	}
	globalSessionStore, err := session.NewFileGlobalSessionStore(appDataDir)
	if err != nil {
		t.Fatalf("NewFileGlobalSessionStore: %v", err)
	}

	container, err := bootstrap.BuildContainer(ctx, cfg, bootstrap.Dependencies{
		Clock:              testkit.NewFixedClock(time.Date(2026, 11, 28, 13, 15, 0, 0, time.UTC)),
		SecretStore:        testkit.NewFakeSecretStore(nil),
		EventBus:           testkit.NewInMemoryEventBus(),
		BrowserOpener:      testkit.NewFakeBrowserOpener(),
		MindFSFactory:      localfs.NewSandboxedMindFS,
		MindScaffolder:     mind.NewOSDirScaffolder(),
		MindRegistry:       registry,
		GlobalSessionStore: globalSessionStore,
		WindowDriver: session.NewFakeNativeWindowDriver([]session.DisplayBounds{
			{ID: "primary", X: 0, Y: 0, Width: 2560, Height: 1440, IsPrimary: true},
		}),
	})
	if err != nil {
		t.Fatalf("BuildContainer failed: %v", err)
	}

	createdMind, err := container.MindService.CreateMind(ctx, mind.CreateMindRequest{
		RootDir: workMindDir,
		MindID:  "mind_work",
		Name:    "Work Mind",
	})
	if err != nil {
		t.Fatalf("CreateMind failed: %v", err)
	}

	noteBody := []byte("# Project Alpha\n\nLinked to [[People/Sara]].\n")
	if err := createdMind.FS.WriteFileAtomic(ctx, "Projects/Project-Alpha.md", noteBody, ports.WriteScopeUser); err != nil {
		t.Fatalf("WriteFileAtomic failed: %v", err)
	}
	if err := createdMind.FS.WriteFileAtomic(ctx, "People/Sara.md", []byte("# Sara\n"), ports.WriteScopeUser); err != nil {
		t.Fatalf("WriteFileAtomic Sara failed: %v", err)
	}

	// Verify link-aware refactor moves People/Sara.md -> Coworkers/Sara.md and rewrites Project-Alpha.md!
	if _, err := container.RefactorService.MoveOrRename(ctx, createdMind.FS, "People/Sara.md", "Coworkers/Sara.md"); err != nil {
		t.Fatalf("MoveOrRename failed: %v", err)
	}

	onDisk, err := os.ReadFile(filepath.Join(workMindDir, "Projects", "Project-Alpha.md"))
	if err != nil {
		t.Fatalf("os.ReadFile failed: %v", err)
	}
	if !bytes.Contains(onDisk, []byte("[[Coworkers/Sara]]")) {
		t.Fatalf("expected rewritten link [[Coworkers/Sara]], got %q", string(onDisk))
	}

	// Guarded events/ lockbox enforced on real filesystem too.
	if err := createdMind.FS.WriteFileAtomic(ctx, "events/2026-11-28T13-15-00.md", []byte("x"), ports.WriteScopeUser); !errors.Is(err, ports.ErrProtectedEventsDir) {
		t.Fatalf("expected ErrProtectedEventsDir, got %v", err)
	}
	if err := createdMind.FS.WriteFileAtomic(ctx, "events/2026-11-28T13-15-00.md", []byte("# Sync\n"), ports.WriteScopeEventEngine); err != nil {
		t.Fatalf("expected EventEngine scope write to succeed, got %v", err)
	}
}
