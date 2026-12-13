package updater_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/updater"
)

type fakeManifestClient struct {
	manifest updater.SignedManifest
	err      error
}

func (f *fakeManifestClient) FetchLatestManifest(_ context.Context) (updater.SignedManifest, error) {
	return f.manifest, f.err
}

type fakeDownloader struct {
	blobs map[string][]byte
	err   error
	calls int
}

func (f *fakeDownloader) DownloadArtifact(_ context.Context, url string) ([]byte, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	b, ok := f.blobs[url]
	if !ok {
		return nil, errors.New("404 not found")
	}
	cp := make([]byte, len(b))
	copy(cp, b)
	return cp, nil
}

type fakeApplier struct {
	applied []string
	err     error
}

func (f *fakeApplier) ApplyStagedBinary(_ context.Context, stagedPath string) error {
	if f.err != nil {
		return f.err
	}
	f.applied = append(f.applied, stagedPath)
	return nil
}

func TestCompareSemVer(t *testing.T) {
	t.Parallel()
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.1.0", "v0.2.0", -1},
		{"0.2.0", "v0.1.0", 1},
		{"v0.2.0", "0.2.0", 0},
		{"v1.0.0-rc.1", "v1.0.0", -1},
		{"v1.0.0-alpha.2", "v1.0.0-alpha.10", -1},
		{"v1.2.3+build1", "v1.2.3+build2", 0},
	}
	for _, tc := range cases {
		got, err := updater.CompareSemVer(tc.a, tc.b)
		if err != nil {
			t.Fatalf("CompareSemVer(%q, %q) unexpected error: %v", tc.a, tc.b, err)
		}
		if got != tc.want {
			t.Errorf("CompareSemVer(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}

	bad := []string{"", "v1.2", "not-a-version", "v01.2.3", "v1.-1.0"}
	for _, b := range bad {
		if _, err := updater.CompareSemVer(b, "v0.1.0"); !errors.Is(err, updater.ErrInvalidVersion) {
			t.Errorf("CompareSemVer(%q): expected ErrInvalidVersion, got %v", b, err)
		}
	}
}

func TestNewService_FailFastValidation(t *testing.T) {
	t.Parallel()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	validCfg := updater.Config{
		CurrentVersion: "v0.1.0",
		PublicKey:      pub,
		StagingDir:     t.TempDir(),
		TargetOS:       "linux",
		TargetArch:     "amd64",
	}
	validDeps := updater.Dependencies{
		ManifestClient: &fakeManifestClient{},
		Downloader:     &fakeDownloader{},
		Applier:        &fakeApplier{},
		EventBus:       testkit.NewInMemoryEventBus(),
	}

	badPub := validCfg
	badPub.PublicKey = []byte("short")
	if _, err := updater.NewService(badPub, validDeps); !errors.Is(err, updater.ErrInvalidPublicKey) {
		t.Errorf("expected ErrInvalidPublicKey, got %v", err)
	}

	badVer := validCfg
	badVer.CurrentVersion = "invalid"
	if _, err := updater.NewService(badVer, validDeps); !errors.Is(err, updater.ErrInvalidVersion) {
		t.Errorf("expected ErrInvalidVersion, got %v", err)
	}

	nilBus := validDeps
	nilBus.EventBus = nil
	if _, err := updater.NewService(validCfg, nilBus); !errors.Is(err, updater.ErrInvalidConfig) {
		t.Errorf("expected ErrInvalidConfig for nil EventBus, got %v", err)
	}
}

func TestUpdater_HappyPath_CheckStageApplyAndEvents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	binaryBytes := []byte("#!/bin/sh\necho braindump v0.2.0\n")
	artifactURL := "https://github.com/darin/braindump/releases/download/v0.2.0/braindump-linux-amd64"
	signed := buildSignedManifest(t, priv, "v0.2.0", "linux", "amd64", artifactURL, binaryBytes)

	stagingDir := t.TempDir()
	bus := testkit.NewInMemoryEventBus()
	var states []updater.State
	unsub := bus.Subscribe(updater.TopicUpdateStatus, func(payload any) {
		ev := payload.(updater.StatusEvent)
		states = append(states, ev.State)
	})
	defer unsub()

	dl := &fakeDownloader{blobs: map[string][]byte{artifactURL: binaryBytes}}
	applier := &fakeApplier{}

	svc, err := updater.NewService(updater.Config{
		CurrentVersion: "v0.1.0",
		PublicKey:      pub,
		StagingDir:     stagingDir,
		TargetOS:       "linux",
		TargetArch:     "amd64",
	}, updater.Dependencies{
		ManifestClient: &fakeManifestClient{manifest: signed},
		Downloader:     dl,
		Applier:        applier,
		EventBus:       bus,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	if got := svc.CurrentStatus().State; got != updater.StateUpToDate {
		t.Fatalf("initial state = %q, want %q", got, updater.StateUpToDate)
	}

	avail, err := svc.CheckForUpdate(ctx)
	if err != nil {
		t.Fatalf("CheckForUpdate: %v", err)
	}
	if avail == nil || avail.Version != "v0.2.0" {
		t.Fatalf("unexpected AvailableUpdate: %+v", avail)
	}

	stagedPath, err := svc.StageUpdate(ctx)
	if err != nil {
		t.Fatalf("StageUpdate: %v", err)
	}

	onDisk, err := os.ReadFile(stagedPath)
	if err != nil {
		t.Fatalf("ReadFile stagedPath: %v", err)
	}
	if !bytes.Equal(onDisk, binaryBytes) {
		t.Fatalf("staged binary mismatch")
	}

	if err := svc.ApplyUpdate(ctx); err != nil {
		t.Fatalf("ApplyUpdate: %v", err)
	}
	if len(applier.applied) != 1 || applier.applied[0] != stagedPath {
		t.Fatalf("applied = %v, want [%s]", applier.applied, stagedPath)
	}

	wantStates := []updater.State{
		updater.StateChecking,
		updater.StateUpdateAvailable,
		updater.StateDownloading,
		updater.StateReadyToApply,
		updater.StateUpToDate,
	}
	if !reflect.DeepEqual(states, wantStates) {
		t.Errorf("emitted states = %v, want %v", states, wantStates)
	}
	if got := svc.CurrentStatus().CurrentVersion; got != "v0.2.0" {
		t.Errorf("CurrentVersion after ApplyUpdate = %q, want v0.2.0", got)
	}
}

func TestUpdater_SecurityGuards_RejectMissingInvalidTamperedOrDowngraded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	_, attackerPriv, _ := ed25519.GenerateKey(rand.Reader)

	binaryBytes := []byte("verified-binary-payload-v0.2.0")
	artifactURL := "https://releases.example.com/v0.2.0/braindump"

	t.Run("missing manifest signature", func(t *testing.T) {
		signed := buildSignedManifest(t, priv, "v0.2.0", "linux", "amd64", artifactURL, binaryBytes)
		signed.Signature = nil
		svc := newTestUpdater(t, "v0.1.0", pub, signed, binaryBytes, artifactURL)
		if _, err := svc.CheckAndStage(ctx); !errors.Is(err, updater.ErrMissingSignature) {
			t.Fatalf("expected ErrMissingSignature, got %v", err)
		}
		if svc.CurrentStatus().State != updater.StateError {
			t.Fatalf("expected StateError, got %q", svc.CurrentStatus().State)
		}
	})

	t.Run("manifest signed by wrong key", func(t *testing.T) {
		signed := buildSignedManifest(t, attackerPriv, "v0.2.0", "linux", "amd64", artifactURL, binaryBytes)
		svc := newTestUpdater(t, "v0.1.0", pub, signed, binaryBytes, artifactURL)
		if _, err := svc.CheckAndStage(ctx); !errors.Is(err, updater.ErrInvalidSignature) {
			t.Fatalf("expected ErrInvalidSignature, got %v", err)
		}
	})

	t.Run("version downgrade rejected", func(t *testing.T) {
		signed := buildSignedManifest(t, priv, "v0.1.5", "linux", "amd64", artifactURL, binaryBytes)
		svc := newTestUpdater(t, "v0.2.0", pub, signed, binaryBytes, artifactURL)
		if _, err := svc.CheckForUpdate(ctx); !errors.Is(err, updater.ErrVersionDowngrade) {
			t.Fatalf("expected ErrVersionDowngrade, got %v", err)
		}
	})

	t.Run("same version emits up_to_date without downloading", func(t *testing.T) {
		signed := buildSignedManifest(t, priv, "v0.2.0", "linux", "amd64", artifactURL, binaryBytes)
		dl := &fakeDownloader{blobs: map[string][]byte{artifactURL: binaryBytes}}
		bus := testkit.NewInMemoryEventBus()
		svc, err := updater.NewService(updater.Config{
			CurrentVersion: "v0.2.0",
			PublicKey:      pub,
			StagingDir:     t.TempDir(),
			TargetOS:       "linux",
			TargetArch:     "amd64",
		}, updater.Dependencies{
			ManifestClient: &fakeManifestClient{manifest: signed},
			Downloader:     dl,
			Applier:        &fakeApplier{},
			EventBus:       bus,
		})
		if err != nil {
			t.Fatalf("NewService: %v", err)
		}
		avail, err := svc.CheckForUpdate(ctx)
		if err != nil || avail != nil {
			t.Fatalf("expected (nil, nil), got (%+v, %v)", avail, err)
		}
		if svc.CurrentStatus().State != updater.StateUpToDate {
			t.Fatalf("expected StateUpToDate, got %q", svc.CurrentStatus().State)
		}
		if dl.calls != 0 {
			t.Fatalf("expected 0 downloads, got %d", dl.calls)
		}
	})

	t.Run("tampered binary fails SHA-256 and leaves zero staged files", func(t *testing.T) {
		signed := buildSignedManifest(t, priv, "v0.2.0", "linux", "amd64", artifactURL, binaryBytes)
		tampered := append([]byte(nil), binaryBytes...)
		tampered[0] ^= 0xff
		stagingDir := t.TempDir()
		svc, _ := updater.NewService(updater.Config{
			CurrentVersion: "v0.1.0",
			PublicKey:      pub,
			StagingDir:     stagingDir,
			TargetOS:       "linux",
			TargetArch:     "amd64",
		}, updater.Dependencies{
			ManifestClient: &fakeManifestClient{manifest: signed},
			Downloader:     &fakeDownloader{blobs: map[string][]byte{artifactURL: tampered}},
			Applier:        &fakeApplier{},
			EventBus:       testkit.NewInMemoryEventBus(),
		})
		if _, err := svc.CheckAndStage(ctx); !errors.Is(err, updater.ErrChecksumMismatch) {
			t.Fatalf("expected ErrChecksumMismatch, got %v", err)
		}
		entries, _ := os.ReadDir(stagingDir)
		if len(entries) != 0 {
			t.Fatalf("expected empty stagingDir after tampered download, got %d files", len(entries))
		}
	})

	t.Run("binary with forged artifact signature fails Ed25519 even if SHA-256 matches", func(t *testing.T) {
		sum := sha256.Sum256(binaryBytes)
		badArtifactSig := ed25519.Sign(attackerPriv, binaryBytes)
		manifest := updater.ReleaseManifest{
			Version:     "v0.2.0",
			PublishedAt: "2026-11-28T12:00:00Z",
			Artifacts: []updater.PlatformArtifact{{
				OS:        "linux",
				Arch:      "amd64",
				URL:       artifactURL,
				SHA256:    hex.EncodeToString(sum[:]),
				Signature: badArtifactSig,
				SizeBytes: int64(len(binaryBytes)),
			}},
		}
		raw, _ := json.Marshal(manifest)
		signed := updater.SignedManifest{
			RawManifest: raw,
			Signature:   ed25519.Sign(priv, raw),
		}
		stagingDir := t.TempDir()
		svc, _ := updater.NewService(updater.Config{
			CurrentVersion: "v0.1.0",
			PublicKey:      pub,
			StagingDir:     stagingDir,
			TargetOS:       "linux",
			TargetArch:     "amd64",
		}, updater.Dependencies{
			ManifestClient: &fakeManifestClient{manifest: signed},
			Downloader:     &fakeDownloader{blobs: map[string][]byte{artifactURL: binaryBytes}},
			Applier:        &fakeApplier{},
			EventBus:       testkit.NewInMemoryEventBus(),
		})
		if _, err := svc.CheckAndStage(ctx); !errors.Is(err, updater.ErrInvalidSignature) {
			t.Fatalf("expected ErrInvalidSignature on forged binary signature, got %v", err)
		}
		entries, _ := filepath.Glob(filepath.Join(stagingDir, "*"))
		if len(entries) != 0 {
			t.Fatalf("expected zero staged files, found %v", entries)
		}
	})
}

func buildSignedManifest(t *testing.T, priv ed25519.PrivateKey, version, goos, goarch, url string, binary []byte) updater.SignedManifest {
	t.Helper()
	sum := sha256.Sum256(binary)
	manifest := updater.ReleaseManifest{
		Version:     version,
		PublishedAt: "2026-11-28T13:00:00Z",
		Notes:       "Signed release",
		Artifacts: []updater.PlatformArtifact{
			{
				OS:        goos,
				Arch:      goarch,
				URL:       url,
				SHA256:    hex.EncodeToString(sum[:]),
				Signature: ed25519.Sign(priv, binary),
				SizeBytes: int64(len(binary)),
			},
		},
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return updater.SignedManifest{
		RawManifest: raw,
		Signature:   ed25519.Sign(priv, raw),
	}
}

func newTestUpdater(t *testing.T, currentVer string, pub ed25519.PublicKey, signed updater.SignedManifest, binary []byte, url string) *updater.Service {
	t.Helper()
	svc, err := updater.NewService(updater.Config{
		CurrentVersion: currentVer,
		PublicKey:      pub,
		StagingDir:     t.TempDir(),
		TargetOS:       "linux",
		TargetArch:     "amd64",
	}, updater.Dependencies{
		ManifestClient: &fakeManifestClient{manifest: signed},
		Downloader:     &fakeDownloader{blobs: map[string][]byte{url: binary}},
		Applier:        &fakeApplier{},
		EventBus:       testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc
}

func TestAtomicFileBinaryApplier_RenameAsideOnLockedTarget(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "braindump-windows-amd64.exe")
	staged := filepath.Join(dir, "staged.exe")
	if err := os.WriteFile(target, []byte("OLD-BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, []byte("NEW-BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Simulate Windows: renaming over an existing running .exe fails with Access is denied,
	// whereas renaming the running .exe aside to .old succeeds and then renaming tmp -> target succeeds.
	simulatedWindowsRename := func(oldPath, newPath string) error {
		if newPath == target {
			if _, statErr := os.Stat(target); statErr == nil {
				return errors.New("Access is denied")
			}
		}
		return os.Rename(oldPath, newPath)
	}

	applier, err := updater.NewAtomicFileBinaryApplierWithRename(target, simulatedWindowsRename)
	if err != nil {
		t.Fatalf("NewAtomicFileBinaryApplierWithRename: %v", err)
	}
	if err := applier.ApplyStagedBinary(context.Background(), staged); err != nil {
		t.Fatalf("ApplyStagedBinary failed: %v", err)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read updated target: %v", err)
	}
	if string(got) != "NEW-BINARY" {
		t.Fatalf("expected NEW-BINARY at %s, got %q", target, string(got))
	}
	if _, err := os.Stat(target + ".old"); err != nil {
		t.Fatalf("expected old binary moved aside to %s.old: %v", target, err)
	}
}

func TestAtomicFileBinaryApplier_ReportsRollbackFailureOnWindowsSwap(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "braindump.exe")
	staged := filepath.Join(dir, "braindump.exe.staged")
	if err := os.WriteFile(target, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, []byte("NEW"), 0o755); err != nil {
		t.Fatal(err)
	}

	calls := 0
	failingSwap := func(oldPath, newPath string) error {
		calls++
		switch calls {
		case 1:
			return errors.New("access denied on running exe")
		case 2:
			return os.Rename(oldPath, newPath) // target -> .old succeeds
		case 3:
			return errors.New("retry rename failed")
		default:
			return errors.New("rollback rename failed")
		}
	}

	applier, err := updater.NewAtomicFileBinaryApplierWithRename(target, failingSwap)
	if err != nil {
		t.Fatal(err)
	}
	err = applier.ApplyStagedBinary(context.Background(), staged)
	if err == nil || !strings.Contains(err.Error(), "rollback") {
		t.Fatalf("expected error to report rollback failure, got: %v", err)
	}
}
