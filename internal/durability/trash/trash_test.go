package trash_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/durability/trash"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type renameScopeSpyFS struct {
	ports.MindFS
	renameScopes map[string]ports.WriteScope
	writeScopes  map[string]ports.WriteScope
}

func newRenameScopeSpyFS(inner ports.MindFS) *renameScopeSpyFS {
	return &renameScopeSpyFS{
		MindFS:       inner,
		renameScopes: make(map[string]ports.WriteScope),
		writeScopes:  make(map[string]ports.WriteScope),
	}
}

func (s *renameScopeSpyFS) Rename(ctx context.Context, oldRel, newRel string, scope ports.WriteScope) error {
	s.renameScopes[newRel] = scope
	return s.MindFS.Rename(ctx, oldRel, newRel, scope)
}

func (s *renameScopeSpyFS) WriteFileAtomic(ctx context.Context, relPath string, data []byte, scope ports.WriteScope) error {
	s.writeScopes[relPath] = scope
	return s.MindFS.WriteFileAtomic(ctx, relPath, data, scope)
}

func TestNewService_FailFastOnNilDeps(t *testing.T) {
	t.Parallel()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))

	if _, err := trash.NewService(nil, clock, nil); !errors.Is(err, trash.ErrInvalidDependency) {
		t.Fatalf("expected ErrInvalidDependency for nil MindFS, got %v", err)
	}
	if _, err := trash.NewService(fs, nil, nil); !errors.Is(err, trash.ErrInvalidDependency) {
		t.Fatalf("expected ErrInvalidDependency for nil Clock, got %v", err)
	}
}

func TestService_SoftDelete_NotesEventsAssets_AndPreDeleteRefCallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	t0 := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	clock := testkit.NewFixedClock(t0)

	_ = fs.WriteFileAtomic(ctx, "Projects/Alpha.md", []byte("# Alpha\n"), ports.WriteScopeUser)
	_ = fs.WriteFileAtomic(ctx, "events/2026-11-28T12-00-00.md", []byte("# Sync\n"), ports.WriteScopeEventEngine)
	_ = fs.WriteFileAtomic(ctx, "assets/pdfs/Spec.pdf", []byte("%PDF-1.7"), ports.WriteScopeUser)

	refCheckCalledFor := ""
	refChecker := func(_ context.Context, targetPath string) (trash.ReferenceCount, error) {
		refCheckCalledFor = targetPath
		if targetPath == "Projects/Alpha.md" {
			return trash.ReferenceCount{Events: 12, Notes: 3}, nil
		}
		return trash.ReferenceCount{}, nil
	}

	svc, err := trash.NewService(fs, clock, refChecker)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// Pre-flight reference check.
	refs, err := svc.CheckReferences(ctx, "Projects/Alpha.md")
	if err != nil {
		t.Fatalf("CheckReferences: %v", err)
	}
	if refs.Events != 12 || refs.Notes != 3 || refs.WarningMessage() != "Referenced by 12 Events and 3 Notes" {
		t.Fatalf("unexpected ReferenceCount: %+v (%q)", refs, refs.WarningMessage())
	}

	// Soft-delete Note.
	resNote, err := svc.SoftDelete(ctx, "Projects/Alpha.md")
	if err != nil {
		t.Fatalf("SoftDelete Note: %v", err)
	}
	if refCheckCalledFor != "Projects/Alpha.md" || resNote.References.Events != 12 || resNote.References.Notes != 3 {
		t.Fatalf("expected pre-delete ref callback result on SoftDelete, got %+v", resNote.References)
	}
	if resNote.Item.ItemKind != trash.KindNote || !strings.HasPrefix(resNote.Item.TrashPath, ".braindump/trash/notes/") {
		t.Fatalf("unexpected Note trash item: %+v", resNote.Item)
	}
	if !resNote.Item.PurgeAfter.Equal(t0.Add(7 * 24 * time.Hour)) {
		t.Fatalf("got PurgeAfter %v, want %v", resNote.Item.PurgeAfter, t0.Add(7*24*time.Hour))
	}
	if _, err := fs.ReadFile(ctx, "Projects/Alpha.md"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected original Note removed after SoftDelete, got %v", err)
	}

	// Soft-delete Event.
	clock.Advance(time.Minute)
	resEvt, err := svc.SoftDelete(ctx, "events/2026-11-28T12-00-00.md")
	if err != nil {
		t.Fatalf("SoftDelete Event: %v", err)
	}
	if resEvt.Item.ItemKind != trash.KindEvent || !strings.HasPrefix(resEvt.Item.TrashPath, ".braindump/trash/events/") {
		t.Fatalf("unexpected Event trash item: %+v", resEvt.Item)
	}

	// Soft-delete Asset.
	clock.Advance(time.Minute)
	resAsset, err := svc.SoftDelete(ctx, "assets/pdfs/Spec.pdf")
	if err != nil {
		t.Fatalf("SoftDelete Asset: %v", err)
	}
	if resAsset.Item.ItemKind != trash.KindAsset || !strings.HasPrefix(resAsset.Item.TrashPath, ".braindump/trash/assets/") {
		t.Fatalf("unexpected Asset trash item: %+v", resAsset.Item)
	}

	items, err := svc.ListTrash(ctx)
	if err != nil {
		t.Fatalf("ListTrash: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("expected 3 items in trash, got %d", len(items))
	}
	// Ordered newest-first.
	if items[0].OriginalPath != "assets/pdfs/Spec.pdf" || items[2].OriginalPath != "Projects/Alpha.md" {
		t.Fatalf("unexpected ListTrash order: %+v", items)
	}
}

