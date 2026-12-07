//go:build regression

package regression_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/migrate"
	"github.com/darin/braindump/internal/testkit"
)

func TestPhase4_Regression_FencedHeadingsIgnoredAndSourceUntouched(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	vault := t.TempDir()
	dailyPath := filepath.Join(vault, "Daily Notes", "2026-11-12.md")
	if err := os.MkdirAll(filepath.Dir(dailyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	original := "# 2026-11-12\n\n```markdown\n### [[Projects/Alpha]] 10:00 - Fake Meeting Inside Fence\n```\n"
	if err := os.WriteFile(dailyPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	eventSvc, err := events.NewService(clock, bus)
	if err != nil {
		t.Fatal(err)
	}
	migSvc, err := migrate.NewService(eventSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	report, err := migSvc.Scan(ctx, vault, "TestMind")
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(report.PlannedEvents) != 0 {
		t.Fatalf("fenced heading must not be parsed as meeting, got %+v", report.PlannedEvents)
	}

	dstFS := testkit.NewInMemoryMindFSWithClock(clock)
	if _, err := migSvc.Execute(ctx, vault, dstFS, "TestMind", migrate.ExecuteOptions{
		DefaultScratchAction: "invalid_action",
	}); !errors.Is(err, migrate.ErrInvalidScratchAction) {
		t.Fatalf("expected ErrInvalidScratchAction, got %v", err)
	}

	if _, err := migSvc.Execute(ctx, vault, dstFS, "TestMind", migrate.ExecuteOptions{
		DefaultScratchAction: migrate.ScratchKeepAsNote,
		Location:             time.UTC,
	}); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	after, err := os.ReadFile(dailyPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != original {
		t.Fatalf("source vault file was modified: got %q, want %q", string(after), original)
	}
}
