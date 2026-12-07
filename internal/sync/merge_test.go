package sync_test

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"testing"
	"time"

	"gocloud.dev/blob/memblob"

	"github.com/darin/braindump/internal/crypto"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/sync"
	"github.com/darin/braindump/internal/sync/remote"
	"github.com/darin/braindump/internal/testkit"
)

func newTwoDeviceMergeEnv(t *testing.T, mindID string) (*sync.Engine, *testkit.InMemoryMindFS, *remote.BlobSyncAdapter, *sync.Engine, *testkit.InMemoryMindFS, *remote.BlobSyncAdapter) {
	t.Helper()
	bucket := memblob.OpenBucket(nil)
	t.Cleanup(func() { _ = bucket.Close() })

	clock := testkit.NewFixedClock(time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	kmA, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	kmB, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))

	fsA := testkit.NewInMemoryMindFS()
	fsB := testkit.NewInMemoryMindFS()
	storeA, err := remote.NewBlobSyncAdapter(bucket, mindID)
	if err != nil {
		t.Fatal(err)
	}
	storeB, err := remote.NewBlobSyncAdapter(bucket, mindID)
	if err != nil {
		t.Fatal(err)
	}
	engA, err := sync.NewEngine(sync.EngineDeps{MindFS: fsA, KeyManager: kmA, Clock: clock, EventBus: bus, Logger: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	engB, err := sync.NewEngine(sync.EngineDeps{MindFS: fsB, KeyManager: kmB, Clock: clock, EventBus: bus, Logger: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	return engA, fsA, storeA, engB, fsB, storeB
}

func TestThreeWayMerge_NonOverlappingAndConflicting(t *testing.T) {
	base := "# Note\n\nAlpha\nBeta\nGamma\n"
	local := "# Note\n\nAlpha from A\nBeta\nGamma\n"
	remoteText := "# Note\n\nAlpha\nBeta\nGamma from B\n"

	merged, hasConflict := sync.ThreeWayMerge(base, local, remoteText)
	if hasConflict {
		t.Fatalf("expected non-overlapping merge to succeed without conflict, got:\n%s", merged)
	}
	want := "# Note\n\nAlpha from A\nBeta\nGamma from B\n"
	if merged != want {
		t.Fatalf("unexpected merged output:\ngot:  %q\nwant: %q", merged, want)
	}

	// Identical edits on both sides should also merge cleanly.
	sameMerged, sameConflict := sync.ThreeWayMerge(base, local, local)
	if sameConflict || sameMerged != local {
		t.Fatalf("expected identical edits to merge cleanly, got conflict=%v merged=%q", sameConflict, sameMerged)
	}

	// Overlapping edits on the same line must produce conflict markers.
	localOverlap := "# Note\n\nAlpha from A\nBeta\nGamma\n"
	remoteOverlap := "# Note\n\nAlpha from B\nBeta\nGamma\n"
	conflictOut, isConflict := sync.ThreeWayMerge(base, localOverlap, remoteOverlap)
	if !isConflict {
		t.Fatalf("expected overlapping edit to report conflict, got:\n%s", conflictOut)
	}
	if !strings.Contains(conflictOut, "<<<<<<< Local") ||
		!strings.Contains(conflictOut, "=======") ||
		!strings.Contains(conflictOut, ">>>>>>> Remote") {
		t.Fatalf("expected conflict markers in output, got:\n%s", conflictOut)
	}
}

func TestEngine_ThreeWayAutoMerge_NonOverlappingEdits(t *testing.T) {
	ctx := context.Background()
	engA, fsA, storeA, engB, fsB, storeB := newTwoDeviceMergeEnv(t, "mind-merge")

	// Initial sync from A -> B.
	initial := "# Project\n\nTop line\nMiddle line\nBottom line\n"
	if err := fsA.WriteFileAtomic(ctx, "notes/project.md", []byte(initial), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := engA.SyncOnce(ctx, "mind-merge", false, storeA, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := engB.SyncOnce(ctx, "mind-merge", false, storeB, nil); err != nil {
		t.Fatal(err)
	}

	// Both devices edit different sections offline.
	if err := fsA.WriteFileAtomic(ctx, "notes/project.md", []byte("# Project\n\nTop line (A)\nMiddle line\nBottom line\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fsB.WriteFileAtomic(ctx, "notes/project.md", []byte("# Project\n\nTop line\nMiddle line\nBottom line (B)\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	// A pushes first.
	if _, err := engA.SyncOnce(ctx, "mind-merge", false, storeA, nil); err != nil {
		t.Fatal(err)
	}

	// B syncs: should auto-merge cleanly with zero conflicts.
	resB, err := engB.SyncOnce(ctx, "mind-merge", false, storeB, nil)
	if err != nil {
		t.Fatalf("SyncOnce B failed: %v", err)
	}
	if resB.State != sync.StateSynced || len(resB.Conflicts) != 0 {
		t.Fatalf("expected auto-merged StateSynced, got state=%s conflicts=%d", resB.State, len(resB.Conflicts))
	}

	want := "# Project\n\nTop line (A)\nMiddle line\nBottom line (B)\n"
	gotB, _ := fsB.ReadFile(ctx, "notes/project.md")
	if string(gotB) != want {
		t.Fatalf("unexpected merged file on B:\ngot:  %q\nwant: %q", string(gotB), want)
	}

	// A syncs again and receives the merged result.
	if _, err := engA.SyncOnce(ctx, "mind-merge", false, storeA, nil); err != nil {
		t.Fatal(err)
	}
	gotA, _ := fsA.ReadFile(ctx, "notes/project.md")
	if string(gotA) != want {
		t.Fatalf("unexpected merged file on A:\ngot:  %q\nwant: %q", string(gotA), want)
	}
}

func TestEngine_TrueConflict_ReturnsFullContentAndResolvesWithMerged(t *testing.T) {
	ctx := context.Background()
	engA, fsA, storeA, engB, fsB, storeB := newTwoDeviceMergeEnv(t, "mind-manual-merge")

	base := "# Shared\n\nSame line\n"
	if err := fsA.WriteFileAtomic(ctx, "notes/shared.md", []byte(base), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := engA.SyncOnce(ctx, "mind-manual-merge", false, storeA, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := engB.SyncOnce(ctx, "mind-manual-merge", false, storeB, nil); err != nil {
		t.Fatal(err)
	}

	if err := fsA.WriteFileAtomic(ctx, "notes/shared.md", []byte("# Shared\n\nEdited by A\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fsB.WriteFileAtomic(ctx, "notes/shared.md", []byte("# Shared\n\nEdited by B\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	if _, err := engA.SyncOnce(ctx, "mind-manual-merge", false, storeA, nil); err != nil {
		t.Fatal(err)
	}
	cRes, err := engB.SyncOnce(ctx, "mind-manual-merge", false, storeB, nil)
	if err != nil {
		t.Fatalf("SyncOnce B failed: %v", err)
	}
	if cRes.State != sync.StateConflict || len(cRes.Conflicts) != 1 {
		t.Fatalf("expected 1 conflict, got %+v", cRes)
	}
	c := cRes.Conflicts[0]
	if c.LocalContent != "# Shared\n\nEdited by B\n" || c.RemoteContent != "# Shared\n\nEdited by A\n" || c.BaseContent != base {
		t.Fatalf("expected full conflict contents, got %+v", c)
	}
	if !strings.Contains(c.MergedPreview, "<<<<<<< Local") {
		t.Fatalf("expected MergedPreview with conflict markers, got %q", c.MergedPreview)
	}

	// Resolve with user-merged content.
	finalMerged := "# Shared\n\nEdited by B and A\n"
	res, err := engB.ResolveConflictsWithContent(
		ctx,
		"mind-manual-merge",
		false,
		storeB,
		map[string]sync.ConflictResolution{"notes/shared.md": sync.ResolutionUseMerged},
		map[string]string{"notes/shared.md": finalMerged},
	)
	if err != nil {
		t.Fatalf("ResolveConflictsWithContent failed: %v", err)
	}
	if res.State != sync.StateSynced {
		t.Fatalf("expected StateSynced, got %s", res.State)
	}
	gotB, _ := fsB.ReadFile(ctx, "notes/shared.md")
	if string(gotB) != finalMerged {
		t.Fatalf("expected %q on B, got %q", finalMerged, string(gotB))
	}
	if _, err := engA.SyncOnce(ctx, "mind-manual-merge", false, storeA, nil); err != nil {
		t.Fatal(err)
	}
	gotA, _ := fsA.ReadFile(ctx, "notes/shared.md")
	if string(gotA) != finalMerged {
		t.Fatalf("expected %q on A, got %q", finalMerged, string(gotA))
	}
}

func TestThreeWayMerge_HighLineCountMemoryBudget(t *testing.T) {
	const lineCount = 50000
	lines := make([]string, lineCount)
	for i := range lines {
		lines[i] = fmt.Sprintf("line-%06d: some typical markdown note content", i)
	}
	base := strings.Join(lines, "\n") + "\n"

	localLines := append([]string(nil), lines...)
	localLines[10] = "line-000010: edited by local"
	localLines[40000] = "line-040000: edited by local"
	local := strings.Join(localLines, "\n") + "\n"

	remoteLines := append([]string(nil), lines...)
	remoteLines[20000] = "line-020000: edited by remote"
	remoteLines[lineCount-10] = "line-remote: edited by remote"
	remoteText := strings.Join(remoteLines, "\n") + "\n"

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	merged, hasConflict := sync.ThreeWayMerge(base, local, remoteText)

	runtime.ReadMemStats(&after)
	if hasConflict {
		t.Fatalf("expected clean merge on non-overlapping high-line-count edits")
	}
	if !strings.Contains(merged, "line-000010: edited by local") ||
		!strings.Contains(merged, "line-040000: edited by local") ||
		!strings.Contains(merged, "line-020000: edited by remote") ||
		!strings.Contains(merged, "line-remote: edited by remote") {
		t.Fatalf("expected all scattered edits in merged output")
	}

	allocDelta := after.TotalAlloc - before.TotalAlloc
	const maxAllowedAlloc = 32 * 1024 * 1024 // 32 MiB for 50k lines
	if allocDelta > maxAllowedAlloc {
		t.Fatalf("ThreeWayMerge allocated too much memory for %d lines: %d bytes (limit %d)", lineCount, allocDelta, maxAllowedAlloc)
	}
}

func TestThreeWayMerge_EmptyBaseAndCRLF(t *testing.T) {
	// Empty base with distinct local and remote content produces conflict markers.
	merged, hasConflict := sync.ThreeWayMerge("", "local line\n", "remote line\n")
	if !hasConflict {
		t.Fatalf("expected conflict when merging two distinct files against empty base")
	}
	if !strings.Contains(merged, "<<<<<<< Local") || !strings.Contains(merged, "remote line") {
		t.Fatalf("expected conflict markers, got:\n%s", merged)
	}

	// Empty base with identical content merges cleanly.
	same, sameConflict := sync.ThreeWayMerge("", "same\r\nline\r\n", "same\nline\n")
	if sameConflict || same != "same\nline\n" {
		t.Fatalf("expected clean CRLF-normalized merge, got conflict=%v out=%q", sameConflict, same)
	}

	// CRLF in base, local, and remote merges cleanly and normalizes to LF.
	base := "alpha\r\nbeta\r\ngamma\r\n"
	local := "alpha local\r\nbeta\r\ngamma\r\n"
	remoteText := "alpha\r\nbeta\r\ngamma remote\r\n"
	crlfMerged, crlfConflict := sync.ThreeWayMerge(base, local, remoteText)
	if crlfConflict {
		t.Fatalf("expected clean CRLF merge, got conflict:\n%s", crlfMerged)
	}
	want := "alpha local\nbeta\ngamma remote\n"
	if crlfMerged != want {
		t.Fatalf("unexpected CRLF merge output:\ngot:  %q\nwant: %q", crlfMerged, want)
	}
}

func TestEngine_BinaryAndOversizedGuards(t *testing.T) {
	ctx := context.Background()
	engA, fsA, storeA, engB, fsB, storeB := newTwoDeviceMergeEnv(t, "mind-guards")

	// 1. NUL byte in .md file -> treated as binary (IsBinary=true, no 3-way merge preview).
	if err := fsA.WriteFileAtomic(ctx, "notes/nul.md", []byte("hello\x00worldA"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fsB.WriteFileAtomic(ctx, "notes/nul.md", []byte("hello\x00worldB"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := engA.SyncOnce(ctx, "mind-guards", false, storeA, nil); err != nil {
		t.Fatal(err)
	}
	resNul, err := engB.SyncOnce(ctx, "mind-guards", false, storeB, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resNul.State != sync.StateConflict || len(resNul.Conflicts) != 1 || !resNul.Conflicts[0].IsBinary {
		t.Fatalf("expected binary conflict for NUL-byte file, got %+v", resNul)
	}

	// Resolve NUL conflict so we can test oversized guard cleanly.
	if _, err := engB.ResolveConflicts(ctx, "mind-guards", false, storeB, map[string]sync.ConflictResolution{
		"notes/nul.md": sync.ResolutionKeepLocal,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := engA.SyncOnce(ctx, "mind-guards", false, storeA, nil); err != nil {
		t.Fatal(err)
	}

	// 2. Oversized (> 4 MiB) text file -> treated as non-mergeable (IsBinary=true, no merge OOM).
	bigA := []byte(strings.Repeat("A", 4*1024*1024+100))
	bigB := []byte(strings.Repeat("B", 4*1024*1024+100))
	if err := fsA.WriteFileAtomic(ctx, "notes/huge.md", bigA, ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fsB.WriteFileAtomic(ctx, "notes/huge.md", bigB, ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := engA.SyncOnce(ctx, "mind-guards", false, storeA, nil); err != nil {
		t.Fatal(err)
	}
	resBig, err := engB.SyncOnce(ctx, "mind-guards", false, storeB, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resBig.State != sync.StateConflict || len(resBig.Conflicts) != 1 || !resBig.Conflicts[0].IsBinary {
		t.Fatalf("expected IsBinary=true for >4MiB file conflict, got %+v", resBig)
	}
}

func TestThreeWayMerge_OneSidedDeleteVsEditAndCRLFEdges(t *testing.T) {
	t.Parallel()

	// 1. One-sided delete of a middle line while remote edits a non-overlapping line -> clean merge.
	base := "line1\nline2\nline3\nline4\n"
	localDeleted := "line1\nline3\nline4\n"
	remoteEdited := "line1\nline2\nline3\nline4-edited\n"
	merged, hasConflict := sync.ThreeWayMerge(base, localDeleted, remoteEdited)
	if hasConflict {
		t.Fatalf("expected clean merge for non-overlapping one-sided delete vs edit, got:\n%s", merged)
	}
	if merged != "line1\nline3\nline4-edited\n" {
		t.Fatalf("unexpected merged output: %q", merged)
	}

	// 2. One-sided delete of a line that the other side edited -> conflict.
	localDeletedLine2 := "line1\nline3\n"
	remoteEditedLine2 := "line1\nline2-modified\nline3\n"
	conflictOut, isConflict := sync.ThreeWayMerge(base[:len("line1\nline2\nline3\n")], localDeletedLine2, remoteEditedLine2)
	if !isConflict {
		t.Fatalf("expected conflict when one side deletes a line the other side edited, got:\n%s", conflictOut)
	}
	if !strings.Contains(conflictOut, "<<<<<<< Local") || !strings.Contains(conflictOut, "line2-modified") {
		t.Fatalf("expected conflict markers with remote edit, got:\n%s", conflictOut)
	}

	// 3. One-sided full deletion vs no-op remote -> clean empty output.
	fullDel, fullDelConflict := sync.ThreeWayMerge("only\n", "", "only\n")
	if fullDelConflict || fullDel != "" {
		t.Fatalf("expected clean full deletion, got conflict=%v out=%q", fullDelConflict, fullDel)
	}

	// 4. Empty base where one side is empty and the other adds content -> clean merge.
	addOnly, addConflict := sync.ThreeWayMerge("", "", "added\r\n")
	if addConflict || addOnly != "added\n" {
		t.Fatalf("expected clean CRLF-normalized addition from empty base, got conflict=%v out=%q", addConflict, addOnly)
	}
}
