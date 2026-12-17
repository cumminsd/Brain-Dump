package fsutil

import (
	"os"
	"time"
)

const (
	defaultMaxAttempts = 12
	defaultBaseDelay   = 10 * time.Millisecond
	defaultMaxDelay    = 500 * time.Millisecond
)

// RenameWithRetry renames oldpath to newpath, retrying briefly on transient Windows AV/indexer file locks.
func RenameWithRetry(oldpath, newpath string) error {
	return retryOp(defaultMaxAttempts, defaultBaseDelay, isTransientLockError, func() error {
		return os.Rename(oldpath, newpath)
	})
}

// RemoveWithRetry removes path, retrying briefly on transient Windows AV/indexer file locks.
func RemoveWithRetry(path string) error {
	return retryOp(defaultMaxAttempts, defaultBaseDelay, isTransientLockError, func() error {
		return os.Remove(path)
	})
}

// OpenWithRetry opens path for reading, retrying briefly on transient Windows AV/indexer file locks.
func OpenWithRetry(path string) (*os.File, error) {
	var f *os.File
	err := retryOp(defaultMaxAttempts, defaultBaseDelay, isTransientLockError, func() error {
		var openErr error
		f, openErr = os.Open(path)
		return openErr
	})
	return f, err
}

// ReadFileWithRetry reads path, retrying briefly on transient Windows AV/indexer file locks.
func ReadFileWithRetry(path string) ([]byte, error) {
	var data []byte
	err := retryOp(defaultMaxAttempts, defaultBaseDelay, isTransientLockError, func() error {
		var readErr error
		data, readErr = os.ReadFile(path)
		return readErr
	})
	return data, err
}

func retryOp(maxAttempts int, baseDelay time.Duration, shouldRetry func(error) bool, op func() error) error {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	var err error
	delay := baseDelay
	for attempt := 0; attempt < maxAttempts; attempt++ {
		err = op()
		if err == nil || !shouldRetry(err) || attempt == maxAttempts-1 {
			return err
		}
		time.Sleep(delay)
		delay *= 2
		if delay > defaultMaxDelay {
			delay = defaultMaxDelay
		}
	}
	return err
}