func TestService_PreDeleteCallbackErrorAbortsSoftDelete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	_ = fs.WriteFileAtomic(ctx, "Notes/Protected.md", []byte("keep me"), ports.WriteScopeUser)

	boom := errors.New("sqlite index unavailable")
	svc, _ := trash.NewService(fs, clock, func(_ context.Context, _ string) (trash.ReferenceCount, error) {
		return trash.ReferenceCount{}, boom
	})

	if _, err := svc.SoftDelete(ctx, "Notes/Protected.md"); !errors.Is(err, boom) {
		t.Fatalf("expected pre-delete callback error %v, got %v", boom, err)
	}
	if b, err := fs.ReadFile(ctx, "Notes/Protected.md"); err != nil || string(b) != "keep me" {
		t.Fatalf("expected Notes/Protected.md untouched on callback failure, got %q, err=%v", string(b), err)
	}
}

func TestService_Restore_RestoresWithEventEngineScopeForEvents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	spyFS := newRenameScopeSpyFS(testkit.NewInMemoryMindFS())
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))

	noteBytes := []byte("# Note Content\n")
	evtBytes := []byte("---\ntype: event\n---\n# Event Content\n")
	_ = spyFS.WriteFileAtomic(ctx, "Projects/Beta.md", noteBytes, ports.WriteScopeUser)
	_ = spyFS.WriteFileAtomic(ctx, "events/2026-11-28T15-00-00.md", evtBytes, ports.WriteScopeEventEngine)

	svc, _ := trash.NewService(spyFS, clock, nil)

	delNote, err := svc.SoftDelete(ctx, "Projects/Beta.md")
	if err != nil {
		t.Fatalf("SoftDelete note: %v", err)
	}
	delEvt, err := svc.SoftDelete(ctx, "events/2026-11-28T15-00-00.md")
	if err != nil {
		t.Fatalf("SoftDelete event: %v", err)
	}

	// Restore Event and verify WriteScopeEventEngine was used.
	restoredEvt, err := svc.Restore(ctx, delEvt.Item.TrashPath)
	if err != nil {
		t.Fatalf("Restore event: %v", err)
	}
	if restoredEvt.OriginalPath != "events/2026-11-28T15-00-00.md" {
		t.Fatalf("unexpected restored event: %+v", restoredEvt)
	}
	if scope, ok := spyFS.renameScopes["events/2026-11-28T15-00-00.md"]; !ok || scope != ports.WriteScopeEventEngine {
		t.Fatalf("expected WriteScopeEventEngine on event restore, got %v (ok=%v)", scope, ok)
	}
	gotEvt, err := spyFS.ReadFile(ctx, "events/2026-11-28T15-00-00.md")
	if err != nil || !bytes.Equal(gotEvt, evtBytes) {
		t.Fatalf("restored event mismatch: got %q, err=%v", string(gotEvt), err)
	}

	// Restore Note and verify WriteScopeUser was used.
	if _, err := svc.Restore(ctx, delNote.Item.TrashPath); err != nil {
		t.Fatalf("Restore note: %v", err)
	}
	if scope, ok := spyFS.renameScopes["Projects/Beta.md"]; !ok || scope != ports.WriteScopeUser {
		t.Fatalf("expected WriteScopeUser on note restore, got %v (ok=%v)", scope, ok)
	}

	// Verify trash list is now empty.
	items, _ := svc.ListTrash(ctx)
	if len(items) != 0 {
		t.Fatalf("expected 0 trash items after restoring all, got %d", len(items))
	}
}

