//go:build linux

package system

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ListInstalledApps discovers GUI desktop applications from standard XDG/Flatpak .desktop entries.
func ListInstalledApps() ([]InstalledApp, error) {
	home, _ := os.UserHomeDir()
	dirs := []string{
		"/usr/share/applications",
		"/usr/local/share/applications",
		"/var/lib/flatpak/exports/share/applications",
		"/var/lib/snapd/desktop/applications",
	}
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local", "share", "applications"),
			filepath.Join(home, ".local", "share", "flatpak", "exports", "share", "applications"),
		)
	}
	return discoverDesktopAppsInDirs(dirs, exec.LookPath), nil
}

func discoverDesktopAppsInDirs(dirs []string, lookPath func(string) (string, error)) []InstalledApp {
	var apps []InstalledApp
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".desktop") {
				continue
			}
			app, ok := parseDesktopEntryFile(filepath.Join(dir, entry.Name()), lookPath)
			if ok {
				apps = append(apps, app)
			}
		}
	}
	return dedupeAndSortInstalledApps(apps)
}

func parseDesktopEntryFile(filePath string, lookPath func(string) (string, error)) (InstalledApp, bool) {
	f, err := os.Open(filePath)
	if err != nil {
		return InstalledApp{}, false
	}
	defer f.Close()

	inDesktopEntry := false
	var name, execLine string
	var noDisplay, hidden, terminal bool

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inDesktopEntry = line == "[Desktop Entry]"
			continue
		}
		if !inDesktopEntry {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:eq])
		v := strings.TrimSpace(line[eq+1:])
		switch k {
		case "Name":
			if name == "" {
				name = v
			}
		case "Exec":
			execLine = v
		case "NoDisplay":
			noDisplay = strings.EqualFold(v, "true")
		case "Hidden":
			hidden = strings.EqualFold(v, "true")
		case "Terminal":
			terminal = strings.EqualFold(v, "true")
		}
	}
	if noDisplay || hidden || terminal || name == "" || execLine == "" {
		return InstalledApp{}, false
	}
	binPath := extractDesktopExecBinary(execLine, lookPath)
	if binPath == "" {
		return InstalledApp{}, false
	}
	return InstalledApp{Name: name, Path: binPath}, true
}

func extractDesktopExecBinary(execLine string, lookPath func(string) (string, error)) string {
	trimmed := strings.TrimSpace(execLine)
	if trimmed == "" {
		return ""
	}
	var token string
	if strings.HasPrefix(trimmed, `"`) {
		if end := strings.IndexByte(trimmed[1:], '"'); end >= 0 {
			token = trimmed[1 : 1+end]
		}
	} else {
		fields := strings.Fields(trimmed)
		if len(fields) > 0 {
			// Skip "env" prefix if present (e.g., env VAR=1 /usr/bin/app %U)
			for _, field := range fields {
				if field == "env" || strings.Contains(field, "=") {
					continue
				}
				token = field
				break
			}
		}
	}
	if token == "" || strings.HasPrefix(token, "%") {
		return ""
	}
	if filepath.IsAbs(token) {
		if info, err := os.Stat(token); err == nil && !info.IsDir() {
			return token
		}
		return ""
	}
	if lookPath != nil {
		if resolved, err := lookPath(token); err == nil {
			return resolved
		}
	}
	return ""
}
