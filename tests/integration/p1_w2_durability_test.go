//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/adapters/system"
	"github.com/darin/braindump/internal/durability/autosave"
	"github.com/darin/braindump/internal/durability/history"
	"github.com/darin/braindump/internal/durability/trash"
	"github.com/darin/braindump/internal/durability/wal"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestPhase1W2_CrashRecoveryAndAutoSave_RealSandboxedMindFS(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mindDir := t.TempDir()

	mindFS, err := localfs.NewSandboxedMindFS(mindDir)
	if err != nil {
		t.Fatalf("NewSandboxedMindFS: %v", err)
	}
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 13, 30, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	var walSignals atomic.Int32
	unsubWAL := bus.Subscribe(autosave.TopicWALActive, func(_ any) {
		walSignals.Add(1)
	})
	defer unsubWAL()

	journalBeforeCrash, err := wal.NewJournal(mindFS, clock)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}
	coord, err := autosave.NewCoordinator(autosave.Config{
		FS:       mindFS,
		WAL:      journalBeforeCrash,
		Clock:    clock,
		EventBus: bus,
	})
	if err != nil {
		t.Fatalf("NewCoordinator: %v", err)
	}

	noteDraft := []byte("# Project Alpha\n\nMid-session typing before power loss.\n")
	eventDraft := []byte("---\ntype: event\n---\n# Architecture Review\n- [ ] Verify WAL recovery [category:: Reliability]\n")

	if err := coord.UpdateBuffer(ctx, "Projects/Project-Alpha.md", noteDraft); err != nil {
		t.Fatalf("UpdateBuffer note: %v", err)
	}
	if err := coord.UpdateBuffer(ctx, "events/2026-11-28T13-30-00.md", eventDraft); err != nil {
		t.Fatalf("UpdateBuffer event: %v", err)
	}

	// Advance 150ms so both buffers hit .braindump/wal/ on real OS filesystem, but BEFORE 500ms disk save.
	clock.Advance(150 * time.Millisecond)
	if err := coord.Tick(ctx); err != nil {
		t.Fatalf("Tick 150ms: %v", err)
	}
	if walSignals.Load() != 2 {
		t.Fatalf("expected 2 durability.wal_active events, got %d", walSignals.Load())
	}

	// Target Markdown files do not exist on disk yet.
	if _, err := os.Stat(filepath.Join(mindDir, "Projects", "Project-Alpha.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected Project-Alpha.md not flushed before 500ms, got err=%v", err)
	}

	// Simulate abrupt OS crash (do NOT call coord.Close or FlushAll).
	mindFSAfterBoot, err := localfs.NewSandboxedMindFS(mindDir)
	if err != nil {
		t.Fatalf("NewSandboxedMindFS restart: %v", err)
	}
	journalAfterBoot, err := wal.NewJournal(mindFSAfterBoot, clock)
	if err != nil {
		t.Fatalf("NewJournal restart: %v", err)
	}

	report, err := journalAfterBoot.RecoverUncommitted(ctx)
	if err != nil {
		t.Fatalf("RecoverUncommitted: %v", err)
	}
	if len(report.Corrupted) != 0 || len(report.Recovered) != 2 {
		t.Fatalf("unexpected recovery report: recovered=%d corrupted=%d", len(report.Recovered), len(report.Corrupted))
	}

	recoveredNote, err := os.ReadFile(filepath.Join(mindDir, "Projects", "Project-Alpha.md"))
	if err != nil || !bytes.Equal(recoveredNote, noteDraft) {
		t.Fatalf("recovered note mismatch: %q, err=%v", string(recoveredNote), err)
	}
	recoveredEvent, err := os.ReadFile(filepath.Join(mindDir, "events", "2026-11-28T13-30-00.md"))
	if err != nil || !bytes.Equal(recoveredEvent, eventDraft) {
		t.Fatalf("recovered event mismatch: %q, err=%v", string(recoveredEvent), err)
	}

	// Ensure .braindump/tmp has zero leftover staging files.
	tmpEntries, err := os.ReadDir(filepath.Join(mindDir, ".braindump", "tmp"))
	if err != nil || len(tmpEntries) != 0 {
		t.Fatalf("expected empty .braindump/tmp, got %d entries (err=%v)", len(tmpEntries), err)
	}
}

