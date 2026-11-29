//go:build perf

package perf_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type perfBuffers struct{}

func (perfBuffers) DirtyBuffers(_ context.Context) ([]assets.DirtyBuffer, error) { return nil, nil }

type perfRecorder struct{}

func (perfRecorder) ActiveRecordingPaths(_ context.Context) ([]string, error) { return nil, nil }

func BenchmarkPhase3W3_PruneOnce500Notes500Assets(b *testing.B) {
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)

	for i := 0; i < 500; i++ {
		assetPath := fmt.Sprintf("assets/images/img-%04d.png", i)
		if err := fs.WriteFileAtomic(ctx, assetPath, []byte("png"), ports.WriteScopeUser); err != nil {
			b.Fatal(err)
		}
		// Reference 90% of assets so only 10% are orphans on the first run; subsequent runs scan 450 assets + 500 notes.
		body := fmt.Sprintf("# Note %d\n", i)
		if i%10 != 0 {
			body += fmt.Sprintf("![[%s]]\n", assetPath)
		}
		if err := fs.WriteFileAtomic(ctx, fmt.Sprintf("notes/note-%04d.md", i), []byte(body), ports.WriteScopeUser); err != nil {
			b.Fatal(err)
		}
	}
	clock.Advance(31 * time.Minute)

	pruner, err := assets.NewPruner(assets.PrunerDeps{
		FS:       fs,
		Clock:    clock,
		Buffers:  perfBuffers{},
		Recorder: perfRecorder{},
		EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := pruner.PruneOnce(ctx); err != nil {
			b.Fatal(err)
		}
	}
}
