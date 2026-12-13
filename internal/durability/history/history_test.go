package history_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/durability/history"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestNewService_FailFastOnNilDeps(t *testing.T) {
	t.Parallel()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))

	if _, err := history.NewService(nil, clock); !errors.Is(err, history.ErrInvalidDependency) {
		t.Fatalf("expected ErrInvalidDependency for nil MindFS, got %v", err)
	}
	if _, err := history.NewService(fs, nil); !errors.Is(err, history.ErrInvalidDependency) {
		t.Fatalf("expected ErrInvalidDependency for nil Clock, got %v", err)
	}
}

func TestService_CaptureDeduplicateListAndZstdFormat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	clock := testkit.NewFixedClock(t0)

	svc, err := history.NewService(fs, clock)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	v1 := []byte(strings.Repeat("# Project Alpha\nDetailed architecture specification line.\n", 20))
	snap1, captured, err := svc.CaptureSnapshot(ctx, "Projects/Alpha.md", v1)
	if err != nil {
		t.Fatalf("CaptureSnapshot v1: %v", err)
	}
	if !captured {
		t.Fatalf("expected first snapshot to be captured")
	}
	if !snap1.PurgeAfter.Equal(t0.Add(30 * 24 * time.Hour)) {
		t.Fatalf("got PurgeAfter %v, want %v", snap1.PurgeAfter, t0.Add(30*24*time.Hour))
	}
	if !strings.HasPrefix(snap1.BlobPath, ".braindump/history/") {
		t.Fatalf("expected blob inside .braindump/history/, got %q", snap1.BlobPath)
	}

	// Verify blob is genuine zstd frame (magic 0x28 0xB5 0x2F 0xFD) and compressed smaller than input.
	rawBlob, err := fs.ReadFile(ctx, snap1.BlobPath)
	if err != nil {
		t.Fatalf("ReadFile zstd blob: %v", err)
	}
	zstdMagic := []byte{0x28, 0xB5, 0x2F, 0xFD}
	if len(rawBlob) < 4 || !bytes.Equal(rawBlob[:4], zstdMagic) {
		t.Fatalf("blob does not start with zstd magic bytes: %x", rawBlob[:min(4, len(rawBlob))])
	}
	if len(rawBlob) >= len(v1) {
		t.Fatalf("expected zstd compression (%d bytes) < raw (%d bytes)", len(rawBlob), len(v1))
	}

	// Deduplication: identical content must be skipped.
	clock.Advance(5 * time.Minute)
	snapDup, capturedDup, err := svc.CaptureSnapshot(ctx, "Projects/Alpha.md", v1)
	if err != nil {
		t.Fatalf("CaptureSnapshot duplicate: %v", err)
	}
	if capturedDup {
		t.Fatalf("expected duplicate SHA-256 snapshot to be skipped")
	}
	if snapDup.ID != snap1.ID {
		t.Fatalf("expected duplicate call to return latest snapshot ID %q, got %q", snap1.ID, snapDup.ID)
	}

	// Capture v2 with modified content.
	clock.Advance(5 * time.Minute)
	v2 := append([]byte{}, v1...)
	v2 = append(v2, []byte("\n## Decision\nApproved.\n")...)
	snap2, captured2, err := svc.CaptureSnapshot(ctx, "Projects/Alpha.md", v2)
	if err != nil || !captured2 {
		t.Fatalf("CaptureSnapshot v2: captured=%v, err=%v", captured2, err)
	}

	list, err := svc.ListSnapshots(ctx, "Projects/Alpha.md")
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 snapshots, got %d", len(list))
	}
	// Newest first.
	if list[0].ID != snap2.ID || list[1].ID != snap1.ID {
		t.Fatalf("unexpected snapshot order: got [%s, %s], want [%s, %s]", list[0].ID, list[1].ID, snap2.ID, snap1.ID)
	}
}

