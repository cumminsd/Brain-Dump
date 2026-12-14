//go:build windows

package fsutil

import (
	"fmt"
	"syscall"
	"testing"
)

func TestIsTransientLockError_WindowsErrnos(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "access denied", err: fmt.Errorf("rename: %w", errAccessDenied), want: true},
		{name: "sharing violation", err: fmt.Errorf("rename: %w", errSharingViolation), want: true},
		{name: "lock violation", err: fmt.Errorf("rename: %w", errLockViolation), want: true},
		{name: "file not found", err: fmt.Errorf("rename: %w", syscall.Errno(2)), want: false},
	}
	for _, tc := range cases {
		if got := isTransientLockError(tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
