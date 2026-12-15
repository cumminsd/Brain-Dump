package localfs_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/ports"
)

func newFS(t *testing.T) (ports.MindFS, string) {
	t.Helper()
	root := t.TempDir()
	fs, err := localfs.NewSandboxedMindFS(root)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	canonical, _ := filepath.EvalSymlinks(root)
	return fs, canonical
}

func TestNewSandboxedMindFS_Validation(t *testing.T) {
	t.Parallel()

	if _, err := localfs.NewSandboxedMindFS("   "); err == nil {
		t.Fatal("expected error for blank root")
	}

	// A root that cannot host .braindump/tmp (a regular file) must fail fast.
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := localfs.NewSandboxedMindFS(file); err == nil {
		t.Fatal("expected error when root is a file")
	}
}

func TestSandboxedMindFS_WriteReadRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs, _ := newFS(t)

	if err := fs.WriteFileAtomic(ctx, "Notes/a.md", []byte("hello"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	got, err := fs.ReadFile(ctx, "Notes/a.md")
	if err != nil || string(got) != "hello" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := fs.ReadFile(ctx, "Notes/missing.md"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("got %v, want ErrFileNotFound", err)
	}
	if _, err := fs.ReadFile(ctx, "../etc/passwd"); !errors.Is(err, ports.ErrPathOutsideMind) {
		t.Fatalf("got %v, want ErrPathOutsideMind", err)
	}
}

func TestSandboxedMindFS_EventsLockbox(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs, _ := newFS(t)

	if err := fs.WriteFileAtomic(ctx, "events/2026-01-01T00-00-00.md", []byte("e"), ports.WriteScopeUser); !errors.Is(err, ports.ErrProtectedEventsDir) {
		t.Fatalf("user write: got %v, want ErrProtectedEventsDir", err)
	}
	if err := fs.WriteFileAtomic(ctx, "events/2026-01-01T00-00-00.md", []byte("e"), ports.WriteScopeEventEngine); err != nil {
		t.Fatalf("engine write: %v", err)
	}
}

func TestSandboxedMindFS_OpenReader(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs, _ := newFS(t)
	if err := fs.WriteFileAtomic(ctx, "a.bin", []byte("stream-me"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	r, err := fs.OpenReader(ctx, "a.bin")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, _ := io.ReadAll(r)
	if string(got) != "stream-me" {
		t.Fatalf("got %q", got)
	}

	if _, err := fs.OpenReader(ctx, "nope.bin"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("got %v, want ErrFileNotFound", err)
	}
	if _, err := fs.OpenReader(ctx, "/abs"); !errors.Is(err, ports.ErrPathOutsideMind) {
		t.Fatalf("got %v, want ErrPathOutsideMind", err)
	}
}

func TestSandboxedMindFS_RenameAndRemove(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs, _ := newFS(t)
	if err := fs.WriteFileAtomic(ctx, "a.md", []byte("x"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	if err := fs.Rename(ctx, "a.md", "sub/b.md", ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.ReadFile(ctx, "a.md"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("old path still readable: %v", err)
	}
	if err := fs.Rename(ctx, "ghost.md", "c.md", ports.WriteScopeUser); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("got %v, want ErrFileNotFound", err)
	}
	if err := fs.Rename(ctx, "sub/b.md", "events/x.md", ports.WriteScopeUser); !errors.Is(err, ports.ErrProtectedEventsDir) {
		t.Fatalf("got %v, want ErrProtectedEventsDir", err)
	}
	if err := fs.Rename(ctx, "../x.md", "y.md", ports.WriteScopeUser); !errors.Is(err, ports.ErrPathOutsideMind) {
		t.Fatalf("got %v, want ErrPathOutsideMind", err)
	}
	if err := fs.Rename(ctx, "sub/b.md", "../y.md", ports.WriteScopeUser); !errors.Is(err, ports.ErrPathOutsideMind) {
		t.Fatalf("got %v, want ErrPathOutsideMind", err)
	}

	if err := fs.Remove(ctx, "sub/b.md", ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fs.Remove(ctx, "sub/b.md", ports.WriteScopeUser); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("got %v, want ErrFileNotFound", err)
	}
	if err := fs.Remove(ctx, "events/x.md", ports.WriteScopeUser); !errors.Is(err, ports.ErrProtectedEventsDir) {
		t.Fatalf("got %v, want ErrProtectedEventsDir", err)
	}
}

func TestSandboxedMindFS_ListFilesExcludesBraindumpAndSymlinks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs, root := newFS(t)

	if err := fs.WriteFileAtomic(ctx, "Notes/a.md", []byte("a"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".braindump", "index.sqlite"), []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.md")
	_ = os.WriteFile(outside, []byte("o"), 0o600)
	_ = os.Symlink(outside, filepath.Join(root, "Notes", "link.md"))

	entries, err := fs.ListFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].RelPath != "Notes/a.md" || entries[0].SizeBytes != 1 {
		t.Fatalf("unexpected entries: %+v", entries)
	}
}

func TestSandboxedMindFS_SymlinkEscapeRejected(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs, root := newFS(t)

	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.md")
	if err := os.WriteFile(secret, []byte("top secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "leak.md")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "events"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "events"), filepath.Join(root, "alias")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	assertOutside := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Fatalf("%s: got %v, want ErrPathOutsideMind", name, err)
		}
	}

	_, err := fs.ReadFile(ctx, "escape/secret.md")
	assertOutside("read via dir symlink", err)
	_, err = fs.ReadFile(ctx, "leak.md")
	assertOutside("read via file symlink", err)
	_, err = fs.OpenReader(ctx, "leak.md")
	assertOutside("open reader via file symlink", err)
	assertOutside("write via dir symlink", fs.WriteFileAtomic(ctx, "escape/new.md", []byte("x"), ports.WriteScopeUser))
	assertOutside("write via events alias", fs.WriteFileAtomic(ctx, "alias/e.md", []byte("x"), ports.WriteScopeUser))
	assertOutside("rename source", fs.Rename(ctx, "leak.md", "stolen.md", ports.WriteScopeUser))
	assertOutside("rename dest", fs.Rename(ctx, "escape/secret.md", "stolen.md", ports.WriteScopeUser))
	assertOutside("remove", fs.Remove(ctx, "escape/secret.md", ports.WriteScopeUser))

	if _, err := os.Stat(secret); err != nil {
		t.Fatalf("outside file was disturbed: %v", err)
	}
}

func TestNewSandboxedMindFS_CanonicalizesSymlinkedRoot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "mind-link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	fs, err := localfs.NewSandboxedMindFS(link)
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "a.md", []byte("ok"), ports.WriteScopeUser); err != nil {
		t.Fatalf("write through symlinked root should work: %v", err)
	}
	if _, err := os.Stat(filepath.Join(real, "a.md")); err != nil {
		t.Fatalf("file not written under physical root: %v", err)
	}
}

func TestNewSandboxedMindFS_DoesNotCreateTmpDirEagerly(t *testing.T) {
	t.Parallel()
	nonMindDir := t.TempDir()
	if _, err := localfs.NewSandboxedMindFS(nonMindDir); err != nil {
		t.Fatalf("NewSandboxedMindFS: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(nonMindDir, ".braindump")); !os.IsNotExist(statErr) {
		t.Fatalf("expected .braindump not to be created eagerly on non-Mind dir, got statErr=%v", statErr)
	}
}

func TestSandboxedMindFS_CreateDir(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cases := []struct {
		name    string
		dir     string
		scope   ports.WriteScope
		wantErr error
	}{
		{name: "user nested dir", dir: "Notes/Projects/Alpha", scope: ports.WriteScopeUser},
		{name: "user rejects events root", dir: "events", scope: ports.WriteScopeUser, wantErr: ports.ErrProtectedEventsDir},
		{name: "user rejects events subdir", dir: "events/2026", scope: ports.WriteScopeUser, wantErr: ports.ErrProtectedEventsDir},
		{name: "event engine allows events subdir", dir: "events/2026", scope: ports.WriteScopeEventEngine},
		{name: "user rejects .braindump", dir: ".braindump/custom", scope: ports.WriteScopeUser, wantErr: ports.ErrProtectedSystemDir},
		{name: "event engine rejects .braindump", dir: ".braindump/custom", scope: ports.WriteScopeEventEngine, wantErr: ports.ErrProtectedSystemDir},
		{name: "system allows .braindump", dir: ".braindump/custom", scope: ports.WriteScopeSystem},
		{name: "rejects parent traversal", dir: "../outside", scope: ports.WriteScopeUser, wantErr: ports.ErrPathOutsideMind},
		{name: "rejects absolute path", dir: "/tmp/outside", scope: ports.WriteScopeUser, wantErr: ports.ErrPathOutsideMind},
		{name: "rejects empty path", dir: "   ", scope: ports.WriteScopeUser, wantErr: ports.ErrPathOutsideMind},
		{name: "rejects dot path", dir: ".", scope: ports.WriteScopeUser, wantErr: ports.ErrPathOutsideMind},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fs, root := newFS(t)
			err := fs.CreateDir(ctx, tc.dir, tc.scope)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("CreateDir(%q, %v): got %v, want %v", tc.dir, tc.scope, err, tc.wantErr)
			}
			if tc.wantErr == nil {
				info, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(tc.dir)))
				if statErr != nil || !info.IsDir() {
					t.Fatalf("expected directory %q to exist on disk (err=%v)", tc.dir, statErr)
				}
			}
		})
	}

	t.Run("rejects symlink escape", func(t *testing.T) {
		t.Parallel()
		fs, root := newFS(t)
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
			t.Skipf("symlinks unsupported: %v", err)
		}
		err := fs.CreateDir(ctx, "escape/sub", ports.WriteScopeUser)
		if !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Fatalf("got %v, want ErrPathOutsideMind", err)
		}
		if _, statErr := os.Stat(filepath.Join(outside, "sub")); !os.IsNotExist(statErr) {
			t.Fatalf("outside directory should not have been created (err=%v)", statErr)
		}
	})
}

