package system

import (
	"sort"
	"strings"
)

// InstalledApp describes a desktop application discovered on the local machine.
type InstalledApp struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func dedupeAndSortInstalledApps(apps []InstalledApp) []InstalledApp {
	seenPath := make(map[string]struct{}, len(apps))
	out := make([]InstalledApp, 0, len(apps))
	for _, app := range apps {
		name := strings.TrimSpace(app.Name)
		p := strings.TrimSpace(app.Path)
		if name == "" || p == "" {
			continue
		}
		key := strings.ToLower(p)
		if _, ok := seenPath[key]; ok {
			continue
		}
		seenPath[key] = struct{}{}
		out = append(out, InstalledApp{Name: name, Path: p})
	}
	sort.Slice(out, func(i, j int) bool {
		ni := strings.ToLower(out[i].Name)
		nj := strings.ToLower(out[j].Name)
		if ni != nj {
			return ni < nj
		}
		return out[i].Path < out[j].Path
	})
	return out
}
