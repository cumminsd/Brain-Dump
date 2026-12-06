package updater_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/darin/braindump/internal/updater"
)

func TestCleanupStagedUpdates_NonExistentDir(t *testing.T) {
	t.Parallel()
	removed, err := updater.CleanupStagedUpdates(filepath.Join(t.TempDir(), "missing"), "1.5.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if removed != 0 {
		t.Fatalf("removed = %d, want 0", removed)
	}
}

func TestCleanupStagedUpdates_DevVersionStillRemovesTmpFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".stage-1234abcd.tmp"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "braindump-1.5.0"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}

	removed, err := updater.CleanupStagedUpdates(dir, "dev")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := os.Stat(filepath.Join(dir, ".stage-1234abcd.tmp")); !os.IsNotExist(err) {
		t.Fatal(".stage-1234abcd.tmp should have been removed")
	}
	if _, err := os.Stat(filepath.Join(dir, "braindump-1.5.0")); err != nil {
		t.Fatal("braindump-1.5.0 should be preserved when version is dev")
	}
}

func TestCleanupStagedUpdates_RemovesTmpAndSupersededKeepsNewer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	toRemove := []string{
		".stage-1234abcd.tmp",
		"braindump-1.4.0",
		"braindump-1.5.0",
		"braindump-1.5.0.exe",
	}
	toKeep := []string{
		"braindump-1.6.0",
		"notes.txt",
	}

	for _, name := range append(append([]string{}, toRemove...), toKeep...) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	removed, err := updater.CleanupStagedUpdates(dir, "v1.5.0")
	if err != nil {
		t.Fatalf("CleanupStagedUpdates: %v", err)
	}
	if removed != len(toRemove) {
		t.Fatalf("removed = %d, want %d", removed, len(toRemove))
	}

	for _, name := range toRemove {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("%s should have been removed", name)
		}
	}
	for _, name := range toKeep {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s should be preserved: %v", name, err)
		}
	}
}
