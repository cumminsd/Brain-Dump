package updater

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// CleanupStagedUpdates removes interrupted *.tmp staging files and any staged
// update binaries whose version is less than or equal to currentVersion.
// Missing staging directories are treated as a no-op.
func CleanupStagedUpdates(stagingDir, currentVersion string) (int, error) {
	if strings.TrimSpace(stagingDir) == "" {
		return 0, errors.New("staging directory must not be empty")
	}
	currentVer, verErr := ParseSemVer(currentVersion)
	hasSemVer := verErr == nil

	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}

	removed := 0
	var errs []error
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		name := entry.Name()
		if !shouldRemoveStagedEntry(name, currentVer, hasSemVer) {
			continue
		}
		if err := os.Remove(filepath.Join(stagingDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		removed++
	}
	return removed, errors.Join(errs...)
}

func shouldRemoveStagedEntry(name string, currentVer SemVer, hasSemVer bool) bool {
	if strings.HasSuffix(name, ".tmp") {
		return true
	}
	if !hasSemVer || !strings.HasPrefix(name, "braindump-") {
		return false
	}
	rawVer := strings.TrimPrefix(name, "braindump-")
	rawVer = strings.TrimSuffix(rawVer, ".exe")
	stagedVer, err := ParseSemVer(rawVer)
	if err != nil {
		return false
	}
	return stagedVer.Compare(currentVer) <= 0
}