func TestService_DiffSnapshot_LineByLineStructuredAndUnified(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC))
	svc, _ := history.NewService(fs, clock)

	oldDoc := []byte("# Title\nLine A\nLine B\nLine C\n")
	snap, _, err := svc.CaptureSnapshot(ctx, "Notes/Diff.md", oldDoc)
	if err != nil {
		t.Fatalf("CaptureSnapshot: %v", err)
	}

	// Identical diff check.
	sameDiff, err := svc.DiffSnapshot(ctx, snap.ID, oldDoc)
	if err != nil {
		t.Fatalf("DiffSnapshot identical: %v", err)
	}
	if sameDiff.HasChanges {
		t.Fatalf("expected HasChanges=false for identical content")
	}

	// Modified diff check.
	newDoc := []byte("# Title\nLine A\nLine B Modified\nLine C\nLine D Added\n")
	diff, err := svc.DiffSnapshot(ctx, snap.ID, newDoc)
	if err != nil {
		t.Fatalf("DiffSnapshot modified: %v", err)
	}
	if !diff.HasChanges {
		t.Fatalf("expected HasChanges=true")
	}
	if !strings.Contains(diff.Unified, "-Line B\n") || !strings.Contains(diff.Unified, "+Line B Modified\n") || !strings.Contains(diff.Unified, "+Line D Added\n") {
		t.Fatalf("unexpected unified diff:\n%s", diff.Unified)
	}

	var sawDelete, sawInsert bool
	for _, ln := range diff.Lines {
		if ln.Kind == history.DiffDelete && ln.Text == "Line B" {
			sawDelete = true
		}
		if ln.Kind == history.DiffInsert && ln.Text == "Line B Modified" {
			sawInsert = true
		}
	}
	if !sawDelete || !sawInsert {
		t.Fatalf("structured diff missing expected delete/insert lines: %+v", diff.Lines)
	}
}

func TestService_RestoreSnapshot_NotesEventsAndCorruptDetection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC))
	svc, _ := history.NewService(fs, clock)

	noteV1 := []byte("# Note V1\n")
	snapNoteV1, _, err := svc.CaptureSnapshot(ctx, "Projects/Alpha.md", noteV1)
	if err != nil {
		t.Fatalf("CaptureSnapshot note v1: %v", err)
	}
	clock.Advance(time.Minute)
	_, _, _ = svc.CaptureSnapshot(ctx, "Projects/Alpha.md", []byte("# Note V2 Accidental Delete\n"))
	_ = fs.WriteFileAtomic(ctx, "Projects/Alpha.md", []byte("# Note V2 Accidental Delete\n"), ports.WriteScopeUser)

	// Also test restoring an Event inside protected events/.
	evtV1 := []byte("---\ntype: event\n---\n# Event V1\n")
	snapEvtV1, _, err := svc.CaptureSnapshot(ctx, "events/2026-11-28T10-00-00.md", evtV1)
	if err != nil {
		t.Fatalf("CaptureSnapshot event v1: %v", err)
	}

	if _, restored, err := svc.RestoreSnapshot(ctx, snapNoteV1.ID); err != nil || !bytes.Equal(restored, noteV1) {
		t.Fatalf("RestoreSnapshot note: err=%v", err)
	}
	onDiskNote, _ := fs.ReadFile(ctx, "Projects/Alpha.md")
	if !bytes.Equal(onDiskNote, noteV1) {
		t.Fatalf("on-disk note %q, want %q", string(onDiskNote), string(noteV1))
	}

	if _, restoredEvt, err := svc.RestoreSnapshot(ctx, snapEvtV1.ID); err != nil || !bytes.Equal(restoredEvt, evtV1) {
		t.Fatalf("RestoreSnapshot event: err=%v", err)
	}
	onDiskEvt, _ := fs.ReadFile(ctx, "events/2026-11-28T10-00-00.md")
	if !bytes.Equal(onDiskEvt, evtV1) {
		t.Fatalf("on-disk event %q, want %q", string(onDiskEvt), string(evtV1))
	}

	// Corrupt the zstd blob and verify RestoreSnapshot fails fast with ErrCorruptSnapshot.
	_ = fs.WriteFileAtomic(ctx, snapNoteV1.BlobPath, []byte("corrupt-not-zstd"), ports.WriteScopeSystem)
	if _, _, err := svc.RestoreSnapshot(ctx, snapNoteV1.ID); !errors.Is(err, history.ErrCorruptSnapshot) {
		t.Fatalf("expected ErrCorruptSnapshot, got %v", err)
	}
}

