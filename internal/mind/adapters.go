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

// FileRegistryStore persists minds-registry.json atomically inside AppDataDir.
type FileRegistryStore struct {
	mu       sync.Mutex
	filePath string
}

func NewFileRegistryStore(appDataDir string) (RegistryStore, error) {
	if strings.TrimSpace(appDataDir) == "" {
		return nil, errors.New("appDataDir must not be empty")
	}
	if err := os.MkdirAll(appDataDir, 0o750); err != nil {
		return nil, fmt.Errorf("create registry directory: %w", err)
	}
	return &FileRegistryStore{
		filePath: filepath.Join(appDataDir, "minds-registry.json"),
	}, nil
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
	return snap, nil
}

func (s *FileRegistryStore) Save(_ context.Context, snap RegistrySnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	encoded, err := json.MarshalIndent(snap, "", "  ")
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
