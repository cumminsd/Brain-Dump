//go:build integration

package integration_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type integrationBuffers struct {
	buffers []assets.DirtyBuffer
}

func (b *integrationBuffers) DirtyBuffers(_ context.Context) ([]assets.DirtyBuffer, error) {
	return b.buffers, nil
}

type integrationRecorder struct {
	paths []string
}

func (r *integrationRecorder) ActiveRecordingPaths(_ context.Context) ([]string, error) {
	return r.paths, nil
}

func TestPhase3W3_Integration_PrunerTwoStageOnSandboxedMindFS(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	mindFS, err := localfs.NewSandboxedMindFS(root)
	if err != nil {
		t.Fatal(err)
	}

	// Use wall time as base so real disk ModTime matches clock.Now() at creation.
	base := time.Now().UTC()
	clock := testkit.NewFixedClock(base)

	router, err := assets.NewRouter(mindFS, clock)
	if err != nil {
		t.Fatal(err)
	}

	keptImg, err := router.Route(ctx, "kept.png", []byte("png-data"))
	if err != nil {
		t.Fatal(err)
	}
	dirtyDoc, err := router.Route(ctx, "dirty.pdf", []byte("pdf-data"))
	if err != nil {
		t.Fatal(err)
	}
	recAudio, err := router.Route(ctx, "live.opus", []byte("opus-data"))
	if err != nil {
		t.Fatal(err)
	}
	orphanZip, err := router.Route(ctx, "orphan.zip", []byte("zip-data"))
	if err != nil {
		t.Fatal(err)
	}

	if err := mindFS.WriteFileAtomic(ctx, "notes/home.md", []byte("![["+keptImg.RelPath+"]]\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	// Advance clock past the 30-minute creation grace window.
	clock.Advance(35 * time.Minute)

	bus := testkit.NewInMemoryEventBus()
	var gotEvents int
	unsub := bus.Subscribe(assets.TopicAssetsPruned, func(payload any) {
		if _, ok := payload.(assets.PrunedEvent); ok {
			gotEvents++
		}
	})
	defer unsub()

	pruner, err := assets.NewPruner(assets.PrunerDeps{
		FS:       mindFS,
		Clock:    clock,
		Buffers:  &integrationBuffers{buffers: []assets.DirtyBuffer{{RelPath: "notes/draft.md", Content: "[[" + dirtyDoc.RelPath + "]]"}}},
		Recorder: &integrationRecorder{paths: []string{recAudio.RelPath}},
		EventBus: bus,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Stage 1: orphan.zip moves to .braindump/trash/assets/other/orphan.zip.
	res1, err := pruner.PruneOnce(ctx)
	if err != nil {
		t.Fatalf("Stage 1 PruneOnce: %v", err)
	}
	if len(res1.Trashed) != 1 || res1.Trashed[0].OriginalPath != orphanZip.RelPath {
		t.Fatalf("Trashed = %+v, want %s", res1.Trashed, orphanZip.RelPath)
	}

	// Verify on real OS filesystem.
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(orphanZip.RelPath))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected original orphan removed from disk, got %v", err)
	}
	trashDiskPath := filepath.Join(root, ".braindump", "trash", "assets", "other", "orphan.zip")
	if data, err := os.ReadFile(trashDiskPath); err != nil || string(data) != "zip-data" {
		t.Fatalf("expected orphan in trash on disk, got %q, %v", data, err)
	}

	// Recreate a fresh Pruner instance (simulating app restart) and advance 7 days.
	clock.Advance(7 * 24 * time.Hour)
	prunerRestarted, err := assets.NewPruner(assets.PrunerDeps{
		FS:       mindFS,
		Clock:    clock,
		Buffers:  &integrationBuffers{buffers: []assets.DirtyBuffer{{RelPath: "notes/draft.md", Content: "[[" + dirtyDoc.RelPath + "]]"}}},
		Recorder: &integrationRecorder{paths: []string{recAudio.RelPath}},
		EventBus: bus,
	})
	if err != nil {
		t.Fatal(err)
	}

	res2, err := prunerRestarted.PruneOnce(ctx)
	if err != nil {
		t.Fatalf("Stage 2 PruneOnce: %v", err)
	}
	if len(res2.Purged) != 1 || res2.Purged[0] != ".braindump/trash/assets/other/orphan.zip" {
		t.Fatalf("Purged = %+v, want orphan.zip", res2.Purged)
	}
	if _, err := os.Stat(trashDiskPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected purged file deleted from disk, got %v", err)
	}
	if gotEvents != 2 {
		t.Fatalf("expected 2 assets.pruned events, got %d", gotEvents)
	}
}
