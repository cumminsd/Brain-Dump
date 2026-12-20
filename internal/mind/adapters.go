package mind

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/darin/braindump/internal/fsutil"
)

// OSDirScaffolder creates Mind directory trees and lists Mind roots on the host OS filesystem.
type OSDirScaffolder struct{}

func NewOSDirScaffolder() DirScaffolder {
	return OSDirScaffolder{}
}

func (OSDirScaffolder) EnsureDirs(rootDir string, relDirs []string) error {
	if err := os.MkdirAll(rootDir, 0o750); err != nil {
		return fmt.Errorf("mkdir Mind root: %w", err)
	}
	for _, rel := range relDirs {
		clean := path.Clean(strings.ReplaceAll(rel, "\\", "/"))
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			return fmt.Errorf("invalid scaffold directory %q", rel)
		}
		target := filepath.Join(rootDir, filepath.FromSlash(clean))
		if err := os.MkdirAll(target, 0o750); err != nil {
			return fmt.Errorf("mkdir %s: %w", clean, err)
		}
	}
	return nil
}

func (OSDirScaffolder) ListSubdirs(parentDir string) ([]string, error) {
	entries, err := os.ReadDir(parentDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			out = append(out, filepath.Join(parentDir, entry.Name()))
		}
	}
	sort.Strings(out)
	return out, nil
}

// FileRegistryStore persists minds-registry.json atomically.
type FileRegistryStore struct {
	mu           sync.Mutex
	filePath     string
	baseMindsDir string
}

func NewFileRegistryStore(appDataDir string) (RegistryStore, error) {
	return NewConsolidatedFileRegistryStore(appDataDir, "")
}

// NewConsolidatedFileRegistryStore persists minds-registry.json inside registryDir and
// normalizes Mind RootDir paths inside baseMindsDir as relative paths for portable backups.
func NewConsolidatedFileRegistryStore(registryDir, baseMindsDir string) (RegistryStore, error) {
	if strings.TrimSpace(registryDir) == "" {
		return nil, errors.New("registryDir must not be empty")
	}
	if err := os.MkdirAll(registryDir, 0o750); err != nil {
		return nil, fmt.Errorf("create registry directory: %w", err)
	}
	cleanBase := strings.TrimSpace(baseMindsDir)
	if cleanBase != "" {
		cleanBase = filepath.Clean(cleanBase)
	}
	return &FileRegistryStore{
		filePath:     filepath.Join(registryDir, "minds-registry.json"),
		baseMindsDir: cleanBase,
	}, nil
}

// MigrateRegistryIfMissing copies <legacyDir>/minds-registry.json into <targetDir>/minds-registry.json
// when the target file does not exist yet.
func MigrateRegistryIfMissing(legacyDir, targetDir string) error {
	cleanLegacy := strings.TrimSpace(legacyDir)
	cleanTarget := strings.TrimSpace(targetDir)
	if cleanLegacy == "" || cleanTarget == "" || filepath.Clean(cleanLegacy) == filepath.Clean(cleanTarget) {
		return nil
	}
	targetPath := filepath.Join(cleanTarget, "minds-registry.json")
	if _, err := os.Stat(targetPath); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	legacyPath := filepath.Join(cleanLegacy, "minds-registry.json")
	if _, err := os.Stat(legacyPath); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	legacyStore, err := NewFileRegistryStore(cleanLegacy)
	if err != nil {
		return err
	}
	snap, err := legacyStore.Load(context.Background())
	if err != nil {
		return err
	}
	targetStore, err := NewFileRegistryStore(cleanTarget)
	if err != nil {
		return err
	}
	return targetStore.Save(context.Background(), snap)
}

func (s *FileRegistryStore) Load(_ context.Context) (RegistrySnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RegistrySnapshot{}, nil
		}
		return RegistrySnapshot{}, err
	}
	var snap RegistrySnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return RegistrySnapshot{}, fmt.Errorf("corrupt Mind registry: %w", err)
	}
	if s.baseMindsDir != "" {
		snap.ActiveRootDir = resolveFromBaseDir(s.baseMindsDir, snap.ActiveRootDir)
		for i := range snap.Minds {
			snap.Minds[i].RootDir = resolveFromBaseDir(s.baseMindsDir, snap.Minds[i].RootDir)
		}
	}
	return snap, nil
}

func (s *FileRegistryStore) Save(_ context.Context, snap RegistrySnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	toSave := snap
	if s.baseMindsDir != "" {
		toSave.ActiveRootDir = relativizeToBaseDir(s.baseMindsDir, snap.ActiveRootDir)
		if len(snap.Minds) > 0 {
			toSave.Minds = make([]RegistryEntry, len(snap.Minds))
			copy(toSave.Minds, snap.Minds)
			for i := range toSave.Minds {
				toSave.Minds[i].RootDir = relativizeToBaseDir(s.baseMindsDir, toSave.Minds[i].RootDir)
			}
		}
	}

	encoded, err := json.MarshalIndent(toSave, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')

	tmp := s.filePath + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	if _, err := f.Write(encoded); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return fsutil.RenameWithRetry(tmp, s.filePath)
}

func relativizeToBaseDir(baseDir, p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" || baseDir == "" {
		return trimmed
	}
	clean := filepath.Clean(trimmed)
	rel, err := filepath.Rel(baseDir, clean)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return clean
	}
	return rel
}

func resolveFromBaseDir(baseDir, p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" || baseDir == "" || filepath.IsAbs(trimmed) {
		return trimmed
	}
	return filepath.Clean(filepath.Join(baseDir, trimmed))
}
