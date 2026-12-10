//go:build !windows

package fsutil

func isTransientLockError(error) bool {
	return false
}
