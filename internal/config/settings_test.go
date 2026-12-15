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
