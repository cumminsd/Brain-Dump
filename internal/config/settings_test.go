package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAppSettingsStore_LoadSaveAndUpdate(t *testing.T) {
	t.Parallel()
	appDir := t.TempDir()
	store := NewAppSettingsStore(appDir)

	// Missing settings.json returns zero value without error.
	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load() on empty dir failed: %v", err)
	}
	if got.SemanticModelID != "" || got.WhisperModelID != "" || got.Preferences != nil {
		t.Fatalf("expected empty AppSettings, got %+v", got)
	}

	updated, err := store.Update(func(s *AppSettings) {
		s.SemanticModelID = "all-MiniLM-L6-v2"
		s.WhisperModelID = "base.en"
		s.LastPDFExportDir = "/home/user/Documents"
		s.Preferences = &UIPreferences{
			EventTimeRounding:   15,
			TimeFormat:          "12h",
			NoteEventsSortOrder: "newest",
			DailyNoteSortOrder:  "oldest",
			EventCardMaxLines:   20,
			ShowLineNumbers:     true,
			ThemeMode:           "dark",
			LinkColor:           "#61afef",
			FontSizes: UIFontSizes{
				Tabs:      12,
				Document:  15,
				CodeBlock: 13,
				System:    13,
				StatusBar: 11,
			},
			ExternalAppOverrides: map[string]string{
				"powerpoint": `C:\Program Files\LibreOffice\program\simpress.exe`,
			},
		}
	})
	if err != nil {
		t.Fatalf("Update() failed: %v", err)
	}
	if updated.SemanticModelID != "all-MiniLM-L6-v2" || updated.WhisperModelID != "base.en" {
		t.Fatalf("unexpected updated settings: %+v", updated)
	}

	reloaded, err := NewAppSettingsStore(appDir).Load()
	if err != nil {
		t.Fatalf("reloaded Load() failed: %v", err)
	}
	if reloaded.SemanticModelID != "all-MiniLM-L6-v2" ||
		reloaded.WhisperModelID != "base.en" ||
		reloaded.LastPDFExportDir != "/home/user/Documents" ||
		reloaded.Preferences == nil ||
		reloaded.Preferences.EventTimeRounding != 15 ||
		!reloaded.Preferences.ShowLineNumbers ||
		reloaded.Preferences.ExternalAppOverrides["powerpoint"] != `C:\Program Files\LibreOffice\program\simpress.exe` {
		t.Fatalf("unexpected reloaded settings: %+v", reloaded)
	}
}

func TestAppSettingsStore_MigratesLegacyActiveTxtFiles(t *testing.T) {
	t.Parallel()
	appDir := t.TempDir()
	modelsDir := filepath.Join(appDir, "models")
	whisperDir := filepath.Join(modelsDir, "whisper")
	if err := os.MkdirAll(whisperDir, 0o750); err != nil {
		t.Fatal(err)
	}
	semActive := filepath.Join(modelsDir, "active.txt")
	whActive := filepath.Join(whisperDir, "active.txt")
	if err := os.WriteFile(semActive, []byte("bge-small-en-v1.5\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(whActive, []byte("small.en\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	store := NewAppSettingsStore(appDir)
	migrated, err := store.MigrateLegacyActiveModels(modelsDir)
	if err != nil {
		t.Fatalf("MigrateLegacyActiveModels failed: %v", err)
	}
	if migrated.SemanticModelID != "bge-small-en-v1.5" || migrated.WhisperModelID != "small.en" {
		t.Fatalf("unexpected migrated IDs: %+v", migrated)
	}
	if _, err := os.Stat(semActive); !os.IsNotExist(err) {
		t.Fatalf("expected legacy %s to be removed after migration, err=%v", semActive, err)
	}
	if _, err := os.Stat(whActive); !os.IsNotExist(err) {
		t.Fatalf("expected legacy %s to be removed after migration, err=%v", whActive, err)
	}
}

func TestMigrateSettingsIfMissing_AndSanitizeHostPaths(t *testing.T) {
	t.Parallel()
	legacyDir := t.TempDir()
	targetDir := t.TempDir()
	validDir := t.TempDir()
	validExe := filepath.Join(t.TempDir(), "custom-viewer")
	if err := os.WriteFile(validExe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	legacyStore := NewAppSettingsStore(legacyDir)
	if _, err := legacyStore.Update(func(s *AppSettings) {
		s.SemanticModelID = "bge-small-en-v1.5"
		s.LastPDFExportDir = "/nonexistent/legacy/pdf/dir"
		s.Preferences = &UIPreferences{
			ExternalAppOverrides: map[string]string{
				"images": validExe,
				"pdfs":   "/nonexistent/legacy/pdf-viewer",
			},
		}
	}); err != nil {
		t.Fatal(err)
	}

	if err := MigrateSettingsIfMissing(legacyDir, targetDir); err != nil {
		t.Fatalf("MigrateSettingsIfMissing: %v", err)
	}
	targetStore := NewAppSettingsStore(targetDir)
	loaded, err := targetStore.Load()
	if err != nil {
		t.Fatalf("Load migrated target: %v", err)
	}
	if loaded.SemanticModelID != "bge-small-en-v1.5" {
		t.Fatalf("expected migrated SemanticModelID, got %+v", loaded)
	}

	sanitized := SanitizeAppSettingsHostPaths(loaded)
	if sanitized.LastPDFExportDir != "" {
		t.Fatalf("expected nonexistent LastPDFExportDir cleared, got %q", sanitized.LastPDFExportDir)
	}
	if sanitized.Preferences.ExternalAppOverrides["images"] != validExe {
		t.Fatalf("expected existing override kept, got %+v", sanitized.Preferences.ExternalAppOverrides)
	}
	if _, ok := sanitized.Preferences.ExternalAppOverrides["pdfs"]; ok {
		t.Fatalf("expected nonexistent override removed, got %+v", sanitized.Preferences.ExternalAppOverrides)
	}

	// Valid LastPDFExportDir is preserved.
	loaded.LastPDFExportDir = validDir
	if got := SanitizeAppSettingsHostPaths(loaded); got.LastPDFExportDir != validDir {
		t.Fatalf("expected valid LastPDFExportDir %q preserved, got %q", validDir, got.LastPDFExportDir)
	}
}

func TestAppSettingsStore_AIProfilesAndThemeMode(t *testing.T) {
	t.Parallel()
	appDir := t.TempDir()
	store := NewAppSettingsStore(appDir)

	updated, err := store.Update(func(s *AppSettings) {
		s.ThemeMode = "light"
		s.AIProfiles = []AIProfile{
			{
				ID:       "gemini-work",
				Name:     "Work Gemini",
				Provider: "gemini",
				Model:    "gemini-2.5-pro",
			},
			{
				ID:       "gemini-personal",
				Name:     "Personal Gemini",
				Provider: "gemini",
				Model:    "gemini-3.5-flash-lite",
			},
		}
	})
	if err != nil {
		t.Fatalf("Update() failed: %v", err)
	}
	if updated.ThemeMode != "light" || len(updated.AIProfiles) != 2 {
		t.Fatalf("unexpected updated settings: %+v", updated)
	}

	reloaded, err := NewAppSettingsStore(appDir).Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if reloaded.ThemeMode != "light" || len(reloaded.AIProfiles) != 2 || reloaded.AIProfiles[1].Name != "Personal Gemini" {
		t.Fatalf("unexpected reloaded settings: %+v", reloaded)
	}
}
