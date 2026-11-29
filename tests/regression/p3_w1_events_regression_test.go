//go:build regression

package regression_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestPhase3W1_Regression_CodeFencesInlineCodeAndEmptyFooterRemoval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	loc := time.FixedZone("MST", -7*3600)
	clk := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 30, 0, 0, loc))
	bus := testkit.NewInMemoryEventBus()
	svc, err := events.NewService(clk, bus)
	if err != nil {
		t.Fatal(err)
	}
	fs := testkit.NewInMemoryMindFSWithClock(clk)

	// 1. Removing all linked events strips only the real managed footer, leaving ~~~ fences intact.
	noteWithFence := strings.Join([]string{
		"# Fence Test",
		"",
		"~~~markdown",
		"<!-- braindump:events:start -->",
		"## Events",
		"- [[events/2026-11-28T14-30-00|keep me]]",
		"<!-- braindump:events:end -->",
		"~~~",
		"",
		"<!-- braindump:events:start -->",
		"## Events",
		"",
		"- [[events/2026-11-28T14-30-00|2026-11-28 14:30 — Real]]",
		"<!-- braindump:events:end -->",
		"",
	}, "\n")

	cleaned := svc.ReconcileNoteFooter(noteWithFence, nil)
	if !strings.Contains(cleaned, "keep me") {
		t.Fatalf("tilde code fence was modified:\n%s", cleaned)
	}
	if strings.Contains(cleaned, "2026-11-28 14:30 — Real") {
		t.Fatalf("real footer was not removed:\n%s", cleaned)
	}

	// 2. RescheduleEvent skips fenced code blocks and inline code, and handles target timestamp collision.
	ev1 := "---\ntype: event\nid: evt_a\ncreated_at: 2026-11-28T14:30:00-07:00\ntitle: First\n---\n\nBody\n"
	ev2 := "---\ntype: event\nid: evt_b\ncreated_at: 2026-11-29T09:00:00-07:00\ntitle: Existing\n---\n\nBody\n"
	refNote := strings.Join([]string{
		"# Ref",
		"Inline: `[[events/2026-11-28T14-30-00|First]]`",
		"Real: [[events/2026-11-28T14-30-00|2026-11-28 14:30 — First]]",
		"```",
		"[[events/2026-11-28T14-30-00|First]]",
		"```",
	}, "\n")

	if err := fs.WriteFileAtomic(ctx, "events/2026-11-28T14-30-00.md", []byte(ev1), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "events/2026-11-29T09-00-00.md", []byte(ev2), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "Notes/Ref.md", []byte(refNote), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	res, err := svc.RescheduleEvent(ctx, fs, "events/2026-11-28T14-30-00.md", time.Date(2026, 11, 29, 9, 0, 0, 0, loc))
	if err != nil {
		t.Fatalf("RescheduleEvent collision failed: %v", err)
	}
	if res.NewPath == "events/2026-11-29T09-00-00.md" {
		t.Fatalf("reschedule overwrote existing event at target timestamp")
	}

	updatedRef, err := fs.ReadFile(ctx, "Notes/Ref.md")
	if err != nil {
		t.Fatal(err)
	}
	refStr := string(updatedRef)
	if !strings.Contains(refStr, "Inline: `[[events/2026-11-28T14-30-00|First]]`") {
		t.Fatalf("inline code link was mutated:\n%s", refStr)
	}
	if !strings.Contains(refStr, "```\n[[events/2026-11-28T14-30-00|First]]\n```") {
		t.Fatalf("fenced code link was mutated:\n%s", refStr)
	}
	newStem := strings.TrimSuffix(strings.TrimPrefix(res.NewPath, "events/"), ".md")
	if !strings.Contains(refStr, "Real: [[events/"+newStem+"|2026-11-29 09:00 — First]]") {
		t.Fatalf("real link was not rewritten:\n%s", refStr)
	}

	// 3. VerifyOnOpen rejects events/ paths.
	if _, err := svc.VerifyOnOpen(ctx, fs, "events/2026-11-29T09-00-00.md", nil); !errors.Is(err, events.ErrInvalidNotePath) {
		t.Fatalf("expected ErrInvalidNotePath, got %v", err)
	}
}
