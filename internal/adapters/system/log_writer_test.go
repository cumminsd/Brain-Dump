package system_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/darin/braindump/internal/adapters/system"
)

func TestNewRotatingFileWriter_FailFastValidation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	validPath := filepath.Join(dir, "logs", "braindump.log")

	if _, err := system.NewRotatingFileWriter("   ", 1024, 3); err == nil {
		t.Fatal("expected error for empty path")
	}
	if _, err := system.NewRotatingFileWriter(validPath, 0, 3); err == nil {
		t.Fatal("expected error for maxBytes <= 0")
	}
	if _, err := system.NewRotatingFileWriter(validPath, 1024, -1); err == nil {
		t.Fatal("expected error for maxBackups < 0")
	}
}

func TestRotatingFileWriter_RotatesAndCapsBackups(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "logs", "braindump.log")
	w, err := system.NewRotatingFileWriter(logPath, 50, 2)
	if err != nil {
		t.Fatalf("NewRotatingFileWriter: %v", err)
	}
	defer func() { _ = w.Close() }()

	lines := []string{
		strings.Repeat("A", 29) + "\n",
		strings.Repeat("B", 29) + "\n",
		strings.Repeat("C", 29) + "\n",
		strings.Repeat("D", 29) + "\n",
	}
	for i, line := range lines {
		n, err := w.Write([]byte(line))
		if err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
		if n != len(line) {
			t.Fatalf("write %d: wrote %d bytes, want %d", i, n, len(line))
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	cur, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read current log: %v", err)
	}
	if string(cur) != lines[3] {
		t.Fatalf("current log = %q, want %q", string(cur), lines[3])
	}

	b1, err := os.ReadFile(logPath + ".1")
	if err != nil {
		t.Fatalf("read .1 backup: %v", err)
	}
	if string(b1) != lines[2] {
		t.Fatalf("backup .1 = %q, want %q", string(b1), lines[2])
	}

	b2, err := os.ReadFile(logPath + ".2")
	if err != nil {
		t.Fatalf("read .2 backup: %v", err)
	}
	if string(b2) != lines[1] {
		t.Fatalf("backup .2 = %q, want %q", string(b2), lines[1])
	}

	if _, err := os.Stat(logPath + ".3"); !os.IsNotExist(err) {
		t.Fatalf("backup .3 should not exist when maxBackups=2, statErr=%v", err)
	}
}

func TestRotatingFileWriter_ZeroBackupsTruncates(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "braindump.log")
	w, err := system.NewRotatingFileWriter(logPath, 30, 0)
	if err != nil {
		t.Fatalf("NewRotatingFileWriter: %v", err)
	}
	defer func() { _ = w.Close() }()

	first := strings.Repeat("1", 25) + "\n"
	second := strings.Repeat("2", 25) + "\n"
	if _, err := w.Write([]byte(first)); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(second)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(logPath + ".1"); !os.IsNotExist(err) {
		t.Fatalf("backup .1 must not exist when maxBackups=0, statErr=%v", err)
	}
	got, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != second {
		t.Fatalf("log = %q, want %q", string(got), second)
	}
}

func TestRotatingFileWriter_ConcurrentWritesAndClose(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "concurrent.log")
	w, err := system.NewRotatingFileWriter(logPath, 200, 3)
	if err != nil {
		t.Fatalf("NewRotatingFileWriter: %v", err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				msg := fmt.Sprintf("worker=%d seq=%02d payload\n", id, i)
				if _, err := w.Write([]byte(msg)); err != nil {
					t.Errorf("concurrent write failed: %v", err)
					return
				}
			}
		}(g)
	}
	wg.Wait()

	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Idempotent second Close.
	if err := w.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	// Write after Close must fail with os.ErrClosed.
	if _, err := w.Write([]byte("after close\n")); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("expected os.ErrClosed after Close, got %v", err)
	}
}
