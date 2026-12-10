package mind_test

import (
	"context"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/darin/braindump/internal/mind"
)

// MemoryDirScaffolder implements DirScaffolder in memory for pure unit tests.
type MemoryDirScaffolder struct {
	mu   sync.RWMutex
	dirs map[string]map[string]bool
}

func NewMemoryDirScaffolder() *MemoryDirScaffolder {
	return &MemoryDirScaffolder{
		dirs: make(map[string]map[string]bool),
	}
}

func (m *MemoryDirScaffolder) EnsureDirs(rootDir string, relDirs []string) error {
	cleanRoot := filepath.Clean(rootDir)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dirs[cleanRoot] == nil {
		m.dirs[cleanRoot] = make(map[string]bool)
	}
	for _, rel := range relDirs {
		clean := path.Clean(strings.ReplaceAll(rel, "\\", "/"))
		m.dirs[cleanRoot][clean] = true
	}
	return nil
}

func (m *MemoryDirScaffolder) ListSubdirs(parentDir string) ([]string, error) {
	cleanParent := filepath.Clean(parentDir)
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []string
	for root := range m.dirs {
		if filepath.Dir(root) == cleanParent {
			out = append(out, root)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (m *MemoryDirScaffolder) HasDir(rootDir, relDir string) bool {
	cleanRoot := filepath.Clean(rootDir)
	cleanRel := path.Clean(strings.ReplaceAll(relDir, "\\", "/"))
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.dirs[cleanRoot][cleanRel]
}

// MemoryRegistryStore implements RegistryStore in memory for unit tests.
type MemoryRegistryStore struct {
	mu   sync.RWMutex
	snap mind.RegistrySnapshot
}

func NewMemoryRegistryStore() *MemoryRegistryStore {
	return &MemoryRegistryStore{}
}

func (m *MemoryRegistryStore) Load(_ context.Context) (mind.RegistrySnapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := mind.RegistrySnapshot{
		ActiveRootDir: m.snap.ActiveRootDir,
		MindsDir:      m.snap.MindsDir,
		Minds:         make([]mind.RegistryEntry, len(m.snap.Minds)),
	}
	copy(cp.Minds, m.snap.Minds)
	return cp, nil
}

func (m *MemoryRegistryStore) Save(_ context.Context, snap mind.RegistrySnapshot) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snap.ActiveRootDir = snap.ActiveRootDir
	m.snap.MindsDir = snap.MindsDir
	m.snap.Minds = make([]mind.RegistryEntry, len(snap.Minds))
	copy(m.snap.Minds, snap.Minds)
	return nil
}
