//go:build darwin

package system

import (
	"os"
	"path/filepath"
	"strings"
)

// ListInstalledApps discovers installed .app bundles from standard macOS Applications folders.
func ListInstalledApps() ([]InstalledApp, error) {
	home, _ := os.UserHomeDir()
	dirs := []string{
		"/Applications",
		"/System/Applications",
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	return discoverMacAppsInDirs(dirs), nil
}

func discoverMacAppsInDirs(dirs []string) []InstalledApp {
	var apps []InstalledApp
	for _, root := range dirs {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			full := filepath.Join(root, entry.Name())
			if strings.HasSuffix(strings.ToLower(entry.Name()), ".app") {
				apps = append(apps, InstalledApp{
					Name: strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())),
					Path: full,
				})
				continue
			}
			// Check one subdirectory deep (e.g. /Applications/Microsoft Office/*.app).
			subEntries, subErr := os.ReadDir(full)
			if subErr != nil {
				continue
			}
			for _, sub := range subEntries {
				if sub.IsDir() && strings.HasSuffix(strings.ToLower(sub.Name()), ".app") {
					apps = append(apps, InstalledApp{
						Name: strings.TrimSuffix(sub.Name(), filepath.Ext(sub.Name())),
						Path: filepath.Join(full, sub.Name()),
					})
				}
			}
		}
	}
	return dedupeAndSortInstalledApps(apps)
}
