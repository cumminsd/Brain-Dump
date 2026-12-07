//go:build integration

package integration_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/migrate"
	"github.com/darin/braindump/internal/testkit"
)

func buildCrossPkgObsidianVault(t *testing.T) string {
	t.Helper()
	vault := t.TempDir()
	write := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(vault, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write(".obsidian/workspace.json", []byte(`{}`))
	write("Attachments/arch.png", []byte("PNG-BYTES-1234"))
	write("Docs/rfc.pdf", []byte("%PDF-1.4 RFC"))
	write("Attachments/unused.png", []byte("ORPHAN"))

	write("Daily Notes/2026-11-12.md", []byte(`# 2026-11-12

### [[People/Alice]] & [[Projects/Alpha]] 09:30 - Architecture Sync
Reviewed ![[arch.png]] and [RFC](Docs/rfc.pdf).
- [ ] Finalize API schema [category:: Work]

## Scratchpad
Unlinked thought for later.
`))

	write("Projects/Alpha.md", []byte(`# Alpha Project

### 2026-11-10 15:00 - Kickoff Call
Initial kickoff notes.
- [ ] Share timeline [category:: Planning]
`))

	write("People/Alice.md", []byte("# Alice\nStaff Engineer.\n"))
	return vault
}

func TestPhase4_MigrateVaultIntoSandboxedMindAndIndex(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	vaultDir := buildCrossPkgObsidianVault(t)
	mindRoot := filepath.Join(t.TempDir(), "MigratedMind")
	mindFS, err := localfs.NewSandboxedMindFS(mindRoot)
	if err != nil {
		t.Fatalf("NewSandboxedMindFS: %v", err)
	}

	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	eventSvc, err := events.NewService(clock, bus)
	if err != nil {
		t.Fatalf("events.NewService: %v", err)
	}
	migSvc, err := migrate.NewService(eventSvc, clock)
	if err != nil {
		t.Fatalf("migrate.NewService: %v", err)
	}

	report, err := migSvc.Scan(ctx, vaultDir, "MigratedMind")
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(report.PlannedEvents) != 2 {
		t.Fatalf("expected 2 planned events, got %d", len(report.PlannedEvents))
	}
	if len(report.PlannedAssets) != 2 {
		t.Fatalf("expected 2 planned assets, got %d", len(report.PlannedAssets))
	}
	if len(report.UnreferencedAssets) != 1 || report.UnreferencedAssets[0] != "Attachments/unused.png" {
		t.Fatalf("unexpected unreferenced assets: %+v", report.UnreferencedAssets)
	}

	res, err := migSvc.Execute(ctx, vaultDir, mindFS, "MigratedMind", migrate.ExecuteOptions{
		DefaultScratchAction: migrate.ScratchKeepAsNote,
		Location:             time.UTC,
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !res.Verification.Passed {
		t.Fatalf("expected verification to pass, got %+v", res.Verification)
	}
	if res.EventsWritten != 2 {
		t.Fatalf("expected 2 events written, got %d", res.EventsWritten)
	}

	// Verify migrated Mind indexes cleanly into SQLite + FTS5.
	store, err := index.OpenStore(ctx, filepath.Join(mindRoot, ".braindump", "index.sqlite"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	idx, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   mindFS,
		Clock:    clock,
		EventBus: bus,
	})
	if err != nil {
		t.Fatalf("NewIndexer: %v", err)
	}
	if _, err := idx.IndexAll(ctx); err != nil {
		t.Fatalf("IndexAll: %v", err)
	}

	hits, err := idx.SearchFTS(ctx, "Architecture", 10)
	if err != nil {
		t.Fatalf("SearchFTS: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected FTS search hits after migrating vault")
	}

	alphaBytes, err := mindFS.ReadFile(ctx, "Projects/Alpha.md")
	if err != nil {
		t.Fatalf("read Alpha.md: %v", err)
	}
	if !strings.Contains(string(alphaBytes), "## Events") || !strings.Contains(string(alphaBytes), "[[events/2026-11-12T09-30") {
		t.Fatalf("expected ## Events footer with migrated event links in Projects/Alpha.md, got:\n%s", string(alphaBytes))
	}
}
