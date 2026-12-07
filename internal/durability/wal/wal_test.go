package wal_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/durability/wal"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type scopeSpyFS struct {
	ports.MindFS
	lastWriteScope map[string]ports.WriteScope
}

func newScopeSpyFS(inner ports.MindFS) *scopeSpyFS {
	return &scopeSpyFS{
		MindFS:         inner,
		lastWriteScope: make(map[string]ports.WriteScope),
	}
}

func (s *scopeSpyFS) WriteFileAtomic(ctx context.Context, relPath string, data []byte, scope ports.WriteScope) error {
	s.lastWriteScope[relPath] = scope
	return s.MindFS.WriteFileAtomic(ctx, relPath, data, scope)
}

func TestNewJournal_FailFastOnNilDeps(t *testing.T) {
	t.Parallel()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))

	if _, err := wal.NewJournal(nil, clock); !errors.Is(err, wal.ErrInvalidDependency) {
		t.Fatalf("expected ErrInvalidDependency for nil MindFS, got %v", err)
	}
	if _, err := wal.NewJournal(fs, nil); !errors.Is(err, wal.ErrInvalidDependency) {
		t.Fatalf("expected ErrInvalidDependency for nil Clock, got %v", err)
	}
}

func TestJournal_RecordReadAckCycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	spyFS := newScopeSpyFS(testkit.NewInMemoryMindFS())
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))

	j, err := wal.NewJournal(spyFS, clock)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	content := []byte("# Draft Note\n\nUncommitted typing.\n")
	entry, err := j.RecordBuffer(ctx, "Projects/Alpha.md", content)
	if err != nil {
		t.Fatalf("RecordBuffer: %v", err)
	}

	if entry.RelPath != "Projects/Alpha.md" {
		t.Fatalf("got RelPath %q, want Projects/Alpha.md", entry.RelPath)
	}
	if entry.SHA256 != sha256Hex(content) {
		t.Fatalf("got SHA256 %q, want %q", entry.SHA256, sha256Hex(content))
	}
	if !entry.UpdatedAt.Equal(clock.Now()) {
		t.Fatalf("got UpdatedAt %v, want %v", entry.UpdatedAt, clock.Now())
	}

	// Verify WAL writes used WriteScopeSystem inside .braindump/wal/.
	foundWALSystemWrite := false
	for p, sc := range spyFS.lastWriteScope {
		if strings.HasPrefix(p, ".braindump/wal/") {
			foundWALSystemWrite = true
			if sc != ports.WriteScopeSystem {
				t.Fatalf("expected WriteScopeSystem for %s, got %v", p, sc)
			}
		}
	}
	if !foundWALSystemWrite {
		t.Fatalf("expected writes under .braindump/wal/")
	}

	got, err := j.ReadEntry(ctx, "Projects/Alpha.md")
	if err != nil {
		t.Fatalf("ReadEntry: %v", err)
	}
	if !bytes.Equal(got.Content, content) {
		t.Fatalf("ReadEntry content %q, want %q", string(got.Content), string(content))
	}

	cleared, err := j.AckSaved(ctx, "Projects/Alpha.md", entry.SHA256)
	if err != nil {
		t.Fatalf("AckSaved: %v", err)
	}
	if !cleared {
		t.Fatalf("expected AckSaved to clear matching WAL entry")
	}

	if _, err := j.ReadEntry(ctx, "Projects/Alpha.md"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected ErrFileNotFound after AckSaved, got %v", err)
	}
}

func TestJournal_AckSaved_PreservesNewerUncommittedMutation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))

	j, err := wal.NewJournal(fs, clock)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	v1 := []byte("# Version 1\n")
	e1, err := j.RecordBuffer(ctx, "Projects/Alpha.md", v1)
	if err != nil {
		t.Fatalf("RecordBuffer v1: %v", err)
	}

	clock.Advance(50 * time.Millisecond)
	v2 := []byte("# Version 1 + extra keystrokes\n")
	if _, err := j.RecordBuffer(ctx, "Projects/Alpha.md", v2); err != nil {
		t.Fatalf("RecordBuffer v2: %v", err)
	}

	// Flushing v1 completes and acknowledges e1.SHA256; v2 must remain in WAL!
	cleared, err := j.AckSaved(ctx, "Projects/Alpha.md", e1.SHA256)
	if err != nil {
		t.Fatalf("AckSaved stale sha: %v", err)
	}
	if cleared {
		t.Fatalf("expected AckSaved with stale SHA256 NOT to clear newer WAL entry")
	}

	got, err := j.ReadEntry(ctx, "Projects/Alpha.md")
	if err != nil {
		t.Fatalf("ReadEntry after stale AckSaved: %v", err)
	}
	if !bytes.Equal(got.Content, v2) {
		t.Fatalf("expected WAL to retain v2 %q, got %q", string(v2), string(got.Content))
	}
}

