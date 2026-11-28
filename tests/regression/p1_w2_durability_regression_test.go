//go:build regression

package regression_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/durability/autosave"
	"github.com/darin/braindump/internal/durability/history"
	"github.com/darin/braindump/internal/durability/trash"
	"github.com/darin/braindump/internal/durability/wal"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestDurabilityRegression_UnicodePathsSameSecondEventsAndCodeBlocks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mindFS, err := localfs.NewSandboxedMindFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewSandboxedMindFS: %v", err)
	}
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	journal, _ := wal.NewJournal(mindFS, clock)
	coord, _ := autosave.NewCoordinator(autosave.Config{
		FS:       mindFS,
		WAL:      journal,
		Clock:    clock,
		EventBus: bus,
	})
	defer func() { _ = coord.Close(ctx) }()
	histSvc, _ := history.NewService(mindFS, clock)
	trashSvc, _ := trash.NewService(mindFS, clock, nil)

	trickyPaths := []string{
		"Projects/Q4 Planning — Café & Résumé 🧠.md",
		"events/2026-11-28T14-00-00.md",
		"events/2026-11-28T14-00-00-evt2.md",
	}
	markdownWithFences := []byte("---\ntitle: \"Café Sync\"\n---\n\n```go\n// [[FakeLinkInsideCode]]\n- [ ] Fake todo\n```\n\n- [ ] Real todo [category:: Legal] =={yellow}highlight==\n")

	for _, p := range trickyPaths {
		if err := coord.UpdateBuffer(ctx, p, markdownWithFences); err != nil {
			t.Fatalf("UpdateBuffer %q: %v", p, err)
		}
		if err := coord.FlushFile(ctx, p); err != nil {
			t.Fatalf("FlushFile %q: %v", p, err)
		}
		snap, captured, err := histSvc.CaptureSnapshot(ctx, p, markdownWithFences)
		if err != nil || !captured {
			t.Fatalf("CaptureSnapshot %q: captured=%v err=%v", p, captured, err)
		}

		// Diff CRLF vs LF content cleanly without panic.
		crlfVariant := bytes.ReplaceAll(markdownWithFences, []byte("\n"), []byte("\r\n"))
		crlfVariant = append(crlfVariant, []byte("Extra trailing line\r\n")...)
		diff, err := histSvc.DiffSnapshot(ctx, snap.ID, crlfVariant)
		if err != nil || !diff.HasChanges || !strings.Contains(diff.Unified, "+Extra trailing line") {
			t.Fatalf("DiffSnapshot CRLF %q failed: %+v, err=%v", p, diff, err)
		}

		// Soft-delete and restore round-trip preserves exact bytes and path.
		del, err := trashSvc.SoftDelete(ctx, p)
		if err != nil {
			t.Fatalf("SoftDelete %q: %v", p, err)
		}
		if _, err := trashSvc.Restore(ctx, del.Item.TrashPath); err != nil {
			t.Fatalf("Restore %q: %v", p, err)
		}
		got, err := mindFS.ReadFile(ctx, p)
		if err != nil || !bytes.Equal(got, markdownWithFences) {
			t.Fatalf("round-trip mismatch for %q: err=%v", p, err)
		}
	}
}

