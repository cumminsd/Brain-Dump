package system

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// CleanupStaleTempFiles removes regular *.tmp files left in dir by interrupted
// atomic writes. Missing directories are treated as a no-op.
func CleanupStaleTempFiles(dir string) (int, error) {
	if strings.TrimSpace(dir) == "" {
		return 0, errors.New("cleanup directory must not be empty")
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}

	removed := 0
	var errs []error
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".tmp") {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		removed++
	}
	return removed, errors.Join(errs...)
}
