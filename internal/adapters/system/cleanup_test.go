package system_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/darin/braindump/internal/adapters/system"
)

func TestCleanupStaleTempFiles_NonExistentDir(t *testing.T) {
	t.Parallel()
	removed, err := system.CleanupStaleTempFiles(filepath.Join(t.TempDir(), "missing"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if removed != 0 {
		t.Fatalf("removed = %d, want 0", removed)
	}
}

func TestCleanupStaleTempFiles_RemovesOnlyRegularTmpFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// Stale temp files that should be removed.
	for _, name := range []string{
		".ui-session-abc123.tmp",
		".secrets-deadbeef.tmp",
		"minds-registry.json.tmp",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Real state files and a directory ending in .tmp that must be preserved.
	for _, name := range []string{"secrets.json", "minds-registry.json", "ui-session.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "keepdir.tmp"), 0o700); err != nil {
		t.Fatal(err)
	}

	removed, err := system.CleanupStaleTempFiles(dir)
	if err != nil {
		t.Fatalf("CleanupStaleTempFiles: %v", err)
	}
	if removed != 3 {
		t.Fatalf("removed = %d, want 3", removed)
	}

	for _, gone := range []string{".ui-session-abc123.tmp", ".secrets-deadbeef.tmp", "minds-registry.json.tmp"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s should have been removed", gone)
		}
	}
	for _, keep := range []string{"secrets.json", "minds-registry.json", "ui-session.json", "keepdir.tmp"} {
		if _, err := os.Stat(filepath.Join(dir, keep)); err != nil {
			t.Fatalf("%s should be preserved: %v", keep, err)
		}
	}
}