func TestDurabilityRegression_RestoreCollisionAndTruncatedWALVariants(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC))

	// 1. Trash Restore must never clobber a newly created file at originalPath.
	trashSvc, _ := trash.NewService(fs, clock, nil)
	_ = fs.WriteFileAtomic(ctx, "Notes/Collision.md", []byte("original-v1"), ports.WriteScopeUser)
	del, err := trashSvc.SoftDelete(ctx, "Notes/Collision.md")
	if err != nil {
		t.Fatalf("SoftDelete: %v", err)
	}
	_ = fs.WriteFileAtomic(ctx, "Notes/Collision.md", []byte("new-file-v2"), ports.WriteScopeUser)

	if _, err := trashSvc.Restore(ctx, del.Item.ID); !errors.Is(err, trash.ErrRestoreTargetExists) {
		t.Fatalf("expected ErrRestoreTargetExists, got %v", err)
	}
	stillV2, _ := fs.ReadFile(ctx, "Notes/Collision.md")
	if string(stillV2) != "new-file-v2" {
		t.Fatalf("Restore clobbered existing file: got %q", string(stillV2))
	}

	// 2. Truncated/zero-byte WAL records are isolated without panicking or losing valid entries.
	journal, _ := wal.NewJournal(fs, clock)
	_, _ = journal.RecordBuffer(ctx, "Notes/ZeroByteWAL.md", []byte("draft"))
	_, _ = journal.RecordBuffer(ctx, "Notes/TruncatedHeaderWAL.md", []byte("draft"))
	_, _ = journal.RecordBuffer(ctx, "Notes/EmptyValidContent.md", []byte{})

	_ = fs.WriteFileAtomic(ctx, wal.EntryStoragePath("Notes/ZeroByteWAL.md"), []byte{}, ports.WriteScopeSystem)
	_ = fs.WriteFileAtomic(ctx, wal.EntryStoragePath("Notes/TruncatedHeaderWAL.md"), []byte("BDWAL1\nabc"), ports.WriteScopeSystem)

	jRestart, _ := wal.NewJournal(fs, clock)
	report, err := jRestart.RecoverUncommitted(ctx)
	if err != nil {
		t.Fatalf("RecoverUncommitted: %v", err)
	}
	if len(report.Corrupted) != 2 {
		t.Fatalf("expected 2 corrupted WAL entries, got %d", len(report.Corrupted))
	}
	if len(report.Recovered) != 1 || report.Recovered[0].RelPath != "Notes/EmptyValidContent.md" {
		t.Fatalf("expected EmptyValidContent.md recovered, got %+v", report.Recovered)
	}
}

func TestDurabilityRegression_PathConfinementAndSystemDirGuards(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	journal, _ := wal.NewJournal(fs, clock)
	coord, _ := autosave.NewCoordinator(autosave.Config{FS: fs, WAL: journal, Clock: clock, EventBus: bus})
	defer func() { _ = coord.Close(ctx) }()
	histSvc, _ := history.NewService(fs, clock)
	trashSvc, _ := trash.NewService(fs, clock, nil)

	escapePaths := []string{"../outside.md", "/etc/passwd", "\\..\\escape.md"}
	for _, bad := range escapePaths {
		if _, err := journal.RecordBuffer(ctx, bad, []byte("x")); !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Errorf("wal RecordBuffer(%q) = %v, want ErrPathOutsideMind", bad, err)
		}
		if err := coord.UpdateBuffer(ctx, bad, []byte("x")); !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Errorf("autosave UpdateBuffer(%q) = %v, want ErrPathOutsideMind", bad, err)
		}
		if _, _, err := histSvc.CaptureSnapshot(ctx, bad, []byte("x")); !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Errorf("history CaptureSnapshot(%q) = %v, want ErrPathOutsideMind", bad, err)
		}
		if _, err := trashSvc.SoftDelete(ctx, bad); !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Errorf("trash SoftDelete(%q) = %v, want ErrPathOutsideMind", bad, err)
		}
	}

	systemPaths := []string{".braindump", ".braindump/mind.json", ".braindump/wal/manifest.json"}
	for _, sysPath := range systemPaths {
		if _, err := journal.RecordBuffer(ctx, sysPath, []byte("x")); !errors.Is(err, wal.ErrReservedSystemPath) {
			t.Errorf("wal RecordBuffer(%q) = %v, want ErrReservedSystemPath", sysPath, err)
		}
		if err := coord.UpdateBuffer(ctx, sysPath, []byte("x")); !errors.Is(err, autosave.ErrReservedSystemPath) {
			t.Errorf("autosave UpdateBuffer(%q) = %v, want ErrReservedSystemPath", sysPath, err)
		}
		if _, _, err := histSvc.CaptureSnapshot(ctx, sysPath, []byte("x")); !errors.Is(err, history.ErrReservedSystemPath) {
			t.Errorf("history CaptureSnapshot(%q) = %v, want ErrReservedSystemPath", sysPath, err)
		}
		if _, err := trashSvc.SoftDelete(ctx, sysPath); !errors.Is(err, trash.ErrReservedSystemPath) {
			t.Errorf("trash SoftDelete(%q) = %v, want ErrReservedSystemPath", sysPath, err)
		}
	}
}
