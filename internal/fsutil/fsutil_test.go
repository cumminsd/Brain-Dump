package fsutil

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestRetryTransient_RetriesLockErrorsAndSucceeds(t *testing.T) {
	t.Parallel()
	attempts := 0
	transientErr := errors.New("sharing violation")
	err := retryOp(5, time.Millisecond, func(err error) bool {
		return errors.Is(err, transientErr)
	}, func() error {
		attempts++
		if attempts < 3 {
			return transientErr
		}
		return nil
	})
	if err != nil {
		t.Fatalf("expected success on 3rd attempt, got %v", err)
	}
	if attempts != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts)
	}
}

func TestRetryTransient_StopsImmediatelyOnPermanentError(t *testing.T) {
	t.Parallel()
	attempts := 0
	permErr := errors.New("permission denied")
	err := retryOp(5, time.Millisecond, func(err error) bool {
		return false
	}, func() error {
		attempts++
		return permErr
	})
	if !errors.Is(err, permErr) {
		t.Fatalf("expected %v, got %v", permErr, err)
	}
	if attempts != 1 {
		t.Fatalf("expected 1 attempt on permanent error, got %d", attempts)
	}
}

func TestRetryTransient_RespectsMaxAttempts(t *testing.T) {
	t.Parallel()
	attempts := 0
	transientErr := errors.New("lock violation")
	err := retryOp(4, time.Millisecond, func(err error) bool {
		return errors.Is(err, transientErr)
	}, func() error {
		attempts++
		return transientErr
	})
	if !errors.Is(err, transientErr) {
		t.Fatalf("expected %v, got %v", transientErr, err)
	}
	if attempts != 4 {
		t.Fatalf("expected 4 attempts, got %d", attempts)
	}
}

func TestReadAndOpenWithRetry_ReadsExistingFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := dir + "/sample.txt"
	if err := os.WriteFile(p, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFileWithRetry(p)
	if err != nil {
		t.Fatalf("ReadFileWithRetry: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("expected hello, got %q", string(got))
	}
	f, err := OpenWithRetry(p)
	if err != nil {
		t.Fatalf("OpenWithRetry: %v", err)
	}
	_ = f.Close()
}
