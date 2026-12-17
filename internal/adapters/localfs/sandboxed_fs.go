package localfs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/darin/braindump/internal/adapters/pathguard"
	"github.com/darin/braindump/internal/fsutil"
	"github.com/darin/braindump/internal/ports"
)

// SandboxedMindFS confines all filesystem operations inside a single Mind root
// and writes files via temp-file + fsync + atomic rename.
type SandboxedMindFS struct {
	rootDir string
	tmpDir  string
}

// NewSandboxedMindFS initializes a confined MindFS rooted at the symlink-resolved mindRootDir.
func NewSandboxedMindFS(mindRootDir string) (ports.MindFS, error) {
	if strings.TrimSpace(mindRootDir) == "" {
		return nil, errors.New("mindRootDir must not be empty")
	}
	absRoot, err := filepath.Abs(mindRootDir)
	if err != nil {
		return nil, fmt.Errorf("resolve Mind root: %w", err)
	}
	if err := os.MkdirAll(absRoot, 0o750); err != nil {
		return nil, fmt.Errorf("create Mind root dir: %w", err)
	}
	canonicalRoot, err := pathguard.CanonicalRoot(absRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve Mind root: %w", err)
	}
	return &SandboxedMindFS{
		rootDir: canonicalRoot,
		tmpDir:  filepath.Join(canonicalRoot, ".braindump", "tmp"),
	}, nil
}

func (m *SandboxedMindFS) resolveTarget(relPath string, scope ports.WriteScope, isMutating bool) (string, string, error) {
	cleanRel, err := ports.NormalizeMindPath(relPath, scope, isMutating)
	if err != nil {
		return "", "", err
	}
	absTarget, err := pathguard.Resolve(m.rootDir, cleanRel)
	if err != nil {
		return "", "", err
	}
	return cleanRel, absTarget, nil
}

func (m *SandboxedMindFS) OpenReader(_ context.Context, relPath string) (io.ReadCloser, error) {
	_, absTarget, err := m.resolveTarget(relPath, ports.WriteScopeUser, false)
	if err != nil {
		return nil, err
	}
	f, err := fsutil.OpenWithRetry(absTarget)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ports.ErrFileNotFound
		}
		return nil, err
	}
	return f, nil
}

func (m *SandboxedMindFS) ReadFile(_ context.Context, relPath string) ([]byte, error) {
	_, absTarget, err := m.resolveTarget(relPath, ports.WriteScopeUser, false)
	if err != nil {
		return nil, err
	}
	data, err := fsutil.ReadFileWithRetry(absTarget)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ports.ErrFileNotFound
		}
		return nil, err
	}
	return data, nil
}

// Stat returns file metadata (ModTime, SizeBytes) for a single Mind-relative path without walking the tree.
func (m *SandboxedMindFS) Stat(_ context.Context, relPath string) (ports.FileEntry, error) {
	clean, absTarget, err := m.resolveTarget(relPath, ports.WriteScopeUser, false)
	if err != nil {
		return ports.FileEntry{}, err
	}
	info, err := os.Lstat(absTarget)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ports.FileEntry{}, ports.ErrFileNotFound
		}
		return ports.FileEntry{}, err
	}
	if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return ports.FileEntry{}, ports.ErrFileNotFound
	}
	return ports.FileEntry{
		RelPath:   clean,
		SizeBytes: info.Size(),
		ModTime:   info.ModTime().UTC(),
	}, nil
}

func (m *SandboxedMindFS) WriteFileAtomic(_ context.Context, relPath string, data []byte, scope ports.WriteScope) error {
	return m.writeFileAtomic(relPath, data, scope, true)
}

// WriteCacheFile writes a recoverable cache file atomically via temp+rename without fsync.
func (m *SandboxedMindFS) WriteCacheFile(_ context.Context, relPath string, data []byte, scope ports.WriteScope) error {
	return m.writeFileAtomic(relPath, data, scope, false)
}

