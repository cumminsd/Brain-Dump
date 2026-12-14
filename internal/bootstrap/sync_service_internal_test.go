package bootstrap

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/crypto"
	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/sync"
	"github.com/darin/braindump/internal/sync/remote"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/weblinks"
	"gocloud.dev/blob/memblob"
)

type stubPageFetcher struct{}

func (s *stubPageFetcher) Fetch(_ context.Context, _ string) (weblinks.Page, error) {
	return weblinks.Page{}, nil
}

type stubSecretStore struct {
	secrets map[string]string
	getErr  error
}

func (s *stubSecretStore) GetSecret(_ context.Context, key string) (string, error) {
	if s.getErr != nil {
		return "", s.getErr
	}
	v, ok := s.secrets[key]
	if !ok {
		return "", ports.ErrSecretNotFound
	}
	return v, nil
}

func (s *stubSecretStore) SetSecret(_ context.Context, key, value string) error {
	if s.secrets == nil {
		s.secrets = make(map[string]string)
	}
	s.secrets[key] = value
	return nil
}

func (s *stubSecretStore) DeleteSecret(_ context.Context, key string) error {
	delete(s.secrets, key)
	return nil
}

func TestMaskSecretPreview_ExposesOnlyLastFourForLongSecrets(t *testing.T) {
	t.Parallel()

	if got := maskSecretPreview(""); got != "" {
		t.Fatalf("empty = %q, want empty", got)
	}
	if got := maskSecretPreview("   "); got != "" {
		t.Fatalf("whitespace = %q, want empty", got)
	}
	if got := maskSecretPreview("short"); got != "****" {
		t.Fatalf("short = %q, want ****", got)
	}
	if got := maskSecretPreview("12345678901"); got != "****" {
		t.Fatalf("11 chars = %q, want ****", got)
	}
	if got := maskSecretPreview("123456789012"); got != "********9012" {
		t.Fatalf("12 chars = %q, want ********9012", got)
	}
	if got := maskSecretPreview("AKIAIOSFODNN7EXAMPLE"); got != "********MPLE" {
		t.Fatalf("long = %q, want ********MPLE", got)
	}
}

func TestDetectS3BucketRegion_NilClientUsesSafeClientAndBlocksLocalhost(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Amz-Bucket-Region", "us-east-1")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ws := &WorkspaceService{
		s3RegionEndpoint: srv.URL,
		s3RegionClient:   nil,
	}
	if _, err := ws.DetectS3BucketRegion(ctx, "my-bucket"); err == nil {
		t.Fatal("expected safe client to block loopback httptest server when s3RegionClient is nil")
	}
}

func newSyncLoggingTestWorkspace(t *testing.T, secrets ports.SecretStore, remoteFactory RemoteStoreFactory) (*WorkspaceService, *bytes.Buffer) {
	t.Helper()
	ctx := context.Background()
	appDir := t.TempDir()
	cfg := config.AppConfig{
		AppDataDir:      appDir,
		DefaultMindsDir: filepath.Join(appDir, "Minds"),
		LogLevel:        "debug",
	}
	fsMap := make(map[string]ports.MindFS)
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	container, err := BuildContainer(ctx, cfg, Dependencies{
		Clock:         testkit.NewFixedClock(time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)),
		SecretStore:   secrets,
		EventBus:      testkit.NewInMemoryEventBus(),
		BrowserOpener: testkit.NewFakeBrowserOpener(),
		Logger:        logger,
		MindFSFactory: func(rootDir string) (ports.MindFS, error) {
			if existing, ok := fsMap[rootDir]; ok {
				return existing, nil
			}
			if rootDir != "" {
				if err := os.MkdirAll(filepath.Join(rootDir, ".braindump"), 0o750); err != nil {
					return nil, err
				}
			}
			fs := testkit.NewInMemoryMindFS()
			fsMap[rootDir] = fs
			return fs, nil
		},
		MindScaffolder:     &inMemScaffolder{},
		MindRegistry:       &inMemRegistry{},
		GlobalSessionStore: session.NewInMemoryGlobalSessionStore(),
		WindowDriver: session.NewFakeNativeWindowDriver([]session.DisplayBounds{
			{ID: "primary", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
		}),
		WebPageFetcher: &stubPageFetcher{},
	})
	if err != nil {
		t.Fatalf("BuildContainer: %v", err)
	}
	ws := container.WorkspaceService
	if remoteFactory != nil {
		ws.remoteFactory = remoteFactory
	}
	if _, err := ws.CreateMind(ctx, "Sync Log Test"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}
	if _, err := ws.mindSvc.UpdateSyncConfig(ctx, &mind.SyncConfig{
		Enabled:  true,
		Provider: mind.SyncProviderS3,
		Target:   `{"bucketOrRepo":"s3://test-bucket","regionOrBranch":"us-east-1"}`,
	}); err != nil {
		t.Fatalf("UpdateSyncConfig: %v", err)
	}
	t.Cleanup(func() { _ = ws.Close(context.Background()) })
	return ws, &logBuf
}

