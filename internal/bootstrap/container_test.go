package bootstrap_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/bootstrap"
	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/updater"
	"github.com/darin/braindump/internal/weblinks"
)

type fakePageFetcher struct{}

func (fakePageFetcher) Fetch(_ context.Context, rawURL string) (weblinks.Page, error) {
	return weblinks.Page{
		FinalURL: rawURL,
		HTML:     []byte("<html><head><title>Example</title></head></html>"),
	}, nil
}

type fakeDirScaffolder struct {
	mu   sync.RWMutex
	dirs map[string]map[string]bool
}

func newFakeDirScaffolder() *fakeDirScaffolder {
	return &fakeDirScaffolder{dirs: make(map[string]map[string]bool)}
}

func (m *fakeDirScaffolder) EnsureDirs(rootDir string, relDirs []string) error {
	cleanRoot := filepath.Clean(rootDir)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dirs[cleanRoot] == nil {
		m.dirs[cleanRoot] = make(map[string]bool)
	}
	for _, rel := range relDirs {
		m.dirs[cleanRoot][path.Clean(strings.ReplaceAll(rel, "\\", "/"))] = true
	}
	return nil
}

func (m *fakeDirScaffolder) ListSubdirs(parentDir string) ([]string, error) {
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

type fakeRegistryStore struct {
	mu      sync.RWMutex
	snap    mind.RegistrySnapshot
	loadErr error
}

func (m *fakeRegistryStore) Load(_ context.Context) (mind.RegistrySnapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.loadErr != nil {
		return mind.RegistrySnapshot{}, m.loadErr
	}
	cp := mind.RegistrySnapshot{
		ActiveRootDir: m.snap.ActiveRootDir,
		Minds:         make([]mind.RegistryEntry, len(m.snap.Minds)),
	}
	copy(cp.Minds, m.snap.Minds)
	return cp, nil
}

func (m *fakeRegistryStore) Save(_ context.Context, snap mind.RegistrySnapshot) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snap.ActiveRootDir = snap.ActiveRootDir
	m.snap.Minds = make([]mind.RegistryEntry, len(snap.Minds))
	copy(m.snap.Minds, snap.Minds)
	return nil
}

