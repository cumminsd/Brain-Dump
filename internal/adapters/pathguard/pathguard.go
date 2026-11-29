// Package pathguard confines OS paths to a canonical Mind root, rejecting symlinks
// that could escape the root or alias the guarded events/ lockbox.
package pathguard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/darin/braindump/internal/ports"
)

// CanonicalRoot returns the absolute, symlink-free physical path of an existing root directory.
func CanonicalRoot(rootDir string) (string, error) {
	if strings.TrimSpace(rootDir) == "" {
		return "", errors.New("root directory must not be empty")
	}
	abs, err := filepath.Abs(rootDir)
	if err != nil {
		return "", fmt.Errorf("resolve root: %w", err)
	}
	canonical, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("canonicalize root: %w", err)
	}
	return canonical, nil
}

// Resolve joins a normalized slash-separated relative path onto canonicalRoot and verifies
// that no existing component is a symlink and that the nearest existing ancestor physically
// resolves inside canonicalRoot. The target itself need not exist.
func Resolve(canonicalRoot, cleanRel string) (string, error) {
	current := canonicalRoot
	for _, part := range strings.Split(cleanRel, "/") {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				break // remaining components cannot exist yet
			}
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", ports.ErrPathOutsideMind
		}
	}

	target := filepath.Join(canonicalRoot, filepath.FromSlash(cleanRel))
	if err := verifyPhysicalInside(canonicalRoot, target); err != nil {
		return "", err
	}
	return target, nil
}

// verifyPhysicalInside resolves the nearest existing ancestor of target and checks it.
func verifyPhysicalInside(canonicalRoot, target string) error {
	ancestor := target
	for {
		if _, err := os.Lstat(ancestor); err == nil {
			break
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return ports.ErrPathOutsideMind
		}
		ancestor = parent
	}
	physical, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return ports.ErrPathOutsideMind
	}
	rel, err := filepath.Rel(canonicalRoot, physical)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ports.ErrPathOutsideMind
	}
	return nil
}