func TestService_PurgeExpired_30DayRetentionViaInjectedClock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC))
	svc, _ := history.NewService(fs, clock)

	snapOld, _, err := svc.CaptureSnapshot(ctx, "Projects/Alpha.md", []byte("day-0"))
	if err != nil {
		t.Fatalf("CaptureSnapshot old: %v", err)
	}

	clock.Advance(10 * 24 * time.Hour) // Day 10
	snapNew, _, err := svc.CaptureSnapshot(ctx, "Projects/Alpha.md", []byte("day-10"))
	if err != nil {
		t.Fatalf("CaptureSnapshot new: %v", err)
	}

	clock.Advance(19 * 24 * time.Hour) // Day 29 (< 30 days)
	purged, err := svc.PurgeExpired(ctx)
	if err != nil || purged != 0 {
		t.Fatalf("expected 0 purged at day 29, got %d, err=%v", purged, err)
	}

	clock.Advance(2 * 24 * time.Hour) // Day 31 (> 30 days for snapOld, 21 days for snapNew)
	purged, err = svc.PurgeExpired(ctx)
	if err != nil || purged != 1 {
		t.Fatalf("expected 1 purged at day 31, got %d, err=%v", purged, err)
	}

	if _, err := fs.ReadFile(ctx, snapOld.BlobPath); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected expired blob %s removed, got %v", snapOld.BlobPath, err)
	}

	remaining, err := svc.ListSnapshots(ctx, "Projects/Alpha.md")
	if err != nil || len(remaining) != 1 || remaining[0].ID != snapNew.ID {
		t.Fatalf("expected only snapNew remaining, got %+v, err=%v", remaining, err)
	}
}

