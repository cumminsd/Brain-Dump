package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/darin/braindump/internal/fsutil"
)

// SettingsFileName is the unified device-local settings file inside AppDataDir.
const SettingsFileName = "settings.json"

// UIFontSizes mirrors the frontend per-surface font size preferences.
type UIFontSizes struct {
	Tabs      int `json:"tabs"`
	Document  int `json:"document"`
	CodeBlock int `json:"codeBlock"`
	System    int `json:"system"`
	StatusBar int `json:"statusBar"`
}

// UIPreferences stores device-local editor, appearance, and event UI preferences.
type UIPreferences struct {
	EventTimeRounding    int               `json:"eventTimeRounding"`
	TimeFormat           string            `json:"timeFormat"`
	NoteEventsSortOrder  string            `json:"noteEventsSortOrder"`
	DailyNoteSortOrder   string            `json:"dailyNoteSortOrder"`
	EventCardMaxLines    int               `json:"eventCardMaxLines"`
	ShowLineNumbers      bool              `json:"showLineNumbers"`
	ThemeMode            string            `json:"themeMode"`
	LinkColor            string            `json:"linkColor"`
	FontSizes            UIFontSizes       `json:"fontSizes"`
	ExternalAppOverrides map[string]string `json:"externalAppOverrides,omitempty"`
}

// AIProfile stores a named global AI provider configuration (e.g. "Work Gemini", "Personal Claude").
// Secrets (API keys) are stored separately in SecretStore keyed by profile ID.
type AIProfile struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Provider       string `json:"provider"`
	Endpoint       string `json:"endpoint"`
	Model          string `json:"model"`
	HasSavedAPIKey bool   `json:"hasSavedApiKey,omitempty"`
}

// AppSettings stores all device-local application configuration in <AppDataDir>/settings.json,
// keeping downloadable model caches (models/) free of configuration files and keeping dev/release
// builds aligned.
type AppSettings struct {
	SemanticModelID  string         `json:"semanticModelId,omitempty"`
	WhisperModelID   string         `json:"whisperModelId,omitempty"`
	LastPDFExportDir string         `json:"lastPdfExportDir,omitempty"`
	ThemeMode        string         `json:"themeMode,omitempty"`
	AIProfiles       []AIProfile    `json:"aiProfiles,omitempty"`
	Preferences      *UIPreferences `json:"preferences,omitempty"`
}

// AppSettingsStore provides thread-safe atomic persistence for AppSettings.
type AppSettingsStore struct {
	mu   sync.Mutex
	path string
}

// NewAppSettingsStore constructs a store backed by <appDataDir>/settings.json.
func NewAppSettingsStore(appDataDir string) *AppSettingsStore {
	cleanDir := strings.TrimSpace(appDataDir)
	path := ""
	if cleanDir != "" {
		path = filepath.Join(cleanDir, SettingsFileName)
	}
	return &AppSettingsStore{path: path}
}

