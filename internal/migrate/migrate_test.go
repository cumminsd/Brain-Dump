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
	// - two meetings at 09:00 on same date (advances to 09:01)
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
	if !strings.Contains(string(aliceRaw), "events/2026-11-15T09-01") {
		t.Fatalf("expected minute-incremented event in People/Alice.md footer:\n%s", string(aliceRaw))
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

func TestService_DailyNoteEmbedsExtractNoteSectionsAndFlagIrregularToLookAt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := t.TempDir()

	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(vault, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("Projects/Beta.md", `# Beta

Overview that must stay.

### 2026-11-20 09:30 - Architecture Sync
Reviewed storage layer.
- [ ] Benchmark WAL [category:: Perf]

### 2026-11-21 - Quick Checkin
All good.

### Other Section
Other note content that must stay.
`)

	write("daily notes/2026-11-20.md", `# 2026-11-20

### [[Projects/Beta]]
![[Projects/Beta#2026-11-20 09:30 - Architecture Sync]]

### [[Missing Note]]
![[Missing Note#2026-11-20 - Broken Link]]

Some direct text written in the daily note.
[[Projects/Beta]]
`)

	write("daily notes/2026-11-21.md", `# 2026-11-21

### [[Projects/Beta]]
![[Projects/Beta#2026-11-21 - Quick Checkin]]
`)

	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 4, 8, 40, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	dstFS := testkit.NewInMemoryMindFS()
	res, err := svc.Execute(ctx, vault, dstFS, "RealVaultMind", migrate.ExecuteOptions{Location: loc})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if res.EventsWritten != 2 {
		t.Fatalf("expected exactly 2 events (no duplicates), got %d", res.EventsWritten)
	}

	ev1, err := dstFS.ReadFile(ctx, "events/2026-11-20T09-30.md")
	if err != nil {
		t.Fatalf("expected events/2026-11-20T09-30.md: %v", err)
	}
	ev1Str := string(ev1)
	if !strings.Contains(ev1Str, "Reviewed storage layer.") || !strings.Contains(ev1Str, "Benchmark WAL") {
		t.Fatalf("expected extracted body in 2026-11-20 event, got:\n%s", ev1Str)
	}
	if strings.Contains(ev1Str, "![[Projects/Beta#") {
		t.Fatalf("event must not contain embed link trash:\n%s", ev1Str)
	}

	ev2, err := dstFS.ReadFile(ctx, "events/2026-11-21T00-00.md")
	if err != nil {
		t.Fatalf("expected events/2026-11-21T00-00.md: %v", err)
	}
	if !strings.Contains(string(ev2), "All good.") {
		t.Fatalf("expected extracted body in 2026-11-21 event, got:\n%s", string(ev2))
	}

	betaRaw, err := dstFS.ReadFile(ctx, "Projects/Beta.md")
	if err != nil {
		t.Fatalf("read Projects/Beta.md: %v", err)
	}
	betaStr := string(betaRaw)
	if strings.Contains(betaStr, "Reviewed storage layer.") || strings.Contains(betaStr, "All good.") {
		t.Fatalf("extracted event sections should be removed from Projects/Beta.md:\n%s", betaStr)
	}
	if !strings.Contains(betaStr, "Overview that must stay.") || !strings.Contains(betaStr, "### Other Section") || !strings.Contains(betaStr, "Other note content that must stay.") {
		t.Fatalf("non-event note content must remain in Projects/Beta.md:\n%s", betaStr)
	}
	if !strings.Contains(betaStr, "## Events") || !strings.Contains(betaStr, "2026-11-20T09-30") || !strings.Contains(betaStr, "2026-11-21T00-00") {
		t.Fatalf("expected ## Events footer linking both events in Projects/Beta.md:\n%s", betaStr)
	}

	// Clean daily note (2026-11-21) must NOT produce a look at/ file.
	if _, err := dstFS.ReadFile(ctx, "look at/2026-11-21.md"); err == nil {
		t.Fatalf("did not expect look at/2026-11-21.md for clean daily note")
	}

	// Irregular daily note (2026-11-20) must be saved in look at/ with converted links stripped and leftovers kept.
	lookAtRaw, err := dstFS.ReadFile(ctx, "look at/2026-11-20.md")
	if err != nil {
		t.Fatalf("expected look at/2026-11-20.md for irregular daily note: %v", err)
	}
	lookAtStr := string(lookAtRaw)
	if strings.Contains(lookAtStr, "![[Projects/Beta#2026-11-20 09:30 - Architecture Sync]]") || strings.Contains(lookAtStr, "### [[Projects/Beta]]") {
		t.Fatalf("converted event link and its empty heading should be removed from look at/2026-11-20.md:\n%s", lookAtStr)
	}
	if !strings.Contains(lookAtStr, "![[Missing Note#2026-11-20 - Broken Link]]") || !strings.Contains(lookAtStr, "Some direct text written in the daily note.") || !strings.Contains(lookAtStr, "[[Projects/Beta]]") {
		t.Fatalf("expected broken link, direct text, and plain note link preserved in look at/2026-11-20.md:\n%s", lookAtStr)
	}
}

func TestService_DailyNoteDirectInlineEventUnderBareWikiHeading(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := t.TempDir()

	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(vault, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("Projects/Beta.md", "# Beta\n\nOverview.\n")
	write("daily notes/2026-11-22.md", `# 2026-11-22

### [[Projects/Beta]]
Direct meeting notes inside the daily note itself.
- [ ] Follow up with Beta team
`)

	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 4, 9, 15, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	dstFS := testkit.NewInMemoryMindFS()
	res, err := svc.Execute(ctx, vault, dstFS, "InlineEventMind", migrate.ExecuteOptions{Location: loc})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if res.EventsWritten != 1 {
		t.Fatalf("expected 1 event written from inline daily note section, got %d", res.EventsWritten)
	}
	evRaw, err := dstFS.ReadFile(ctx, "events/2026-11-22T00-00.md")
	if err != nil {
		t.Fatalf("expected events/2026-11-22T00-00.md: %v", err)
	}
	if !strings.Contains(string(evRaw), "Direct meeting notes inside the daily note itself.") || !strings.Contains(string(evRaw), "Follow up with Beta team") {
		t.Fatalf("expected inline event body and todo preserved, got:\n%s", string(evRaw))
	}
	betaRaw, err := dstFS.ReadFile(ctx, "Projects/Beta.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(betaRaw), "## Events") || !strings.Contains(string(betaRaw), "2026-11-22T00-00") {
		t.Fatalf("expected ## Events footer link in Projects/Beta.md, got:\n%s", string(betaRaw))
	}
	if _, err := dstFS.ReadFile(ctx, "look at/2026-11-22.md"); err == nil {
		t.Fatalf("did not expect look at/2026-11-22.md when inline event was cleanly converted")
	}
}

func TestService_DailyNoteJournalAndMeetingSections(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := t.TempDir()

	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(vault, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("Projects/Beta.md", `# Beta

### 2026-11-23 09:00 - Standup
Standup notes.

### 2026-11-24 10:00 - Sync
Sync notes.
`)

	// Case 1: explicit ## Journal + ## Meeting header.
	write("daily notes/2026-11-23.md", `# 2026-11-23

## Journal
Slept well. Focused on migration logic today.

## Meeting
### [[Projects/Beta]]
![[Projects/Beta#2026-11-23 09:00 - Standup]]
`)

	// Case 2: journal text directly above ## Meetings without a ## Journal header.
	write("daily notes/2026-11-24.md", `# 2026-11-24

Woke up early and reviewed PRs.

## Meetings
### [[Projects/Beta]]
![[Projects/Beta#2026-11-24 10:00 - Sync]]
`)

	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 4, 9, 25, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	dstFS := testkit.NewInMemoryMindFS()
	res, err := svc.Execute(ctx, vault, dstFS, "JournalMind", migrate.ExecuteOptions{Location: loc})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	// 2 Journal events + 2 Meeting events = 4 events.
	if res.EventsWritten != 4 {
		t.Fatalf("expected 4 events (2 journals + 2 meetings), got %d", res.EventsWritten)
	}

	j23, err := dstFS.ReadFile(ctx, "events/2026-11-23T00-00.md")
	if err != nil {
		t.Fatalf("expected journal event events/2026-11-23T00-00.md: %v", err)
	}
	if !strings.Contains(string(j23), "# Journal") || !strings.Contains(string(j23), "Slept well. Focused on migration logic today.") {
		t.Fatalf("unexpected 2026-11-23 journal event:\n%s", string(j23))
	}

	j24, err := dstFS.ReadFile(ctx, "events/2026-11-24T00-00.md")
	if err != nil {
		t.Fatalf("expected journal event events/2026-11-24T00-00.md: %v", err)
	}
	if !strings.Contains(string(j24), "# Journal") || !strings.Contains(string(j24), "Woke up early and reviewed PRs.") {
		t.Fatalf("unexpected 2026-11-24 journal event:\n%s", string(j24))
	}

	for _, d := range []string{"2026-11-23", "2026-11-24"} {
		if _, err := dstFS.ReadFile(ctx, "look at/"+d+".md"); err == nil {
			t.Fatalf("did not expect look at/%s.md for clean Journal + Meeting daily note", d)
		}
	}
}

func TestService_DailyNoteIgnoresEmptyJournalAndMeetingBoilerplate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := t.TempDir()

	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(vault, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("Projects/Beta.md", `# Beta

### 2026-11-25 09:00 - Review
Review notes.
`)

	write("daily notes/2026-11-25.md", `# 2026-11-25

## Journal:
-
---

## Meetings:
---

### Meeting Description
-

### [[Projects/Beta]]
![[Projects/Beta#2026-11-25 09:00 - Review]]
`)

	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 4, 9, 35, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	report, err := svc.Scan(ctx, vault, "CleanDryRunMind")
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(report.ScratchItems) != 0 {
		t.Fatalf("expected 0 scratch items for empty Journal/Meetings boilerplate, got %+v", report.ScratchItems)
	}
	if len(report.PlannedEvents) != 1 || report.PlannedEvents[0].Title != "Beta - Review" {
		t.Fatalf("expected only 1 'Beta - Review' event (no empty Journal event), got %+v", report.PlannedEvents)
	}
	if len(report.PlannedNotes) != 1 || report.PlannedNotes[0].TargetPath != "Projects/Beta.md" {
		t.Fatalf("expected only Projects/Beta.md in PlannedNotes (no look at/ file), got %+v", report.PlannedNotes)
	}
}

func TestService_DailyNoteKeepsSubheadingsInsideParentMeetingAndJournal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := t.TempDir()

	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(vault, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("Engineering Leaders.md", "# Engineering Leaders\n\nTeam charter.\n")
	write("daily notes/2026-12-01.md", `# 2026-12-01

## Journal
### Morning Focus
Finish Q4 roadmap.

## Meetings
### [[Engineering Leaders]]
Discussed staffing.

#### Key Outcomes
- Approved two headcount requisitions.

### Decisions Made
- Deploy via cloud tool.
`)

	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 4, 9, 55, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	report, err := svc.Scan(ctx, vault, "SubheadingMind")
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(report.ScratchItems) != 0 {
		t.Fatalf("expected 0 scratch items (Key Outcomes & Morning Focus belong to parent events), got %+v", report.ScratchItems)
	}
	if len(report.PlannedEvents) != 2 {
		t.Fatalf("expected 2 events (Journal + Engineering Leaders), got %d: %+v", len(report.PlannedEvents), report.PlannedEvents)
	}
	if !strings.Contains(report.PlannedEvents[0].Body, "### Morning Focus") {
		t.Fatalf("expected ### Morning Focus inside Journal event body, got:\n%s", report.PlannedEvents[0].Body)
	}
	if !strings.Contains(report.PlannedEvents[1].Body, "#### Key Outcomes") || !strings.Contains(report.PlannedEvents[1].Body, "Approved two headcount requisitions.") || !strings.Contains(report.PlannedEvents[1].Body, "### Decisions Made") {
		t.Fatalf("expected #### Key Outcomes and ### Decisions Made inside Engineering Leaders event body, got:\n%s", report.PlannedEvents[1].Body)
	}
}

func TestService_ResolvesObsidianWikiBracketsInNoteHeadings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := t.TempDir()

	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(vault, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("SPG.md", `# SPG

### [[2025-11-12]] - Multi-Tenancy
Multi-tenancy notes here.

### [[2025-11-13]] - Bob's Q4 Review (Draft)
Q4 review notes.

### [[2025-11-14]] - Platform | Security
Pipe heading notes.
`)

	write("Daily Notes/2025-11-12.md", `## Meetings:

### [[SPG]] - Multi-Tenancy
![[SPG#2025-11-12 - Multi-Tenancy]]
`)

	write("Daily Notes/2025-11-13.md", `## Meetings:

### [[SPG]] - Bob's Q4 Review
![[SPG#2025-11-13 - Bobs Q4 Review Draft]]
`)

	write("Daily Notes/2025-11-14.md", `## Meetings:

### [[SPG]] - Platform | Security
![[SPG#2025-11-14 - Platform | Security]]
`)

	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 4, 10, 15, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	report, err := svc.Scan(ctx, vault, "BracketMatchMind")
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(report.Warnings) != 0 {
		t.Fatalf("expected 0 warnings when note heading has [[YYYY-MM-DD]] brackets, got %+v", report.Warnings)
	}
	if len(report.PlannedEvents) != 3 || !strings.Contains(report.PlannedEvents[0].Body, "Multi-tenancy notes here.") || !strings.Contains(report.PlannedEvents[1].Body, "Q4 review notes.") || !strings.Contains(report.PlannedEvents[2].Body, "Pipe heading notes.") {
		t.Fatalf("expected 3 extracted events with bodies, got %+v", report.PlannedEvents)
	}
}

func TestService_ResolvesHeadingAcrossDuplicateNoteBasenames(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := t.TempDir()

	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(vault, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("Bob Purcell.md", "### [[2025-11-12]] - 1:1\nOld notes.\n")
	write("People/Bob Purcell.md", "### [[2026-06-08]] - 1:1\nJune 2026 1:1 notes.\n")
	write("Daily Notes/2026-06-08.md", "## Meetings:\n\n### [[Bob Purcell|Bob]] - 1:1\n![[Bob Purcell#2026-06-08 - 1:1]]\n")

	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 4, 10, 30, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	report, err := svc.Scan(ctx, vault, "DupBaseMind")
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(report.Warnings) != 0 {
		t.Fatalf("expected 0 warnings when heading lives in People/Bob Purcell.md, got %+v", report.Warnings)
	}
	if len(report.PlannedEvents) != 2 || !strings.Contains(report.PlannedEvents[0].Body, "June 2026 1:1 notes.") {
		t.Fatalf("expected extracted event from People/Bob Purcell.md (+ historical from Bob Purcell.md), got %+v", report.PlannedEvents)
	}
	dstFS := testkit.NewInMemoryMindFS()
	if _, err := svc.Execute(ctx, vault, dstFS, "DupBaseMind", migrate.ExecuteOptions{Location: loc}); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	evRaw, err := dstFS.ReadFile(ctx, "events/2026-06-08T00-00.md")
	if err != nil {
		t.Fatalf("expected events/2026-06-08T00-00.md: %v", err)
	}
	evStr := string(evRaw)
	if !strings.Contains(evStr, "# Bob Purcell - 1:1") {
		t.Fatalf("expected title '# Bob Purcell - 1:1', got:\n%s", evStr)
	}
	if strings.Count(evStr, "[[") != 1 || !strings.Contains(evStr, "[[People/Bob Purcell]]") {
		t.Fatalf("expected exactly 1 link [[People/Bob Purcell]], got:\n%s", evStr)
	}
}

func TestService_ConvertsAttendeeWikiLinksToPlainNamesInEventBody(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := t.TempDir()

	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(vault, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("Architecture.md", "# Architecture\n")
	write("SPG.md", `# SPG

### [[2026-11-13]] - Security Hardening
[[Joshua Bendson|Josh]], [[Maria Rosario Strauch|Rosario]], [[People/Dahiana Fuentes|Dahi]], [[Jesse Kimble]]
Attendee Count: 5
See [[Architecture]] for details.
`)
	write("Daily Notes/2026-11-13.md", "## Meetings:\n\n### [[SPG]] - Security Hardening\n![[SPG#2026-11-13 - Security Hardening]]\n")

	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 4, 16, 30, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	dstFS := testkit.NewInMemoryMindFS()
	if _, err := svc.Execute(ctx, vault, dstFS, "AttendeeMind", migrate.ExecuteOptions{Location: loc}); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	evRaw, err := dstFS.ReadFile(ctx, "events/2026-11-13T00-00.md")
	if err != nil {
		t.Fatal(err)
	}
	evStr := string(evRaw)
	if !strings.Contains(evStr, "Josh, Rosario, Dahi, Jesse Kimble") {
		t.Fatalf("expected attendee links converted to plain names, got:\n%s", evStr)
	}
	if !strings.Contains(evStr, "See [[Architecture]] for details.") {
		t.Fatalf("expected non-attendee prose link preserved, got:\n%s", evStr)
	}
}

func TestService_IgnoresDuplicateEmbedOfSameHeadingWithoutWarning(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := t.TempDir()

	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(vault, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("Titan Timber Structures.md", "### [[2024-06-03]] - Looking at Rebuilding Patio\nPatio rebuild notes.\n")
	write("Daily Notes/2024-06-03.md", `## Meetings:

### [[Titan Timber Structures]]
![[Titan Timber Structures#2024-06-03 - Looking at Rebuilding Patio]]

### [[Titan Timber Structures]]
![[Titan Timber Structures#2024-06-03 - Looking at Rebuilding Patio]]
`)

	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 4, 11, 30, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	report, err := svc.Scan(ctx, vault, "DupEmbedMind")
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(report.Warnings) != 0 {
		t.Fatalf("expected 0 warnings for duplicate embed, got %+v", report.Warnings)
	}
	if len(report.PlannedEvents) != 1 || !strings.Contains(report.PlannedEvents[0].Body, "Patio rebuild notes.") {
		t.Fatalf("expected 1 deduplicated event, got %+v", report.PlannedEvents)
	}
	if len(report.PlannedNotes) != 1 || report.PlannedNotes[0].TargetPath != "Titan Timber Structures.md" {
		t.Fatalf("expected no look at/ file for duplicate embed, got %+v", report.PlannedNotes)
	}
}

func TestMigrate_AllocatesSequentialMinutesOnSameMinuteCollisions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "Daily Notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Project.md"), []byte(`# Project

### [[2026-11-12]] - First Undated
First notes.

### [[2026-11-12]] - Second Undated
Second notes.

### [[2026-11-12]] - Third Undated
Third notes.
`), 0o644); err != nil {
		t.Fatal(err)
	}

	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 4, 11, 30, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	report, err := svc.Scan(ctx, vault, "MinuteMind")
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(report.PlannedEvents) != 3 {
		t.Fatalf("expected 3 events, got %+v", report.PlannedEvents)
	}
	wantPaths := []string{
		"events/2026-11-12T00-00.md",
		"events/2026-11-12T00-01.md",
		"events/2026-11-12T00-02.md",
	}
	for i, want := range wantPaths {
		if report.PlannedEvents[i].EventPath != want {
			t.Errorf("event[%d] EventPath = %q, want %q", i, report.PlannedEvents[i].EventPath, want)
		}
		if report.PlannedEvents[i].OccurredAt.Minute() != i {
			t.Errorf("event[%d] OccurredAt minute = %d, want %d", i, report.PlannedEvents[i].OccurredAt.Minute(), i)
		}
	}
}

func TestMigrate_ConvertsObsidianTodoProperties(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "Tasks.md"), []byte(`# Tasks

- [ ] Ship v1 ⏫ 📅 2026-12-10 ⏳ 2026-12-08 🛫 2026-12-05 ➕ 2026-12-01 🔁 every week #Work
- [x] File taxes 🔽 ✅ 2026-12-07 (owner:: Darin) [category:: Finance]
`), 0o644); err != nil {
		t.Fatal(err)
	}

	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 4, 11, 30, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	dstFS := testkit.NewInMemoryMindFS()
	res, err := svc.Execute(ctx, vault, dstFS, "TasksMind", migrate.ExecuteOptions{Location: loc})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !res.Verification.Passed || res.Verification.PreservedTodos != 2 {
		t.Fatalf("expected verification pass with 2 todos, got %+v", res.Verification)
	}

	raw, err := dstFS.ReadFile(ctx, "Tasks.md")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := index.ParseMarkdown("Tasks.md", raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Todos) != 2 {
		t.Fatalf("expected 2 parsed todos, got %+v\nraw:\n%s", parsed.Todos, string(raw))
	}

	t0 := parsed.Todos[0]
	if t0.DueDate != "2026-12-10" || t0.Category != "Work" ||
		t0.Properties["priority"] != "High" ||
		t0.Properties["scheduled"] != "2026-12-08" ||
		t0.Properties["start"] != "2026-12-05" ||
		t0.Properties["created"] != "2026-12-01" ||
		t0.Properties["recurrence"] != "every week" {
		t.Fatalf("unexpected converted properties for todo 0: %+v\nraw:\n%s", t0, string(raw))
	}

	t1 := parsed.Todos[1]
	if !t1.Completed || t1.Category != "Finance" ||
		t1.Properties["priority"] != "Low" ||
		t1.Properties["completed"] != "2026-12-07" ||
		t1.Properties["owner"] != "Darin" {
		t.Fatalf("unexpected converted properties for todo 1: %+v\nraw:\n%s", t1, string(raw))
	}
}

func TestMigrate_ScratchConvertToEventStartsAtMidnight(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "Daily Notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Daily Notes/2026-11-18.md"), []byte(`## Scratch
Random untimed note from today.
`), 0o644); err != nil {
		t.Fatal(err)
	}

	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 4, 11, 30, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	dstFS := testkit.NewInMemoryMindFS()
	res, err := svc.Execute(ctx, vault, dstFS, "ScratchMidnightMind", migrate.ExecuteOptions{
		Location:             loc,
		DefaultScratchAction: migrate.ScratchConvertToEvent,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !res.Verification.Passed || res.EventsWritten != 1 {
		t.Fatalf("expected 1 verified event written, got %+v", res)
	}
	if _, err := dstFS.ReadFile(ctx, "events/2026-11-18T00-00.md"); err != nil {
		t.Fatalf("expected scratch event at 00:00 (events/2026-11-18T00-00.md): %v", err)
	}
}

func TestService_ScanWarnsOnDuplicateSuffixWikiLinks(t *testing.T) {
	ctx := context.Background()
	vault := t.TempDir()
	write := func(rel string, body string) {
		p := filepath.Join(vault, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("People/Kris Denos.md", "# Kris Denos\n")
	write("People/Rob Grimstad.md", "# Rob Grimstad\n")
	write("Projects/Phase 1.md", "# Phase 1\n")
	write("Daily Notes/2026-11-12.md", "### [[Kris Denos 1]] - Branching Strategies\nDiscussed [[Phase 1]].\n")
	write("Lightspeed/HR.md", "Attendees: [[Rob Grimstad 1|Rob]]\n\n```md\n[[Kris Denos 1]]\n```\n")

	loc := time.FixedZone("MST", -7*3600)
	clock := testkit.NewFixedClock(time.Date(2026, 12, 14, 8, 15, 0, 0, loc))
	evSvc, err := events.NewService(clock, testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		t.Fatal(err)
	}

	report, err := svc.Scan(ctx, vault, "TestMind")
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}

	if len(report.Warnings) != 2 {
		t.Fatalf("expected exactly 2 duplicate-suffix link warnings, got %d: %+v", len(report.Warnings), report.Warnings)
	}
	joined := strings.Join(report.Warnings, "\n")
	if !strings.Contains(joined, "Daily Notes/2026-11-12.md:1:") || !strings.Contains(joined, "[[Kris Denos 1]]") || !strings.Contains(joined, "[[People/Kris Denos]]") {
		t.Fatalf("expected Kris Denos 1 warning with suggested People/Kris Denos, got:\n%s", joined)
	}
	if !strings.Contains(joined, "Lightspeed/HR.md:1:") || !strings.Contains(joined, "[[Rob Grimstad 1]]") || !strings.Contains(joined, "[[People/Rob Grimstad]]") {
		t.Fatalf("expected Rob Grimstad 1 warning with suggested People/Rob Grimstad, got:\n%s", joined)
	}
}
