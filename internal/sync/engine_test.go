package sync_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	stdsync "sync"
	"sync/atomic"
	"testing"
	"time"

	"gocloud.dev/blob/memblob"

	"github.com/darin/braindump/internal/crypto"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/sync"
	"github.com/darin/braindump/internal/sync/remote"
	"github.com/darin/braindump/internal/testkit"
)

func newTestSyncEnv(t *testing.T) (*sync.Engine, *testkit.InMemoryMindFS, *testkit.FakeSecretStore, *testkit.InMemoryEventBus, *remote.BlobSyncAdapter) {
	t.Helper()
	fs := testkit.NewInMemoryMindFS()
	secrets := testkit.NewFakeSecretStore(nil)
	km, err := crypto.NewKeyManager(secrets)
	if err != nil {
		t.Fatal(err)
	}
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	eng, err := sync.NewEngine(sync.EngineDeps{
		MindFS:     fs,
		KeyManager: km,
		Clock:      clock,
		EventBus:   bus,
		Logger:     slog.Default(),
	})
	if err != nil {
		t.Fatal(err)
	}
	bucket := memblob.OpenBucket(nil)
	t.Cleanup(func() { _ = bucket.Close() })
	store, err := remote.NewBlobSyncAdapter(bucket, "mind-1")
	if err != nil {
		t.Fatal(err)
	}
	return eng, fs, secrets, bus, store
}

