package system

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// RotatingFileWriter is a thread-safe io.WriteCloser that rotates log files
// when appending a write would exceed maxBytes, keeping up to maxBackups rotated files.
type RotatingFileWriter struct {
	mu          sync.Mutex
	path        string
	maxBytes    int64
	maxBackups  int
	file        *os.File
	currentSize int64
}

// NewRotatingFileWriter validates configuration, ensures the parent directory exists,
// and opens path for appending.
func NewRotatingFileWriter(path string, maxBytes int64, maxBackups int) (*RotatingFileWriter, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return nil, errors.New("log_writer: path is required")
	}
	if maxBytes <= 0 {
		return nil, errors.New("log_writer: maxBytes must be > 0")
	}
	if maxBackups < 0 {
		return nil, errors.New("log_writer: maxBackups must be >= 0")
	}

	if err := os.MkdirAll(filepath.Dir(trimmed), 0o750); err != nil {
		return nil, fmt.Errorf("log_writer: create log directory: %w", err)
	}

	f, err := os.OpenFile(trimmed, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("log_writer: open log file: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("log_writer: stat log file: %w", err)
	}

	return &RotatingFileWriter{
		path:        trimmed,
		maxBytes:    maxBytes,
		maxBackups:  maxBackups,
		file:        f,
		currentSize: info.Size(),
	}, nil
}

// Write appends p to the active log file, rotating first if the write would exceed maxBytes.
func (w *RotatingFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file == nil {
		return 0, os.ErrClosed
	}

	if w.currentSize > 0 && w.currentSize+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}

	n, err := w.file.Write(p)
	w.currentSize += int64(n)
	return n, err
}

// Close closes the underlying log file. Calling Close multiple times is safe.
func (w *RotatingFileWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

func (w *RotatingFileWriter) rotateLocked() error {
	if err := w.file.Close(); err != nil {
		w.file = nil
		return fmt.Errorf("log_writer: close before rotate: %w", err)
	}
	w.file = nil

	if w.maxBackups == 0 {
		if err := os.Remove(w.path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("log_writer: remove active log: %w", err)
		}
	} else {
		oldest := fmt.Sprintf("%s.%d", w.path, w.maxBackups)
		if err := os.Remove(oldest); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("log_writer: remove oldest backup: %w", err)
		}
		for i := w.maxBackups - 1; i >= 1; i-- {
			src := fmt.Sprintf("%s.%d", w.path, i)
			dst := fmt.Sprintf("%s.%d", w.path, i+1)
			if err := os.Rename(src, dst); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("log_writer: shift backup %d: %w", i, err)
			}
		}
		if err := os.Rename(w.path, w.path+".1"); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("log_writer: rotate active log: %w", err)
		}
	}

	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("log_writer: reopen log file: %w", err)
	}
	w.file = f
	w.currentSize = 0
	return nil
}