type inMemScaffolder struct{}

func (s *inMemScaffolder) EnsureDirs(string, []string) error { return nil }
func (s *inMemScaffolder) ListSubdirs(string) ([]string, error) {
	return nil, nil
}

type inMemRegistry struct {
	snap mind.RegistrySnapshot
}

func (r *inMemRegistry) Load(context.Context) (mind.RegistrySnapshot, error) {
	return r.snap, nil
}

func (r *inMemRegistry) Save(_ context.Context, snap mind.RegistrySnapshot) error {
	r.snap = snap
	return nil
}

func TestGetSyncSettings_LogsWarnOnUnexpectedSecretError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws, logBuf := newSyncLoggingTestWorkspace(t, &stubSecretStore{
		getErr: errors.New("keychain locked"),
	}, nil)

	if _, err := ws.GetSyncSettings(ctx); err != nil {
		t.Fatalf("GetSyncSettings: %v", err)
	}
	logs := logBuf.String()
	if !strings.Contains(logs, "level=WARN") || !strings.Contains(logs, "keychain locked") {
		t.Fatalf("expected WARN log for unexpected GetSecret error, got: %s", logs)
	}
}

type failingRemoteStore struct {
	remote.RemoteStore
	manifestErr error
}

func (f *failingRemoteStore) GetManifest(context.Context) (remote.RemoteManifest, string, error) {
	return remote.RemoteManifest{}, "", f.manifestErr
}

func TestTestSyncConnection_LogsWarnOnFailureAndCloserError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	wsInitFail, logBuf1 := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, func(context.Context, string, string, mind.SyncConfig, ports.SecretStore) (remote.RemoteStore, func() error, error) {
		return nil, nil, errors.New("dial timeout")
	})
	res, err := wsInitFail.TestSyncConnection(ctx, SyncSettingsDTO{
		Provider:     "s3",
		BucketOrRepo: "test-bucket",
	}, SyncCredentialsDTO{})
	if err != nil || res.OK {
		t.Fatalf("expected non-error failed result, got res=%+v err=%v", res, err)
	}
	if !strings.Contains(logBuf1.String(), "level=WARN") || !strings.Contains(logBuf1.String(), "dial timeout") {
		t.Fatalf("expected WARN log on remoteFactory failure, got: %s", logBuf1.String())
	}

	wsManifestFail, logBuf2 := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, func(context.Context, string, string, mind.SyncConfig, ports.SecretStore) (remote.RemoteStore, func() error, error) {
		return &failingRemoteStore{manifestErr: errors.New("access denied")}, func() error {
			return errors.New("close failed")
		}, nil
	})
	res, err = wsManifestFail.TestSyncConnection(ctx, SyncSettingsDTO{
		Provider:     "s3",
		BucketOrRepo: "test-bucket",
	}, SyncCredentialsDTO{})
	if err != nil || res.OK {
		t.Fatalf("expected non-error failed result, got res=%+v err=%v", res, err)
	}
	logs2 := logBuf2.String()
	if !strings.Contains(logs2, "access denied") || !strings.Contains(logs2, "close failed") {
		t.Fatalf("expected WARN logs for manifest and closer failures, got: %s", logs2)
	}
}

