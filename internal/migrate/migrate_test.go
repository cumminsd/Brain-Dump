package migrate_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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

func buildSampleObsidianVault(t *testing.T) string {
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

	// Obsidian metadata directory must be ignored.
	write(".obsidian/app.json", []byte(`{"vimMode":true}`))

	// Attachments: referenced image, referenced pdf, and unreferenced legacy png.
	write("Attachments/diagram.png", []byte("PNG-DATA-DIAGRAM"))
	write("Docs/spec.pdf", []byte("%PDF-1.4 SPEC"))
	write("Attachments/orphan-old.png", []byte("ORPHAN-PNG"))

	// Unprocessed daily note with:
	// 1. Raw meeting linking to two notes without explicit time (should get 00:00)
	// 2. Raw meeting with explicit time 14:30 and an attachment + inline todo
	// 3. Unlinked scratch section (should appear in ScratchItems)
	// 4. Fenced code block that must NOT be parsed as a meeting heading
	write("Daily Notes/2026-11-12.md", []byte(`# 2026-11-12

### [[People/Alice]] & [[Projects/Alpha]] - Sprint Planning
Discussed Q4 milestones.
- [ ] Draft release checklist [category:: Work]

### [[Projects/Alpha]] 14:30 - Architecture Review
Reviewed ![[diagram.png]] and [Spec](Docs/spec.pdf).
- [ ] Share PDF with team [category:: Docs]

## Scratchpad
Random unlinked thought for later.

`+"```markdown\n### [[Fake/Note]] - Not a real meeting\n```"+`
`))

	// Target note containing an already-moved historical meeting section from 2026-11-10.
	write("Projects/Alpha.md", []byte(`# Alpha

Core project overview.

## 2026-11-10 10:15 - Kickoff
Initial kickoff notes.
- [ ] Set up repo [category:: Dev]

## References
See ![[diagram.png]].
`))

	write("People/Alice.md", []byte("# Alice\n\nEngineering lead.\n"))

	return vault
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestService_FailsFastOnInvalidInputs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Now())
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.NewService(nil, clock); err == nil {
		t.Fatal("expected NewService(nil, clock) to fail fast")
	}
	if _, err := migrate.NewService(evSvc, nil); err == nil {
		t.Fatal("expected NewService(evSvc, nil) to fail fast")
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}
	vault := t.TempDir()
	if _, err := svc.Execute(ctx, vault, nil, "Personal", migrate.ExecuteOptions{}); err == nil {
		t.Fatal("expected Execute with nil MindFS to fail fast")
	}
	if _, err := svc.Execute(ctx, vault, testkit.NewInMemoryMindFS(), "Personal", migrate.ExecuteOptions{
		ScratchDecisions: map[string]migrate.ScratchAction{"x": "bogus"},
	}); !errors.Is(err, migrate.ErrInvalidScratchAction) {
		t.Fatalf("expected ErrInvalidScratchAction, got %v", err)
	}

	if _, err := svc.Scan(ctx, "", "Personal"); !errors.Is(err, migrate.ErrInvalidSource) {
		t.Fatalf("expected ErrInvalidSource, got %v", err)
	}
	if _, err := svc.Scan(ctx, filepath.Join(t.TempDir(), "missing"), "Personal"); !errors.Is(err, migrate.ErrSourceNotFound) {
		t.Fatalf("expected ErrSourceNotFound, got %v", err)
	}
	if _, err := svc.Scan(ctx, vault, ""); !errors.Is(err, migrate.ErrInvalidTarget) {
		t.Fatalf("expected ErrInvalidTarget, got %v", err)
	}
}

