//go:build windows

package fsutil

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

// AvailableDiskSpace returns the number of free bytes available to the calling
// user on the volume containing dir.
func AvailableDiskSpace(dir string) (uint64, error) {
	ptr, err := windows.UTF16PtrFromString(filepath.Clean(dir))
	if err != nil {
		return 0, err
	}
	var freeBytesAvailable uint64
	if err := windows.GetDiskFreeSpaceEx(ptr, &freeBytesAvailable, nil, nil); err != nil {
		return 0, err
	}
	return freeBytesAvailable, nil
}
