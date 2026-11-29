package pathguard_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/darin/braindump/internal/adapters/pathguard"
	"github.com/darin/braindump/internal/ports"
)

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval symlinks: %v", err)
	}
	return root
}

func TestCanonicalRoot(t *testing.T) {
	t.Parallel()

	t.Run("rejects blank root", func(t *testing.T) {
		t.Parallel()
		if _, err := pathguard.CanonicalRoot("  "); err == nil {
			t.Fatal("expected error for blank root")
		}
	})

	t.Run("rejects missing root", func(t *testing.T) {
		t.Parallel()
		if _, err := pathguard.CanonicalRoot(filepath.Join(t.TempDir(), "missing")); err == nil {
			t.Fatal("expected error for missing root")
		}
	})

	t.Run("resolves symlinked root to physical path", func(t *testing.T) {
		t.Parallel()
		real := canonicalTempDir(t)
		link := filepath.Join(canonicalTempDir(t), "link")
		if err := os.Symlink(real, link); err != nil {
			t.Skipf("symlinks unsupported: %v", err)
		}
		got, err := pathguard.CanonicalRoot(link)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != real {
			t.Fatalf("got %q, want %q", got, real)
		}
	})
}

func TestResolve(t *testing.T) {
	t.Parallel()

	t.Run("allows existing and not-yet-existing paths", func(t *testing.T) {
		t.Parallel()
		root := canonicalTempDir(t)
		if err := os.MkdirAll(filepath.Join(root, "Notes"), 0o750); err != nil {
			t.Fatal(err)
		}
		got, err := pathguard.Resolve(root, "Notes/new/deep.md")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if want := filepath.Join(root, "Notes", "new", "deep.md"); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("rejects symlinked directory escaping root", func(t *testing.T) {
		t.Parallel()
		root := canonicalTempDir(t)
		outside := canonicalTempDir(t)
		if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
			t.Skipf("symlinks unsupported: %v", err)
		}
		if _, err := pathguard.Resolve(root, "escape/secret.md"); !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Fatalf("got %v, want ErrPathOutsideMind", err)
		}
	})

	t.Run("rejects symlinked file", func(t *testing.T) {
		t.Parallel()
		root := canonicalTempDir(t)
		outside := filepath.Join(canonicalTempDir(t), "target.md")
		if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(root, "link.md")); err != nil {
			t.Skipf("symlinks unsupported: %v", err)
		}
		if _, err := pathguard.Resolve(root, "link.md"); !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Fatalf("got %v, want ErrPathOutsideMind", err)
		}
	})

	t.Run("rejects symlink aliasing events lockbox", func(t *testing.T) {
		t.Parallel()
		root := canonicalTempDir(t)
		if err := os.MkdirAll(filepath.Join(root, "events"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(root, "events"), filepath.Join(root, "alias")); err != nil {
			t.Skipf("symlinks unsupported: %v", err)
		}
		if _, err := pathguard.Resolve(root, "alias/2026-01-01T00-00-00.md"); !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Fatalf("got %v, want ErrPathOutsideMind", err)
		}
	})

	t.Run("rejects dangling symlink", func(t *testing.T) {
		t.Parallel()
		root := canonicalTempDir(t)
		if err := os.Symlink(filepath.Join(root, "nowhere"), filepath.Join(root, "dangling")); err != nil {
			t.Skipf("symlinks unsupported: %v", err)
		}
		if _, err := pathguard.Resolve(root, "dangling"); !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Fatalf("got %v, want ErrPathOutsideMind", err)
		}
	})
}
