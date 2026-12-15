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
