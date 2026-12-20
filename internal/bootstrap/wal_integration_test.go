package bootstrap_test

import (
	"context"
	"strings"
	"testing"

	"github.com/darin/braindump/internal/ports"
)

func TestWorkspaceService_WALRecordedOnDirtyAndAckedOnSave(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	defer func() { _ = c.Close(ctx) }()

	ws := c.WorkspaceService
	if _, err := ws.CreateMind(ctx, "WAL Mind"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}
	if _, err := ws.CreateNote(ctx, "notes/wal-test.md"); err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	// Guarded events/ and assets/ paths must be rejected by SetDirtyBuffer.
	if err := ws.SetDirtyBuffer(ctx, "events/nonexistent.md", "# Fake Event\n", true); err == nil {
		t.Fatal("expected SetDirtyBuffer to reject non-existent events/ path")
	}
	if err := ws.SetDirtyBuffer(ctx, "assets/images/pic.md", "# Asset\n", true); err == nil {
		t.Fatal("expected SetDirtyBuffer to reject assets/ path")
	}

	// dirty=false must not create a WAL entry.
	if err := ws.SetDirtyBuffer(ctx, "notes/clean-only.md", "# Clean\n", false); err != nil {
		t.Fatalf("SetDirtyBuffer(dirty=false): %v", err)
	}

	// Recording a dirty buffer should persist a WAL entry in .braindump/wal/.
	if err := ws.SetDirtyBuffer(ctx, "notes/wal-test.md", "# Unsaved WAL\nCrash-safe content\n", true); err != nil {
		t.Fatalf("SetDirtyBuffer: %v", err)
	}
	state, err := ws.GetWorkspaceState(ctx)
	if err != nil {
		t.Fatalf("GetWorkspaceState: %v", err)
	}
	active, err := c.MindService.OpenMind(ctx, state.ActiveMind.RootDir)
	if err != nil {
		t.Fatalf("OpenMind: %v", err)
	}
	manifestBytes, err := active.FS.ReadFile(ctx, ".braindump/wal/manifest.json")
	if err != nil {
		t.Fatalf("expected .braindump/wal/manifest.json after SetDirtyBuffer(dirty=true): %v", err)
	}
	manifestStr := string(manifestBytes)
	if !strings.Contains(manifestStr, "notes/wal-test.md") {
		t.Fatalf("expected manifest.json to track notes/wal-test.md, got: %s", manifestStr)
	}
	if strings.Contains(manifestStr, "notes/clean-only.md") {
		t.Fatalf("expected dirty=false not to record WAL entry, got: %s", manifestStr)
	}

	// If SaveNote fails (e.g., guarded events/ path or failed write), WAL for wal-test.md remains un-acked.
	if err := ws.SaveNote(ctx, "events/nonexistent.md", "bad"); err == nil {
		t.Fatal("expected SaveNote on nonexistent event to fail")
	}
	manifestStillDirty, err := active.FS.ReadFile(ctx, ".braindump/wal/manifest.json")
	if err != nil || !strings.Contains(string(manifestStillDirty), "notes/wal-test.md") {
		t.Fatalf("expected wal-test.md to remain un-acked after unrelated failed SaveNote")
	}

	// Saving the note should ack and clear the WAL entry.
	if err := ws.SaveNote(ctx, "notes/wal-test.md", "# Saved Content\n"); err != nil {
		t.Fatalf("SaveNote: %v", err)
	}
	manifestAfter, err := active.FS.ReadFile(ctx, ".braindump/wal/manifest.json")
	if err != nil && err != ports.ErrFileNotFound {
		t.Fatalf("ReadFile(manifest.json) after save: %v", err)
	}
	if strings.Contains(string(manifestAfter), "notes/wal-test.md") {
		t.Fatalf("expected SaveNote to ack and remove notes/wal-test.md from WAL manifest, got: %s", string(manifestAfter))
	}
}
