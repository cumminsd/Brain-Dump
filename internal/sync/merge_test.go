package sync_test

import (
	"context"
	"log/slog"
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
