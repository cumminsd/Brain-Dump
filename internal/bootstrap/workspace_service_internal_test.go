package bootstrap

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/adapters/system"
	"github.com/darin/braindump/internal/mind"
)

func TestEnsureIndexer_MissingRootDirFailsFast(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws := &WorkspaceService{
		clock:  system.NewRealClock(),
		bus:    system.NewInProcessEventBus(),
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		search: newSearchDelegate(system.NewRealClock(), system.NewInProcessEventBus(), slog.New(slog.NewTextHandler(io.Discard, nil))),
	}
	missingRoot := filepath.Join(t.TempDir(), "does-not-exist")
	fs, err := localfs.NewSandboxedMindFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := &mind.Mind{
		RootDir: missingRoot,
		Manifest: mind.Manifest{
			MindID: "mind_missing_root",
		},
		FS: fs,
	}

	if _, err := ws.search.ensureIndexer(ctx, m); err == nil {
		t.Fatalf("expected ensureIndexer to fail fast when RootDir %q does not exist", missingRoot)
	}
}
