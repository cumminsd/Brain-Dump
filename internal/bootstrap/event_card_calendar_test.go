package bootstrap_test

import (
	"context"
	"strings"
	"testing"

	"github.com/darin/braindump/internal/ports"
)

func TestWorkspaceService_ListFilesIncludesEventDateAndTime(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	defer func() { _ = c.Close(ctx) }()

	ws := c.WorkspaceService
	if _, err := ws.CreateMind(ctx, "Calendar Mind"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}
	ev, err := ws.CreateEvent(ctx, "Design Review", "2026-12-03T14:30:00Z", nil, "Agenda")
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}
	if err := ws.SaveNote(ctx, ev.RelPath, "---\ncategory: ONE-ON-ONE\n---\n# Design Review\n\nAgenda\n"); err != nil {
		t.Fatalf("SaveNote(event): %v", err)
	}

	// Non-timestamped file inside events/ should have empty EventDate/EventTime.
	state, err := ws.GetWorkspaceState(ctx)
	if err != nil {
		t.Fatalf("GetWorkspaceState: %v", err)
	}
	active, err := c.MindService.OpenMind(ctx, state.ActiveMind.RootDir)
	if err != nil {
		t.Fatalf("OpenMind: %v", err)
	}
	if err := active.FS.WriteFileAtomic(ctx, "events/readme.md", []byte("# Readme\n"), ports.WriteScopeEventEngine); err != nil {
		t.Fatalf("WriteFileAtomic(readme): %v", err)
	}

	files, err := ws.ListFiles(ctx)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	var foundEv, foundReadme bool
	for _, f := range files {
		if f.Path == ev.RelPath {
			foundEv = true
			if f.EventDate != "2026-12-03" || f.EventTime == "" || f.Category != "one-on-one" {
				t.Fatalf("unexpected event ExplorerFile metadata: %+v", f)
			}
		}
		if f.Path == "events/readme.md" {
			foundReadme = true
			if f.EventDate != "" || f.EventTime != "" {
				t.Fatalf("expected empty EventDate/EventTime for non-timestamped event file, got %+v", f)
			}
		}
	}
	if !foundEv || !foundReadme {
		t.Fatalf("missing expected files in ListFiles (ev=%v, readme=%v)", foundEv, foundReadme)
	}
}

func TestWorkspaceService_GetEventCard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	defer func() { _ = c.Close(ctx) }()

	ws := c.WorkspaceService

	// No active Mind fails fast.
	if _, err := ws.GetEventCard(ctx, "events/2026-12-04T09-15-00.md", ""); err == nil {
		t.Fatal("expected error when no Mind is active")
	}

	if _, err := ws.CreateMind(ctx, "Card Mind"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}

	// Non-events path and traversal path must be rejected.
	if _, err := ws.GetEventCard(ctx, "notes/not-an-event.md", ""); err == nil {
		t.Fatal("expected error for non-events/ path")
	}
	if _, err := ws.GetEventCard(ctx, "../escape.md", ""); err == nil {
		t.Fatal("expected error for path traversal")
	}
	if _, err := ws.GetEventCard(ctx, "events/2026-12-04T09-15-00.md", ""); err == nil {
		t.Fatal("expected error for missing event file on disk")
	}

	ev, err := ws.CreateEvent(ctx, "Weekly Sync", "2026-12-04T09:15:00Z", nil, "Initial disk body.")
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}

	// 1. From disk.
	card, err := ws.GetEventCard(ctx, ev.RelPath, "")
	if err != nil {
		t.Fatalf("GetEventCard(disk): %v", err)
	}
	if card.Path != ev.RelPath || card.Title != "Weekly Sync" || card.Body != "Initial disk body." || !strings.HasPrefix(card.CreatedAt, "2026-12-04T") {
		t.Fatalf("unexpected disk event card: %+v", card)
	}

	// 2. With live unsaved markdown override (dirty buffer) & unknown category normalization.
	liveMD := "---\ncategory: UNKNOWN_CAT\n---\n# Weekly Sync Updated\n\nLive unsaved body.\n"
	liveCard, err := ws.GetEventCard(ctx, ev.RelPath, liveMD)
	if err != nil {
		t.Fatalf("GetEventCard(live): %v", err)
	}
	if liveCard.Title != "Weekly Sync Updated" || liveCard.Category != "other" || liveCard.Body != "Live unsaved body." {
		t.Fatalf("unexpected live event card: %+v", liveCard)
	}

	// 3. Markdown without a # Title heading preserves first body line.
	noHeadingCard, err := ws.GetEventCard(ctx, ev.RelPath, "---\ncategory: idea\n---\nFirst paragraph without heading.\n")
	if err != nil {
		t.Fatalf("GetEventCard(no-heading): %v", err)
	}
	if noHeadingCard.Body != "First paragraph without heading." {
		t.Fatalf("expected body without heading to be preserved, got %q", noHeadingCard.Body)
	}
}
