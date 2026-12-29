package mind_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/adapters/system"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestFileRegistryStore_ConsolidatedRelativePathsAndMigration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mindsRoot := t.TempDir()
	systemDir := filepath.Join(mindsRoot, ".braindump")
	legacyDir := t.TempDir()

	// Seed legacy registry in AppDataDir pointing to a Mind inside mindsRoot.
	legacyStore, err := mind.NewFileRegistryStore(legacyDir)
	if err != nil {
		t.Fatalf("NewFileRegistryStore(legacy): %v", err)
	}
	workDir := filepath.Join(mindsRoot, "WorkMind")
	if err := legacyStore.Save(ctx, mind.RegistrySnapshot{
		MindsDir: mindsRoot,
		Minds: []mind.RegistryEntry{
			{MindID: "mind_work", Name: "Work", RootDir: workDir},
			{MindID: "mind_ext", Name: "External", RootDir: "/opt/external/mind"},
		},
	}); err != nil {
		t.Fatalf("Save(legacy): %v", err)
	}

	if err := mind.MigrateRegistryIfMissing(legacyDir, systemDir); err != nil {
		t.Fatalf("MigrateRegistryIfMissing: %v", err)
	}

	reg, err := mind.NewConsolidatedFileRegistryStore(systemDir, mindsRoot)
	if err != nil {
		t.Fatalf("NewConsolidatedFileRegistryStore: %v", err)
	}
	loaded, err := reg.Load(ctx)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(loaded.Minds) != 2 || loaded.Minds[0].RootDir != workDir || loaded.Minds[1].RootDir != "/opt/external/mind" {
		t.Fatalf("unexpected resolved entries: %+v", loaded.Minds)
	}

	// Re-saving must store relative path on disk for entries inside mindsRoot.
	if err := reg.Save(ctx, loaded); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(systemDir, "minds-registry.json"))
	if err != nil {
		t.Fatalf("ReadFile(minds-registry.json): %v", err)
	}
	if strings.Contains(string(raw), workDir) {
		t.Fatalf("expected relative path on disk instead of %q, got:\n%s", workDir, string(raw))
	}
	if !strings.Contains(string(raw), `"WorkMind"`) {
		t.Fatalf("expected relative \"WorkMind\" on disk, got:\n%s", string(raw))
	}
}

func TestMindService_ListMindsSkipsConsolidatedDotBraindumpDir(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mindsRoot := t.TempDir()
	systemDir := filepath.Join(mindsRoot, ".braindump")
	if err := os.MkdirAll(systemDir, 0o750); err != nil {
		t.Fatal(err)
	}
	reg, err := mind.NewConsolidatedFileRegistryStore(systemDir, mindsRoot)
	if err != nil {
		t.Fatal(err)
	}

	svc, err := mind.NewService(mind.Dependencies{
		Clock:       system.NewRealClock(),
		EventBus:    testkit.NewInMemoryEventBus(),
		SecretStore: testkit.NewFakeSecretStore(nil),
		MindFSFactory: func(rootDir string) (ports.MindFS, error) {
			return localfs.NewSandboxedMindFS(rootDir)
		},
		Scaffolder:      mind.NewOSDirScaffolder(),
		Registry:        reg,
		DefaultMindsDir: mindsRoot,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	summaries, err := svc.ListMinds(ctx)
	if err != nil {
		t.Fatalf("ListMinds: %v", err)
	}
	for _, s := range summaries {
		if filepath.Clean(s.RootDir) == filepath.Clean(systemDir) {
			t.Fatalf("ListMinds must skip %s", systemDir)
		}
	}
}
