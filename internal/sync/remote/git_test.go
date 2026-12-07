package remote

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

func initBareRepo(t *testing.T) string {
	t.Helper()
	bareDir := filepath.Join(t.TempDir(), "remote.git")
	if _, err := git.PlainInit(bareDir, true); err != nil {
		t.Fatalf("git.PlainInit(bare) failed: %v", err)
	}
	return bareDir
}

func TestNewGitSyncAdapter_FailFast(t *testing.T) {
	bareDir := initBareRepo(t)
	localDir := filepath.Join(t.TempDir(), "local")

	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	tests := []struct {
		name      string
		localDir  string
		remoteURL string
		branch    string
		clock     ports.Clock
	}{
		{"empty localRepoDir", "", bareDir, "main", clock},
		{"empty remoteURL", localDir, "", "main", clock},
		{"empty branch", localDir, bareDir, "", clock},
		{"nil clock", localDir, bareDir, "main", nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			adapter, err := NewGitSyncAdapter(tc.localDir, tc.remoteURL, tc.branch, nil, tc.clock)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if adapter != nil {
				t.Fatalf("expected nil adapter on error")
			}
		})
	}
}

func TestGitSyncAdapter_ImplementsRemoteStore(t *testing.T) {
	bareDir := initBareRepo(t)
	localDir := filepath.Join(t.TempDir(), "local")

	adapter, err := NewGitSyncAdapter(localDir, bareDir, "main", nil, testkit.NewFixedClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("NewGitSyncAdapter failed: %v", err)
	}

	var _ RemoteStore = adapter
}