func TestJournal_RecoverUncommitted_ReplaysNotesAndProtectedEvents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 30, 0, 0, time.UTC))

	jBeforeCrash, err := wal.NewJournal(fs, clock)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	noteContent := []byte("# Crashed Note\n\nRecovered intact.\n")
	eventContent := []byte("---\ntype: event\n---\n# Meeting Crash Recovery\n")

	if _, err := jBeforeCrash.RecordBuffer(ctx, "Projects/Crash.md", noteContent); err != nil {
		t.Fatalf("RecordBuffer note: %v", err)
	}
	clock.Advance(10 * time.Millisecond)
	if _, err := jBeforeCrash.RecordBuffer(ctx, "events/2026-11-28T14-30-00.md", eventContent); err != nil {
		t.Fatalf("RecordBuffer event: %v", err)
	}

	// Simulate fresh startup after power loss.
	jAfterRestart, err := wal.NewJournal(fs, clock)
	if err != nil {
		t.Fatalf("NewJournal restart: %v", err)
	}

	report, err := jAfterRestart.RecoverUncommitted(ctx)
	if err != nil {
		t.Fatalf("RecoverUncommitted: %v", err)
	}
	if len(report.Corrupted) != 0 {
		t.Fatalf("expected 0 corrupted entries, got %d", len(report.Corrupted))
	}
	if len(report.Recovered) != 2 {
		t.Fatalf("expected 2 recovered entries, got %d", len(report.Recovered))
	}

	onDiskNote, err := fs.ReadFile(ctx, "Projects/Crash.md")
	if err != nil || !bytes.Equal(onDiskNote, noteContent) {
		t.Fatalf("recovered note mismatch: got %q, err=%v", string(onDiskNote), err)
	}
	onDiskEvent, err := fs.ReadFile(ctx, "events/2026-11-28T14-30-00.md")
	if err != nil || !bytes.Equal(onDiskEvent, eventContent) {
		t.Fatalf("recovered event mismatch: got %q, err=%v", string(onDiskEvent), err)
	}

	// Second recovery pass must be empty since WAL entries were cleared after replay.
	report2, err := jAfterRestart.RecoverUncommitted(ctx)
	if err != nil {
		t.Fatalf("second RecoverUncommitted: %v", err)
	}
	if len(report2.Recovered) != 0 {
		t.Fatalf("expected 0 recovered entries on second pass, got %d", len(report2.Recovered))
	}
}