// Load reads AppSettings from disk, returning zero AppSettings if settings.json does not exist yet.
func (s *AppSettingsStore) Load() (AppSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

// Update atomically reads, mutates, and writes AppSettings under lock.
func (s *AppSettingsStore) Update(fn func(*AppSettings)) (AppSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.loadLocked()
	if err != nil {
		return AppSettings{}, err
	}
	if fn != nil {
		fn(&cur)
	}
	if err := s.saveLocked(cur); err != nil {
		return AppSettings{}, err
	}
	return cur, nil
}

// MigrateLegacyActiveModels imports legacy models/active.txt and models/whisper/active.txt
// into settings.json (removing the legacy files once migrated).
func (s *AppSettingsStore) MigrateLegacyActiveModels(modelsDir string) (AppSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cur, err := s.loadLocked()
	if err != nil {
		return AppSettings{}, err
	}
	if strings.TrimSpace(modelsDir) == "" {
		return cur, nil
	}

	changed := false
	semLegacy := filepath.Join(modelsDir, "active.txt")
	if raw, rErr := os.ReadFile(semLegacy); rErr == nil {
		id := strings.TrimSpace(string(raw))
		if cur.SemanticModelID == "" && id != "" {
			cur.SemanticModelID = id
			changed = true
		}
		_ = os.Remove(semLegacy)
	}

	whLegacy := filepath.Join(modelsDir, "whisper", "active.txt")
	if raw, rErr := os.ReadFile(whLegacy); rErr == nil {
		id := strings.TrimSpace(string(raw))
		if cur.WhisperModelID == "" && id != "" {
			cur.WhisperModelID = id
			changed = true
		}
		_ = os.Remove(whLegacy)
	}

	if changed {
		if err := s.saveLocked(cur); err != nil {
			return AppSettings{}, err
		}
	}
	return cur, nil
}

func (s *AppSettingsStore) loadLocked() (AppSettings, error) {
	if s.path == "" {
		return AppSettings{}, nil
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return AppSettings{}, nil
		}
		return AppSettings{}, fmt.Errorf("read %s: %w", s.path, err)
	}
	var out AppSettings
	if err := json.Unmarshal(raw, &out); err != nil {
		return AppSettings{}, fmt.Errorf("decode %s: %w", s.path, err)
	}
	return out, nil
}

func (s *AppSettingsStore) saveLocked(cfg AppSettings) error {
	if s.path == "" {
		return nil
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create settings dir %s: %w", dir, err)
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", s.path, err)
	}
	raw = append(raw, '\n')

	tmp, err := os.CreateTemp(dir, ".settings-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp settings file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		return fmt.Errorf("write temp settings file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync temp settings file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close temp settings file: %w", err)
	}
	if err := fsutil.RenameWithRetry(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace %s: %w", s.path, err)
	}
	return nil
}

// MigrateSettingsIfMissing copies <legacyDir>/settings.json into <targetDir>/settings.json
// when the target file does not exist yet.
func MigrateSettingsIfMissing(legacyDir, targetDir string) error {
	cleanLegacy := strings.TrimSpace(legacyDir)
	cleanTarget := strings.TrimSpace(targetDir)
	if cleanLegacy == "" || cleanTarget == "" || filepath.Clean(cleanLegacy) == filepath.Clean(cleanTarget) {
		return nil
	}
	targetPath := filepath.Join(cleanTarget, SettingsFileName)
	if _, err := os.Stat(targetPath); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	legacyPath := filepath.Join(cleanLegacy, SettingsFileName)
	if _, err := os.Stat(legacyPath); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	loaded, err := NewAppSettingsStore(cleanLegacy).Load()
	if err != nil {
		return err
	}
	return NewAppSettingsStore(cleanTarget).saveLocked(loaded)
}

// SanitizeExternalAppOverrides removes machine-specific external app overrides that do not exist on this host.
func SanitizeExternalAppOverrides(overrides map[string]string) map[string]string {
	if len(overrides) == 0 {
		return nil
	}
	filtered := make(map[string]string, len(overrides))
	for k, appPath := range overrides {
		trimmed := strings.TrimSpace(appPath)
		if trimmed == "" {
			continue
		}
		if _, err := os.Stat(trimmed); err == nil {
			filtered[k] = trimmed
			continue
		}
		if _, err := exec.LookPath(trimmed); err == nil {
			filtered[k] = trimmed
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	return filtered
}

// SanitizeAppSettingsHostPaths clears machine-specific paths that do not exist on the
// current host so restored backups fall back gracefully to defaults.
func SanitizeAppSettingsHostPaths(s AppSettings) AppSettings {
	if cleanDir := strings.TrimSpace(s.LastPDFExportDir); cleanDir != "" {
		if st, err := os.Stat(cleanDir); err != nil || !st.IsDir() {
			s.LastPDFExportDir = ""
		}
	}
	if s.Preferences != nil && len(s.Preferences.ExternalAppOverrides) > 0 {
		prefsCopy := *s.Preferences
		prefsCopy.ExternalAppOverrides = SanitizeExternalAppOverrides(s.Preferences.ExternalAppOverrides)
		s.Preferences = &prefsCopy
	}
	return s
}
