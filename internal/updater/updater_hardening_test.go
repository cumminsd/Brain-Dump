package updater_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/updater"
)

func TestUpdater_RejectsPlaintextHTTPArtifactURL(t *testing.T) {
	t.Parallel()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	binary := []byte("payload")
	url := "http://releases.example.com/v0.2.0/braindump"
	signed := buildSignedManifest(t, priv, "v0.2.0", "linux", "amd64", url, binary)
	svc := newTestUpdater(t, "v0.1.0", pub, signed, binary, url)

	if _, err := svc.CheckForUpdate(context.Background()); !errors.Is(err, updater.ErrInsecureURL) {
		t.Fatalf("expected ErrInsecureURL for http artifact URL, got %v", err)
	}
	if svc.CurrentStatus().State != updater.StateError {
		t.Fatalf("expected StateError, got %q", svc.CurrentStatus().State)
	}
}

func TestNewGitHubReleaseManifestClient_RequiresHTTPS(t *testing.T) {
	t.Parallel()
	c := &http.Client{}
	if _, err := updater.NewGitHubReleaseManifestClient(c, "http://example.com/manifest.json", "https://example.com/manifest.json.sig"); !errors.Is(err, updater.ErrInsecureURL) {
		t.Fatalf("expected ErrInsecureURL for http manifest URL, got %v", err)
	}
	if _, err := updater.NewGitHubReleaseManifestClient(c, "https://example.com/manifest.json", "http://example.com/manifest.json.sig"); !errors.Is(err, updater.ErrInsecureURL) {
		t.Fatalf("expected ErrInsecureURL for http signature URL, got %v", err)
	}
	if _, err := updater.NewGitHubReleaseManifestClient(c, "https://example.com/manifest.json", "https://example.com/manifest.json.sig"); err != nil {
		t.Fatalf("https URLs must be accepted: %v", err)
	}
}

func TestHTTPArtifactDownloader_RequiresHTTPS(t *testing.T) {
	t.Parallel()
	d, err := updater.NewHTTPArtifactDownloader(&http.Client{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DownloadArtifact(context.Background(), "http://example.com/braindump"); !errors.Is(err, updater.ErrInsecureURL) {
		t.Fatalf("expected ErrInsecureURL, got %v", err)
	}
}

func TestUpdater_StatusEventErrorIsSanitizedButReturnedErrorKeepsDetail(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	binary := []byte("verified-binary-payload")
	url := "https://releases.example.com/v0.2.0/braindump"
	signed := buildSignedManifest(t, priv, "v0.2.0", "linux", "amd64", url, binary)

	// A staging "directory" nested under a regular file cannot be created.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	stagingDir := filepath.Join(blocker, "staging")

	bus := testkit.NewInMemoryEventBus()
	var events []updater.StatusEvent
	bus.Subscribe(updater.TopicUpdateStatus, func(p any) { events = append(events, p.(updater.StatusEvent)) })

	svc, err := updater.NewService(updater.Config{
		CurrentVersion: "v0.1.0", PublicKey: pub, StagingDir: stagingDir, TargetOS: "linux", TargetArch: "amd64",
	}, updater.Dependencies{
		ManifestClient: &fakeManifestClient{manifest: signed},
		Downloader:     &fakeDownloader{blobs: map[string][]byte{url: binary}},
		Applier:        &fakeApplier{},
		EventBus:       bus,
	})
	if err != nil {
		t.Fatal(err)
	}

	_, stageErr := svc.CheckAndStage(ctx)
	if stageErr == nil {
		t.Fatal("expected staging failure")
	}
	if !strings.Contains(stageErr.Error(), blocker) {
		t.Fatalf("returned error should retain full detail incl. the filesystem path, got %v", stageErr)
	}

	last := events[len(events)-1]
	if last.State != updater.StateError || last.Error == "" {
		t.Fatalf("expected non-empty error status event, got %+v", last)
	}
	if strings.Contains(last.Error, blocker) || strings.Contains(last.Error, "/") {
		t.Fatalf("StatusEvent.Error leaks internal path: %q", last.Error)
	}
	if svc.CurrentStatus().Error != last.Error {
		t.Fatalf("CurrentStatus must match emitted event")
	}
}

func TestUpdater_StatusEventErrorCategoriesForVerificationFailures(t *testing.T) {
	t.Parallel()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	_, attackerPriv, _ := ed25519.GenerateKey(rand.Reader)
	binary := []byte("payload")
	url := "https://releases.example.com/v0.2.0/braindump"
	svc := newTestUpdater(t, "v0.1.0", pub, buildSignedManifest(t, attackerPriv, "v0.2.0", "linux", "amd64", url, binary), binary, url)

	err := func() error { _, e := svc.CheckForUpdate(context.Background()); return e }()
	if !errors.Is(err, updater.ErrInvalidSignature) {
		t.Fatalf("returned error must wrap ErrInvalidSignature, got %v", err)
	}
	msg := svc.CurrentStatus().Error
	if msg == "" || strings.Contains(msg, "updater:") || strings.Contains(msg, "Ed25519") {
		t.Fatalf("expected clean user-facing category, got %q", msg)
	}
}