func TestJournal_RecoverUncommitted_DetectsCorruptAndTruncatedRecords(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC))

	// Existing committed file on disk must NOT be clobbered by a corrupt WAL record.
	committedGood := []byte("# Committed Good Content\n")
	if err := fs.WriteFileAtomic(ctx, "Notes/CorruptTarget.md", committedGood, ports.WriteScopeUser); err != nil {
		t.Fatalf("WriteFileAtomic: %v", err)
	}

	j, err := wal.NewJournal(fs, clock)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	if _, err := j.RecordBuffer(ctx, "Notes/CorruptTarget.md", []byte("# Uncommitted Draft That Corrupts\n")); err != nil {
		t.Fatalf("RecordBuffer corrupt target: %v", err)
	}
	validDraft := []byte("# Sibling Valid Draft\n")
	if _, err := j.RecordBuffer(ctx, "Notes/ValidSibling.md", validDraft); err != nil {
		t.Fatalf("RecordBuffer sibling: %v", err)
	}

	// Tamper with the WAL file for Notes/CorruptTarget.md in .braindump/wal/entries/.
	corruptEntryPath := wal.EntryStoragePath("Notes/CorruptTarget.md")
	rawWAL, err := fs.ReadFile(ctx, corruptEntryPath)
	if err != nil {
		t.Fatalf("ReadFile WAL entry: %v", err)
	}
	rawWAL[len(rawWAL)-2] ^= 0xFF // Flip bits in payload to trigger SHA-256 mismatch.
	if err := fs.WriteFileAtomic(ctx, corruptEntryPath, rawWAL, ports.WriteScopeSystem); err != nil {
		t.Fatalf("WriteFileAtomic tampered WAL: %v", err)
	}

	jRestart, err := wal.NewJournal(fs, clock)
	if err != nil {
		t.Fatalf("NewJournal restart: %v", err)
	}
	report, err := jRestart.RecoverUncommitted(ctx)
	if err != nil {
		t.Fatalf("RecoverUncommitted: %v", err)
	}

	if len(report.Corrupted) != 1 {
		t.Fatalf("expected 1 corrupted record, got %d", len(report.Corrupted))
	}
	if !errors.Is(report.Corrupted[0].Err, wal.ErrCorruptRecord) {
		t.Fatalf("expected ErrCorruptRecord, got %v", report.Corrupted[0].Err)
	}
	if len(report.Recovered) != 1 || report.Recovered[0].RelPath != "Notes/ValidSibling.md" {
		t.Fatalf("expected ValidSibling.md to still recover, got %+v", report.Recovered)
	}

	// Verify Notes/CorruptTarget.md kept its committed good content untouched.
	stillGood, err := fs.ReadFile(ctx, "Notes/CorruptTarget.md")
	if err != nil || !bytes.Equal(stillGood, committedGood) {
		t.Fatalf("corrupt WAL overwrote good file: got %q", string(stillGood))
	}
}

func TestJournal_RejectsTraversalAndSystemPaths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC))
	j, _ := wal.NewJournal(fs, clock)

	if _, err := j.RecordBuffer(ctx, "../escape.md", []byte("x")); !errors.Is(err, ports.ErrPathOutsideMind) {
		t.Fatalf("expected ErrPathOutsideMind, got %v", err)
	}
	if _, err := j.RecordBuffer(ctx, ".braindump/mind.json", []byte("{}")); !errors.Is(err, wal.ErrReservedSystemPath) {
		t.Fatalf("expected ErrReservedSystemPath, got %v", err)
	}
}

type blockingWriteFS struct {
	ports.MindFS
	blockPath string
	started   chan struct{}
	release   chan struct{}
	once      sync.Once
}

func (b *blockingWriteFS) WriteFileAtomic(ctx context.Context, relPath string, data []byte, scope ports.WriteScope) error {
	if relPath == b.blockPath {
		b.once.Do(func() { close(b.started) })
		<-b.release
	}
	return b.MindFS.WriteFileAtomic(ctx, relPath, data, scope)
}

func TestJournal_PerPathIODoesNotBlockOtherPaths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC))

	pathA := "Notes/PathA.md"
	pathB := "Notes/PathB.md"
	walA := wal.EntryStoragePath(pathA)

	bfs := &blockingWriteFS{
		MindFS:    testkit.NewInMemoryMindFS(),
		blockPath: walA,
		started:   make(chan struct{}),
		release:   make(chan struct{}),
	}

	j, err := wal.NewJournal(bfs, clock)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	// Pre-seed PathB in the manifest so its subsequent RecordBuffer only needs per-path .wal I/O.
	if _, err := j.RecordBuffer(ctx, pathB, []byte("initial B")); err != nil {
		t.Fatalf("seed RecordBuffer B: %v", err)
	}

	errA := make(chan error, 1)
	go func() {
		_, err := j.RecordBuffer(ctx, pathA, []byte("content A"))
		errA <- err
	}()

	<-bfs.started

	doneB := make(chan error, 1)
	go func() {
		_, err := j.RecordBuffer(ctx, pathB, []byte("updated B"))
		doneB <- err
	}()

	select {
	case err := <-doneB:
		if err != nil {
			t.Fatalf("RecordBuffer B failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		close(bfs.release)
		t.Fatalf("RecordBuffer B blocked on PathA .wal WriteFileAtomic")
	}

	close(bfs.release)
	if err := <-errA; err != nil {
		t.Fatalf("RecordBuffer A failed: %v", err)
	}
}