func TestSandboxedMindFS_RemoveDir(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cases := []struct {
		name    string
		setup   func(t *testing.T, fs ports.MindFS)
		dir     string
		scope   ports.WriteScope
		wantErr error
	}{
		{
			name: "removes existing user dir and contents",
			setup: func(t *testing.T, fs ports.MindFS) {
				if err := fs.WriteFileAtomic(ctx, "Archive/2026/a.md", []byte("x"), ports.WriteScopeUser); err != nil {
					t.Fatal(err)
				}
			},
			dir:   "Archive/2026",
			scope: ports.WriteScopeUser,
		},
		{
			name:    "missing dir returns ErrFileNotFound",
			dir:     "Archive/missing",
			scope:   ports.WriteScopeUser,
			wantErr: ports.ErrFileNotFound,
		},
		{
			name: "user rejects events dir",
			setup: func(t *testing.T, fs ports.MindFS) {
				if err := fs.CreateDir(ctx, "events/sub", ports.WriteScopeEventEngine); err != nil {
					t.Fatal(err)
				}
			},
			dir:     "events/sub",
			scope:   ports.WriteScopeUser,
			wantErr: ports.ErrProtectedEventsDir,
		},
		{
			name: "event engine removes events subdir",
			setup: func(t *testing.T, fs ports.MindFS) {
				if err := fs.CreateDir(ctx, "events/sub", ports.WriteScopeEventEngine); err != nil {
					t.Fatal(err)
				}
			},
			dir:   "events/sub",
			scope: ports.WriteScopeEventEngine,
		},
		{
			name:    "user rejects .braindump",
			dir:     ".braindump/tmp",
			scope:   ports.WriteScopeUser,
			wantErr: ports.ErrProtectedSystemDir,
		},
		{
			name:    "event engine rejects .braindump",
			dir:     ".braindump/tmp",
			scope:   ports.WriteScopeEventEngine,
			wantErr: ports.ErrProtectedSystemDir,
		},
		{
			name:    "rejects parent traversal",
			dir:     "../outside",
			scope:   ports.WriteScopeUser,
			wantErr: ports.ErrPathOutsideMind,
		},
		{
			name:    "rejects absolute path",
			dir:     "/tmp/outside",
			scope:   ports.WriteScopeUser,
			wantErr: ports.ErrPathOutsideMind,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fs, root := newFS(t)
			if tc.setup != nil {
				tc.setup(t, fs)
			}
			err := fs.RemoveDir(ctx, tc.dir, tc.scope)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("RemoveDir(%q, %v): got %v, want %v", tc.dir, tc.scope, err, tc.wantErr)
			}
			if tc.wantErr == nil {
				if _, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(tc.dir))); !os.IsNotExist(statErr) {
					t.Fatalf("expected directory %q to be removed (err=%v)", tc.dir, statErr)
				}
			}
		})
	}

	t.Run("rejects symlink escape", func(t *testing.T) {
		t.Parallel()
		fs, root := newFS(t)
		outside := t.TempDir()
		outsideSub := filepath.Join(outside, "victim")
		if err := os.MkdirAll(outsideSub, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
			t.Skipf("symlinks unsupported: %v", err)
		}
		err := fs.RemoveDir(ctx, "escape/victim", ports.WriteScopeUser)
		if !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Fatalf("got %v, want ErrPathOutsideMind", err)
		}
		if _, statErr := os.Stat(outsideSub); statErr != nil {
			t.Fatalf("outside directory was disturbed: %v", statErr)
		}
	})
}

