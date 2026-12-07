//go:build integration

package integration_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"gocloud.dev/blob/memblob"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/crypto"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/sync"
	"github.com/darin/braindump/internal/sync/remote"
	"github.com/darin/braindump/internal/testkit"
)

func TestPhase5_TwoDeviceE2EESyncAndConflictResolution(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	remoteStore, err := remote.NewBlobSyncAdapter(bucket, "mind-alpha")
	if err != nil {
		t.Fatalf("NewBlobSyncAdapter: %v", err)
	}

	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	secrets := testkit.NewFakeSecretStore(nil)
	km, err := crypto.NewKeyManager(secrets)
	if err != nil {
		t.Fatalf("NewKeyManager: %v", err)
	}
	masterKey, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey: %v", err)
	}
	if err := km.StoreMasterKey(ctx, "mind-alpha", masterKey); err != nil {
		t.Fatalf("StoreMasterKey: %v", err)
	}

	// Device A uses SandboxedMindFS; Device B uses InMemoryMindFS.
	fsA, err := localfs.NewSandboxedMindFS(filepath.Join(t.TempDir(), "mind-a"))
	if err != nil {
		t.Fatalf("NewSandboxedMindFS: %v", err)
	}
	fsB := testkit.NewInMemoryMindFSWithClock(clock)

	engineA, err := sync.NewEngine(sync.EngineDeps{
		MindFS: fsA, KeyManager: km, Clock: clock, EventBus: bus,
	})
	if err != nil {
		t.Fatalf("NewEngine A: %v", err)
	}
	engineB, err := sync.NewEngine(sync.EngineDeps{
		MindFS: fsB, KeyManager: km, Clock: clock, EventBus: bus,
	})
	if err != nil {
		t.Fatalf("NewEngine B: %v", err)
	}

	if err := fsA.WriteFileAtomic(ctx, "Notes/shared.md", []byte("# Shared\nLine 1\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	resA, err := engineA.SyncOnce(ctx, "mind-alpha", true, remoteStore, nil)
	if err != nil {
		t.Fatalf("SyncOnce A: %v", err)
	}
	if resA.State != sync.StateSynced || resA.Uploaded != 1 {
		t.Fatalf("unexpected resA: %+v", resA)
	}

	resB, err := engineB.SyncOnce(ctx, "mind-alpha", true, remoteStore, nil)
	if err != nil {
		t.Fatalf("SyncOnce B: %v", err)
	}
	if resB.State != sync.StateSynced || resB.Downloaded != 1 {
		t.Fatalf("unexpected resB: %+v", resB)
	}

	gotB, err := fsB.ReadFile(ctx, "Notes/shared.md")
	if err != nil || string(gotB) != "# Shared\nLine 1\n" {
		t.Fatalf("Device B content mismatch: got %q, err=%v", string(gotB), err)
	}

	// Divergent edits on both devices trigger conflict detection.
	clock.Advance(10 * time.Second)
	if err := fsA.WriteFileAtomic(ctx, "Notes/shared.md", []byte("# Shared\nFrom A\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := engineA.SyncOnce(ctx, "mind-alpha", true, remoteStore, nil); err != nil {
		t.Fatalf("SyncOnce A update: %v", err)
	}

	clock.Advance(10 * time.Second)
	if err := fsB.WriteFileAtomic(ctx, "Notes/shared.md", []byte("# Shared\nFrom B\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	conflictRes, err := engineB.SyncOnce(ctx, "mind-alpha", true, remoteStore, nil)
	if err != nil {
		t.Fatalf("SyncOnce B conflict: %v", err)
	}
	if conflictRes.State != sync.StateConflict || len(conflictRes.Conflicts) != 1 {
		t.Fatalf("expected 1 conflict, got %+v", conflictRes)
	}

	resolved, err := engineB.ResolveConflictsWithContent(
		ctx,
		"mind-alpha",
		true,
		remoteStore,
		map[string]sync.ConflictResolution{"Notes/shared.md": sync.ResolutionUseMerged},
		map[string]string{"Notes/shared.md": "# Shared\nFrom A\nFrom B\n"},
	)
	if err != nil {
		t.Fatalf("ResolveConflictsWithContent: %v", err)
	}
	if resolved.State != sync.StateSynced {
		t.Fatalf("expected synced after resolution, got %+v", resolved)
	}

	gotMerged, err := fsB.ReadFile(ctx, "Notes/shared.md")
	if err != nil || string(gotMerged) != "# Shared\nFrom A\nFrom B\n" {
		t.Fatalf("unexpected merged content: %q, err=%v", string(gotMerged), err)
	}
}
