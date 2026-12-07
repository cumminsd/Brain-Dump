//go:build load

package load_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/migrate"
	"github.com/darin/braindump/internal/testkit"
)

func TestPhase4_Load_MigrateLargeObsidianVault(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	vault := t.TempDir()
	for i := 0; i < 40; i++ {
		notePath := filepath.Join(vault, "Notes", fmt.Sprintf("Project-%02d.md", i))
		if err := os.MkdirAll(filepath.Dir(notePath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(notePath, []byte(fmt.Sprintf("# Project %02d\nBody.\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}

		day := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format("2006-01-02")
		dailyPath := filepath.Join(vault, "Daily Notes", day+".md")
		if err := os.MkdirAll(filepath.Dir(dailyPath), 0o755); err != nil {
			t.Fatal(err)
		}
		dailyBody := fmt.Sprintf("# %s\n\n### [[Notes/Project-%02d]] 10:00 - Sync %02d\nNotes.\n- [ ] Action %02d [category:: Work]\n", day, i, i, i)
		if err := os.WriteFile(dailyPath, []byte(dailyBody), 0o644); err != nil {
			t.Fatal(err)
		}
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

	dstFS, err := localfs.NewSandboxedMindFS(filepath.Join(t.TempDir(), "LargeMind"))
	if err != nil {
		t.Fatal(err)
	}

	res, err := migSvc.Execute(ctx, vault, dstFS, "LargeMind", migrate.ExecuteOptions{
		DefaultScratchAction: migrate.ScratchKeepAsNote,
		Location:             time.UTC,
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !res.Verification.Passed {
		t.Fatalf("expected verification to pass, got %+v", res.Verification)
	}
	if res.EventsWritten != 40 {
		t.Fatalf("expected 40 events written, got %d", res.EventsWritten)
	}
}