func TestSandboxedMindFS_ListDirs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs, root := newFS(t)

	for _, dir := range []string{"Notes", "Notes/Work", "Projects/Alpha"} {
		if err := fs.CreateDir(ctx, dir, ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
	}
	if err := fs.CreateDir(ctx, "events", ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}
	if err := fs.CreateDir(ctx, ".braindump/cache/bookmarks", ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}

	outside := t.TempDir()
	_ = os.Symlink(outside, filepath.Join(root, "escape-dir"))

	dirs, err := fs.ListDirs(ctx)
	if err != nil {
		t.Fatalf("ListDirs: %v", err)
	}

	got := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		got[d] = true
	}

	wantPresent := []string{"Notes", "Notes/Work", "Projects", "Projects/Alpha", "events"}
	for _, w := range wantPresent {
		if !got[w] {
			t.Errorf("expected %q in ListDirs output, got %v", w, dirs)
		}
	}
	wantAbsent := []string{".braindump", ".braindump/tmp", ".braindump/cache", ".braindump/cache/bookmarks", "escape-dir"}
	for _, a := range wantAbsent {
		if got[a] {
			t.Errorf("did not expect %q in ListDirs output, got %v", a, dirs)
		}
	}
}

func TestSandboxedMindFS_ListCacheFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	rawFS, err := localfs.NewSandboxedMindFS(root)
	if err != nil {
		t.Fatal(err)
	}
	fs, ok := rawFS.(*localfs.SandboxedMindFS)
	if !ok {
		t.Fatalf("expected *localfs.SandboxedMindFS, got %T", rawFS)
	}

	// Missing directory returns empty slice without error.
	missing, err := fs.ListCacheFiles(ctx, ".braindump/sync-base")
	if err != nil {
		t.Fatalf("ListCacheFiles missing dir: %v", err)
	}
	if len(missing) != 0 {
		t.Fatalf("expected 0 entries for missing dir, got %v", missing)
	}

	if err := fs.WriteCacheFile(ctx, ".braindump/sync-base/abc123", []byte("data1"), ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteCacheFile(ctx, ".braindump/sync-base/def456", []byte("data2"), ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}

	files, err := fs.ListCacheFiles(ctx, ".braindump/sync-base")
	if err != nil {
		t.Fatalf("ListCacheFiles: %v", err)
	}
	if len(files) != 2 || files[0] != "abc123" || files[1] != "def456" {
		t.Fatalf("expected [abc123 def456], got %v", files)
	}

	// Rejects paths outside .braindump/
	if _, err := fs.ListCacheFiles(ctx, "notes"); err == nil {
		t.Fatal("expected error for non-.braindump path")
	}
}

func TestSandboxedMindFS_ListFilesSkipsOfficeLockFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	fs, err := localfs.NewSandboxedMindFS(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "assets/powerpoint/Deck.pptx", []byte("pptx"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "assets/powerpoint/~$Deck.pptx", []byte("lock"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, "assets/word/.~lock.Doc.docx#", []byte("lock"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	entries, err := fs.ListFiles(ctx)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(entries) != 1 || entries[0].RelPath != "assets/powerpoint/Deck.pptx" {
		t.Fatalf("expected only Deck.pptx, got %+v", entries)
	}
}