func TestNormalizeGitRemoteURL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "shorthand owner/repo", raw: "octocat/braindump", want: "https://github.com/octocat/braindump.git"},
		{name: "shorthand with .git", raw: "octocat/braindump.git", want: "https://github.com/octocat/braindump.git"},
		{name: "https url", raw: "https://gitlab.com/team/vault.git", want: "https://gitlab.com/team/vault.git"},
		{name: "empty", raw: "   ", wantErr: true},
		{name: "http rejected", raw: "http://github.com/octocat/braindump.git", wantErr: true},
		{name: "ssh rejected", raw: "ssh://git@github.com/octocat/braindump.git", wantErr: true},
		{name: "local relative path rejected", raw: "./local/repo", wantErr: true},
		{name: "multi-slash shorthand rejected", raw: "a/b/c", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := normalizeGitRemoteURL(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %q", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("normalizeGitRemoteURL(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestValidateBlobBucketURL_QueryAndFragmentRejected(t *testing.T) {
	t.Parallel()

	for _, p := range []mind.SyncProvider{mind.SyncProviderS3, mind.SyncProviderGCS, mind.SyncProviderAzure} {
		if _, err := validateBlobBucketURL(p, "my-bucket?region=us-east-1", ""); err == nil {
			t.Fatalf("expected query parameter rejection for provider %s", p)
		}
		if _, err := validateBlobBucketURL(p, "my-bucket#frag", ""); err == nil {
			t.Fatalf("expected fragment rejection for provider %s", p)
		}
	}
	got, err := validateBlobBucketURL(mind.SyncProviderS3, "my-bucket", "us-west-2")
	if err != nil || got != "s3://my-bucket?region=us-west-2" {
		t.Fatalf("unexpected S3 URL result: got=%q err=%v", got, err)
	}
	gotGCS, err := validateBlobBucketURL(mind.SyncProviderGCS, "gs://my-gcs-bucket", "")
	if err != nil || gotGCS != "gs://my-gcs-bucket" {
		t.Fatalf("unexpected GCS URL result: got=%q err=%v", gotGCS, err)
	}
}

func TestMindPluginSearcher_UsesSQLiteFTS5(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws, _ := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, nil)
	if _, err := ws.CreateMind(ctx, "PluginSearchMind"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/alpha.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SaveNote(ctx, "notes/alpha.md", "# Alpha\nQuantum entanglement notes.\n"); err != nil {
		t.Fatal(err)
	}
	active := ws.mindSvc.ActiveMind()
	searcher := mindPluginSearcher{mind: active, search: ws.search}

	hits, err := searcher.SearchFTS(ctx, "entanglement", 5)
	if err != nil {
		t.Fatalf("SearchFTS failed: %v", err)
	}
	if len(hits) != 1 || hits[0].Path != "notes/alpha.md" {
		t.Fatalf("expected 1 FTS hit for notes/alpha.md, got %+v", hits)
	}
	empty, err := searcher.SearchFTS(ctx, "   ", 5)
	if err != nil || len(empty) != 0 {
		t.Fatalf("expected empty query to return nil, got hits=%+v err=%v", empty, err)
	}
}

type failingManifestRemoteStore struct {
	remote.RemoteStore
	err error
}

func (s *failingManifestRemoteStore) GetManifest(context.Context) (remote.RemoteManifest, string, error) {
	return remote.RemoteManifest{}, "", s.err
}

func TestSyncMind_OfflineReturnsNilErrorAndPreservesOfflineState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws, _ := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, nil)
	ws.SetRemoteStoreFactory(func(_ context.Context, _ string, _ string, _ mind.SyncConfig, _ ports.SecretStore) (remote.RemoteStore, func() error, error) {
		return &failingManifestRemoteStore{err: errors.New("dial tcp: i/o timeout")}, nil, nil
	})
	if _, err := ws.SaveSyncSettings(ctx, SyncSettingsDTO{
		Provider:       "s3",
		BucketOrRepo:   "test-bucket",
		RegionOrBranch: "us-east-1",
	}, SyncCredentialsDTO{}); err != nil {
		t.Fatal(err)
	}

	res, err := ws.TriggerSync(ctx)
	if err != nil {
		t.Fatalf("expected offline TriggerSync to return nil error, got %v", err)
	}
	if res.Status.State != string(sync.StateOffline) {
		t.Fatalf("expected state=%s, got %+v", sync.StateOffline, res.Status)
	}
}

func TestSyncMind_PendingDeletesWiredAcrossDelete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws, _ := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, nil)
	active := ws.mindSvc.ActiveMind()
	if active == nil {
		t.Fatal("expected active mind")
	}
	if _, err := ws.CreateNote(ctx, "notes/ToDelete.md"); err != nil {
		t.Fatal(err)
	}
	if err := ws.DeleteNote(ctx, "notes/ToDelete.md"); err != nil {
		t.Fatal(err)
	}
	pending := ws.loadPendingDeletes(ctx, active)
	if len(pending) != 1 || pending[0] != "notes/ToDelete.md" {
		t.Fatalf("expected pending delete notes/ToDelete.md, got %+v", pending)
	}
}