func TestBuildContainer_FailFastAndPureDI(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fixedNow := time.Date(2026, 11, 28, 13, 0, 0, 0, time.UTC)

	makeDeps := func(secrets map[string]string) bootstrap.Dependencies {
		return bootstrap.Dependencies{
			Clock:         testkit.NewFixedClock(fixedNow),
			SecretStore:   testkit.NewFakeSecretStore(secrets),
			EventBus:      testkit.NewInMemoryEventBus(),
			BrowserOpener: testkit.NewFakeBrowserOpener(),
			MindFSFactory: func(_ string) (ports.MindFS, error) {
				return testkit.NewInMemoryMindFS(), nil
			},
			MindScaffolder:     newFakeDirScaffolder(),
			MindRegistry:       &fakeRegistryStore{},
			GlobalSessionStore: session.NewInMemoryGlobalSessionStore(),
			WindowDriver: session.NewFakeNativeWindowDriver([]session.DisplayBounds{
				{ID: "primary", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
			}),
			WebPageFetcher: fakePageFetcher{},
		}
	}

	t.Run("fails fast when E2EE is enabled but key is missing from SecretStore", func(t *testing.T) {
		t.Parallel()
		cfg := config.AppConfig{
			AppDataDir:      "/data",
			DefaultMindsDir: "/minds",
			LogLevel:        "info",
			E2EEEnabled:     true,
			E2EEKeyID:       "missing_master_key",
		}

		_, err := bootstrap.BuildContainer(ctx, cfg, makeDeps(nil))
		if !errors.Is(err, ports.ErrSecretNotFound) {
			t.Fatalf("expected ErrSecretNotFound, got %v", err)
		}
	})

	nilCases := []struct {
		name  string
		clear func(*bootstrap.Dependencies)
	}{
		{"Clock", func(d *bootstrap.Dependencies) { d.Clock = nil }},
		{"SecretStore", func(d *bootstrap.Dependencies) { d.SecretStore = nil }},
		{"EventBus", func(d *bootstrap.Dependencies) { d.EventBus = nil }},
		{"BrowserOpener", func(d *bootstrap.Dependencies) { d.BrowserOpener = nil }},
		{"MindFSFactory", func(d *bootstrap.Dependencies) { d.MindFSFactory = nil }},
		{"MindScaffolder", func(d *bootstrap.Dependencies) { d.MindScaffolder = nil }},
		{"MindRegistry", func(d *bootstrap.Dependencies) { d.MindRegistry = nil }},
		{"GlobalSessionStore", func(d *bootstrap.Dependencies) { d.GlobalSessionStore = nil }},
		{"WindowDriver", func(d *bootstrap.Dependencies) { d.WindowDriver = nil }},
		{"WebPageFetcher", func(d *bootstrap.Dependencies) { d.WebPageFetcher = nil }},
	}

	for _, tc := range nilCases {
		t.Run("fails fast when "+tc.name+" is nil", func(t *testing.T) {
			t.Parallel()
			cfg := config.AppConfig{
				AppDataDir:      "/data",
				DefaultMindsDir: "/minds",
				LogLevel:        "info",
			}
			deps := makeDeps(nil)
			tc.clear(&deps)

			if _, err := bootstrap.BuildContainer(ctx, cfg, deps); err == nil {
				t.Fatalf("expected error for nil %s dependency, got nil", tc.name)
			}
		})
	}

	t.Run("constructs container, checks real health status, and closes cleanly", func(t *testing.T) {
		t.Parallel()
		cfg := config.AppConfig{
			AppDataDir:      "/data",
			DefaultMindsDir: "/minds",
			LogLevel:        "info",
			E2EEEnabled:     true,
			E2EEKeyID:       "mind_key_1",
		}

		deps := makeDeps(map[string]string{"mind_key_1": "age-secret-key-123"})
		reg := deps.MindRegistry.(*fakeRegistryStore)

		container, err := bootstrap.BuildContainer(ctx, cfg, deps)
		if err != nil {
			t.Fatalf("unexpected BuildContainer error: %v", err)
		}

		status := container.SystemService.HealthStatus()
		if !status.Ready {
			t.Fatalf("expected SystemService.Ready = true")
		}
		if status.CheckedAt != fixedNow.Format(time.RFC3339) {
			t.Fatalf("got CheckedAt %q, want %q", status.CheckedAt, fixedNow.Format(time.RFC3339))
		}

		// Real readiness check reflects MindRegistry failure.
		reg.mu.Lock()
		reg.loadErr = errors.New("disk I/O error")
		reg.mu.Unlock()
		degraded := container.SystemService.HealthStatus()
		if degraded.Ready {
			t.Fatalf("expected Ready = false when MindRegistry fails")
		}

		if err := container.Close(ctx); err != nil {
			t.Fatalf("unexpected container.Close error: %v", err)
		}
	})

	t.Run("wires updater service through SystemService and applies verified update", func(t *testing.T) {
		t.Parallel()
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("GenerateKey: %v", err)
		}
		binaryBytes := []byte("signed-release-binary-v0.2.0")
		sum := sha256.Sum256(binaryBytes)
		manifest := updater.ReleaseManifest{
			Version:     "0.2.0",
			PublishedAt: fixedNow.Format(time.RFC3339),
			Artifacts: []updater.PlatformArtifact{
				{
					OS:        "linux",
					Arch:      "amd64",
					URL:       "https://github.com/cumminsd/Brain-Dump/releases/download/v0.2.0/braindump-linux-amd64",
					SHA256:    hex.EncodeToString(sum[:]),
					Signature: ed25519.Sign(priv, binaryBytes),
					SizeBytes: int64(len(binaryBytes)),
				},
			},
		}
		rawManifest, _ := json.Marshal(manifest)
		signed := updater.SignedManifest{
			RawManifest: rawManifest,
			Signature:   ed25519.Sign(priv, rawManifest),
		}

		deps := makeDeps(nil)
		var appliedPath string
		restarted := make(chan bool, 1)
		deps.RestartApp = func() error {
			restarted <- true
			return nil
		}
		deps.Updater = &bootstrap.UpdaterDeps{
			ManifestClient: fakeManifestClient{signed: signed},
			Downloader:     fakeArtifactDownloader{data: binaryBytes},
			Applier:        fakeBinaryApplier{onApply: func(p string) { appliedPath = p }},
			PublicKey:      pub,
			StagingDir:     t.TempDir(),
			CurrentVersion: "0.1.0",
			TargetOS:       "linux",
			TargetArch:     "amd64",
		}

		cfg := config.AppConfig{
			AppDataDir:      "/data",
			DefaultMindsDir: "/minds",
			LogLevel:        "info",
		}
		container, err := bootstrap.BuildContainer(ctx, cfg, deps)
		if err != nil {
			t.Fatalf("BuildContainer: %v", err)
		}
		defer func() { _ = container.Close(ctx) }()

		status, err := container.SystemService.CheckForUpdates(ctx)
		if err != nil {
			t.Fatalf("CheckForUpdates: %v", err)
		}
		if status.State != updater.StateReadyToApply || status.LatestVersion != "v0.2.0" {
			t.Fatalf("unexpected CheckForUpdates status: %+v", status)
		}

		if err := container.SystemService.ApplySignedUpdate(ctx); err != nil {
			t.Fatalf("ApplySignedUpdate: %v", err)
		}
		if appliedPath == "" {
			t.Fatalf("expected BinaryApplier to be called")
		}
		after := container.SystemService.GetUpdateStatus()
		if after.State != updater.StateUpToDate || after.CurrentVersion != "v0.2.0" {
			t.Fatalf("unexpected GetUpdateStatus after apply: %+v", after)
		}
		select {
		case <-restarted:
		case <-time.After(2 * time.Second):
			t.Fatal("expected RestartApp to be invoked after ApplySignedUpdate")
		}
	})

	t.Run("delegates SelectDirectory and SelectFile to injected DialogDriver", func(t *testing.T) {
		t.Parallel()
		deps := makeDeps(nil)
		deps.Dialog = &fakeDialogDriver{
			dirPath:  "/Users/alice/ObsidianVault",
			filePath: "/Users/alice/note.md",
		}
		cfg := config.AppConfig{
			AppDataDir:      "/data",
			DefaultMindsDir: "/minds",
			LogLevel:        "info",
		}
		container, err := bootstrap.BuildContainer(ctx, cfg, deps)
		if err != nil {
			t.Fatalf("BuildContainer: %v", err)
		}
		defer func() { _ = container.Close(ctx) }()

		dir, err := container.SystemService.SelectDirectory(ctx, "Pick Vault")
		if err != nil || dir != "/Users/alice/ObsidianVault" {
			t.Fatalf("SelectDirectory = (%q, %v), want (/Users/alice/ObsidianVault, nil)", dir, err)
		}
		file, err := container.SystemService.SelectFile(ctx, "Pick File")
		if err != nil || file != "/Users/alice/note.md" {
			t.Fatalf("SelectFile = (%q, %v), want (/Users/alice/note.md, nil)", file, err)
		}
	})

	t.Run("ExportPDF saves to selected path, remembers last directory, and skips printer when user cancels", func(t *testing.T) {
		t.Parallel()
		printer := &fakePDFPrinter{}
		dlg := &fakeDialogDriver{
			savePath: "/tmp/exports/Alpha.pdf",
		}
		deps := makeDeps(nil)
		deps.Dialog = dlg
		deps.PDFPrinter = printer
		cfg := config.AppConfig{
			AppDataDir:      "/data",
			DefaultMindsDir: "/minds",
			LogLevel:        "info",
		}
		container, err := bootstrap.BuildContainer(ctx, cfg, deps)
		if err != nil {
			t.Fatalf("BuildContainer: %v", err)
		}
		defer func() { _ = container.Close(ctx) }()

		out, err := container.SystemService.ExportPDF(ctx, "Alpha", "")
		if err != nil {
			t.Fatalf("ExportPDF error: %v", err)
		}
		if out != "/tmp/exports/Alpha.pdf" {
			t.Fatalf("ExportPDF = %q, want /tmp/exports/Alpha.pdf", out)
		}
		if len(printer.paths) != 1 || printer.paths[0] != "/tmp/exports/Alpha.pdf" {
			t.Fatalf("printer paths = %+v, want [/tmp/exports/Alpha.pdf]", printer.paths)
		}

		// Second export should default to the previously saved directory
		dlg.savePath = "/tmp/exports/Beta.pdf"
		if _, err := container.SystemService.ExportPDF(ctx, "Beta", ""); err != nil {
			t.Fatalf("second ExportPDF error: %v", err)
		}
		if dlg.lastInitialDir != "/tmp/exports" {
			t.Fatalf("lastInitialDir = %q, want /tmp/exports", dlg.lastInitialDir)
		}

		// Cancelled dialog returns empty path without calling printer
		depsCancel := makeDeps(nil)
		depsCancel.Dialog = &fakeDialogDriver{savePath: ""}
		printerCancel := &fakePDFPrinter{}
		depsCancel.PDFPrinter = printerCancel
		c2, err := bootstrap.BuildContainer(ctx, cfg, depsCancel)
		if err != nil {
			t.Fatalf("BuildContainer cancel: %v", err)
		}
		defer func() { _ = c2.Close(ctx) }()
		out2, err := c2.SystemService.ExportPDF(ctx, "Alpha.pdf", "")
		if err != nil || out2 != "" {
			t.Fatalf("cancelled ExportPDF = (%q, %v), want (\"\", nil)", out2, err)
		}
		if len(printerCancel.paths) != 0 {
			t.Fatalf("expected no print calls on cancel, got %+v", printerCancel.paths)
		}
	})
}