func TestService_ScanExecuteVerify_NonDestructiveAndComplete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := buildSampleObsidianVault(t)
	targetRoot := filepath.Join(t.TempDir(), "MigratedMind")

	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Dry-run scan
	report, err := svc.Scan(ctx, vault, "MigratedMind")
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if report.DailyNotesScanned != 1 {
		t.Fatalf("expected 1 daily note scanned, got %d", report.DailyNotesScanned)
	}
	// 2 unprocessed meetings + 1 historical meeting extracted from Projects/Alpha.md = 3 events.
	if len(report.PlannedEvents) != 3 {
		t.Fatalf("expected 3 planned events, got %d: %+v", len(report.PlannedEvents), report.PlannedEvents)
	}
	if len(report.UnreferencedAssets) != 1 || !strings.HasSuffix(report.UnreferencedAssets[0], "orphan-old.png") {
		t.Fatalf("expected 1 unreferenced asset (orphan-old.png), got %+v", report.UnreferencedAssets)
	}
	if len(report.ScratchItems) != 1 || !strings.Contains(report.ScratchItems[0].Heading, "Scratchpad") {
		t.Fatalf("expected 1 scratch item (Scratchpad), got %+v", report.ScratchItems)
	}

	// Verify source vault was NOT modified by Scan.
	if _, err := os.Stat(filepath.Join(vault, ".braindump")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source vault must not be mutated")
	}

	// 2. Execute migration to a new MindFS, converting the scratch item to an event.
	if err := os.MkdirAll(targetRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	dstFS, err := localfs.NewSandboxedMindFS(targetRoot)
	if err != nil {
		t.Fatal(err)
	}

	scratchDecisions := map[string]migrate.ScratchAction{
		report.ScratchItems[0].ID: migrate.ScratchConvertToEvent,
	}
	execRes, err := svc.Execute(ctx, vault, dstFS, "MigratedMind", migrate.ExecuteOptions{
		ScratchDecisions: scratchDecisions,
		Location:         loc,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if execRes.EventsWritten != 4 {
		t.Fatalf("expected 4 events written (3 meetings + 1 converted scratch), got %d", execRes.EventsWritten)
	}

	// Verify verification report passed with zero broken links and matching checksums.
	if !execRes.Verification.Passed {
		t.Fatalf("expected verification to pass, got %+v", execRes.Verification)
	}
	if len(execRes.Verification.BrokenLinks) != 0 {
		t.Fatalf("expected 0 broken links, got %+v", execRes.Verification.BrokenLinks)
	}
	if len(execRes.Verification.ChecksumMismatches) != 0 {
		t.Fatalf("expected 0 checksum mismatches, got %+v", execRes.Verification.ChecksumMismatches)
	}
	if execRes.Verification.PreservedTodos != 3 {
		t.Fatalf("expected 3 preserved todos, got %d", execRes.Verification.PreservedTodos)
	}

	// Verify typed asset routing & checksums.
	imgBytes, err := dstFS.ReadFile(ctx, "assets/images/diagram.png")
	if err != nil {
		t.Fatalf("expected diagram.png in assets/images/: %v", err)
	}
	if sha256Hex(imgBytes) != sha256Hex([]byte("PNG-DATA-DIAGRAM")) {
		t.Fatalf("diagram.png checksum mismatch")
	}
	if _, err := dstFS.ReadFile(ctx, "assets/pdfs/spec.pdf"); err != nil {
		t.Fatalf("expected spec.pdf in assets/pdfs/: %v", err)
	}

	// Verify Projects/Alpha.md has historical meeting removed, asset link rewritten, and ## Events footer sorted newest-first.
	alphaRaw, err := dstFS.ReadFile(ctx, "Projects/Alpha.md")
	if err != nil {
		t.Fatalf("read Projects/Alpha.md: %v", err)
	}
	alphaStr := string(alphaRaw)
	if strings.Contains(alphaStr, "## 2026-11-10 10:15 - Kickoff") {
		t.Fatalf("historical meeting section should have been extracted from Projects/Alpha.md:\n%s", alphaStr)
	}
	if !strings.Contains(alphaStr, "![[assets/images/diagram.png]]") {
		t.Fatalf("expected rewritten asset embed in Projects/Alpha.md:\n%s", alphaStr)
	}
	if !strings.Contains(alphaStr, "## Events") {
		t.Fatalf("expected ## Events footer in Projects/Alpha.md:\n%s", alphaStr)
	}
	// 2026-11-12 14:30 should appear above 2026-11-12 00:00 and 2026-11-10 10:15.
	idx1430 := strings.Index(alphaStr, "2026-11-12T14-30")
	idx0000 := strings.Index(alphaStr, "2026-11-12T00-00")
	idx1015 := strings.Index(alphaStr, "2026-11-10T10-15")
	if !(idx1430 > 0 && idx1430 < idx0000 && idx0000 < idx1015) {
		t.Fatalf("expected newest-first event ordering in Alpha.md footer, got:\n%s", alphaStr)
	}

	// Verify rewritten event preserves todos & assets.
	ev1430, err := dstFS.ReadFile(ctx, "events/2026-11-12T14-30.md")
	if err != nil {
		t.Fatalf("expected events/2026-11-12T14-30.md: %v", err)
	}
	if !strings.Contains(string(ev1430), "![[assets/images/diagram.png]]") || !strings.Contains(string(ev1430), "assets/pdfs/spec.pdf") {
		t.Fatalf("expected rewritten asset links in event:\n%s", string(ev1430))
	}
	parsedEv, err := index.ParseMarkdown("events/2026-11-12T14-30.md", ev1430)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsedEv.Todos) != 1 || parsedEv.Todos[0].Body != "Share PDF with team" {
		t.Fatalf("expected todo preserved in event, got %+v", parsedEv.Todos)
	}

	// Verify source vault still untouched.
	origAlpha, err := os.ReadFile(filepath.Join(vault, "Projects/Alpha.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(origAlpha), "## 2026-11-10 10:15 - Kickoff") {
		t.Fatalf("source vault file was mutated!")
	}
}

func TestService_SymlinkSkip_BraindumpBlock_ShortestPath_PreHeading_And_KeepScratch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	vault := t.TempDir()
	secretOutside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secretOutside, []byte("TOP-SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretOutside, filepath.Join(vault, "leak.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vault, "People"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "People/Alice.md"), []byte("# Alice\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Daily note with:
	// - pre-heading todo (must not be dropped)
	// - two meetings at 09:00 on same date (tests collision suffix -2.md)
	// - shortest-path [[Alice]] link (must resolve to People/Alice.md, not create root Alice.md)
	if err := os.WriteFile(filepath.Join(vault, "2026-11-15.md"), []byte(`# 2026-11-15
- [ ] Pre-heading todo

### [[Alice]] 09:00 - Coffee Chat
Great chat.

### [[People/Alice]] 09:00 - Followup
- [ ] Send summary
`), 0o644); err != nil {
		t.Fatal(err)
	}

	report, err := svc.Scan(ctx, vault, "TestMind")
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(report.Warnings) == 0 || !strings.Contains(strings.Join(report.Warnings, "\n"), "skipped symlink") {
		t.Fatalf("expected symlink warning, got %+v", report.Warnings)
	}

	dstFS := testkit.NewInMemoryMindFS()
	res, err := svc.Execute(ctx, vault, dstFS, "TestMind", migrate.ExecuteOptions{Location: loc})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !res.Verification.Passed || res.Verification.PreservedTodos != 2 {
		t.Fatalf("expected verification pass with 2 todos, got %+v", res.Verification)
	}
	if _, err := dstFS.ReadFile(ctx, "leak.md"); err == nil {
		t.Fatal("symlinked file leak.md must not be copied")
	}
	if _, err := dstFS.ReadFile(ctx, "Alice.md"); err == nil {
		t.Fatal("shortest-path [[Alice]] should not create duplicate root Alice.md")
	}
	aliceRaw, err := dstFS.ReadFile(ctx, "People/Alice.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(aliceRaw), "events/2026-11-15T09-00-2") {
		t.Fatalf("expected collision-suffixed event in People/Alice.md footer:\n%s", string(aliceRaw))
	}
	importedDaily, err := dstFS.ReadFile(ctx, "Imported/Daily/2026-11-15.md")
	if err != nil {
		t.Fatalf("expected ScratchKeepAsNote output Imported/Daily/2026-11-15.md: %v", err)
	}
	if !strings.Contains(string(importedDaily), "Pre-heading todo") {
		t.Fatalf("expected pre-heading todo preserved in Imported/Daily/2026-11-15.md:\n%s", string(importedDaily))
	}

	// Reject .braindump/ WikiLink targets.
	badVault := t.TempDir()
	if err := os.WriteFile(filepath.Join(badVault, "2026-11-16.md"), []byte("### [[.braindump/wal/evil]] - Bad\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Execute(ctx, badVault, testkit.NewInMemoryMindFS(), "BadMind", migrate.ExecuteOptions{Location: loc}); err == nil {
		t.Fatal("expected .braindump/ WikiLink target to be rejected")
	}
}

func TestScanBestGuessScratchDefaultAction(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	loc := time.FixedZone("UTC-7", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 3, 12, 0, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	vault := t.TempDir()
	daily := `# 2026-12-01
Quick thought before headings.

## Scratchpad
- Buy milk

## 14:30 Team Sync
Discussed sprint goals.

## 1:1 with Bob
Career check-in.

## Weekly Standup
Status updates.

## Project Discussion
Attendees: Alice, Bob
Reviewed architecture.

## Random Ideas
Maybe build a plugin later.
`
	if err := os.WriteFile(filepath.Join(vault, "2026-12-01.md"), []byte(daily), 0o644); err != nil {
		t.Fatal(err)
	}

	report, err := svc.Scan(ctx, vault, "BestGuessMind")
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}

	gotByHeading := make(map[string]migrate.ScratchAction, len(report.ScratchItems))
	for _, item := range report.ScratchItems {
		gotByHeading[item.Heading] = item.DefaultAction
	}

	expected := map[string]migrate.ScratchAction{
		"Daily Notes":        migrate.ScratchKeepAsNote,
		"Scratchpad":         migrate.ScratchKeepAsNote,
		"14:30 Team Sync":    migrate.ScratchConvertToEvent,
		"1:1 with Bob":       migrate.ScratchConvertToEvent,
		"Weekly Standup":     migrate.ScratchConvertToEvent,
		"Project Discussion": migrate.ScratchConvertToEvent,
		"Random Ideas":       migrate.ScratchKeepAsNote,
	}

	for heading, want := range expected {
		got, ok := gotByHeading[heading]
		if !ok {
			t.Fatalf("missing scratch item with heading %q (got %+v)", heading, gotByHeading)
		}
		if got != want {
			t.Errorf("heading %q: got DefaultAction %q, want %q", heading, got, want)
		}
	}
}

func TestExecuteReportsProgress(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	loc := time.FixedZone("UTC-7", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 3, 12, 0, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "2026-12-01.md"), []byte("### [[Projects/Beta]] - Sync\n- [ ] Task\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vault, "Projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Projects/Beta.md"), []byte("# Beta\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var updates []migrate.ProgressEvent
	_, err = svc.Execute(ctx, vault, testkit.NewInMemoryMindFS(), "ProgressMind", migrate.ExecuteOptions{
		Location: loc,
		OnProgress: func(ev migrate.ProgressEvent) {
			updates = append(updates, ev)
		},
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if len(updates) < 2 {
		t.Fatalf("expected multiple progress updates, got %+v", updates)
	}
	last := updates[len(updates)-1]
	if last.Phase != "complete" || last.Percent != 100 {
		t.Fatalf("expected final progress complete/100%%, got %+v", last)
	}
}