func TestService_PurgeExpired_7DayRetentionViaInjectedClock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC))
	svc, _ := trash.NewService(fs, clock, nil)

	_ = fs.WriteFileAtomic(ctx, "Notes/Old.md", []byte("old"), ports.WriteScopeUser)
	delOld, err := svc.SoftDelete(ctx, "Notes/Old.md")
	if err != nil {
		t.Fatalf("SoftDelete Old: %v", err)
	}

	clock.Advance(3 * 24 * time.Hour) // Day 3
	_ = fs.WriteFileAtomic(ctx, "assets/images/Diagram.png", []byte("PNG"), ports.WriteScopeUser)
	delRecent, err := svc.SoftDelete(ctx, "assets/images/Diagram.png")
	if err != nil {
		t.Fatalf("SoftDelete Recent: %v", err)
	}

	clock.Advance(3 * 24 * time.Hour) // Day 6 (< 7 days)
	if purged, err := svc.PurgeExpired(ctx); err != nil || purged != 0 {
		t.Fatalf("expected 0 purged at day 6, got %d, err=%v", purged, err)
	}

	clock.Advance(2 * 24 * time.Hour) // Day 8 (> 7 days for Old, 5 days for Recent)
	purged, err := svc.PurgeExpired(ctx)
	if err != nil || purged != 1 {
		t.Fatalf("expected 1 purged at day 8, got %d, err=%v", purged, err)
	}

	if _, err := fs.ReadFile(ctx, delOld.Item.TrashPath); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected purged trash file deleted, got %v", err)
	}
	items, _ := svc.ListTrash(ctx)
	if len(items) != 1 || items[0].TrashPath != delRecent.Item.TrashPath {
		t.Fatalf("expected only recent item remaining in trash, got %+v", items)
	}
}

// streamingFS forbids ReadFile on binary assets and serves them through OpenReader instead.
type streamingFS struct {
	ports.MindFS
	openReaders int
}

func (s *streamingFS) ReadFile(ctx context.Context, rel string) ([]byte, error) {
	if strings.HasPrefix(rel, "assets/") || strings.Contains(rel, "/assets/") {
		return nil, errors.New("ReadFile must not load binary assets into memory")
	}
	return s.MindFS.ReadFile(ctx, rel)
}

func (s *streamingFS) OpenReader(ctx context.Context, rel string) (io.ReadCloser, error) {
	s.openReaders++
	data, err := s.MindFS.ReadFile(ctx, rel)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func TestService_SoftDeleteAndRestore_StreamHashBinaryAssets(t *testing.T) {
	ctx := context.Background()
	inner := testkit.NewInMemoryMindFS()
	payload := bytes.Repeat([]byte{0xAB, 0xCD}, 4096)
	if err := inner.WriteFileAtomic(ctx, "assets/images/pic.png", payload, ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	fs := &streamingFS{MindFS: inner}
	svc, err := trash.NewService(fs, testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)), nil)
	if err != nil {
		t.Fatal(err)
	}

	res, err := svc.SoftDelete(ctx, "assets/images/pic.png")
	if err != nil {
		t.Fatalf("SoftDelete should stream-hash via OpenReader: %v", err)
	}
	if res.Item.SizeBytes != int64(len(payload)) {
		t.Fatalf("SizeBytes = %d, want %d", res.Item.SizeBytes, len(payload))
	}
	if _, err := svc.Restore(ctx, res.Item.ID); err != nil {
		t.Fatalf("Restore should stream-verify via OpenReader: %v", err)
	}
	if fs.openReaders == 0 {
		t.Fatal("OpenReader was never used")
	}
}
