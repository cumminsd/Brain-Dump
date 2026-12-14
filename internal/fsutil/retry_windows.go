//go:build windows

package fsutil

import (
	"errors"
	"syscall"
)

const (
	errAccessDenied     syscall.Errno = 5
	errSharingViolation syscall.Errno = 32
	errLockViolation    syscall.Errno = 33
)

func isTransientLockError(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == errAccessDenied || errno == errSharingViolation || errno == errLockViolation
	}
	return false
}