func TestService_PurgeExpired_ReturnsErrorOnCorruptIDBucket(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC))
	svc, err := history.NewService(fs, clock)
	if err != nil {
		t.Fatal(err)
	}
	snap, _, err := svc.CaptureSnapshot(ctx, "Notes/Test.md", []byte("v1"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(snap.ID))
	bucketPath := fmt.Sprintf(".braindump/history/ids/%02x.json", sum[0])
	if err := fs.WriteFileAtomic(ctx, bucketPath, []byte("{corrupt-json"), ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}
	clock.Advance(31 * 24 * time.Hour)
	svc2, err := history.NewService(fs, clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc2.PurgeExpired(ctx); err == nil {
		t.Fatal("expected PurgeExpired to return error on corrupt ID bucket")
	}
}

func TestService_CloseIsIdempotentAndReleasesCodecs(t *testing.T) {
	t.Parallel()
	svc, err := history.NewService(testkit.NewInMemoryMindFS(), testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	if err := svc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := svc.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestService_ReadSnapshotRejectsOversizedDeclaredSize(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	svc, err := history.NewService(fs, testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close()

	snap, _, err := svc.CaptureSnapshot(ctx, "Notes/a.md", []byte("hello"))
	if err != nil {
		t.Fatalf("CaptureSnapshot: %v", err)
	}

	// Tamper with the per-path shard so SizeBytes claims an absurd size.
	entries, err := fs.ListFiles(ctx)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	var shardPath string
	for _, e := range entries {
		if strings.HasPrefix(e.RelPath, ".braindump/history/paths/") && strings.HasSuffix(e.RelPath, ".json") {
			shardPath = e.RelPath
			break
		}
	}
	if shardPath == "" {
		t.Fatalf("expected path shard file under .braindump/history/paths/")
	}
	raw, err := fs.ReadFile(ctx, shardPath)
	if err != nil {
		t.Fatalf("read shard: %v", err)
	}
	tampered := bytes.Replace(raw, []byte(`"sizeBytes":5`), []byte(`"sizeBytes":9000000000000`), 1)
	if bytes.Equal(raw, tampered) {
		t.Fatalf("failed to tamper shard: %s", raw)
	}
	if err := fs.WriteFileAtomic(ctx, shardPath, tampered, ports.WriteScopeSystem); err != nil {
		t.Fatalf("write shard: %v", err)
	}
	svc2, err := history.NewService(fs, testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc2.Close()

	if _, _, err := svc2.ReadSnapshot(ctx, snap.ID); !errors.Is(err, history.ErrCorruptSnapshot) {
		t.Fatalf("expected ErrCorruptSnapshot for oversized SizeBytes, got %v", err)
	}
}

func TestService_ShardedIndex_NoMonolithicIndexAndColdStartLookup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC))

	svc, err := history.NewService(fs, clock)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close()

	s1, ok, err := svc.CaptureSnapshot(ctx, "Notes/One.md", []byte("one-v1"))
	if err != nil || !ok {
		t.Fatalf("CaptureSnapshot One: ok=%v err=%v", ok, err)
	}
	clock.Advance(time.Minute)
	s2, ok, err := svc.CaptureSnapshot(ctx, "Notes/Two.md", []byte("two-v1"))
	if err != nil || !ok {
		t.Fatalf("CaptureSnapshot Two: ok=%v err=%v", ok, err)
	}

	if _, err := fs.ReadFile(ctx, ".braindump/history/index.json"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected monolithic .braindump/history/index.json not to be created, got err=%v", err)
	}

	// Cold start new service on same FS.
	svc2, err := history.NewService(fs, clock)
	if err != nil {
		t.Fatalf("NewService cold start: %v", err)
	}
	defer svc2.Close()

	list, err := svc2.ListSnapshots(ctx, "Notes/One.md")
	if err != nil || len(list) != 1 || list[0].ID != s1.ID {
		t.Fatalf("cold-start ListSnapshots: list=%+v err=%v", list, err)
	}

	gotBytes, gotSnap, err := svc2.ReadSnapshot(ctx, s2.ID)
	if err != nil || string(gotBytes) != "two-v1" || gotSnap.ID != s2.ID {
		t.Fatalf("cold-start ReadSnapshot: bytes=%q snap=%+v err=%v", string(gotBytes), gotSnap, err)
	}

	// Deduplication on cold-start service must still work.
	_, dupCaptured, err := svc2.CaptureSnapshot(ctx, "Notes/One.md", []byte("one-v1"))
	if err != nil || dupCaptured {
		t.Fatalf("cold-start dedup failed: captured=%v err=%v", dupCaptured, err)
	}
}

func TestService_ShardedIndex_ScalesTo20kSnapshots(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 20k snapshot scale test in -short mode")
	}
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC))

	svc, err := history.NewService(fs, clock)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close()

	const numPaths = 1000
	const snapsPerPath = 20 // 20,000 total snapshots
	var targetSnap history.Snapshot
	for p := range numPaths {
		path := fmt.Sprintf("Notes/Doc_%04d.md", p)
		for v := range snapsPerPath {
			clock.Advance(time.Second)
			snap, ok, err := svc.CaptureSnapshot(ctx, path, []byte(fmt.Sprintf("doc-%d-v%d", p, v)))
			if err != nil || !ok {
				t.Fatalf("CaptureSnapshot(%s, %d): ok=%v err=%v", path, v, ok, err)
			}
			if p == 500 && v == 10 {
				targetSnap = snap
			}
		}
	}

	// Cold-start lookup at 20,000 snapshots must be fast and accurate.
	svc2, err := history.NewService(fs, clock)
	if err != nil {
		t.Fatalf("NewService cold start: %v", err)
	}
	defer svc2.Close()

	list, err := svc2.ListSnapshots(ctx, "Notes/Doc_0500.md")
	if err != nil || len(list) != snapsPerPath {
		t.Fatalf("ListSnapshots got %d, want %d, err=%v", len(list), snapsPerPath, err)
	}

	raw, got, err := svc2.ReadSnapshot(ctx, targetSnap.ID)
	if err != nil || string(raw) != "doc-500-v10" || got.ID != targetSnap.ID {
		t.Fatalf("ReadSnapshot: raw=%q got=%+v err=%v", string(raw), got, err)
	}
}

func BenchmarkCaptureSnapshot_Sharded(b *testing.B) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC))
	svc, err := history.NewService(fs, clock)
	if err != nil {
		b.Fatalf("NewService: %v", err)
	}
	defer svc.Close()

	// Pre-populate 5,000 snapshots across 500 files.
	for i := range 5000 {
		clock.Advance(time.Second)
		path := fmt.Sprintf("Notes/File_%04d.md", i%500)
		if _, _, err := svc.CaptureSnapshot(ctx, path, []byte(fmt.Sprintf("seed-%d", i))); err != nil {
			b.Fatalf("seed: %v", err)
		}
	}

	b.ResetTimer()
	for i := range b.N {
		clock.Advance(time.Second)
		path := fmt.Sprintf("Notes/File_%04d.md", i%500)
		if _, _, err := svc.CaptureSnapshot(ctx, path, []byte(fmt.Sprintf("bench-%d", i))); err != nil {
			b.Fatalf("CaptureSnapshot: %v", err)
		}
	}
}