type fakeDialogDriver struct {
	dirPath        string
	filePath       string
	savePath       string
	lastInitialDir string
}

func (f fakeDialogDriver) SelectDirectory(_ context.Context, _ string) (string, error) {
	return f.dirPath, nil
}

func (f fakeDialogDriver) SelectFile(_ context.Context, _ string) (string, error) {
	return f.filePath, nil
}

func (f *fakeDialogDriver) SaveFile(_ context.Context, _, _, initialDir, _, _ string) (string, error) {
	f.lastInitialDir = initialDir
	return f.savePath, nil
}

type fakePDFPrinter struct {
	paths []string
	err   error
}

func (f *fakePDFPrinter) PrintToPDF(_ context.Context, outputPath string) error {
	f.paths = append(f.paths, outputPath)
	return f.err
}

type fakeManifestClient struct {
	signed updater.SignedManifest
}

func (f fakeManifestClient) FetchLatestManifest(context.Context) (updater.SignedManifest, error) {
	return f.signed, nil
}

type fakeArtifactDownloader struct {
	data []byte
}

func (f fakeArtifactDownloader) DownloadArtifact(context.Context, string) ([]byte, error) {
	return f.data, nil
}

type fakeBinaryApplier struct {
	onApply func(string)
}

func (f fakeBinaryApplier) ApplyStagedBinary(_ context.Context, stagedPath string) error {
	if f.onApply != nil {
		f.onApply(stagedPath)
	}
	return nil
}