func (m *SandboxedMindFS) writeFileAtomic(relPath string, data []byte, scope ports.WriteScope, syncFile bool) error {
	_, absTarget, err := m.resolveTarget(relPath, scope, true)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(absTarget), 0o750); err != nil {
		return fmt.Errorf("mkdir parent: %w", err)
	}
	if err := os.MkdirAll(m.tmpDir, 0o750); err != nil {
		return fmt.Errorf("mkdir tmp: %w", err)
	}

	var randBuf [16]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return fmt.Errorf("generate staging name: %w", err)
	}
	tmpPath := filepath.Join(m.tmpDir, hex.EncodeToString(randBuf[:])+".tmp")

	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return fmt.Errorf("open staging file: %w", err)
	}

	cleanup := func() {
		_ = os.Remove(tmpPath)
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		cleanup()
		return fmt.Errorf("write staging file: %w", err)
	}
	if syncFile {
		if err := f.Sync(); err != nil {
			_ = f.Close()
			cleanup()
			return fmt.Errorf("fsync staging file: %w", err)
		}
	}
	if err := f.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close staging file: %w", err)
	}
	if err := fsutil.RenameWithRetry(tmpPath, absTarget); err != nil {
		cleanup()
		return fmt.Errorf("atomic rename: %w", err)
	}
	return nil
}

func (m *SandboxedMindFS) Rename(_ context.Context, oldRelPath, newRelPath string, scope ports.WriteScope) error {
	oldScope := scope
	if strings.HasPrefix(strings.ReplaceAll(strings.TrimSpace(oldRelPath), "\\", "/"), ".braindump/trash/") {
		oldScope = ports.WriteScopeSystem
	}
	_, absOld, err := m.resolveTarget(oldRelPath, oldScope, true)
	if err != nil {
		return err
	}
	_, absNew, err := m.resolveTarget(newRelPath, scope, true)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(absNew), 0o750); err != nil {
		return err
	}
	if err := fsutil.RenameWithRetry(absOld, absNew); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ports.ErrFileNotFound
		}
		return err
	}
	return nil
}

func (m *SandboxedMindFS) Remove(_ context.Context, relPath string, scope ports.WriteScope) error {
	_, absTarget, err := m.resolveTarget(relPath, scope, true)
	if err != nil {
		return err
	}
	if err := fsutil.RemoveWithRetry(absTarget); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ports.ErrFileNotFound
		}
		return err
	}
	return nil
}

func (m *SandboxedMindFS) ListFiles(_ context.Context) ([]ports.FileEntry, error) {
	var entries []ports.FileEntry
	err := filepath.WalkDir(m.rootDir, func(absPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if absPath == m.rootDir {
			return nil
		}
		rel, err := filepath.Rel(m.rootDir, absPath)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		if slashRel == ".braindump" || strings.HasPrefix(slashRel, ".braindump/") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return nil // symlinks are never Mind content
		}
		if ports.IsTransientLockFile(slashRel) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entries = append(entries, ports.FileEntry{
			RelPath:   slashRel,
			SizeBytes: info.Size(),
			ModTime:   info.ModTime(),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// ListCacheFiles lists immediate regular file names under a .braindump/ cache subdirectory in O(1) ReadDir.
func (m *SandboxedMindFS) ListCacheFiles(_ context.Context, relDir string) ([]string, error) {
	clean, absDir, err := m.resolveTarget(relDir, ports.WriteScopeSystem, true)
	if err != nil {
		return nil, err
	}
	if clean != ".braindump" && !strings.HasPrefix(clean, ".braindump/") {
		return nil, fmt.Errorf("ListCacheFiles requires a .braindump/ path, got %q", clean)
	}
	dirEntries, err := os.ReadDir(absDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	names := make([]string, 0, len(dirEntries))
	for _, de := range dirEntries {
		if de.IsDir() || de.Type()&fs.ModeSymlink != 0 {
			continue
		}
		names = append(names, de.Name())
	}
	return names, nil
}

func (m *SandboxedMindFS) CreateDir(_ context.Context, relDir string, scope ports.WriteScope) error {
	_, absTarget, err := m.resolveTarget(relDir, scope, true)
	if err != nil {
		return err
	}
	return os.MkdirAll(absTarget, 0o750)
}

func (m *SandboxedMindFS) RemoveDir(_ context.Context, relDir string, scope ports.WriteScope) error {
	_, absTarget, err := m.resolveTarget(relDir, scope, true)
	if err != nil {
		return err
	}
	if _, err := os.Stat(absTarget); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ports.ErrFileNotFound
		}
		return err
	}
	return os.RemoveAll(absTarget)
}

func (m *SandboxedMindFS) ListDirs(_ context.Context) ([]string, error) {
	var dirs []string
	err := filepath.WalkDir(m.rootDir, func(absPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if absPath == m.rootDir || !d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(m.rootDir, absPath)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		if slashRel == ".braindump" || strings.HasPrefix(slashRel, ".braindump/") {
			return filepath.SkipDir
		}
		dirs = append(dirs, slashRel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return dirs, nil
}
