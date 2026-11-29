//go:build integration

package integration_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestPhase3W1_Integration_EventsLifecycleOnSandboxedMindFS(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mindRoot := t.TempDir()

	fs, err := localfs.NewSandboxedMindFS(mindRoot)
	if err != nil {
		t.Fatalf("localfs.NewSandboxedMindFS failed: %v", err)
	}

	loc := time.FixedZone("MST", -7*3600)
	clk := testkit.NewFixedClock(time.Date(2026, 11, 28, 10, 0, 0, 0, loc))
	bus := testkit.NewInMemoryEventBus()
	svc, err := events.NewService(clk, bus)
	if err != nil {
		t.Fatalf("events.NewService failed: %v", err)
	}

	// Guarded events/ lockbox rejects direct user writes.
	if err := fs.WriteFileAtomic(ctx, "events/rogue.md", []byte("bad"), ports.WriteScopeUser); !errors.Is(err, ports.ErrProtectedEventsDir) {
		t.Fatalf("expected ErrProtectedEventsDir for user write, got %v", err)
	}

	// Create a Note and a template.
	if err := fs.WriteFileAtomic(ctx, "Projects/Alpha.md", []byte("# Alpha\n\nCore project note.\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "templates/standup.md", []byte("## {{title}}\n- [ ] Check blockers\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	// Create two events on 2026-11-28.
	ev1, err := svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title:        "Morning Standup",
		TemplateName: "standup",
		Links:        []string{"Projects/Alpha"},
	})
	if err != nil {
		t.Fatalf("CreateEvent 1 failed: %v", err)
	}

	clk.Advance(4 * time.Hour)
	ev2, err := svc.CreateEvent(ctx, fs, events.CreateEventRequest{
		Title:          "Design Deep Dive",
		Body:           "Reviewed [[Projects/Alpha]] and [[Unresolved/New-Note]].",
		AudioAssetPath: "assets/audio/2026-11-28T14-00-00.opus",
	})
	if err != nil {
		t.Fatalf("CreateEvent 2 failed: %v", err)
	}
	if err := fs.WriteFileAtomic(ctx, "assets/audio/2026-11-28T14-00-00.opus", []byte("audio-data"), ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}

	// Unresolved [[Unresolved/New-Note]] must NOT be created on disk.
	if _, err := os.Stat(filepath.Join(mindRoot, "Unresolved", "New-Note.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unresolved WikiLink should not be materialized on disk, stat err=%v", err)
	}

	// Daily note for 2026-11-28 has ev1 then ev2 (oldest -> newest).
	daily, err := svc.CompileDailyNote(ctx, fs, "2026-11-28")
	if err != nil {
		t.Fatalf("CompileDailyNote failed: %v", err)
	}
	if len(daily.Cards) != 2 || daily.Cards[0].EventPath != ev1.RelPath || daily.Cards[1].EventPath != ev2.RelPath {
		t.Fatalf("unexpected daily cards: %+v", daily.Cards)
	}

	// Reschedule ev2 to 2026-11-27 09:00 and verify disk state + Note footer re-sorting.
	res, err := svc.RescheduleEvent(ctx, fs, ev2.RelPath, time.Date(2026, 11, 27, 9, 0, 0, 0, loc))
	if err != nil {
		t.Fatalf("RescheduleEvent failed: %v", err)
	}
	if res.NewPath != "events/2026-11-27T09-00-00.md" || res.NewAudioPath != "assets/audio/2026-11-27T09-00-00.opus" {
		t.Fatalf("unexpected reschedule paths: %+v", res)
	}

	noteRaw, err := fs.ReadFile(ctx, "Projects/Alpha.md")
	if err != nil {
		t.Fatal(err)
	}
	noteStr := string(noteRaw)
	idxEv1 := strings.Index(noteStr, "2026-11-28 10:00 — Morning Standup")
	idxEv2 := strings.Index(noteStr, "2026-11-27 09:00 — Design Deep Dive")
	if !(idxEv1 > 0 && idxEv1 < idxEv2) {
		t.Fatalf("expected 2026-11-28 above 2026-11-27 in Note footer, got:\n%s", noteStr)
	}

	// VerifyOnOpen should report Repaired=false since footer is already in canonical order.
	vRes, err := svc.VerifyOnOpen(ctx, fs, "Projects/Alpha.md", []events.LinkedEventRef{
		{RelPath: ev1.RelPath, OccurredAt: ev1.OccurredAt, Title: ev1.Title},
		{RelPath: res.NewPath, OccurredAt: res.NewOccurredAt, Title: ev2.Title},
	})
	if err != nil {
		t.Fatal(err)
	}
	if vRes.Repaired {
		t.Fatalf("expected VerifyOnOpen Repaired=false on clean note")
	}
}
