package bootstrap_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/system"
	"github.com/darin/braindump/internal/bootstrap"
	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/mind"
)

func TestRunStartupValidityChecks_CleanAndDetectsIssues(t *testing.T) {
	ctx := context.Background()
	appDataDir := t.TempDir()
	mindsDir := t.TempDir()
	sysDir := filepath.Join(mindsDir, ".braindump")
	if err := os.MkdirAll(sysDir, 0o750); err != nil {
		t.Fatalf("mkdir sysDir: %v", err)
	}

	// Create one valid Mind inside mindsDir.
	validMindDir := filepath.Join(mindsDir, "Work")
	if err := os.MkdirAll(filepath.Join(validMindDir, ".braindump"), 0o750); err != nil {
		t.Fatalf("mkdir validMindDir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(validMindDir, "events"), 0o750); err != nil {
		t.Fatalf("mkdir events: %v", err)
	}
	if err := os.WriteFile(filepath.Join(validMindDir, "events", "2026-12-20T10-00-00.md"), []byte("# Event\n"), 0o600); err != nil {
		t.Fatalf("write valid event: %v", err)
	}
	validManifest := mind.Manifest{
		MindID:        "mind-work",
		Name:          "Work",
		FormatVersion: mind.CurrentFormatVersion,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	}
	manifestBytes, _ := json.Marshal(validManifest)
	if err := os.WriteFile(filepath.Join(validMindDir, ".braindump", "mind.json"), manifestBytes, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	// Valid settings.json & minds-registry.json (relative path).
	if err := os.WriteFile(filepath.Join(sysDir, "settings.json"), []byte(`{"semanticModelId":"bge-small"}`), 0o600); err != nil {
		t.Fatalf("write settings.json: %v", err)
	}
	reg := mind.RegistrySnapshot{
		ActiveRootDir: "Work",
		Minds: []mind.RegistryEntry{
			{MindID: "mind-work", Name: "Work", RootDir: "Work"},
		},
	}
	regBytes, _ := json.Marshal(reg)
	if err := os.WriteFile(filepath.Join(sysDir, "minds-registry.json"), regBytes, 0o600); err != nil {
		t.Fatalf("write minds-registry.json: %v", err)
	}
	// Encrypted secrets.json via LocalVaultSecretStoreWithCipher.
	cipherKey := make([]byte, 32)
	for i := range cipherKey {
		cipherKey[i] = byte(i + 1)
	}
	secretCipher, err := system.NewAESGCMCipher(cipherKey)
	if err != nil {
		t.Fatalf("NewAESGCMCipher: %v", err)
	}
	secretStore, err := system.NewLocalVaultSecretStoreWithCipher(appDataDir, secretCipher)
	if err != nil {
		t.Fatalf("NewLocalVaultSecretStoreWithCipher: %v", err)
	}
	if err := secretStore.SetSecret(ctx, "test-key", "test-value"); err != nil {
		t.Fatalf("SetSecret: %v", err)
	}
	if err := os.WriteFile(filepath.Join(appDataDir, "ui-session.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write ui-session.json: %v", err)
	}

	store, err := index.OpenStore(ctx, filepath.Join(validMindDir, ".braindump", "index.sqlite"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer func() { _ = store.Close() }()

	cleanReport := bootstrap.RunStartupValidityChecks(ctx, bootstrap.StartupCheckInput{
		AppDataDir:        appDataDir,
		DefaultMindsDir:   mindsDir,
		ActiveMindRootDir: validMindDir,
		IndexStore:        store,
		SecretStore:       secretStore,
	})
	if len(cleanReport.Issues) != 0 {
		t.Fatalf("expected 0 issues for clean layout, got %+v", cleanReport.Issues)
	}

	// Now introduce:
	// 1. Corrupted settings.json
	if err := os.WriteFile(filepath.Join(sysDir, "settings.json"), []byte("{bad-json"), 0o600); err != nil {
		t.Fatalf("corrupt settings.json: %v", err)
	}
	// 2. Legacy settings.json lingering in appDataDir
	if err := os.WriteFile(filepath.Join(appDataDir, "settings.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatalf("legacy settings.json: %v", err)
	}
	// 3. Corrupted secrets.json
	if err := os.WriteFile(filepath.Join(appDataDir, "secrets.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatalf("corrupt secrets.json: %v", err)
	}
	// 4. Out-of-place non-Mind directory in mindsDir
	if err := os.MkdirAll(filepath.Join(mindsDir, "StrayFolder"), 0o750); err != nil {
		t.Fatalf("mkdir StrayFolder: %v", err)
	}
	// 5. Missing registered Mind in minds-registry.json
	reg.Minds = append(reg.Minds, mind.RegistryEntry{MindID: "mind-missing", Name: "Missing", RootDir: "DoesNotExist"})
	regBytes, _ = json.Marshal(reg)
	if err := os.WriteFile(filepath.Join(sysDir, "minds-registry.json"), regBytes, 0o600); err != nil {
		t.Fatalf("update registry: %v", err)
	}
	// 6. Out-of-place file in active Mind events/
	if err := os.WriteFile(filepath.Join(validMindDir, "events", "random-note.md"), []byte("oops"), 0o600); err != nil {
		t.Fatalf("write stray event file: %v", err)
	}
	// 7. Closed/invalid SQLite store to trigger QuickCheck failure
	_ = store.Close()

	badReport := bootstrap.RunStartupValidityChecks(ctx, bootstrap.StartupCheckInput{
		AppDataDir:        appDataDir,
		DefaultMindsDir:   mindsDir,
		ActiveMindRootDir: validMindDir,
		IndexStore:        store,
		SecretStore:       secretStore,
	})

	wantCodes := map[string]bool{
		"corrupted_settings":           false,
		"out_of_place_legacy_settings": false,
		"corrupted_secrets":            false,
		"out_of_place_dir":             false,
		"missing_registered_mind":      false,
		"out_of_place_event_file":      false,
		"corrupted_sqlite_index":       false,
	}
	for _, issue := range badReport.Issues {
		if _, ok := wantCodes[issue.Code]; ok {
			wantCodes[issue.Code] = true
		}
	}
	for code, seen := range wantCodes {
		if !seen {
			t.Errorf("expected startup issue code %q, got issues: %+v", code, badReport.Issues)
		}
	}
}

func TestWorkspaceService_RunStartupChecksAsync_EmitsAndCachesWarnings(t *testing.T) {
	ctx := context.Background()
	c := newTestWorkspaceContainer(t)
	ws := c.WorkspaceService

	var emitted atomic.Bool
	unsub := c.EventBus.Subscribe(bootstrap.TopicStartupWarnings, func(p any) {
		if report, ok := p.(bootstrap.StartupValidationReport); ok && len(report.Issues) > 0 {
			emitted.Store(true)
		}
	})
	defer unsub()

	// Introduce an out-of-place directory in DefaultMindsDir.
	mindsDir, _, err := c.MindService.GetMindsDir(ctx)
	if err != nil {
		t.Fatalf("GetMindsDir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(mindsDir, "StrayFolder"), 0o750); err != nil {
		t.Fatalf("mkdir StrayFolder: %v", err)
	}

	ws.RunStartupChecksAsync(ctx, t.TempDir())

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		report, err := ws.GetStartupWarnings(ctx)
		if err != nil {
			t.Fatalf("GetStartupWarnings: %v", err)
		}
		if len(report.Issues) > 0 && emitted.Load() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for async startup warnings")
}