type stubSyncEmbedder struct {
	embeddedCh chan string
}

func (e *stubSyncEmbedder) ModelID() string { return "test-embed-v1" }
func (e *stubSyncEmbedder) Dimensions() int { return 3 }
func (e *stubSyncEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	if strings.Contains(text, "SyncedFromRemote") {
		select {
		case e.embeddedCh <- text:
		default:
		}
	}
	return []float32{0.1, 0.2, 0.3}, nil
}

type pauseCheckingRemoteStore struct {
	remote.RemoteStore
	onGetObject func()
}

func (p *pauseCheckingRemoteStore) GetObject(ctx context.Context, key string) ([]byte, error) {
	if p.onGetObject != nil {
		p.onGetObject()
	}
	return p.RemoteStore.GetObject(ctx, key)
}

func TestSyncMind_PausesWatcherAndTriggersBatchedIndexAndEmbeddings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	// Seed a remote note using a separate in-memory MindFS.
	seedFS := testkit.NewInMemoryMindFS()
	_ = seedFS.WriteFileAtomic(ctx, "notes/SyncedFromRemote.md", []byte("# SyncedFromRemote\nUnique remote body.\n"), ports.WriteScopeUser)
	kmSeed, _ := crypto.NewKeyManager(&stubSecretStore{})
	seedStore, err := remote.NewBlobSyncAdapter(bucket, "")
	if err != nil {
		t.Fatal(err)
	}
	seedEng, err := sync.NewEngine(sync.EngineDeps{
		MindFS:     seedFS,
		KeyManager: kmSeed,
		Clock:      testkit.NewFixedClock(time.Date(2026, 12, 14, 9, 45, 0, 0, time.UTC)),
		EventBus:   testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatal(err)
	}

	ws, _ := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, nil)
	active := ws.mindSvc.ActiveMind()
	if active == nil {
		t.Fatal("expected active mind")
	}
	if _, err := seedEng.SyncOnce(ctx, active.Manifest.MindID, false, seedStore, nil); err != nil {
		t.Fatal(err)
	}

	ws.search.closeIndexer(active.Manifest.MindID)
	ws.search.watcherFactory = func() (index.FSWatcher, error) {
		return index.NewChannelWatcher(8), nil
	}
	if _, err := ws.search.ensureIndexer(ctx, active); err != nil {
		t.Fatal(err)
	}
	defer ws.search.closeAll()

	embCh := make(chan string, 4)
	ws.search.setEmbeddingProvider(&stubSyncEmbedder{embeddedCh: embCh}, nil)

	var pausedDuringDownload bool
	ws.SetRemoteStoreFactory(func(_ context.Context, _ string, _ string, _ mind.SyncConfig, _ ports.SecretStore) (remote.RemoteStore, func() error, error) {
		blobStore, err := remote.NewBlobSyncAdapter(bucket, "")
		if err != nil {
			return nil, nil, err
		}
		return &pauseCheckingRemoteStore{
			RemoteStore: blobStore,
			onGetObject: func() {
				if w := ws.search.watchers[active.Manifest.MindID]; w != nil && w.IsPaused() {
					pausedDuringDownload = true
				}
			},
		}, nil, nil
	})
	if _, err := ws.SaveSyncSettings(ctx, SyncSettingsDTO{
		Provider:       "s3",
		BucketOrRepo:   "test-bucket",
		RegionOrBranch: "us-east-1",
	}, SyncCredentialsDTO{}); err != nil {
		t.Fatal(err)
	}

	res, err := ws.TriggerSync(ctx)
	if err != nil {
		t.Fatalf("TriggerSync failed: %v", err)
	}
	if res.Downloaded != 1 {
		t.Fatalf("expected 1 downloaded file, got %+v", res)
	}
	if !pausedDuringDownload {
		t.Fatal("expected WatcherService to be paused during remote object download")
	}
	if w := ws.search.watchers[active.Manifest.MindID]; w == nil || w.IsPaused() {
		t.Fatal("expected WatcherService to be resumed after sync")
	}

	hits, err := ws.SearchNotes(ctx, "SyncedFromRemote")
	if err != nil {
		t.Fatalf("SearchNotes failed: %v", err)
	}
	if len(hits) == 0 || hits[0].Path != "notes/SyncedFromRemote.md" {
		t.Fatalf("expected SyncedFromRemote.md indexed immediately after sync, got %+v", hits)
	}

	select {
	case <-embCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for background embedding sync after TriggerSync")
	}
}