func TestEngine_FailsFastOnNilDepsAndMissingE2EEKey(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	if _, err := sync.NewEngine(sync.EngineDeps{}); err == nil {
		t.Fatal("expected NewEngine with nil deps to fail fast")
	}

	eng, fs, _, _, store := newTestSyncEnv(t)
	if err := fs.WriteFileAtomic(ctx, "notes/secret.md", []byte("# Secret\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	// E2EE enabled but no master key in SecretStore -> MUST fail fast and NEVER upload plaintext.
	_, err := eng.SyncOnce(ctx, "mind-1", true, store, nil)
	if !errors.Is(err, crypto.ErrKeyUnavailable) {
		t.Fatalf("expected crypto.ErrKeyUnavailable, got %v", err)
	}
	manifest, _, err := store.GetManifest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Files) != 0 {
		t.Fatalf("expected zero uploaded files when E2EE key is unavailable, got %+v", manifest.Files)
	}
}

func TestEngine_TwoDeviceSync_E2EE_PendingDelete_And_ConflictResolution(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Shared remote bucket + shared master key representing two devices for the same Mind.
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()
	storeA, err := remote.NewBlobSyncAdapter(bucket, "mind-shared")
	if err != nil {
		t.Fatal(err)
	}
	storeB, err := remote.NewBlobSyncAdapter(bucket, "mind-shared")
	if err != nil {
		t.Fatal(err)
	}

	masterKey, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatal(err)
	}

	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	fsA := testkit.NewInMemoryMindFS()
	kmA, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	if err := kmA.StoreMasterKey(ctx, "mind-shared", masterKey); err != nil {
		t.Fatal(err)
	}
	engA, _ := sync.NewEngine(sync.EngineDeps{MindFS: fsA, KeyManager: kmA, Clock: clock, EventBus: bus})

	fsB := testkit.NewInMemoryMindFS()
	kmB, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	if err := kmB.StoreMasterKey(ctx, "mind-shared", masterKey); err != nil {
		t.Fatal(err)
	}
	engB, _ := sync.NewEngine(sync.EngineDeps{MindFS: fsB, KeyManager: kmB, Clock: clock, EventBus: bus})

	// 1. Device A creates note + asset and syncs with E2EE enabled.
	if err := fsA.WriteFileAtomic(ctx, "notes/plan.md", []byte("# Plan\nConfidential body\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fsA.WriteFileAtomic(ctx, "assets/images/old.png", []byte("PNG-BYTES"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	resA, err := engA.SyncOnce(ctx, "mind-shared", true, storeA, nil)
	if err != nil {
		t.Fatalf("Device A sync failed: %v", err)
	}
	if resA.State != sync.StateSynced || resA.Uploaded != 2 {
		t.Fatalf("unexpected Device A sync result: %+v", resA)
	}

	// Verify remote manifest paths AND SHA-256/size are encrypted (zero plaintext metadata leaks).
	manifest, _, err := storeA.GetManifest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, plainVisible := manifest.Files["notes/plan.md"]; plainVisible {
		t.Fatalf("plaintext path leaked in E2EE remote manifest!")
	}
	for _, entry := range manifest.Files {
		if entry.SHA256 != "" || entry.SizeBytes != 0 || entry.EncryptedMeta == "" {
			t.Fatalf("expected plaintext SHA256/SizeBytes zeroed and EncryptedMeta populated in E2EE manifest, got %+v", entry)
		}
	}

	// Reject E2EE downgrade (connecting with e2eeEnabled=false to an E2EE remote).
	if _, downErr := engB.SyncOnce(ctx, "mind-shared", false, storeB, nil); downErr == nil {
		t.Fatal("expected E2EE downgrade sync to fail fast")
	}

	// 2. Device B syncs and receives decrypted files.
	resB, err := engB.SyncOnce(ctx, "mind-shared", true, storeB, nil)
	if err != nil {
		t.Fatalf("Device B sync failed: %v", err)
	}
	if resB.Downloaded != 2 {
		t.Fatalf("expected Device B to download 2 files, got %+v", resB)
	}
	gotPlan, err := fsB.ReadFile(ctx, "notes/plan.md")
	if err != nil || string(gotPlan) != "# Plan\nConfidential body\n" {
		t.Fatalf("Device B decrypted content mismatch: got=%q err=%v", string(gotPlan), err)
	}

	// 3. Device A propagates pending_delete for pruned asset.
	if err := fsA.Remove(ctx, "assets/images/old.png", ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}
	resDel, err := engA.SyncOnce(ctx, "mind-shared", true, storeA, []string{"assets/images/old.png"})
	if err != nil {
		t.Fatalf("Device A pending_delete sync failed: %v", err)
	}
	if resDel.Deleted != 1 {
		t.Fatalf("expected 1 remote delete, got %+v", resDel)
	}
	resB2, err := engB.SyncOnce(ctx, "mind-shared", true, storeB, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resB2.Deleted != 1 {
		t.Fatalf("expected Device B to delete pruned asset locally, got %+v", resB2)
	}
	if _, err := fsB.ReadFile(ctx, "assets/images/old.png"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected old.png deleted on Device B, got err=%v", err)
	}

	// 4. Both devices edit notes/plan.md concurrently -> Conflict detected, then resolved via keep_both.
	if err := fsA.WriteFileAtomic(ctx, "notes/plan.md", []byte("# Plan\nEdit from A\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := engA.SyncOnce(ctx, "mind-shared", true, storeA, nil); err != nil {
		t.Fatal(err)
	}
	if err := fsB.WriteFileAtomic(ctx, "notes/plan.md", []byte("# Plan\nEdit from B\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	conflictRes, err := engB.SyncOnce(ctx, "mind-shared", true, storeB, nil)
	if err != nil {
		t.Fatal(err)
	}
	if conflictRes.State != sync.StateConflict || len(conflictRes.Conflicts) != 1 || conflictRes.Conflicts[0].Path != "notes/plan.md" {
		t.Fatalf("expected 1 conflict on notes/plan.md, got %+v", conflictRes)
	}

	resolved, err := engB.ResolveConflicts(ctx, "mind-shared", true, storeB, map[string]sync.ConflictResolution{
		"notes/plan.md": sync.ResolutionKeepBoth,
	})
	if err != nil {
		t.Fatalf("ResolveConflicts failed: %v", err)
	}
	if resolved.State != sync.StateSynced {
		t.Fatalf("expected StateSynced after conflict resolution, got %+v", resolved)
	}
	finalB, err := fsB.ReadFile(ctx, "notes/plan.md")
	if err != nil || string(finalB) != "# Plan\nEdit from A\n" {
		t.Fatalf("expected remote version at notes/plan.md, got %q", string(finalB))
	}
	copyB, err := fsB.ReadFile(ctx, "notes/plan.conflict-20261129T200000Z.md")
	if err != nil || string(copyB) != "# Plan\nEdit from B\n" {
		t.Fatalf("expected local copy at conflict path, got %q err=%v", string(copyB), err)
	}
}

func TestEngine_KeepLocal_KeepRemote_InvalidResolution_NonE2EE_And_AutoDelete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()
	storeA, _ := remote.NewBlobSyncAdapter(bucket, "mind-plain")
	storeB, _ := remote.NewBlobSyncAdapter(bucket, "mind-plain")
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC))

	var statuses []sync.StatusEvent
	bus := testkit.NewInMemoryEventBus()
	unsub := bus.Subscribe("sync:status", func(payload any) {
		if ev, ok := payload.(sync.StatusEvent); ok {
			statuses = append(statuses, ev)
		}
	})
	defer unsub()

	fsA := testkit.NewInMemoryMindFS()
	kmA, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	engA, _ := sync.NewEngine(sync.EngineDeps{MindFS: fsA, KeyManager: kmA, Clock: clock, EventBus: bus})

	fsB := testkit.NewInMemoryMindFS()
	kmB, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	engB, _ := sync.NewEngine(sync.EngineDeps{MindFS: fsB, KeyManager: kmB, Clock: clock, EventBus: bus})

	// 1. Non-E2EE sync including an event file (tests WriteScopeEventEngine on download).
	if err := fsA.WriteFileAtomic(ctx, "events/2026-11-29T10-00.md", []byte("# Sync Event\n"), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}
	if err := fsA.WriteFileAtomic(ctx, "notes/a.md", []byte("A v1"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fsA.WriteFileAtomic(ctx, "notes/b.md", []byte("B v1"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := engA.SyncOnce(ctx, "mind-plain", false, storeA, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := engB.SyncOnce(ctx, "mind-plain", false, storeB, nil); err != nil {
		t.Fatal(err)
	}

	// Verify k/N progress status events were emitted.
	sawProgress := false
	for _, st := range statuses {
		if st.State == sync.StateSyncing && st.Total == 3 && st.Progress == 3 {
			sawProgress = true
		}
	}
	if !sawProgress {
		t.Fatalf("expected Syncing (3/3) status event, got %+v", statuses)
	}

	// 2. Concurrent edits on notes/a.md and notes/b.md -> resolve with keep_local and keep_remote.
	_ = fsA.WriteFileAtomic(ctx, "notes/a.md", []byte("A from A"), ports.WriteScopeUser)
	_ = fsA.WriteFileAtomic(ctx, "notes/b.md", []byte("B from A"), ports.WriteScopeUser)
	if _, err := engA.SyncOnce(ctx, "mind-plain", false, storeA, nil); err != nil {
		t.Fatal(err)
	}
	_ = fsB.WriteFileAtomic(ctx, "notes/a.md", []byte("A from B"), ports.WriteScopeUser)
	_ = fsB.WriteFileAtomic(ctx, "notes/b.md", []byte("B from B"), ports.WriteScopeUser)

	cRes, err := engB.SyncOnce(ctx, "mind-plain", false, storeB, nil)
	if err != nil || len(cRes.Conflicts) != 2 {
		t.Fatalf("expected 2 conflicts, got res=%+v err=%v", cRes, err)
	}

	if _, err := engB.ResolveConflicts(ctx, "mind-plain", false, storeB, map[string]sync.ConflictResolution{
		"notes/a.md": "bogus",
	}); !errors.Is(err, sync.ErrInvalidResolution) {
		t.Fatalf("expected ErrInvalidResolution, got %v", err)
	}

	if _, err := engB.ResolveConflicts(ctx, "mind-plain", false, storeB, map[string]sync.ConflictResolution{
		"notes/a.md": sync.ResolutionKeepLocal,
		"notes/b.md": sync.ResolutionKeepRemote,
	}); err != nil {
		t.Fatalf("ResolveConflicts failed: %v", err)
	}

	gotA, _ := fsB.ReadFile(ctx, "notes/a.md")
	gotB, _ := fsB.ReadFile(ctx, "notes/b.md")
	if string(gotA) != "A from B" || string(gotB) != "B from A" {
		t.Fatalf("unexpected resolved contents: a=%q b=%q", string(gotA), string(gotB))
	}

	// 3. Auto-detected local delete (without passing pendingDeletes) propagates to Device A.
	if err := fsB.Remove(ctx, "notes/b.md", ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	delRes, err := engB.SyncOnce(ctx, "mind-plain", false, storeB, nil)
	if err != nil || delRes.Deleted != 1 {
		t.Fatalf("expected auto-detected local delete to propagate (Deleted=1), got res=%+v err=%v", delRes, err)
	}
	if _, err := engA.SyncOnce(ctx, "mind-plain", false, storeA, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := fsA.ReadFile(ctx, "notes/b.md"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected notes/b.md deleted on Device A, got err=%v", err)
	}
}

func TestEngine_PublishesWrappedKeyAndSecondDeviceUnwraps(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()
	storeA, err := remote.NewBlobSyncAdapter(bucket, "mind-wrapped")
	if err != nil {
		t.Fatal(err)
	}
	storeB, err := remote.NewBlobSyncAdapter(bucket, "mind-wrapped")
	if err != nil {
		t.Fatal(err)
	}

	masterKey, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := crypto.WrapMasterKey(masterKey, "shared-passphrase-123")
	if err != nil {
		t.Fatal(err)
	}

	clock := testkit.NewFixedClock(time.Date(2026, 12, 6, 8, 45, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	fsA := testkit.NewInMemoryMindFS()
	kmA, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	if err := kmA.StoreWrappedKey(ctx, "mind-wrapped", wrapped); err != nil {
		t.Fatal(err)
	}
	if err := kmA.StoreMasterKey(ctx, "mind-wrapped", masterKey); err != nil {
		t.Fatal(err)
	}
	engA, _ := sync.NewEngine(sync.EngineDeps{MindFS: fsA, KeyManager: kmA, Clock: clock, EventBus: bus})

	if err := fsA.WriteFileAtomic(ctx, "notes/hello.md", []byte("# Hello E2EE\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := engA.SyncOnce(ctx, "mind-wrapped", true, storeA, nil); err != nil {
		t.Fatalf("Device A SyncOnce: %v", err)
	}

	manifest, _, err := storeB.GetManifest(ctx)
	if err != nil {
		t.Fatalf("GetManifest: %v", err)
	}
	if manifest.WrappedKey == nil {
		t.Fatal("expected remote manifest to include WrappedKey")
	}

	unwrapped, err := crypto.UnwrapMasterKey(*manifest.WrappedKey, "shared-passphrase-123")
	if err != nil {
		t.Fatalf("UnwrapMasterKey: %v", err)
	}

	fsB := testkit.NewInMemoryMindFS()
	kmB, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	if err := kmB.StoreWrappedKey(ctx, "mind-wrapped", *manifest.WrappedKey); err != nil {
		t.Fatal(err)
	}
	if err := kmB.StoreMasterKey(ctx, "mind-wrapped", unwrapped); err != nil {
		t.Fatal(err)
	}
	engB, _ := sync.NewEngine(sync.EngineDeps{MindFS: fsB, KeyManager: kmB, Clock: clock, EventBus: bus})
	if _, err := engB.SyncOnce(ctx, "mind-wrapped", true, storeB, nil); err != nil {
		t.Fatalf("Device B SyncOnce: %v", err)
	}
	got, err := fsB.ReadFile(ctx, "notes/hello.md")
	if err != nil {
		t.Fatalf("ReadFile on Device B: %v", err)
	}
	if string(got) != "# Hello E2EE\n" {
		t.Fatalf("got %q, want %q", string(got), "# Hello E2EE\n")
	}
}

type countingReaderFS struct {
	ports.MindFS
	openReaderCalls int
}

func (c *countingReaderFS) OpenReader(ctx context.Context, relPath string) (io.ReadCloser, error) {
	c.openReaderCalls++
	return c.MindFS.OpenReader(ctx, relPath)
}

func TestEngine_SkipsHashingUnchangedFilesByMtimeAndSize(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	baseFS := testkit.NewInMemoryMindFS()
	cfs := &countingReaderFS{MindFS: baseFS}
	km, err := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	if err != nil {
		t.Fatal(err)
	}
	clock := testkit.NewFixedClock(time.Date(2026, 12, 6, 9, 30, 0, 0, time.UTC))
	eng, err := sync.NewEngine(sync.EngineDeps{
		MindFS:     cfs,
		KeyManager: km,
		Clock:      clock,
		EventBus:   testkit.NewInMemoryEventBus(),
		Logger:     slog.Default(),
	})
	if err != nil {
		t.Fatal(err)
	}
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()
	store, err := remote.NewBlobSyncAdapter(bucket, "mind-skip")
	if err != nil {
		t.Fatal(err)
	}

	if err := baseFS.WriteFileAtomic(ctx, "notes/unchanged.md", []byte("# Unchanged\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SyncOnce(ctx, "mind-skip", false, store, nil); err != nil {
		t.Fatalf("first SyncOnce: %v", err)
	}
	if cfs.openReaderCalls == 0 {
		t.Fatal("expected initial SyncOnce to hash local file")
	}

	cfs.openReaderCalls = 0
	if _, err := eng.SyncOnce(ctx, "mind-skip", false, store, nil); err != nil {
		t.Fatalf("second SyncOnce: %v", err)
	}
	if cfs.openReaderCalls != 0 {
		t.Fatalf("expected 0 OpenReader calls for unchanged file, got %d", cfs.openReaderCalls)
	}
}

func TestEngine_ParallelUploadsAndDownloads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()
	storeA, err := remote.NewBlobSyncAdapter(bucket, "mind-parallel")
	if err != nil {
		t.Fatal(err)
	}
	storeB, err := remote.NewBlobSyncAdapter(bucket, "mind-parallel")
	if err != nil {
		t.Fatal(err)
	}

	clock := testkit.NewFixedClock(time.Date(2026, 12, 6, 10, 35, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	fsA := testkit.NewInMemoryMindFS()
	kmA, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	engA, _ := sync.NewEngine(sync.EngineDeps{MindFS: fsA, KeyManager: kmA, Clock: clock, EventBus: bus})

	const fileCount = 16
	for i := 0; i < fileCount; i++ {
		rel := fmt.Sprintf("notes/note-%02d.md", i)
		body := fmt.Sprintf("# Note %02d\nBody %d\n", i, i)
		if err := fsA.WriteFileAtomic(ctx, rel, []byte(body), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}

	resA, err := engA.SyncOnce(ctx, "mind-parallel", false, storeA, nil)
	if err != nil || resA.Uploaded != fileCount {
		t.Fatalf("Device A SyncOnce: res=%+v err=%v", resA, err)
	}

	fsB := testkit.NewInMemoryMindFS()
	kmB, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	engB, _ := sync.NewEngine(sync.EngineDeps{MindFS: fsB, KeyManager: kmB, Clock: clock, EventBus: bus})
	resB, err := engB.SyncOnce(ctx, "mind-parallel", false, storeB, nil)
	if err != nil || resB.Downloaded != fileCount {
		t.Fatalf("Device B SyncOnce: res=%+v err=%v", resB, err)
	}

	for i := 0; i < fileCount; i++ {
		rel := fmt.Sprintf("notes/note-%02d.md", i)
		want := fmt.Sprintf("# Note %02d\nBody %d\n", i, i)
		got, readErr := fsB.ReadFile(ctx, rel)
		if readErr != nil || string(got) != want {
			t.Fatalf("Device B %s: got=%q err=%v", rel, string(got), readErr)
		}
	}
}

func TestEngine_ConcurrentSyncOnce_Serialized(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eng, fs, _, _, store := newTestSyncEnv(t)

	for i := 0; i < 5; i++ {
		if err := fs.WriteFileAtomic(ctx, fmt.Sprintf("notes/c-%d.md", i), []byte(fmt.Sprintf("body %d\n", i)), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}

	const goroutines = 6
	var wg stdsync.WaitGroup
	errs := make(chan error, goroutines)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := eng.SyncOnce(ctx, "mind-1", false, store, nil)
			if err != nil {
				errs <- err
				return
			}
			if res.State != sync.StateSynced {
				errs <- fmt.Errorf("expected StateSynced, got %s", res.State)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent SyncOnce failed: %v", err)
	}
}

func TestEngine_PrunesObsoleteBaseSnapshots(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eng, fs, _, _, store := newTestSyncEnv(t)

	sumHex := func(s string) string {
		sum := sha256.Sum256([]byte(s))
		return hex.EncodeToString(sum[:])
	}

	v1 := "# Note\nversion 1\n"
	v2 := "# Note\nversion 2\n"
	sha1 := sumHex(v1)
	sha2 := sumHex(v2)

	// 1. Sync v1 -> base snapshot sha1 exists.
	if err := fs.WriteFileAtomic(ctx, "notes/prune.md", []byte(v1), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SyncOnce(ctx, "mind-1", false, store, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.ReadFile(ctx, ".braindump/sync-base/"+sha1); err != nil {
		t.Fatalf("expected base snapshot %s to exist after v1 sync: %v", sha1, err)
	}

	// 2. Update to v2 and sync -> sha2 exists and obsolete sha1 is pruned.
	if err := fs.WriteFileAtomic(ctx, "notes/prune.md", []byte(v2), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SyncOnce(ctx, "mind-1", false, store, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.ReadFile(ctx, ".braindump/sync-base/"+sha2); err != nil {
		t.Fatalf("expected base snapshot %s to exist after v2 sync: %v", sha2, err)
	}
	if _, err := fs.ReadFile(ctx, ".braindump/sync-base/"+sha1); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected obsolete base snapshot %s to be pruned, got err=%v", sha1, err)
	}

	// 3. Delete file and sync -> sha2 is pruned.
	if err := fs.Remove(ctx, "notes/prune.md", ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SyncOnce(ctx, "mind-1", false, store, []string{"notes/prune.md"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.ReadFile(ctx, ".braindump/sync-base/"+sha2); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected obsolete base snapshot %s to be pruned after delete, got err=%v", sha2, err)
	}
}

func TestEngine_ResolveConflictsWithContent_ErrorPaths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eng, _, _, _, store := newTestSyncEnv(t)

	// 1. Invalid resolution value.
	_, err := eng.ResolveConflictsWithContent(ctx, "mind-1", false, store, map[string]sync.ConflictResolution{
		"notes/a.md": sync.ConflictResolution("bogus"),
	}, nil)
	if !errors.Is(err, sync.ErrInvalidResolution) {
		t.Fatalf("expected ErrInvalidResolution for bogus resolution, got %v", err)
	}

	// 2. ResolutionUseMerged without mergedContents entry.
	_, err = eng.ResolveConflictsWithContent(ctx, "mind-1", false, store, map[string]sync.ConflictResolution{
		"notes/a.md": sync.ResolutionUseMerged,
	}, map[string]string{"notes/other.md": "hello"})
	if !errors.Is(err, sync.ErrInvalidResolution) {
		t.Fatalf("expected ErrInvalidResolution for missing merged content, got %v", err)
	}

	// 3. Nil RemoteStore fails fast.
	_, err = eng.ResolveConflictsWithContent(ctx, "mind-1", false, nil, map[string]sync.ConflictResolution{
		"notes/a.md": sync.ResolutionUseMerged,
	}, map[string]string{"notes/a.md": "merged"})
	if err == nil {
		t.Fatal("expected error for nil RemoteStore")
	}

	// 4. E2EE enabled without master key fails with StateAuthError.
	resAuth, err := eng.ResolveConflictsWithContent(ctx, "mind-missing-key", true, store, map[string]sync.ConflictResolution{
		"notes/a.md": sync.ResolutionUseMerged,
	}, map[string]string{"notes/a.md": "merged"})
	if err == nil || resAuth.State != sync.StateAuthError {
		t.Fatalf("expected StateAuthError for missing E2EE key, got state=%s err=%v", resAuth.State, err)
	}
}

type concurrentBarrierStore struct {
	remote.RemoteStore
	inFlight atomic.Int32
	maxSeen  atomic.Int32
	barrier  chan struct{}
	once     stdsync.Once
}

func (s *concurrentBarrierStore) GetObject(ctx context.Context, key string) ([]byte, error) {
	cur := s.inFlight.Add(1)
	for {
		prev := s.maxSeen.Load()
		if cur <= prev || s.maxSeen.CompareAndSwap(prev, cur) {
			break
		}
	}
	if cur >= 2 {
		s.once.Do(func() { close(s.barrier) })
	}
	select {
	case <-s.barrier:
	case <-ctx.Done():
		s.inFlight.Add(-1)
		return nil, ctx.Err()
	}
	defer s.inFlight.Add(-1)
	return s.RemoteStore.GetObject(ctx, key)
}

func TestEngine_ParallelConflictDownloads(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	engA, fsA, _, _, storeA := newTestSyncEnv(t)
	engB := func() *sync.Engine {
		fsB := testkit.NewInMemoryMindFS()
		kmB, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
		e, err := sync.NewEngine(sync.EngineDeps{
			MindFS:     fsB,
			KeyManager: kmB,
			Clock:      testkit.NewFixedClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)),
			EventBus:   testkit.NewInMemoryEventBus(),
		})
		if err != nil {
			t.Fatal(err)
		}
		// Seed 4 conflicting files on B.
		for i := 0; i < 4; i++ {
			p := fmt.Sprintf("notes/c-%d.md", i)
			if err := fsB.WriteFileAtomic(ctx, p, []byte(fmt.Sprintf("local-%d", i)), ports.WriteScopeUser); err != nil {
				t.Fatal(err)
			}
		}
		return e
	}()

	for i := 0; i < 4; i++ {
		p := fmt.Sprintf("notes/c-%d.md", i)
		if err := fsA.WriteFileAtomic(ctx, p, []byte(fmt.Sprintf("remote-%d", i)), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := engA.SyncOnce(ctx, "mind-1", false, storeA, nil); err != nil {
		t.Fatal(err)
	}

	barrierStore := &concurrentBarrierStore{
		RemoteStore: storeA,
		barrier:     make(chan struct{}),
	}
	res, err := engB.SyncOnce(ctx, "mind-1", false, barrierStore, nil)
	if err != nil {
		t.Fatalf("SyncOnce with parallel conflict downloads failed: %v", err)
	}
	if res.State != sync.StateConflict || len(res.Conflicts) != 4 {
		t.Fatalf("expected 4 conflicts, got state=%s len=%d", res.State, len(res.Conflicts))
	}
	if barrierStore.maxSeen.Load() < 2 {
		t.Fatalf("expected concurrent conflict downloads (>=2 in flight), maxSeen=%d", barrierStore.maxSeen.Load())
	}
	// Verify deterministic sorted order of conflicts.
	for i, c := range res.Conflicts {
		want := fmt.Sprintf("notes/c-%d.md", i)
		if c.Path != want {
			t.Fatalf("conflict[%d].Path = %q, want %q", i, c.Path, want)
		}
	}
}

type failPutManifestStore struct {
	remote.RemoteStore
	putCalled atomic.Bool
}

func (s *failPutManifestStore) PutManifestCAS(_ context.Context, _ remote.RemoteManifest, _ string) (string, error) {
	s.putCalled.Store(true)
	return "", remote.ErrManifestConflict
}

func TestEngine_DownloadOnlyInitialSyncSkipsPutManifestCAS(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC))
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	storeA, err := remote.NewBlobSyncAdapter(bucket, "shared-mind")
	if err != nil {
		t.Fatal(err)
	}
	fsA := testkit.NewInMemoryMindFSWithClock(clk)
	if err := fsA.WriteFileAtomic(ctx, "notes/hello.md", []byte("# Hello\n\nFrom A\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	kmA, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	engA, err := sync.NewEngine(sync.EngineDeps{
		MindFS:     fsA,
		KeyManager: kmA,
		Clock:      clk,
		EventBus:   testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engA.SyncOnce(ctx, "mind-a", false, storeA, nil); err != nil {
		t.Fatalf("seed sync A failed: %v", err)
	}

	// New Mind B downloads all files from existing remote manifest without local changes.
	fsB := testkit.NewInMemoryMindFSWithClock(clk)
	kmB, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	engB, err := sync.NewEngine(sync.EngineDeps{
		MindFS:     fsB,
		KeyManager: kmB,
		Clock:      clk,
		EventBus:   testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}
	wrappedStore := &failPutManifestStore{RemoteStore: storeA}
	res, err := engB.SyncOnce(ctx, "mind-b", false, wrappedStore, nil)
	if err != nil {
		t.Fatalf("download-only SyncOnce failed: %v", err)
	}
	if res.State != sync.StateSynced || res.Downloaded != 1 {
		t.Fatalf("expected StateSynced with 1 download, got %+v", res)
	}
	if wrappedStore.putCalled.Load() {
		t.Fatalf("expected PutManifestCAS not to be called on download-only sync")
	}
}

type failNthGetStore struct {
	remote.RemoteStore
	calls  atomic.Int32
	failOn int32
}

func (s *failNthGetStore) GetObject(ctx context.Context, objectKey string) ([]byte, error) {
	n := s.calls.Add(1)
	if n == s.failOn {
		return nil, errors.New("simulated network reset")
	}
	return s.RemoteStore.GetObject(ctx, objectKey)
}

func TestSyncOnce_PersistsPartialDownloadsOnTransferFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC))
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	storeA, err := remote.NewBlobSyncAdapter(bucket, "shared-partial")
	if err != nil {
		t.Fatal(err)
	}
	fsA := testkit.NewInMemoryMindFSWithClock(clk)
	_ = fsA.WriteFileAtomic(ctx, "notes/a.md", []byte("# A\n"), ports.WriteScopeUser)
	_ = fsA.WriteFileAtomic(ctx, "notes/b.md", []byte("# B\n"), ports.WriteScopeUser)
	kmA, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	engA, _ := sync.NewEngine(sync.EngineDeps{MindFS: fsA, KeyManager: kmA, Clock: clk, EventBus: testkit.NewInMemoryEventBus()})
	if _, err := engA.SyncOnce(ctx, "mind-a", false, storeA, nil); err != nil {
		t.Fatal(err)
	}

	fsB := testkit.NewInMemoryMindFSWithClock(clk)
	kmB, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	engB, _ := sync.NewEngine(sync.EngineDeps{MindFS: fsB, KeyManager: kmB, Clock: clk, EventBus: testkit.NewInMemoryEventBus()})

	// Fail on 2nd GetObject so 1st download succeeds and 2nd fails.
	partialStore := &failNthGetStore{RemoteStore: storeA, failOn: 2}
	if _, err := engB.SyncOnce(ctx, "mind-b", false, partialStore, nil); err == nil {
		t.Fatal("expected partial sync failure")
	}

	// Device A updates both files; Device B must fast-forward cleanly without conflicts
	// because KnownSHA256 for the first downloaded file was persisted.
	_ = fsA.WriteFileAtomic(ctx, "notes/a.md", []byte("# A v2\n"), ports.WriteScopeUser)
	_ = fsA.WriteFileAtomic(ctx, "notes/b.md", []byte("# B v2\n"), ports.WriteScopeUser)
	if _, err := engA.SyncOnce(ctx, "mind-a", false, storeA, nil); err != nil {
		t.Fatal(err)
	}

	// Next sync with healthy store must NOT report a conflict for the already-downloaded file.
	res, err := engB.SyncOnce(ctx, "mind-b", false, storeA, nil)
	if err != nil {
		t.Fatalf("recovery SyncOnce failed: %v", err)
	}
	if res.State != sync.StateSynced || len(res.Conflicts) != 0 {
		t.Fatalf("expected clean StateSynced with 0 conflicts, got state=%s conflicts=%+v", res.State, res.Conflicts)
	}
}

func TestSyncOnce_DoesNotEmitSyncingWhenNoChanges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC))
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	storeA, err := remote.NewBlobSyncAdapter(bucket, "mind-noop-status")
	if err != nil {
		t.Fatal(err)
	}
	fsA := testkit.NewInMemoryMindFSWithClock(clk)
	_ = fsA.WriteFileAtomic(ctx, "notes/a.md", []byte("# A\n"), ports.WriteScopeUser)
	kmA, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	bus := testkit.NewInMemoryEventBus()
	engA, _ := sync.NewEngine(sync.EngineDeps{MindFS: fsA, KeyManager: kmA, Clock: clk, EventBus: bus})

	if _, err := engA.SyncOnce(ctx, "mind-noop", false, storeA, nil); err != nil {
		t.Fatal(err)
	}

	var syncingEmitted atomic.Bool
	unsub := bus.Subscribe("sync:status", func(payload any) {
		if st, ok := payload.(sync.StatusEvent); ok && st.State == sync.StateSyncing {
			syncingEmitted.Store(true)
		}
	})
	defer unsub()

	res, err := engA.SyncOnce(ctx, "mind-noop", false, storeA, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.State != sync.StateSynced {
		t.Fatalf("expected StateSynced, got %s", res.State)
	}
	if syncingEmitted.Load() {
		t.Fatal("expected no StateSyncing event when there are 0 changes to sync")
	}
}

type trackingCacheFS struct {
	ports.MindFS
	cacheWrites []string
}

func (f *trackingCacheFS) WriteCacheFile(ctx context.Context, relPath string, data []byte, scope ports.WriteScope) error {
	f.cacheWrites = append(f.cacheWrites, relPath)
	return f.MindFS.WriteFileAtomic(ctx, relPath, data, scope)
}

func TestEngine_ThrottlesProgressEventsForLargeBatches(t *testing.T) {
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 14, 9, 45, 0, 0, time.UTC))
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()
	storeA, err := remote.NewBlobSyncAdapter(bucket, "mind-throttle")
	if err != nil {
		t.Fatal(err)
	}

	fsA := testkit.NewInMemoryMindFSWithClock(clk)
	const fileCount = 50
	for i := 0; i < fileCount; i++ {
		rel := fmt.Sprintf("notes/bulk-%02d.md", i)
		_ = fsA.WriteFileAtomic(ctx, rel, []byte(fmt.Sprintf("# Bulk %02d\n", i)), ports.WriteScopeUser)
	}
	kmA, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	engA, err := sync.NewEngine(sync.EngineDeps{MindFS: fsA, KeyManager: kmA, Clock: clk, EventBus: testkit.NewInMemoryEventBus()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engA.SyncOnce(ctx, "mind-throttle", false, storeA, nil); err != nil {
		t.Fatal(err)
	}

	fsB := testkit.NewInMemoryMindFSWithClock(clk)
	kmB, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	busB := testkit.NewInMemoryEventBus()
	engB, _ := sync.NewEngine(sync.EngineDeps{MindFS: fsB, KeyManager: kmB, Clock: clk, EventBus: busB})

	var mu stdsync.Mutex
	var events []sync.StatusEvent
	unsub := busB.Subscribe("sync:status", func(payload any) {
		if st, ok := payload.(sync.StatusEvent); ok && st.State == sync.StateSyncing {
			mu.Lock()
			events = append(events, st)
			mu.Unlock()
		}
	})
	defer unsub()

	res, err := engB.SyncOnce(ctx, "mind-throttle", false, storeA, nil)
	if err != nil || res.Downloaded != fileCount {
		t.Fatalf("SyncOnce failed: res=%+v err=%v", res, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) >= fileCount {
		t.Fatalf("expected throttled progress events (< %d), got %d", fileCount, len(events))
	}
	last := events[len(events)-1]
	if last.Progress != fileCount || last.Total != fileCount {
		t.Fatalf("expected final progress %d/%d, got %+v", fileCount, fileCount, last)
	}
}

func TestEngine_SaveBaseSnapshotUsesCacheWriterWhenAvailable(t *testing.T) {
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 14, 9, 45, 0, 0, time.UTC))
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()
	store, err := remote.NewBlobSyncAdapter(bucket, "mind-cache")
	if err != nil {
		t.Fatal(err)
	}

	fsA := testkit.NewInMemoryMindFSWithClock(clk)
	_ = fsA.WriteFileAtomic(ctx, "notes/a.md", []byte("# A\n"), ports.WriteScopeUser)
	kmA, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	engA, err := sync.NewEngine(sync.EngineDeps{MindFS: fsA, KeyManager: kmA, Clock: clk, EventBus: testkit.NewInMemoryEventBus()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engA.SyncOnce(ctx, "mind-cache", false, store, nil); err != nil {
		t.Fatal(err)
	}

	baseFS := testkit.NewInMemoryMindFSWithClock(clk)
	tfs := &trackingCacheFS{MindFS: baseFS}
	kmB, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	engB, err := sync.NewEngine(sync.EngineDeps{MindFS: tfs, KeyManager: kmB, Clock: clk, EventBus: testkit.NewInMemoryEventBus()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engB.SyncOnce(ctx, "mind-cache", false, store, nil); err != nil {
		t.Fatal(err)
	}
	if len(tfs.cacheWrites) != 1 || !strings.HasPrefix(tfs.cacheWrites[0], ".braindump/sync-base/") {
		t.Fatalf("expected sync-base write via WriteCacheFile, got %+v", tfs.cacheWrites)
	}
}

func TestEngine_VerifyIntegrity_MatchesAndDetectsDiscrepancies(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 14, 10, 10, 0, 0, time.UTC))
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	storeA, err := remote.NewBlobSyncAdapter(bucket, "mind-verify")
	if err != nil {
		t.Fatal(err)
	}
	storeB, err := remote.NewBlobSyncAdapter(bucket, "mind-verify")
	if err != nil {
		t.Fatal(err)
	}

	fsA := testkit.NewInMemoryMindFSWithClock(clk)
	_ = fsA.WriteFileAtomic(ctx, "notes/a.md", []byte("# Alpha\n"), ports.WriteScopeUser)
	_ = fsA.WriteFileAtomic(ctx, "notes/b.md", []byte("# Beta\n"), ports.WriteScopeUser)
	_ = fsA.WriteFileAtomic(ctx, "notes/deleted.md", []byte("# Deleted\n"), ports.WriteScopeUser)
	secA := testkit.NewFakeSecretStore(nil)
	kmA, _ := crypto.NewKeyManager(secA)
	masterKey, _ := crypto.GenerateMasterKey()
	wrapped, _ := crypto.WrapMasterKey(masterKey, "passphrase123")
	_ = kmA.StoreMasterKey(ctx, "mind-verify", masterKey)
	_ = kmA.StoreWrappedKey(ctx, "mind-verify", wrapped)

	engA, err := sync.NewEngine(sync.EngineDeps{MindFS: fsA, KeyManager: kmA, Clock: clk, EventBus: testkit.NewInMemoryEventBus()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engA.SyncOnce(ctx, "mind-verify", true, storeA, nil); err != nil {
		t.Fatal(err)
	}
	// Delete notes/deleted.md on A and sync so manifest.json contains a Deleted: true tombstone.
	_ = fsA.Remove(ctx, "notes/deleted.md", ports.WriteScopeUser)
	if _, err := engA.SyncOnce(ctx, "mind-verify", true, storeA, []string{"notes/deleted.md"}); err != nil {
		t.Fatal(err)
	}

	fsB := testkit.NewInMemoryMindFSWithClock(clk)
	secB := testkit.NewFakeSecretStore(nil)
	kmB, _ := crypto.NewKeyManager(secB)
	_ = kmB.StoreMasterKey(ctx, "mind-verify", masterKey)
	_ = kmB.StoreWrappedKey(ctx, "mind-verify", wrapped)
	engB, err := sync.NewEngine(sync.EngineDeps{MindFS: fsB, KeyManager: kmB, Clock: clk, EventBus: testkit.NewInMemoryEventBus()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engB.SyncOnce(ctx, "mind-verify", true, storeB, nil); err != nil {
		t.Fatal(err)
	}

	okRes, err := engB.VerifyIntegrity(ctx, "mind-verify", true, storeB)
	if err != nil {
		t.Fatalf("VerifyIntegrity failed: %v", err)
	}
	if !okRes.Passed || okRes.Matched != 2 || okRes.RemoteFiles != 2 || okRes.LocalFiles != 2 {
		t.Fatalf("expected clean integrity pass for 2 files, got %+v", okRes)
	}

	// Mutate local disk: corrupt a.md, delete b.md, add extra.md.
	_ = fsB.WriteFileAtomic(ctx, "notes/a.md", []byte("# Alpha TAMPERED\n"), ports.WriteScopeUser)
	_ = fsB.Remove(ctx, "notes/b.md", ports.WriteScopeUser)
	_ = fsB.WriteFileAtomic(ctx, "notes/extra.md", []byte("# Extra\n"), ports.WriteScopeUser)

	badRes, err := engB.VerifyIntegrity(ctx, "mind-verify", true, storeB)
	if err != nil {
		t.Fatalf("VerifyIntegrity after mutation failed: %v", err)
	}
	if badRes.Passed || badRes.Matched != 0 {
		t.Fatalf("expected integrity failure with 0 matched, got %+v", badRes)
	}
	if len(badRes.SHAMismatches) != 1 || badRes.SHAMismatches[0] != "notes/a.md" {
		t.Fatalf("expected SHAMismatches=[notes/a.md], got %+v", badRes.SHAMismatches)
	}
	if len(badRes.MissingLocally) != 1 || badRes.MissingLocally[0] != "notes/b.md" {
		t.Fatalf("expected MissingLocally=[notes/b.md], got %+v", badRes.MissingLocally)
	}
	if len(badRes.ExtraLocally) != 1 || badRes.ExtraLocally[0] != "notes/extra.md" {
		t.Fatalf("expected ExtraLocally=[notes/extra.md], got %+v", badRes.ExtraLocally)
	}
}

type readTrackingFS struct {
	ports.MindFS
	mu    stdsync.Mutex
	reads map[string]int
}

func (r *readTrackingFS) ReadFile(ctx context.Context, relPath string) ([]byte, error) {
	r.mu.Lock()
	if r.reads == nil {
		r.reads = make(map[string]int)
	}
	r.reads[relPath]++
	r.mu.Unlock()
	return r.MindFS.ReadFile(ctx, relPath)
}

func (r *readTrackingFS) resetReads() {
	r.mu.Lock()
	r.reads = make(map[string]int)
	r.mu.Unlock()
}

func (r *readTrackingFS) readCount(relPath string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads[relPath]
}

func TestEngine_NoopSyncSkipsReadingCachedBaseSnapshotsAndBinaries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 14, 12, 50, 0, 0, time.UTC))
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()
	store, err := remote.NewBlobSyncAdapter(bucket, "mind-noop-reads")
	if err != nil {
		t.Fatal(err)
	}

	baseFS := testkit.NewInMemoryMindFSWithClock(clk)
	rfs := &readTrackingFS{MindFS: baseFS}
	_ = rfs.WriteFileAtomic(ctx, "notes/unchanged.md", []byte("# Unchanged\n"), ports.WriteScopeUser)
	_ = rfs.WriteFileAtomic(ctx, "assets/images/pic.png", []byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0x01}, ports.WriteScopeUser)
	_ = rfs.WriteFileAtomic(ctx, "events/2026-12-14T12-00-00.md", []byte("# Meeting\n"), ports.WriteScopeEventEngine)

	km, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	eng, err := sync.NewEngine(sync.EngineDeps{
		MindFS:     rfs,
		KeyManager: km,
		Clock:      clk,
		EventBus:   testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Initial sync populates remote, local state, and .braindump/sync-base/<sha> for text files.
	if _, err := eng.SyncOnce(ctx, "mind-noop-reads", false, store, nil); err != nil {
		t.Fatal(err)
	}

	// Advance clock and modify ONLY the event file.
	clk.Advance(2 * time.Second)
	_ = rfs.WriteFileAtomic(ctx, "events/2026-12-14T12-00-00.md", []byte("# Meeting\nUpdated note\n"), ports.WriteScopeEventEngine)
	rfs.resetReads()

	res, err := eng.SyncOnce(ctx, "mind-noop-reads", false, store, nil)
	if err != nil {
		t.Fatalf("second SyncOnce failed: %v", err)
	}
	if res.Uploaded != 1 {
		t.Fatalf("expected 1 upload, got %+v", res)
	}

	// Unchanged binary and unchanged text files with cached base snapshots must NOT be read from disk.
	if got := rfs.readCount("assets/images/pic.png"); got != 0 {
		t.Fatalf("expected 0 reads for unchanged binary asset, got %d", got)
	}
	if got := rfs.readCount("notes/unchanged.md"); got != 0 {
		t.Fatalf("expected 0 reads for unchanged note, got %d", got)
	}
	unchangedSum := sha256.Sum256([]byte("# Unchanged\n"))
	unchangedBasePath := ".braindump/sync-base/" + hex.EncodeToString(unchangedSum[:])
	if got := rfs.readCount(unchangedBasePath); got != 0 {
		t.Fatalf("expected 0 reads for cached sync-base snapshot %s, got %d", unchangedBasePath, got)
	}
}

func TestEngine_SkipsOfficeLockFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 15, 13, 45, 0, 0, time.UTC))
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()
	store, err := remote.NewBlobSyncAdapter(bucket, "mind-lock-skip")
	if err != nil {
		t.Fatal(err)
	}

	fs := testkit.NewInMemoryMindFSWithClock(clk)
	_ = fs.WriteFileAtomic(ctx, "assets/powerpoint/Deck.pptx", []byte("pptx"), ports.WriteScopeUser)
	_ = fs.WriteFileAtomic(ctx, "assets/powerpoint/~$Deck.pptx", []byte("lock"), ports.WriteScopeUser)

	km, _ := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	eng, err := sync.NewEngine(sync.EngineDeps{
		MindFS:     fs,
		KeyManager: km,
		Clock:      clk,
		EventBus:   testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := eng.SyncOnce(ctx, "mind-lock-skip", false, store, nil)
	if err != nil {
		t.Fatalf("SyncOnce failed: %v", err)
	}
	if res.Uploaded != 1 {
		t.Fatalf("expected only Deck.pptx uploaded (1), got %+v", res)
	}
}
