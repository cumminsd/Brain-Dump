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
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/sync/remote"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/weblinks"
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

func TestOpenAzureBucketWithSecrets_ValidatesAccountContainerAndSASToken(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cases := []struct {
		name      string
		account   string
		bucketURL string
		token     string
		wantSub   string
	}{
		{
			name:      "invalid account uppercase",
			account:   "BadAccount",
			bucketURL: "azblob://valid-container",
			token:     "sv=2021-06-08&sig=abc",
			wantSub:   "account",
		},
		{
			name:      "invalid account too short",
			account:   "ab",
			bucketURL: "azblob://valid-container",
			token:     "sv=2021-06-08&sig=abc",
			wantSub:   "account",
		},
		{
			name:      "invalid account punctuation",
			account:   "bad.account",
			bucketURL: "azblob://valid-container",
			token:     "sv=2021-06-08&sig=abc",
			wantSub:   "account",
		},
		{
			name:      "invalid container leading hyphen",
			account:   "validaccount123",
			bucketURL: "azblob://-bad-container",
			token:     "sv=2021-06-08&sig=abc",
			wantSub:   "container",
		},
		{
			name:      "invalid container uppercase",
			account:   "validaccount123",
			bucketURL: "azblob://BadContainer",
			token:     "sv=2021-06-08&sig=abc",
			wantSub:   "container",
		},
		{
			name:      "sas token with fragment",
			account:   "validaccount123",
			bucketURL: "azblob://valid-container",
			token:     "sv=2021-06-08&sig=abc#evil",
			wantSub:   "SAS",
		},
		{
			name:      "sas token with whitespace",
			account:   "validaccount123",
			bucketURL: "azblob://valid-container",
			token:     "sv=2021-06-08 sig=abc",
			wantSub:   "SAS",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			secrets := &stubSecretStore{
				secrets: map[string]string{
					syncTokenSecretKey("mind_1"): tc.token,
				},
			}
			_, err := openAzureBucketWithSecrets(ctx, "mind_1", tc.bucketURL, storedSyncTarget{
				BucketOrRepo:   tc.bucketURL,
				RegionOrBranch: tc.account,
			}, secrets)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantSub)) {
				t.Fatalf("error %q does not mention %q", err.Error(), tc.wantSub)
			}
		})
	}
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
