package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
)

const TopicStartupWarnings = "startup:warnings"

var eventFilenamePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}\.md$`)

// StartupIssue describes a non-fatal configuration, layout, or integrity issue detected at startup.
type StartupIssue struct {
	Code    string `json:"code"`
	Title   string `json:"title"`
	Message string `json:"message"`
	Path    string `json:"path,omitempty"`
}

// StartupValidationReport summarizes all issues found during background startup validity checks.
type StartupValidationReport struct {
	Issues []StartupIssue `json:"issues"`
}

// StartupCheckInput provides explicit paths and handles for startup validity verification.
type StartupCheckInput struct {
	AppDataDir        string
	DefaultMindsDir   string
	ActiveMindRootDir string
	IndexStore        *index.Store
	SecretStore       ports.SecretStore
}

// RunStartupValidityChecks inspects consolidated config, Mind directories, local AppData JSON files,
// and the active Mind's manifest, events lockbox, and SQLite index.
func RunStartupValidityChecks(ctx context.Context, input StartupCheckInput) StartupValidationReport {
	report := StartupValidationReport{Issues: []StartupIssue{}}
	seen := make(map[string]bool)
	addIssue := func(issue StartupIssue) {
		key := issue.Code + "\x00" + issue.Path
		if seen[key] {
			return
		}
		seen[key] = true
		report.Issues = append(report.Issues, issue)
	}

	appDataDir := strings.TrimSpace(input.AppDataDir)
	mindsDir := strings.TrimSpace(input.DefaultMindsDir)
	activeRoot := strings.TrimSpace(input.ActiveMindRootDir)

	if mindsDir != "" {
		checkMindsDirAndConfig(ctx, mindsDir, appDataDir, addIssue)
	}
	if appDataDir != "" {
		checkSecretStoreValid(ctx, input.SecretStore, filepath.Join(appDataDir, "secrets.json"), addIssue)
		checkJSONFileValid(filepath.Join(appDataDir, "ui-session.json"), "corrupted_ui_session", "Corrupted UI session file", addIssue)
	}
	if activeRoot != "" {
		checkMindManifest(activeRoot, addIssue)
		checkEventsLockbox(ctx, activeRoot, addIssue)
	}
	if input.IndexStore != nil {
		if err := input.IndexStore.QuickCheck(ctx); err != nil {
			dbPath := ""
			if activeRoot != "" {
				dbPath = filepath.Join(activeRoot, ".braindump", "index.sqlite")
			}
			addIssue(StartupIssue{
				Code:    "corrupted_sqlite_index",
				Title:   "Corrupted SQLite search index",
				Message: fmt.Sprintf("SQLite integrity check failed (%v). Rebuilding the search index may be needed.", err),
				Path:    dbPath,
			})
		}
	}

	return report
}

func checkMindsDirAndConfig(ctx context.Context, mindsDir, appDataDir string, addIssue func(StartupIssue)) {
	if ctx.Err() != nil {
		return
	}
	st, err := os.Stat(mindsDir)
	if err != nil || !st.IsDir() {
		addIssue(StartupIssue{
			Code:    "missing_minds_dir",
			Title:   "Minds directory missing",
			Message: fmt.Sprintf("Configured Minds folder %q is missing or not a directory.", mindsDir),
			Path:    mindsDir,
		})
		return
	}

	sysDir := filepath.Join(mindsDir, ".braindump")
	settingsPath := filepath.Join(sysDir, "settings.json")
	if data, readErr := os.ReadFile(settingsPath); readErr == nil {
		var parsed config.AppSettings
		if jsonErr := json.Unmarshal(data, &parsed); jsonErr != nil {
			addIssue(StartupIssue{
				Code:    "corrupted_settings",
				Title:   "Corrupted settings.json",
				Message: fmt.Sprintf("Settings file could not be parsed (%v).", jsonErr),
				Path:    settingsPath,
			})
		}
		if appDataDir != "" {
			legacySettings := filepath.Join(appDataDir, "settings.json")
			if _, legErr := os.Stat(legacySettings); legErr == nil {
				addIssue(StartupIssue{
					Code:    "out_of_place_legacy_settings",
					Title:   "Legacy settings.json in AppData",
					Message: "A duplicate legacy settings.json remains in AppData alongside the consolidated Minds/.braindump/settings.json.",
					Path:    legacySettings,
				})
			}
		}
	} else if !os.IsNotExist(readErr) {
		addIssue(StartupIssue{
			Code:    "corrupted_settings",
			Title:   "Unreadable settings.json",
			Message: fmt.Sprintf("Could not read settings.json (%v).", readErr),
			Path:    settingsPath,
		})
	}

	registryPath := filepath.Join(sysDir, "minds-registry.json")
	if data, readErr := os.ReadFile(registryPath); readErr == nil {
		var snap mind.RegistrySnapshot
		if jsonErr := json.Unmarshal(data, &snap); jsonErr != nil {
			addIssue(StartupIssue{
				Code:    "corrupted_registry",
				Title:   "Corrupted minds-registry.json",
				Message: fmt.Sprintf("Mind registry could not be parsed (%v).", jsonErr),
				Path:    registryPath,
			})
		} else {
			for _, entry := range snap.Minds {
				resolvedRoot := entry.RootDir
				if resolvedRoot != "" && !filepath.IsAbs(resolvedRoot) {
					resolvedRoot = filepath.Join(mindsDir, filepath.FromSlash(resolvedRoot))
				}
				if resolvedRoot == "" {
					continue
				}
				if mst, mErr := os.Stat(resolvedRoot); mErr != nil || !mst.IsDir() {
					addIssue(StartupIssue{
						Code:    "missing_registered_mind",
						Title:   "Registered Mind missing",
						Message: fmt.Sprintf("Registered Mind %q was not found on disk.", entry.Name),
						Path:    resolvedRoot,
					})
					continue
				}
				checkMindManifest(resolvedRoot, addIssue)
			}
		}
		if appDataDir != "" {
			legacyRegistry := filepath.Join(appDataDir, "minds-registry.json")
			if _, legErr := os.Stat(legacyRegistry); legErr == nil {
				addIssue(StartupIssue{
					Code:    "out_of_place_legacy_registry",
					Title:   "Legacy minds-registry.json in AppData",
					Message: "A duplicate legacy minds-registry.json remains in AppData alongside Minds/.braindump/minds-registry.json.",
					Path:    legacyRegistry,
				})
			}
		}
	} else if !os.IsNotExist(readErr) {
		addIssue(StartupIssue{
			Code:    "corrupted_registry",
			Title:   "Unreadable minds-registry.json",
			Message: fmt.Sprintf("Could not read minds-registry.json (%v).", readErr),
			Path:    registryPath,
		})
	}

	// Check for non-hidden subdirectories in DefaultMindsDir that are not valid Minds.
	entries, readErr := os.ReadDir(mindsDir)
	if readErr != nil {
		return
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		candidate := filepath.Join(mindsDir, entry.Name())
		manifestPath := filepath.Join(candidate, ".braindump", "mind.json")
		if _, statErr := os.Stat(manifestPath); os.IsNotExist(statErr) {
			addIssue(StartupIssue{
				Code:    "out_of_place_dir",
				Title:   "Out-of-place folder in Minds directory",
				Message: fmt.Sprintf("Folder %q is inside the Minds directory but has no .braindump/mind.json.", entry.Name()),
				Path:    candidate,
			})
		}
	}
}

func checkSecretStoreValid(ctx context.Context, store ports.SecretStore, secretsPath string, addIssue func(StartupIssue)) {
	if store == nil {
		return
	}
	if _, err := os.Stat(secretsPath); os.IsNotExist(err) {
		return
	}
	_, err := store.GetSecret(ctx, "__startup_health_probe__")
	if err == nil || errors.Is(err, ports.ErrSecretNotFound) {
		return
	}
	addIssue(StartupIssue{
		Code:    "corrupted_secrets",
		Title:   "Corrupted secrets file",
		Message: fmt.Sprintf("Secrets store could not be decrypted or parsed (%v).", err),
		Path:    secretsPath,
	})
}

func checkJSONFileValid(filePath, code, title string, addIssue func(StartupIssue)) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		addIssue(StartupIssue{
			Code:    code,
			Title:   title,
			Message: fmt.Sprintf("Could not read file (%v).", err),
			Path:    filePath,
		})
		return
	}
	var raw any
	if jsonErr := json.Unmarshal(data, &raw); jsonErr != nil {
		addIssue(StartupIssue{
			Code:    code,
			Title:   title,
			Message: fmt.Sprintf("File contains invalid JSON (%v).", jsonErr),
			Path:    filePath,
		})
	}
}

func checkMindManifest(mindRoot string, addIssue func(StartupIssue)) {
	manifestPath := filepath.Join(mindRoot, ".braindump", "mind.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		addIssue(StartupIssue{
			Code:    "missing_mind_manifest",
			Title:   "Missing Mind manifest",
			Message: fmt.Sprintf("Mind at %q is missing .braindump/mind.json.", filepath.Base(mindRoot)),
			Path:    manifestPath,
		})
		return
	}
	var m mind.Manifest
	if jsonErr := json.Unmarshal(data, &m); jsonErr != nil {
		addIssue(StartupIssue{
			Code:    "corrupted_mind_manifest",
			Title:   "Corrupted Mind manifest",
			Message: fmt.Sprintf("Mind manifest %q has invalid JSON (%v).", filepath.Base(mindRoot), jsonErr),
			Path:    manifestPath,
		})
		return
	}
	if valErr := m.Validate(); valErr != nil {
		addIssue(StartupIssue{
			Code:    "corrupted_mind_manifest",
			Title:   "Invalid Mind manifest",
			Message: fmt.Sprintf("Mind manifest %q failed validation (%v).", filepath.Base(mindRoot), valErr),
			Path:    manifestPath,
		})
	}
}

func checkEventsLockbox(ctx context.Context, mindRoot string, addIssue func(StartupIssue)) {
	eventsDir := filepath.Join(mindRoot, "events")
	entries, err := os.ReadDir(eventsDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if entry.IsDir() || !eventFilenamePattern.MatchString(name) {
			addIssue(StartupIssue{
				Code:    "out_of_place_event_file",
				Title:   "Unexpected item in events/ folder",
				Message: fmt.Sprintf("Item %q inside events/ does not match the expected YYYY-MM-DDTHH-mm-ss.md format.", name),
				Path:    filepath.Join(eventsDir, name),
			})
		}
	}
}
