//go:build regression

package regression_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"gocloud.dev/blob/memblob"

	"github.com/darin/braindump/internal/crypto"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/sync"
	"github.com/darin/braindump/internal/sync/remote"
	"github.com/darin/braindump/internal/testkit"
)

func TestPhase5_Regression_E2EECiphertextAndInvalidResolutionFailFast(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	store, err := remote.NewBlobSyncAdapter(bucket, "mind-sec")
	if err != nil {
		t.Fatal(err)
	}

	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	secrets := testkit.NewFakeSecretStore(nil)
	km, err := crypto.NewKeyManager(secrets)
	if err != nil {
		t.Fatal(err)
	}
	masterKey, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := km.StoreMasterKey(ctx, "mind-sec", masterKey); err != nil {
		t.Fatal(err)
	}

	fs := testkit.NewInMemoryMindFSWithClock(clock)
	engine, err := sync.NewEngine(sync.EngineDeps{
		MindFS: fs, KeyManager: km, Clock: clock, EventBus: bus,
	})
	if err != nil {
		t.Fatal(err)
	}

	secretPlaintext := []byte("SUPER-SECRET-NOTE-PLAINTEXT")
	if err := fs.WriteFileAtomic(ctx, "Notes/secret.md", secretPlaintext, ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.SyncOnce(ctx, "mind-sec", true, store, nil); err != nil {
		t.Fatalf("SyncOnce: %v", err)
	}

	// Verify no object stored in memblob contains the plaintext.
	iter := bucket.List(nil)
	for {
		obj, err := iter.Next(ctx)
		if err != nil {
			break
		}
		raw, readErr := bucket.ReadAll(ctx, obj.Key)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if bytes.Contains(raw, secretPlaintext) {
			t.Fatalf("remote blob %q leaked plaintext when E2EE was enabled", obj.Key)
		}
	}

	// Invalid conflict resolution must fail fast.
	if _, err := engine.ResolveConflicts(ctx, "mind-sec", true, store, map[string]sync.ConflictResolution{
		"Notes/secret.md": "bogus_choice",
	}); !errors.Is(err, sync.ErrInvalidResolution) {
		t.Fatalf("expected ErrInvalidResolution, got %v", err)
	}
}
