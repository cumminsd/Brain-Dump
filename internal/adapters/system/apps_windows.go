//go:build windows

package system

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// ListInstalledApps discovers installed Windows applications from App Paths and Uninstall registry keys.
func ListInstalledApps() ([]InstalledApp, error) {
	var apps []InstalledApp

	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		apps = append(apps, readAppPathsRegistry(root, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths`)...)
	}
	uninstallPaths := []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
	}
	for _, u := range uninstallPaths {
		apps = append(apps, readUninstallRegistry(u.root, u.path)...)
	}

	return dedupeAndSortInstalledApps(apps), nil
}

func readAppPathsRegistry(root registry.Key, subkeyPath string) []InstalledApp {
	k, err := registry.OpenKey(root, subkeyPath, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer k.Close()

	names, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return nil
	}
	var out []InstalledApp
	for _, sub := range names {
		sk, err := registry.OpenKey(k, sub, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		rawVal, _, valErr := sk.GetStringValue("")
		sk.Close()
		if valErr != nil {
			continue
		}
		exe := cleanWindowsExePath(rawVal)
		if exe == "" {
			continue
		}
		display := strings.TrimSuffix(sub, filepath.Ext(sub))
		out = append(out, InstalledApp{Name: display, Path: exe})
	}
	return out
}

func readUninstallRegistry(root registry.Key, subkeyPath string) []InstalledApp {
	k, err := registry.OpenKey(root, subkeyPath, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer k.Close()

	names, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return nil
	}
	var out []InstalledApp
	for _, sub := range names {
		sk, err := registry.OpenKey(k, sub, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		displayName, _, nameErr := sk.GetStringValue("DisplayName")
		displayIcon, _, iconErr := sk.GetStringValue("DisplayIcon")
		sk.Close()
		if nameErr != nil || strings.TrimSpace(displayName) == "" || iconErr != nil {
			continue
		}
		exe := cleanWindowsExePath(displayIcon)
		if exe == "" {
			continue
		}
		out = append(out, InstalledApp{Name: strings.TrimSpace(displayName), Path: exe})
	}
	return out
}

func cleanWindowsExePath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		if end := strings.IndexByte(s[1:], '"'); end >= 0 {
			s = s[1 : 1+end]
		}
	} else if idx := strings.IndexByte(s, ','); idx >= 0 {
		// DisplayIcon often has ",0" icon resource index suffix
		s = s[:idx]
	}
	s = strings.TrimSpace(os.ExpandEnv(s))
	if !strings.HasSuffix(strings.ToLower(s), ".exe") {
		return ""
	}
	if info, err := os.Stat(s); err == nil && !info.IsDir() {
		return s
	}
	return ""
}