func TestPhase1W2_RealClockBackgroundAutoSaveTimers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mindFS, err := localfs.NewSandboxedMindFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewSandboxedMindFS: %v", err)
	}
	realClock := system.NewRealClock()
	bus := testkit.NewInMemoryEventBus()
	journal, _ := wal.NewJournal(mindFS, realClock)

	savedCh := make(chan autosave.StatusEvent, 1)
	unsub := bus.Subscribe(autosave.TopicSaved, func(payload any) {
		if ev, ok := payload.(autosave.StatusEvent); ok {
			select {
			case savedCh <- ev:
			default:
			}
		}
	})
	defer unsub()

	coord, err := autosave.NewCoordinator(autosave.Config{
		FS:               mindFS,
		WAL:              journal,
		Clock:            realClock,
		EventBus:         bus,
		WALDelay:         15 * time.Millisecond,
		IdleFlushDelay:   45 * time.Millisecond,
		MaxFlushInterval: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewCoordinator: %v", err)
	}
	defer func() { _ = coord.Close(ctx) }()

	want := []byte("# Background Timer Flush\n")
	if err := coord.UpdateBuffer(ctx, "Notes/Timer.md", want); err != nil {
		t.Fatalf("UpdateBuffer: %v", err)
	}

	select {
	case ev := <-savedCh:
		if ev.RelPath != "Notes/Timer.md" {
			t.Fatalf("unexpected saved path: %q", ev.RelPath)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for background auto-save flush")
	}

	got, err := mindFS.ReadFile(ctx, "Notes/Timer.md")
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %q, want %q, err=%v", string(got), string(want), err)
	}
}

