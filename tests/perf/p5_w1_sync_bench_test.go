//go:build perf

package perf_test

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

func BenchmarkPhase5_SyncOnceE2EE(b *testing.B) {
	ctx := context.Background()
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	store, err := remote.NewBlobSyncAdapter(bucket, "bench-mind")
	if err != nil {
		b.Fatal(err)
	}
	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	km, err := crypto.NewKeyManager(testkit.NewFakeSecretStore(nil))
	if err != nil {
		b.Fatal(err)
	}
	masterKey, err := crypto.GenerateMasterKey()
	if err != nil {
		b.Fatal(err)
	}
	if err := km.StoreMasterKey(ctx, "bench-mind", masterKey); err != nil {
		b.Fatal(err)
	}

	fs := testkit.NewInMemoryMindFSWithClock(clock)
	engine, err := sync.NewEngine(sync.EngineDeps{MindFS: fs, KeyManager: km, Clock: clock, EventBus: bus})
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if err := fs.WriteFileAtomic(ctx, fmt.Sprintf("Notes/n-%02d.md", i), []byte("# Note\nBody"), ports.WriteScopeUser); err != nil {
			b.Fatal(err)
		}
	}
	if _, err := engine.SyncOnce(ctx, "bench-mind", true, store, nil); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clock.Advance(time.Second)
		if err := fs.WriteFileAtomic(ctx, "Notes/n-00.md", []byte(fmt.Sprintf("# Note\nIter %d", i)), ports.WriteScopeUser); err != nil {
			b.Fatal(err)
		}
		if _, err := engine.SyncOnce(ctx, "bench-mind", true, store, nil); err != nil {
			b.Fatal(err)
		}
	}
}
