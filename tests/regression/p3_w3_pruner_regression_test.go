//go:build regression

package regression_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type regBuffers struct{ bufs []assets.DirtyBuffer }

func (b *regBuffers) DirtyBuffers(_ context.Context) ([]assets.DirtyBuffer, error) {
	return b.bufs, nil
}

type regRecorder struct{ paths []string }

func (r *regRecorder) ActiveRecordingPaths(_ context.Context) ([]string, error) {
	return r.paths, nil
}

func TestPhase3W3_Regression_EdgeCasesAndBoundaries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)

	// Assets at T=10:00.
	for _, p := range []string{
		"assets/images/fenced-tilde.png",
		"assets/images/inline-code.png",
		"assets/images/html-comment.png",
		"assets/images/rel-parent.png",
		"assets/pdfs/My Spec (Final).pdf",
		"assets/images/boundary-29m59s.png",
	} {
		// Create boundary-29m59s later.
		if p == "assets/images/boundary-29m59s.png" {
			continue
		}
		if err := fs.WriteFileAtomic(ctx, p, []byte("data"), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}

	// Note in nested folder with relative link, spaces, and non-link code/comments.
	if err := fs.WriteFileAtomic(ctx, "notes/sub/deep.md", []byte(
		"~~~\n![[assets/images/fenced-tilde.png]]\n~~~\n"+
			"Inline `[[assets/images/inline-code.png]]` should not protect.\n"+
			"<!-- [[assets/images/html-comment.png]] -->\n"+
			"[parent](../../assets/images/rel-parent.png)\n"+
			"[[assets/pdfs/My Spec (Final).pdf#page=2|Spec]]\n",
	), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	// Advance 1 second, create boundary asset, then advance 29m59s (total 30m00s for early assets, 29m59s for boundary).
	clock.Advance(1 * time.Second)
	if err := fs.WriteFileAtomic(ctx, "assets/images/boundary-29m59s.png", []byte("boundary"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	clock.Advance(29*time.Minute + 59*time.Second)

	pruner, err := assets.NewPruner(assets.PrunerDeps{
		FS:       fs,
		Clock:    clock,
		Buffers:  &regBuffers{},
		Recorder: &regRecorder{},
		EventBus: testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := pruner.PruneOnce(ctx)
	if err != nil {
		t.Fatalf("PruneOnce: %v", err)
	}

	// Only fenced-tilde, inline-code, html-comment should be trashed.
	// rel-parent, My Spec (Final).pdf, and boundary-29m59s must be kept.
	if len(res.Trashed) != 3 {
		t.Fatalf("expected 3 trashed, got %d: %+v", len(res.Trashed), res.Trashed)
	}
	for _, kept := range []string{
		"assets/images/rel-parent.png",
		"assets/pdfs/My Spec (Final).pdf",
		"assets/images/boundary-29m59s.png",
	} {
		if _, err := fs.ReadFile(ctx, kept); err != nil {
			t.Errorf("expected %s to be protected, got %v", kept, err)
		}
	}
	for _, trashed := range []string{
		"assets/images/fenced-tilde.png",
		"assets/images/inline-code.png",
		"assets/images/html-comment.png",
	} {
		if _, err := fs.ReadFile(ctx, trashed); !errors.Is(err, ports.ErrFileNotFound) {
			t.Errorf("expected %s to be trashed, got %v", trashed, err)
		}
	}
}
