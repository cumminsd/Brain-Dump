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
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestPhase0_LocalMindFS_AtomicWritesAndConfinement(t *testing.T) {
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

	container, err := bootstrap.BuildContainer(ctx, cfg, bootstrap.Dependencies{
		Clock:         testkit.NewFixedClock(time.Date(2026, 11, 28, 13, 15, 0, 0, time.UTC)),
		SecretStore:   testkit.NewFakeSecretStore(nil),
		EventBus:      testkit.NewInMemoryEventBus(),
		BrowserOpener: testkit.NewFakeBrowserOpener(),
		MindFSFactory: localfs.NewSandboxedMindFS,
	})
	if err != nil {
		t.Fatalf("BuildContainer failed: %v", err)
	}

	mindFS, err := container.MindFSFactory(workMindDir)
	if err != nil {
		t.Fatalf("MindFSFactory failed: %v", err)
	}

	noteBody := []byte("# Project Alpha\n\nAtomic write verification.\n")
	if err := mindFS.WriteFileAtomic(ctx, "Projects/Project-Alpha.md", noteBody, ports.WriteScopeUser); err != nil {
		t.Fatalf("WriteFileAtomic failed: %v", err)
	}

	// Verify file exists on real OS filesystem and tmp directory has no leftover staging files.
	onDisk, err := os.ReadFile(filepath.Join(workMindDir, "Projects", "Project-Alpha.md"))
	if err != nil {
		t.Fatalf("os.ReadFile failed: %v", err)
	}
	if !bytes.Equal(onDisk, noteBody) {
		t.Fatalf("got %q, want %q", string(onDisk), string(noteBody))
	}

	tmpEntries, err := os.ReadDir(filepath.Join(workMindDir, ".braindump", "tmp"))
	if err != nil {
		t.Fatalf("ReadDir .braindump/tmp failed: %v", err)
	}
	if len(tmpEntries) != 0 {
		t.Fatalf("expected 0 leftover staging files in .braindump/tmp, found %d", len(tmpEntries))
	}

	// Guarded events/ lockbox enforced on real filesystem too.
	if err := mindFS.WriteFileAtomic(ctx, "events/2026-11-28T13-15-00.md", []byte("x"), ports.WriteScopeUser); !errors.Is(err, ports.ErrProtectedEventsDir) {
		t.Fatalf("expected ErrProtectedEventsDir, got %v", err)
	}
	if err := mindFS.WriteFileAtomic(ctx, "events/2026-11-28T13-15-00.md", []byte("# Sync\n"), ports.WriteScopeEventEngine); err != nil {
		t.Fatalf("expected EventEngine scope write to succeed, got %v", err)
	}
}
