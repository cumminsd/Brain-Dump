//go:build !linux && !darwin && !windows

package system

// ListInstalledApps returns an empty list on unsupported platforms.
func ListInstalledApps() ([]InstalledApp, error) {
	return nil, nil
}
