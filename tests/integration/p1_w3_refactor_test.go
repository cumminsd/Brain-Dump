//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/refactor"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/updater"
)

func TestPhase1W3_Integration_MoveNoteAndFolderOnSandboxedMindFS(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	mindDir := t.TempDir()
	mindFS, err := localfs.NewSandboxedMindFS(mindDir)
	if err != nil {
		t.Fatalf("NewSandboxedMindFS: %v", err)
	}

	bus := testkit.NewInMemoryEventBus()
	var movedEvents []refactor.MovedEvent
	unsub := bus.Subscribe(refactor.TopicRefactorMoved, func(payload any) {
		movedEvents = append(movedEvents, payload.(refactor.MovedEvent))
	})
	defer unsub()

	svc, err := refactor.NewService(bus)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	writeMindFile(t, mindFS, "People/Sara.md", "# Sara\n\nCollaborates with [Bob](Leads/Bob.md) on [Alpha](../Projects/Project-Alpha.md).\n", ports.WriteScopeUser)
	writeMindFile(t, mindFS, "People/Leads/Bob.md", "# Bob\n\nReports to [[People/Sara|Sara]].\n", ports.WriteScopeUser)
	writeMindFile(t, mindFS, "Projects/Project-Alpha.md", "# Project Alpha\n\nOwner: [[People/Sara]]\nBio: [[Sara#Bio]]\nLead: [Bob](../People/Leads/Bob.md)\n`[[People/Sara]]`\n```\n[[People/Sara]]\n```\n", ports.WriteScopeUser)
	writeMindFile(t, mindFS, "events/2026-11-28T10-00-00.md", "---\ntype: event\nlinks:\n  - \"[[People/Sara]]\"\n  - \"[[People/Leads/Bob]]\"\n---\n\n# Architecture Sync\n\nReviewed spec with [[People/Sara]] and ![[People/Leads/Bob]].\n", ports.WriteScopeEventEngine)

	// 1. Dynamic Note-to-Note backlinks before refactoring (excludes events/ and code blocks).
	initialBacklinks, err := svc.NoteBacklinks(ctx, mindFS, "People/Sara.md")
	if err != nil {
		t.Fatalf("NoteBacklinks: %v", err)
	}
	wantInitial := []refactor.Backlink{
		{SourcePath: "People/Leads/Bob.md", LineNumber: 3, Snippet: "Reports to [[People/Sara|Sara]]."},
		{SourcePath: "Projects/Project-Alpha.md", LineNumber: 3, Snippet: "Owner: [[People/Sara]]"},
		{SourcePath: "Projects/Project-Alpha.md", LineNumber: 4, Snippet: "Bio: [[Sara#Bio]]"},
	}
	if !reflect.DeepEqual(initialBacklinks, wantInitial) {
		t.Fatalf("initial backlinks = %+v, want %+v", initialBacklinks, wantInitial)
	}

	// 2. Rename single Note People/Sara.md -> People/Sarah-Chen.md.
	if _, err := svc.MoveOrRename(ctx, mindFS, "People/Sara.md", "People/Sarah-Chen.md"); err != nil {
		t.Fatalf("MoveOrRename single note: %v", err)
	}

	// 3. Move entire directory subtree People/ -> Org/Coworkers/.
	if _, err := svc.MoveOrRename(ctx, mindFS, "People/", "Org/Coworkers/"); err != nil {
		t.Fatalf("MoveOrRename directory subtree: %v", err)
	}

	// Verify old files no longer exist on disk.
	if _, err := os.Stat(filepath.Join(mindDir, "People", "Sara.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected old Sara.md to be removed, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(mindDir, "People", "Sarah-Chen.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected old Sarah-Chen.md to be removed, err=%v", err)
	}

	// Verify moved files on disk have updated outgoing relative links.
	sarahDisk, err := os.ReadFile(filepath.Join(mindDir, "Org", "Coworkers", "Sarah-Chen.md"))
	if err != nil {
		t.Fatalf("ReadFile Sarah-Chen.md: %v", err)
	}
	wantSarah := "# Sara\n\nCollaborates with [Bob](Leads/Bob.md) on [Alpha](../../Projects/Project-Alpha.md).\n"
	if string(sarahDisk) != wantSarah {
		t.Errorf("Sarah-Chen.md = %q, want %q", string(sarahDisk), wantSarah)
	}

	alphaDisk, err := os.ReadFile(filepath.Join(mindDir, "Projects", "Project-Alpha.md"))
	if err != nil {
		t.Fatalf("ReadFile Project-Alpha.md: %v", err)
	}
	wantAlpha := "# Project Alpha\n\nOwner: [[Org/Coworkers/Sarah-Chen]]\nBio: [[Org/Coworkers/Sarah-Chen#Bio]]\nLead: [Bob](../Org/Coworkers/Leads/Bob.md)\n`[[People/Sara]]`\n```\n[[People/Sara]]\n```\n"
	if string(alphaDisk) != wantAlpha {
		t.Errorf("Project-Alpha.md =\n%s\nwant:\n%s", string(alphaDisk), wantAlpha)
	}

	eventDisk, err := os.ReadFile(filepath.Join(mindDir, "events", "2026-11-28T10-00-00.md"))
	if err != nil {
		t.Fatalf("ReadFile event: %v", err)
	}
	wantEvent := "---\ntype: event\nlinks:\n  - \"[[Org/Coworkers/Sarah-Chen]]\"\n  - \"[[Org/Coworkers/Leads/Bob]]\"\n---\n\n# Architecture Sync\n\nReviewed spec with [[Org/Coworkers/Sarah-Chen]] and ![[Org/Coworkers/Leads/Bob]].\n"
	if string(eventDisk) != wantEvent {
		t.Errorf("event =\n%s\nwant:\n%s", string(eventDisk), wantEvent)
	}

	// Verify .braindump/tmp has zero leftover staging files.
	tmpEntries, err := os.ReadDir(filepath.Join(mindDir, ".braindump", "tmp"))
	if err != nil {
		t.Fatalf("ReadDir .braindump/tmp: %v", err)
	}
	if len(tmpEntries) != 0 {
		t.Fatalf("expected 0 leftover staging files in .braindump/tmp, found %d", len(tmpEntries))
	}

	// Verify updated NoteBacklinks and zero stale backlinks.
	updatedBacklinks, err := svc.NoteBacklinks(ctx, mindFS, "Org/Coworkers/Sarah-Chen.md")
	if err != nil {
		t.Fatalf("NoteBacklinks updated: %v", err)
	}
	if len(updatedBacklinks) != 3 {
		t.Fatalf("expected 3 updated backlinks, got %+v", updatedBacklinks)
	}
	staleBacklinks, err := svc.NoteBacklinks(ctx, mindFS, "People/Sara.md")
	if err != nil {
		t.Fatalf("NoteBacklinks stale: %v", err)
	}
	if len(staleBacklinks) != 0 {
		t.Fatalf("expected 0 stale backlinks, got %+v", staleBacklinks)
	}

	// Verify guarded events/ lockbox enforced on real filesystem.
	if _, err := svc.MoveOrRename(ctx, mindFS, "events/2026-11-28T10-00-00.md", "Projects/Stolen.md"); !errors.Is(err, ports.ErrProtectedEventsDir) {
		t.Fatalf("expected ErrProtectedEventsDir moving out of events/, got %v", err)
	}
	if _, err := svc.MoveOrRename(ctx, mindFS, "Projects/Project-Alpha.md", "events/2026-11-28T11-00-00.md"); !errors.Is(err, ports.ErrProtectedEventsDir) {
		t.Fatalf("expected ErrProtectedEventsDir moving into events/, got %v", err)
	}

	if len(movedEvents) != 2 {
		t.Fatalf("expected 2 refactor.moved broadcasts, got %d", len(movedEvents))
	}
}

func TestPhase1W3_Integration_SignedGitHubReleaseHTTPAndAtomicApply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	newBinary := []byte("#!/bin/sh\necho 'Brain Dump v0.2.0 verified release'\n")
	sum := sha256.Sum256(newBinary)
	binSig := ed25519.Sign(priv, newBinary)

	var rawManifest []byte
	var manifestSigHex string

	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()

	artifactURL := srv.URL + "/releases/download/v0.2.0/braindump-linux-amd64"
	manifest := updater.ReleaseManifest{
		Version:     "v0.2.0",
		PublishedAt: "2026-11-28T14:00:00Z",
		Notes:       "Phase 1 signed release",
		Artifacts: []updater.PlatformArtifact{
			{
				OS:        "linux",
				Arch:      "amd64",
				URL:       artifactURL,
				SHA256:    hex.EncodeToString(sum[:]),
				Signature: binSig,
				SizeBytes: int64(len(newBinary)),
			},
		},
	}
	rawManifest, err = json.Marshal(manifest)
	if err != nil {
		t.Fatalf("Marshal manifest: %v", err)
	}
	manifestSigHex = hex.EncodeToString(ed25519.Sign(priv, rawManifest))

	mux.HandleFunc("/releases/latest/manifest.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(rawManifest)
	})
	mux.HandleFunc("/releases/latest/manifest.json.sig", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(manifestSigHex + "\n"))
	})
	mux.HandleFunc("/releases/download/v0.2.0/braindump-linux-amd64", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(newBinary)
	})

	rootDir := t.TempDir()
	stagingDir := filepath.Join(rootDir, "staging")
	installedBinPath := filepath.Join(rootDir, "bin", "braindump")
	if err := os.MkdirAll(filepath.Dir(installedBinPath), 0o750); err != nil {
		t.Fatalf("MkdirAll bin: %v", err)
	}
	if err := os.WriteFile(installedBinPath, []byte("old-v0.1.0"), 0o755); err != nil {
		t.Fatalf("WriteFile old binary: %v", err)
	}

	manifestClient, err := updater.NewGitHubReleaseManifestClient(
		srv.Client(),
		srv.URL+"/releases/latest/manifest.json",
		srv.URL+"/releases/latest/manifest.json.sig",
	)
	if err != nil {
		t.Fatalf("NewGitHubReleaseManifestClient: %v", err)
	}
	downloader, err := updater.NewHTTPArtifactDownloader(srv.Client(), 10<<20)
	if err != nil {
		t.Fatalf("NewHTTPArtifactDownloader: %v", err)
	}
	applier, err := updater.NewAtomicFileBinaryApplier(installedBinPath)
	if err != nil {
		t.Fatalf("NewAtomicFileBinaryApplier: %v", err)
	}

	bus := testkit.NewInMemoryEventBus()
	svc, err := updater.NewService(updater.Config{
		CurrentVersion: "v0.1.0",
		PublicKey:      pub,
		StagingDir:     stagingDir,
		TargetOS:       "linux",
		TargetArch:     "amd64",
	}, updater.Dependencies{
		ManifestClient: manifestClient,
		Downloader:     downloader,
		Applier:        applier,
		EventBus:       bus,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	stagedPath, err := svc.CheckAndStage(ctx)
	if err != nil {
		t.Fatalf("CheckAndStage: %v", err)
	}
	if stagedPath == "" {
		t.Fatalf("expected non-empty stagedPath")
	}
	if status := svc.CurrentStatus(); status.State != updater.StateReadyToApply || status.BadgeText != "⬆ Update v0.2.0 Ready" {
		t.Fatalf("unexpected ready status: %+v", status)
	}

	if err := svc.ApplyUpdate(ctx); err != nil {
		t.Fatalf("ApplyUpdate: %v", err)
	}

	replacedBytes, err := os.ReadFile(installedBinPath)
	if err != nil {
		t.Fatalf("ReadFile installedBinPath: %v", err)
	}
	if !bytes.Equal(replacedBytes, newBinary) {
		t.Fatalf("installed binary mismatch: got %q, want %q", string(replacedBytes), string(newBinary))
	}
}

func writeMindFile(t *testing.T, fs ports.MindFS, relPath, body string, scope ports.WriteScope) {
	t.Helper()
	if err := fs.WriteFileAtomic(context.Background(), relPath, []byte(body), scope); err != nil {
		t.Fatalf("WriteFileAtomic(%s): %v", relPath, err)
	}
}