func TestGitSyncAdapter_ObjectLifecycleAndExclusions(t *testing.T) {
	ctx := context.Background()
	bareDir := initBareRepo(t)
	localDir := filepath.Join(t.TempDir(), "local")

	adapter, err := NewGitSyncAdapter(localDir, bareDir, "main", nil, testkit.NewFixedClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("NewGitSyncAdapter failed: %v", err)
	}

	notePath := "notes/meeting.md"
	noteData := []byte("# Meeting Notes\nAction items.")

	if err := adapter.PutObject(ctx, notePath, noteData); err != nil {
		t.Fatalf("PutObject failed: %v", err)
	}

	exists, err := adapter.ObjectExists(ctx, notePath)
	if err != nil {
		t.Fatalf("ObjectExists failed: %v", err)
	}
	if !exists {
		t.Fatalf("expected %s to exist", notePath)
	}

	got, err := adapter.GetObject(ctx, notePath)
	if err != nil {
		t.Fatalf("GetObject failed: %v", err)
	}
	if !bytes.Equal(got, noteData) {
		t.Fatalf("GetObject mismatch: got %q, want %q", got, noteData)
	}

	// Excluded paths must never be stored or committed.
	excludedPaths := []string{
		".braindump/trash/deleted.md",
		".braindump/index.sqlite",
	}
	for _, p := range excludedPaths {
		if err := adapter.PutObject(ctx, p, []byte("secret-local-only")); err != nil {
			t.Fatalf("PutObject(%s) failed: %v", p, err)
		}
		ex, err := adapter.ObjectExists(ctx, p)
		if err != nil {
			t.Fatalf("ObjectExists(%s) failed: %v", p, err)
		}
		if ex {
			t.Fatalf("expected excluded path %s not to exist", p)
		}
	}

	// Even if excluded files exist on disk in localDir, PutManifestCAS must exclude them.
	if err := os.MkdirAll(filepath.Join(localDir, ".braindump", "trash"), 0o755); err != nil {
		t.Fatalf("mkdir trash failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localDir, ".braindump", "trash", "stray.md"), []byte("trash"), 0o644); err != nil {
		t.Fatalf("write stray trash failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localDir, ".braindump", "index.sqlite"), []byte("sqlite"), 0o644); err != nil {
		t.Fatalf("write stray sqlite failed: %v", err)
	}

	now := time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)
	m := RemoteManifest{
		Version:   1,
		UpdatedAt: now,
		Files: map[string]RemoteFileEntry{
			notePath: {
				ObjectKey: notePath,
				SHA256:    "abc",
				SizeBytes: int64(len(noteData)),
				UpdatedAt: now,
			},
			".braindump/trash/stray.md": {
				ObjectKey: ".braindump/trash/stray.md",
				SHA256:    "def",
				SizeBytes: 5,
				UpdatedAt: now,
			},
			".braindump/index.sqlite": {
				ObjectKey: ".braindump/index.sqlite",
				SHA256:    "ghi",
				SizeBytes: 6,
				UpdatedAt: now,
			},
		},
	}

	etag, err := adapter.PutManifestCAS(ctx, m, "")
	if err != nil {
		t.Fatalf("PutManifestCAS failed: %v", err)
	}
	if etag == "" {
		t.Fatalf("expected non-empty commit hash etag")
	}

	// Verify committed tree in bare repo does not contain excluded files.
	bareRepo, err := git.PlainOpen(bareDir)
	if err != nil {
		t.Fatalf("open bare repo failed: %v", err)
	}
	ref, err := bareRepo.Reference(plumbing.NewBranchReferenceName("main"), true)
	if err != nil {
		t.Fatalf("get main ref failed: %v", err)
	}
	commit, err := bareRepo.CommitObject(ref.Hash())
	if err != nil {
		t.Fatalf("get commit failed: %v", err)
	}
	tree, err := commit.Tree()
	if err != nil {
		t.Fatalf("get tree failed: %v", err)
	}
	if _, err := tree.File(notePath); err != nil {
		t.Fatalf("expected %s in git tree: %v", notePath, err)
	}
	if _, err := tree.File("manifest.json"); err != nil {
		t.Fatalf("expected manifest.json in git tree: %v", err)
	}
	for _, p := range []string{".braindump/trash/stray.md", ".braindump/index.sqlite"} {
		if _, err := tree.File(p); err == nil {
			t.Fatalf("excluded path %s must not be in git tree", p)
		}
	}

	// DeleteObject removes a file.
	if err := adapter.DeleteObject(ctx, notePath); err != nil {
		t.Fatalf("DeleteObject failed: %v", err)
	}
	ex, err := adapter.ObjectExists(ctx, notePath)
	if err != nil {
		t.Fatalf("ObjectExists after delete failed: %v", err)
	}
	if ex {
		t.Fatalf("expected %s not to exist after DeleteObject", notePath)
	}
}

func TestGitSyncAdapter_ManifestCAS_PushPullAndDeletes(t *testing.T) {
	ctx := context.Background()
	bareDir := initBareRepo(t)
	localA := filepath.Join(t.TempDir(), "clientA")
	localB := filepath.Join(t.TempDir(), "clientB")

	clientA, err := NewGitSyncAdapter(localA, bareDir, "main", nil, testkit.NewFixedClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("NewGitSyncAdapter A failed: %v", err)
	}
	clientB, err := NewGitSyncAdapter(localB, bareDir, "main", nil, testkit.NewFixedClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("NewGitSyncAdapter B failed: %v", err)
	}

	// Empty remote returns empty manifest + "" + nil
	m0, etag0, err := clientB.GetManifest(ctx)
	if err != nil {
		t.Fatalf("GetManifest on empty remote failed: %v", err)
	}
	if etag0 != "" || m0.Version != 0 || len(m0.Files) != 0 {
		t.Fatalf("expected empty manifest, got %+v etag=%q", m0, etag0)
	}

	// Client A writes two files and pushes manifest v1.
	alphaData := []byte("# Alpha")
	betaData := []byte("# Beta")
	if err := clientA.PutObject(ctx, "notes/alpha.md", alphaData); err != nil {
		t.Fatalf("PutObject alpha failed: %v", err)
	}
	if err := clientA.PutObject(ctx, "notes/beta.md", betaData); err != nil {
		t.Fatalf("PutObject beta failed: %v", err)
	}

	now := time.Date(2026, 11, 29, 15, 0, 0, 0, time.UTC)
	m1 := RemoteManifest{
		Version:   1,
		UpdatedAt: now,
		Files: map[string]RemoteFileEntry{
			"notes/alpha.md": {ObjectKey: "notes/alpha.md", SHA256: "a1", SizeBytes: int64(len(alphaData)), UpdatedAt: now},
			"notes/beta.md":  {ObjectKey: "notes/beta.md", SHA256: "b1", SizeBytes: int64(len(betaData)), UpdatedAt: now},
		},
	}

	etag1, err := clientA.PutManifestCAS(ctx, m1, "")
	if err != nil {
		t.Fatalf("PutManifestCAS v1 failed: %v", err)
	}
	if etag1 == "" {
		t.Fatalf("expected non-empty etag1")
	}

	// Client B pulls manifest and reads alpha.md.
	gotM1, gotEtag1, err := clientB.GetManifest(ctx)
	if err != nil {
		t.Fatalf("Client B GetManifest failed: %v", err)
	}
	if gotEtag1 != etag1 || gotM1.Version != 1 {
		t.Fatalf("expected v1 etag %q, got v%d etag %q", etag1, gotM1.Version, gotEtag1)
	}
	gotAlpha, err := clientB.GetObject(ctx, "notes/alpha.md")
	if err != nil {
		t.Fatalf("Client B GetObject alpha failed: %v", err)
	}
	if !bytes.Equal(gotAlpha, alphaData) {
		t.Fatalf("Client B alpha mismatch: got %q, want %q", gotAlpha, alphaData)
	}

	// Client B updates alpha and marks beta Deleted: true.
	alphaV2 := []byte("# Alpha v2")
	if err := clientB.PutObject(ctx, "notes/alpha.md", alphaV2); err != nil {
		t.Fatalf("Client B PutObject alphaV2 failed: %v", err)
	}
	m2 := RemoteManifest{
		Version:   2,
		UpdatedAt: now.Add(time.Minute),
		Files: map[string]RemoteFileEntry{
			"notes/alpha.md": {ObjectKey: "notes/alpha.md", SHA256: "a2", SizeBytes: int64(len(alphaV2)), UpdatedAt: now.Add(time.Minute)},
			"notes/beta.md":  {ObjectKey: "notes/beta.md", SHA256: "b1", SizeBytes: int64(len(betaData)), UpdatedAt: now.Add(time.Minute), Deleted: true},
		},
	}
	etag2, err := clientB.PutManifestCAS(ctx, m2, gotEtag1)
	if err != nil {
		t.Fatalf("Client B PutManifestCAS v2 failed: %v", err)
	}
	if etag2 == "" || etag2 == etag1 {
		t.Fatalf("expected distinct etag2, got %q", etag2)
	}

	// Verify beta.md is deleted on Client B and in the remote git tree.
	exBetaB, err := clientB.ObjectExists(ctx, "notes/beta.md")
	if err != nil {
		t.Fatalf("Client B ObjectExists beta failed: %v", err)
	}
	if exBetaB {
		t.Fatalf("expected notes/beta.md to be deleted on Client B")
	}

	// Client A tries to push with stale etag1 -> must fail with ErrManifestConflict.
	if _, err := clientA.PutManifestCAS(ctx, m2, etag1); !errors.Is(err, ErrManifestConflict) {
		t.Fatalf("expected ErrManifestConflict for stale etag1, got %v", err)
	}

	// Client A pulls v2 -> beta.md is removed from Client A as well.
	gotM2, gotEtag2, err := clientA.GetManifest(ctx)
	if err != nil {
		t.Fatalf("Client A GetManifest v2 failed: %v", err)
	}
	if gotEtag2 != etag2 || gotM2.Version != 2 {
		t.Fatalf("expected v2 etag %q, got v%d etag %q", etag2, gotM2.Version, gotEtag2)
	}
	exBetaA, err := clientA.ObjectExists(ctx, "notes/beta.md")
	if err != nil {
		t.Fatalf("Client A ObjectExists beta failed: %v", err)
	}
	if exBetaA {
		t.Fatalf("expected notes/beta.md to be deleted on Client A after pull")
	}

	// Re-opening an existing localRepoDir works cleanly.
	clientBReopened, err := NewGitSyncAdapter(localB, bareDir, "main", nil, testkit.NewFixedClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("reopen NewGitSyncAdapter B failed: %v", err)
	}
	reopenedM2, reopenedEtag2, err := clientBReopened.GetManifest(ctx)
	if err != nil {
		t.Fatalf("reopened GetManifest failed: %v", err)
	}
	if reopenedEtag2 != etag2 || reopenedM2.Version != 2 {
		t.Fatalf("expected v2 etag %q on reopen, got v%d etag %q", etag2, reopenedM2.Version, reopenedEtag2)
	}
}
