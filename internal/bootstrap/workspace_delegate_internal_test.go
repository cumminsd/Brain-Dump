package bootstrap

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/adapters/system"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/semantic"
	"github.com/darin/braindump/internal/testkit"
)

func TestSelectSemanticModel_RejectsTraversalAndUnknownModels(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	modelsDir := t.TempDir()
	// Even if a directory with a non-catalog name exists on disk, it must be rejected.
	unknownDir := filepath.Join(modelsDir, "custom-untrusted-model")
	if err := os.MkdirAll(unknownDir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"model.safetensors", "tokenizer.json", "config.json"} {
		if err := os.WriteFile(filepath.Join(unknownDir, f), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	ws := &WorkspaceService{
		search: newSearchDelegate(system.NewRealClock(), system.NewInProcessEventBus(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))),
	}
	ws.ConfigureSemanticModels(modelsDir, nil, nil)

	for _, badID := range []string{"../evil", "foo/bar", `foo\bar`, "custom-untrusted-model"} {
		if _, err := ws.SelectSemanticModel(ctx, badID); err == nil {
			t.Fatalf("expected SelectSemanticModel(%q) to fail, got nil", badID)
		}
	}
}

func TestImportLocalFiles_RejectsNonRegularAndOversizedFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws, _ := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, nil)
	tmp := t.TempDir()

	// 1. Directory must be rejected.
	subDir := filepath.Join(tmp, "subdir")
	if err := os.MkdirAll(subDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.ImportLocalFiles(ctx, []string{subDir}); err == nil {
		t.Fatal("expected ImportLocalFiles to reject directory")
	}

	// 2. Symlink must be rejected.
	target := filepath.Join(tmp, "real.png")
	if err := os.WriteFile(target, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(tmp, "link.png")
	if err := os.Symlink(target, linkPath); err == nil {
		if _, err := ws.ImportLocalFiles(ctx, []string{linkPath}); err == nil {
			t.Fatal("expected ImportLocalFiles to reject symlink")
		}
	}

	// 3. Oversized sparse file (> 100 MiB) must be rejected without reading into memory.
	bigFile := filepath.Join(tmp, "huge.bin")
	f, err := os.Create(bigFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate((100 << 20) + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := ws.ImportLocalFiles(ctx, []string{bigFile}); err == nil {
		t.Fatal("expected ImportLocalFiles to reject file > 100 MiB")
	}
}

type stubEmbeddingProvider struct {
	id string
}

func (s *stubEmbeddingProvider) ModelID() string { return s.id }
func (s *stubEmbeddingProvider) Dimensions() int { return 384 }
func (s *stubEmbeddingProvider) Embed(_ context.Context, _ string) ([]float32, error) {
	return nil, nil
}

var _ semantic.EmbeddingProvider = (*stubEmbeddingProvider)(nil)

func TestTriggerBackgroundEmbeddingSync_EmitsErrorAndLogsOnFailure(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	bus := testkit.NewInMemoryEventBus()
	var emittedStates []string
	unsub := bus.Subscribe("semantic:index", func(payload any) {
		if m, ok := payload.(map[string]any); ok {
			if st, ok := m["state"].(string); ok {
				emittedStates = append(emittedStates, st)
			}
		}
	})
	defer unsub()
	d := newSearchDelegate(system.NewRealClock(), bus, logger)
	d.embeddingProvider = &stubEmbeddingProvider{id: "test-model"}

	fs, err := localfs.NewSandboxedMindFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	missingRoot := filepath.Join(t.TempDir(), "does-not-exist")
	m := &mind.Mind{
		RootDir:  missingRoot,
		Manifest: mind.Manifest{MindID: "mind_err_test"},
		FS:       fs,
	}

	done := d.triggerBackgroundEmbeddingSync(m)
	if done == nil {
		t.Fatal("expected non-nil done channel")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for background embedding sync")
	}

	logs := logBuf.String()
	if !strings.Contains(logs, "mind_err_test") || !strings.Contains(logs, "test-model") {
		t.Fatalf("expected WARN log with mindId and modelId, got: %s", logs)
	}

	foundError := false
	for _, st := range emittedStates {
		if st == "error" {
			foundError = true
		}
	}
	if !foundError {
		t.Fatalf("expected semantic:index event with state=error, got states: %+v", emittedStates)
	}
}

func TestStopAssetPruner_WaitsForSchedulerGoroutine(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws, _ := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, nil)
	active, err := ws.mindSvc.OpenMind(ctx, ws.mindSvc.ActiveMind().RootDir)
	if err != nil {
		t.Fatal(err)
	}
	ws.syncAssetPruner(active)
	ws.stopAssetPruner()

	// After stopPruner returns, prunerWg.Wait() must return immediately (goroutine exited).
	waited := make(chan struct{})
	go func() {
		ws.assets.prunerWg.Wait()
		close(waited)
	}()
	select {
	case <-waited:
	case <-time.After(2 * time.Second):
		t.Fatal("expected prunerWg to be 0 after stopAssetPruner")
	}
}

var _ ports.MindFS = (ports.MindFS)(nil)
