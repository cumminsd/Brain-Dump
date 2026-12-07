//go:build load

package load_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"gocloud.dev/blob/memblob"

	"github.com/darin/braindump/internal/crypto"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/sync"
	"github.com/darin/braindump/internal/sync/remote"
	"github.com/darin/braindump/internal/testkit"
)

func TestPhase5_Load_BulkE2EESyncAcrossDevices(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	store, err := remote.NewBlobSyncAdapter(bucket, "load-mind")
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
	if err := km.StoreMasterKey(ctx, "load-mind", masterKey); err != nil {
		t.Fatal(err)
	}

	fsA := testkit.NewInMemoryMindFSWithClock(clock)
	fsB := testkit.NewInMemoryMindFSWithClock(clock)

	engineA, err := sync.NewEngine(sync.EngineDeps{MindFS: fsA, KeyManager: km, Clock: clock, EventBus: bus})
	if err != nil {
		t.Fatal(err)
	}
	engineB, err := sync.NewEngine(sync.EngineDeps{MindFS: fsB, KeyManager: km, Clock: clock, EventBus: bus})
	if err != nil {
		t.Fatal(err)
	}

	const fileCount = 60
	for i := 0; i < fileCount; i++ {
		rel := fmt.Sprintf("Notes/note-%03d.md", i)
		body := fmt.Sprintf("# Note %03d\nPayload line for bulk E2EE sync.\n", i)
		if err := fsA.WriteFileAtomic(ctx, rel, []byte(body), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}

	resA, err := engineA.SyncOnce(ctx, "load-mind", true, store, nil)
	if err != nil {
		t.Fatalf("SyncOnce A: %v", err)
	}
	if resA.Uploaded != fileCount {
		t.Fatalf("expected %d uploaded, got %d", fileCount, resA.Uploaded)
	}

	resB, err := engineB.SyncOnce(ctx, "load-mind", true, store, nil)
	if err != nil {
		t.Fatalf("SyncOnce B: %v", err)
	}
	if resB.Downloaded != fileCount {
		t.Fatalf("expected %d downloaded, got %d", fileCount, resB.Downloaded)
	}
}
