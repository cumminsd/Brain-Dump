package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/darin/braindump/internal/ports"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

// GitSyncAdapter implements RemoteStore over a git repository using go-git.
type GitSyncAdapter struct {
	localRepoDir string
	remoteURL    string
	branch       string
	auth         transport.AuthMethod
	clock        ports.Clock
	mu           sync.Mutex
}

// NewGitSyncAdapter constructs a GitSyncAdapter with fail-fast validation.
func NewGitSyncAdapter(localRepoDir, remoteURL, branch string, auth transport.AuthMethod, clock ports.Clock) (*GitSyncAdapter, error) {
	if strings.TrimSpace(localRepoDir) == "" {
		return nil, errors.New("remote: localRepoDir is required")
	}
	if strings.TrimSpace(remoteURL) == "" {
		return nil, errors.New("remote: remoteURL is required")
	}
	if strings.TrimSpace(branch) == "" {
		return nil, errors.New("remote: branch is required")
	}
	if clock == nil {
		return nil, errors.New("remote: clock is required")
	}
	return &GitSyncAdapter{
		localRepoDir: localRepoDir,
		remoteURL:    remoteURL,
		branch:       branch,
		auth:         auth,
		clock:        clock,
	}, nil
}

func (a *GitSyncAdapter) openOrCloneRepo(ctx context.Context) (*git.Repository, error) {
	repo, err := git.PlainOpen(a.localRepoDir)
	if err == nil {
		return repo, nil
	}
	if !errors.Is(err, git.ErrRepositoryNotExists) {
		return nil, err
	}
	if mkErr := os.MkdirAll(a.localRepoDir, 0o750); mkErr != nil {
		return nil, mkErr
	}
	branchRef := plumbing.NewBranchReferenceName(a.branch)
	repo, cloneErr := git.PlainCloneContext(ctx, a.localRepoDir, false, &git.CloneOptions{
		URL:           a.remoteURL,
		Auth:          a.auth,
		ReferenceName: branchRef,
		SingleBranch:  true,
	})
	if cloneErr == nil {
		return repo, nil
	}
	if errors.Is(cloneErr, transport.ErrEmptyRemoteRepository) || strings.Contains(cloneErr.Error(), "couldn't find remote ref") {
		repo, initErr := git.PlainInit(a.localRepoDir, false)
		if initErr != nil {
			return nil, initErr
		}
		if _, remErr := repo.CreateRemote(&config.RemoteConfig{
			Name: "origin",
			URLs: []string{a.remoteURL},
		}); remErr != nil && !errors.Is(remErr, git.ErrRemoteExists) {
			return nil, remErr
		}
		if setRefErr := repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, branchRef)); setRefErr != nil {
			return nil, fmt.Errorf("git set HEAD reference: %w", setRefErr)
		}
		return repo, nil
	}
	return nil, cloneErr
}

func (a *GitSyncAdapter) syncRemoteBranch(ctx context.Context, repo *git.Repository) (string, error) {
	err := repo.FetchContext(ctx, &git.FetchOptions{
		RemoteName: "origin",
		Auth:       a.auth,
		Force:      true,
	})
	if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) && !errors.Is(err, transport.ErrEmptyRemoteRepository) {
		if !strings.Contains(err.Error(), "couldn't find remote ref") {
			return "", err
		}
	}

	remoteRefName := plumbing.NewRemoteReferenceName("origin", a.branch)
	remoteRef, refErr := repo.Reference(remoteRefName, true)
	if refErr != nil {
		return "", nil
	}
	wt, wtErr := repo.Worktree()
	if wtErr != nil {
		return "", wtErr
	}
	if err := wt.Checkout(&git.CheckoutOptions{
		Branch: plumbing.NewBranchReferenceName(a.branch),
		Hash:   remoteRef.Hash(),
		Create: true,
		Force:  true,
	}); err != nil {
		if resetErr := wt.Reset(&git.ResetOptions{Commit: remoteRef.Hash(), Mode: git.HardReset}); resetErr != nil {
			return "", fmt.Errorf("git checkout (%w) and reset failed: %w", err, resetErr)
		}
	}
	return remoteRef.Hash().String(), nil
}

func (a *GitSyncAdapter) resolveDiskPath(key string) (string, string, error) {
	cleaned, err := validateRemoteKey(key)
	if err != nil {
		return "", "", err
	}
	abs := filepath.Join(a.localRepoDir, filepath.FromSlash(cleaned))
	rel, relErr := filepath.Rel(filepath.Clean(a.localRepoDir), filepath.Clean(abs))
	if relErr != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", ErrInvalidRemoteKey
	}
	return cleaned, abs, nil
}

func isExcludedGitPath(cleaned string) bool {
	return cleaned == ".braindump/trash" ||
		strings.HasPrefix(cleaned, ".braindump/trash/") ||
		cleaned == ".braindump/index.sqlite" ||
		strings.HasPrefix(cleaned, ".braindump/index.sqlite-")
}

// PutObject writes a content blob into the git working tree atomically.
func (a *GitSyncAdapter) PutObject(ctx context.Context, key string, data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.openOrCloneRepo(ctx); err != nil {
		return err
	}
	cleaned, abs, err := a.resolveDiskPath(key)
	if err != nil {
		return err
	}
	if isExcludedGitPath(cleaned) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, abs)
}