func TestSyncMind_VerifySyncIntegrityReportsExactStatus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	ws, _ := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, nil)
	ws.SetRemoteStoreFactory(func(_ context.Context, _ string, _ string, _ mind.SyncConfig, _ ports.SecretStore) (remote.RemoteStore, func() error, error) {
		s, err := remote.NewBlobSyncAdapter(bucket, "")
		return s, nil, err
	})
	if _, err := ws.SaveSyncSettings(ctx, SyncSettingsDTO{
		Provider:       "s3",
		BucketOrRepo:   "verify-bucket",
		RegionOrBranch: "us-east-1",
	}, SyncCredentialsDTO{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.CreateNote(ctx, "notes/CheckMe.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.TriggerSync(ctx); err != nil {
		t.Fatal(err)
	}

	okRes, err := ws.VerifySyncIntegrity(ctx)
	if err != nil {
		t.Fatalf("VerifySyncIntegrity failed: %v", err)
	}
	if !okRes.Passed || okRes.Matched != 1 {
		t.Fatalf("expected clean integrity pass for 1 note, got %+v", okRes)
	}

	// Create an unsynced local note -> VerifySyncIntegrity must flag it in ExtraLocally.
	if _, err := ws.CreateNote(ctx, "notes/UnsyncedLocal.md"); err != nil {
		t.Fatal(err)
	}
	badRes, err := ws.VerifySyncIntegrity(ctx)
	if err != nil {
		t.Fatalf("VerifySyncIntegrity after local edit failed: %v", err)
	}
	if badRes.Passed || len(badRes.ExtraLocally) != 1 || badRes.ExtraLocally[0] != "notes/UnsyncedLocal.md" {
		t.Fatalf("expected ExtraLocally=[notes/UnsyncedLocal.md], got %+v", badRes)
	}
}
