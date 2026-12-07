package index_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/index"
)

func TestFSNotifyWatcher_OffloadsNewDirectoryWalkAndEmitsFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	w, err := index.NewFSNotifyWatcher()
	if err != nil {
		t.Fatalf("NewFSNotifyWatcher: %v", err)
	}
	if err := w.WatchRoot(root); err != nil {
		_ = w.Close()
		t.Fatalf("WatchRoot: %v", err)
	}
	defer func() { _ = w.Close() }()

	// Stage a nested directory with a markdown file and move/create it under root
	// so fsnotify emits a directory CREATE event handled by walkWorker.
	staged := filepath.Join(t.TempDir(), "nested")
	if err := os.MkdirAll(filepath.Join(staged, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staged, "sub", "note.md"), []byte("# Nested\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staged, filepath.Join(root, "nested")); err != nil {
		t.Fatal(err)
	}

	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev, ok := <-w.Events():
			if !ok {
				t.Fatal("watcher events channel closed unexpectedly")
			}
			if ev.RelPath == "nested/sub/note.md" {
				return
			}
		case err := <-w.Errors():
			t.Fatalf("unexpected watcher error: %v", err)
		case <-deadline:
			t.Fatal("timed out waiting for nested/sub/note.md event from background walkWorker")
		}
	}
}