// GetObject reads a content blob from the git working tree.
func (a *GitSyncAdapter) GetObject(ctx context.Context, key string) ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.openOrCloneRepo(ctx); err != nil {
		return nil, err
	}
	_, abs, err := a.resolveDiskPath(key)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrObjectNotFound
		}
		return nil, err
	}
	return data, nil
}

// DeleteObject removes a content blob from the git working tree.
func (a *GitSyncAdapter) DeleteObject(ctx context.Context, key string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.openOrCloneRepo(ctx); err != nil {
		return err
	}
	_, abs, err := a.resolveDiskPath(key)
	if err != nil {
		return err
	}
	err = os.Remove(abs)
	if err != nil && os.IsNotExist(err) {
		return nil
	}
	return err
}

// ObjectExists reports whether key exists in the git working tree.
func (a *GitSyncAdapter) ObjectExists(ctx context.Context, key string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.openOrCloneRepo(ctx); err != nil {
		return false, err
	}
	_, abs, err := a.resolveDiskPath(key)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// GetManifest fetches the remote branch and reads manifest.json + current commit hash.
func (a *GitSyncAdapter) GetManifest(ctx context.Context) (RemoteManifest, string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	repo, err := a.openOrCloneRepo(ctx)
	if err != nil {
		return RemoteManifest{}, "", err
	}
	rev, err := a.syncRemoteBranch(ctx, repo)
	if err != nil {
		return RemoteManifest{}, "", err
	}
	if rev == "" {
		return RemoteManifest{
			Files: map[string]RemoteFileEntry{},
		}, "", nil
	}
	manifestPath := filepath.Join(a.localRepoDir, "manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			return RemoteManifest{
				Files: map[string]RemoteFileEntry{},
			}, rev, nil
		}
		return RemoteManifest{}, "", err
	}
	var m RemoteManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return RemoteManifest{}, "", fmt.Errorf("decode git manifest: %w", err)
	}
	if m.Files == nil {
		m.Files = map[string]RemoteFileEntry{}
	}
	return m, rev, nil
}

// PutManifestCAS stages manifest.json and all referenced object files, commits, and pushes.
func (a *GitSyncAdapter) PutManifestCAS(ctx context.Context, manifest RemoteManifest, expectedETag string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	repo, err := a.openOrCloneRepo(ctx)
	if err != nil {
		return "", err
	}
	currentRev, err := a.syncRemoteBranch(ctx, repo)
	if err != nil {
		return "", err
	}
	if currentRev != expectedETag {
		return "", ErrManifestConflict
	}

	if manifest.Version == 0 {
		manifest.Version = 1
	}
	if manifest.Files == nil {
		manifest.Files = map[string]RemoteFileEntry{}
	}

	wt, err := repo.Worktree()
	if err != nil {
		return "", err
	}

	manifestData, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return "", err
	}
	manifestData = append(manifestData, '\n')
	if err := os.WriteFile(filepath.Join(a.localRepoDir, "manifest.json"), manifestData, 0o640); err != nil {
		return "", err
	}
	if _, err := wt.Add("manifest.json"); err != nil {
		return "", err
	}

	for rawPath, entry := range manifest.Files {
		if rawPath == ".braindump" || strings.HasPrefix(rawPath, ".braindump/") {
			continue
		}
		if _, pErr := validateRemoteKey(rawPath); pErr != nil && entry.EncryptedMeta == "" {
			continue
		}
		if entry.ObjectKey != "" {
			objRel, objAbs, objErr := a.resolveDiskPath(entry.ObjectKey)
			if objErr == nil {
				if entry.Deleted {
					_ = os.Remove(objAbs)
					_, _ = wt.Remove(objRel)
				} else if _, statErr := os.Stat(objAbs); statErr == nil {
					if _, addErr := wt.Add(objRel); addErr != nil {
						return "", addErr
					}
				}
			}
		}
	}

	when := manifest.UpdatedAt
	if when.IsZero() {
		when = a.clock.Now().UTC()
	}
	commitHash, err := wt.Commit("braindump sync", &git.CommitOptions{
		AllowEmptyCommits: true,
		Author: &object.Signature{
			Name:  "Brain Dump Sync",
			Email: "sync@braindump.local",
			When:  when,
		},
	})
	if err != nil {
		return "", err
	}

	pushRefSpec := config.RefSpec(fmt.Sprintf("%s:refs/heads/%s", plumbing.NewBranchReferenceName(a.branch), a.branch))
	if err := repo.PushContext(ctx, &git.PushOptions{
		RemoteName: "origin",
		Auth:       a.auth,
		RefSpecs:   []config.RefSpec{pushRefSpec},
	}); err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		if currentRev != "" {
			_ = wt.Reset(&git.ResetOptions{Commit: plumbing.NewHash(currentRev), Mode: git.HardReset})
		}
		if strings.Contains(err.Error(), "non-fast-forward") || strings.Contains(err.Error(), "rejected") {
			return "", ErrManifestConflict
		}
		return "", err
	}
	return commitHash.String(), nil
}