func TestPhase1W2_HistoryAndTrash_EndToEndOnSandboxedMindFS(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mindDir := t.TempDir()
	mindFS, err := localfs.NewSandboxedMindFS(mindDir)
	if err != nil {
		t.Fatalf("NewSandboxedMindFS: %v", err)
	}
	clock := testkit.NewFixedClock(time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC))

	histSvc, err := history.NewService(mindFS, clock)
	if err != nil {
		t.Fatalf("history.NewService: %v", err)
	}
	trashSvc, err := trash.NewService(mindFS, clock, func(_ context.Context, target string) (trash.ReferenceCount, error) {
		if target == "Projects/Roadmap.md" {
			return trash.ReferenceCount{Events: 4, Notes: 2}, nil
		}
		return trash.ReferenceCount{}, nil
	})
	if err != nil {
		t.Fatalf("trash.NewService: %v", err)
	}

	v1 := []byte("# Roadmap\n- Phase 1\n")
	v2 := []byte("# Roadmap\n- Phase 1\n- Phase 2\n")
	if err := mindFS.WriteFileAtomic(ctx, "Projects/Roadmap.md", v2, ports.WriteScopeUser); err != nil {
		t.Fatalf("WriteFileAtomic note: %v", err)
	}
	if err := mindFS.WriteFileAtomic(ctx, "events/2026-11-01T09-00-00.md", []byte("# Kickoff\n"), ports.WriteScopeEventEngine); err != nil {
		t.Fatalf("WriteFileAtomic event: %v", err)
	}
	if err := mindFS.WriteFileAtomic(ctx, "assets/pdfs/Overview.pdf", []byte("%PDF-1.7-overview"), ports.WriteScopeUser); err != nil {
		t.Fatalf("WriteFileAtomic asset: %v", err)
	}

	snap1, _, err := histSvc.CaptureSnapshot(ctx, "Projects/Roadmap.md", v1)
	if err != nil {
		t.Fatalf("CaptureSnapshot v1: %v", err)
	}
	clock.Advance(10 * time.Minute)
	if _, _, err := histSvc.CaptureSnapshot(ctx, "Projects/Roadmap.md", v2); err != nil {
		t.Fatalf("CaptureSnapshot v2: %v", err)
	}

	// Verify SandboxedMindFS.ListFiles excludes .braindump/ internal files while History & Trash still work.
	visibleFiles, err := mindFS.ListFiles(ctx)
	if err != nil || len(visibleFiles) != 3 {
		t.Fatalf("expected 3 visible Mind files, got %d (err=%v)", len(visibleFiles), err)
	}

	diff, err := histSvc.DiffSnapshot(ctx, snap1.ID, v2)
	if err != nil || !diff.HasChanges {
		t.Fatalf("DiffSnapshot failed: hasChanges=%v err=%v", diff.HasChanges, err)
	}

	// Restore Roadmap.md to v1, then soft-delete all 3 items.
	if _, _, err := histSvc.RestoreSnapshot(ctx, snap1.ID); err != nil {
		t.Fatalf("RestoreSnapshot: %v", err)
	}
	delNote, err := trashSvc.SoftDelete(ctx, "Projects/Roadmap.md")
	if err != nil || delNote.References.Events != 4 || delNote.References.Notes != 2 {
		t.Fatalf("SoftDelete note: res=%+v err=%v", delNote, err)
	}
	delEvt, err := trashSvc.SoftDelete(ctx, "events/2026-11-01T09-00-00.md")
	if err != nil {
		t.Fatalf("SoftDelete event: %v", err)
	}
	delAsset, err := trashSvc.SoftDelete(ctx, "assets/pdfs/Overview.pdf")
	if err != nil {
		t.Fatalf("SoftDelete asset: %v", err)
	}

	// Visible Mind files must now be 0 while all 3 sit in .braindump/trash/.
	visibleAfterDelete, err := mindFS.ListFiles(ctx)
	if err != nil || len(visibleAfterDelete) != 0 {
		t.Fatalf("expected 0 visible files after SoftDelete, got %d", len(visibleAfterDelete))
	}

	// Reload fresh service instances from disk to prove metadata durability across app restarts.
	histReloaded, _ := history.NewService(mindFS, clock)
	trashReloaded, _ := trash.NewService(mindFS, clock, nil)

	snapsReloaded, err := histReloaded.ListSnapshots(ctx, "Projects/Roadmap.md")
	if err != nil || len(snapsReloaded) != 2 {
		t.Fatalf("expected 2 snapshots after reload, got %d (err=%v)", len(snapsReloaded), err)
	}
	trashItemsReloaded, err := trashReloaded.ListTrash(ctx)
	if err != nil || len(trashItemsReloaded) != 3 {
		t.Fatalf("expected 3 trash items after reload, got %d (err=%v)", len(trashItemsReloaded), err)
	}

	// Restore Event and Note within 7-day window; let Asset expire after 8 days.
	if _, err := trashReloaded.Restore(ctx, delEvt.Item.ID); err != nil {
		t.Fatalf("Restore event: %v", err)
	}
	if _, err := trashReloaded.Restore(ctx, delNote.Item.ID); err != nil {
		t.Fatalf("Restore note: %v", err)
	}

	clock.Advance(8 * 24 * time.Hour)
	purgedTrash, err := trashReloaded.PurgeExpired(ctx)
	if err != nil || purgedTrash != 1 {
		t.Fatalf("expected 1 expired asset purged from trash, got %d (err=%v)", purgedTrash, err)
	}
	if _, err := os.Stat(filepath.Join(mindDir, filepath.FromSlash(delAsset.Item.TrashPath))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected purged asset deleted from disk, stat err=%v", err)
	}

	// Advance past 30 days and verify expired history snapshots purge cleanly.
	clock.Advance(23 * 24 * time.Hour)
	purgedHist, err := histReloaded.PurgeExpired(ctx)
	if err != nil || purgedHist != 2 {
		t.Fatalf("expected 2 expired snapshots purged, got %d (err=%v)", purgedHist, err)
	}
}
