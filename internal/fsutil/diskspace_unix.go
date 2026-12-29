//go:build !windows

package fsutil

import "golang.org/x/sys/unix"

// AvailableDiskSpace returns the number of free bytes available to unprivileged
// processes on the filesystem containing dir.
func AvailableDiskSpace(dir string) (uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(dir, &stat); err != nil {
		return 0, err
	}
	if stat.Bsize <= 0 {
		return 0, nil
	}
	return stat.Bavail * uint64(stat.Bsize), nil
}
