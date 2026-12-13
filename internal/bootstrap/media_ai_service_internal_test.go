package bootstrap

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
)

func TestBuildContainer_WiresSafeHTTPClients(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	appDir := t.TempDir()
	cfg := config.AppConfig{
		AppDataDir:      appDir,
		DefaultMindsDir: filepath.Join(appDir, "Minds"),
		LogLevel:        "info",
	}
	fsMap := make(map[string]ports.MindFS)
	c, err := BuildContainer(ctx, cfg, Dependencies{
		Clock:         testkit.NewFixedClock(time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)),
		SecretStore:   testkit.NewFakeSecretStore(nil),
		EventBus:      testkit.NewInMemoryEventBus(),
		BrowserOpener: testkit.NewFakeBrowserOpener(),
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
	t.Cleanup(func() { _ = c.WorkspaceService.Close(context.Background()) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	mediaClient, ok := c.WorkspaceService.httpClient.(*http.Client)
	if !ok || mediaClient == nil {
		t.Fatalf("expected *http.Client on WorkspaceService.httpClient, got %T", c.WorkspaceService.httpClient)
	}
	if mediaClient.Timeout != defaultMediaHTTPTimeout {
		t.Fatalf("mediaClient.Timeout = %v, want %v", mediaClient.Timeout, defaultMediaHTTPTimeout)
	}
	if mediaClient.CheckRedirect == nil {
		t.Fatal("expected safe mediaClient to have CheckRedirect configured")
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if _, err := mediaClient.Do(req); err == nil {
		t.Fatal("expected safe mediaClient to block loopback httptest server")
	}

	if c.WorkspaceService.search.modelHTTPClient == nil {
		t.Fatal("expected modelHTTPClient to be wired")
	}
	if c.WorkspaceService.search.modelHTTPClient.Timeout != 5*time.Minute {
		t.Fatalf("modelHTTPClient.Timeout = %v, want 5m", c.WorkspaceService.search.modelHTTPClient.Timeout)
	}
	if c.WorkspaceService.search.modelHTTPClient.CheckRedirect == nil {
		t.Fatal("expected safe modelHTTPClient to have CheckRedirect configured")
	}
	req2, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if _, err := c.WorkspaceService.search.modelHTTPClient.Do(req2); err == nil {
		t.Fatal("expected safe modelHTTPClient to block loopback httptest server")
	}
}

func TestSaveAISettings_RejectsNonPublicEndpointsForCloudProviders(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ws, _ := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, nil)

	for _, endpoint := range []string{
		"https://127.0.0.1:8080/v1",
		"https://localhost/v1",
		"https://10.0.0.1/v1",
		"https://169.254.169.254/latest",
	} {
		if err := ws.SaveAISettings(ctx, AISettingsDTO{
			Provider: "openai",
			Endpoint: endpoint,
			Model:    "gpt-4o-mini",
		}, "sk-test"); err == nil {
			t.Fatalf("expected SaveAISettings to reject private/loopback endpoint %q for openai", endpoint)
		}
	}

	// Local ollama continues to allow localhost/loopback.
	if err := ws.SaveAISettings(ctx, AISettingsDTO{
		Provider: "ollama",
		Endpoint: "http://127.0.0.1:11434/v1",
		Model:    "llama3.2",
	}, ""); err != nil {
		t.Fatalf("expected SaveAISettings to allow loopback for ollama, got: %v", err)
	}

	// Cloud provider accepts public HTTPS endpoint.
	if err := ws.SaveAISettings(ctx, AISettingsDTO{
		Provider: "openai",
		Endpoint: "https://api.openai.com/v1",
		Model:    "gpt-4o-mini",
	}, "sk-test"); err != nil {
		t.Fatalf("expected SaveAISettings to allow public HTTPS endpoint for openai, got: %v", err)
	}
}

func TestWorkspaceService_CloseBoundsBlockedBackgroundSync(t *testing.T) {
	t.Parallel()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC))
	ws := &WorkspaceService{
		clock:   clk,
		logger:  slog.Default(),
		assets:  &assetDelegate{},
		search:  newSearchDelegate(clk, testkit.NewInMemoryEventBus(), nil),
		plugins: newPluginDelegate(clk, testkit.NewInMemoryEventBus(), nil, nil),
	}
	release := make(chan struct{})
	ws.bgSyncWg.Add(1)
	go func() {
		defer ws.bgSyncWg.Done()
		<-release
	}()
	defer close(release)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- ws.Close(shutdownCtx)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Close returned unexpected error: %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("WorkspaceService.Close hung waiting on blocked bgSyncWg instead of respecting ctx")
	}
}

func TestAISummarize_OllamaDoesNotRequireSecretAndSaveAISettingsPreservesSTT(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"llama3.2","choices":[{"message":{"content":"- Summary bullet"}}]}`))
	}))
	defer srv.Close()

	ws, _ := newSyncLoggingTestWorkspace(t, &stubSecretStore{}, nil)
	ws.httpClient = srv.Client()

	// Configure STT first (like a user setting up Gemini STT before summarizing).
	if _, err := ws.SaveSTTSettings(ctx, "gemini", "gm-secret", "gemini-3.5-flash-lite"); err != nil {
		t.Fatalf("SaveSTTSettings failed: %v", err)
	}

	// Save Ollama AI settings with no API key (should succeed and preserve STT settings).
	if err := ws.SaveAISettings(ctx, AISettingsDTO{
		Provider: "ollama",
		Endpoint: srv.URL,
		Model:    "llama3.2",
	}, ""); err != nil {
		t.Fatalf("SaveAISettings(ollama) failed: %v", err)
	}

	res, err := ws.AISummarize(ctx, "Speaker 1: Hello world", false)
	if err != nil {
		t.Fatalf("AISummarize(ollama without secret) failed: %v", err)
	}
	if res.Summary != "- Summary bullet" {
		t.Fatalf("unexpected summary: %+v", res)
	}

	stt, err := ws.GetSTTStatus(ctx)
	if err != nil {
		t.Fatalf("GetSTTStatus failed: %v", err)
	}
	if stt.STTProvider != "gemini" || stt.STTModel != "gemini-3.5-flash-lite" {
		t.Fatalf("SaveAISettings clobbered STT settings: %+v", stt)
	}
}

func TestBuildContainer_OllamaAllowsLoopbackWhileCloudRemainsSafe(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	appDir := t.TempDir()
	cfg := config.AppConfig{
		AppDataDir:      appDir,
		DefaultMindsDir: filepath.Join(appDir, "Minds"),
		LogLevel:        "info",
	}
	fsMap := make(map[string]ports.MindFS)
	c, err := BuildContainer(ctx, cfg, Dependencies{
		Clock:         testkit.NewFixedClock(time.Date(2026, 12, 13, 11, 0, 0, 0, time.UTC)),
		SecretStore:   testkit.NewFakeSecretStore(nil),
		EventBus:      testkit.NewInMemoryEventBus(),
		BrowserOpener: testkit.NewFakeBrowserOpener(),
		MindFSFactory: func(rootDir string) (ports.MindFS, error) {
			if existing, ok := fsMap[rootDir]; ok {
				return existing, nil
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
	t.Cleanup(func() { _ = c.WorkspaceService.Close(context.Background()) })

	if _, err := c.WorkspaceService.CreateMind(ctx, "OllamaMind"); err != nil {
		t.Fatalf("CreateMind: %v", err)
	}

	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"llama3.2","choices":[{"message":{"content":"- Local Ollama summary"}}]}`))
	}))
	defer ollamaSrv.Close()

	if err := c.WorkspaceService.SaveAISettings(ctx, AISettingsDTO{
		Provider: "ollama",
		Endpoint: ollamaSrv.URL,
		Model:    "llama3.2",
	}, ""); err != nil {
		t.Fatalf("SaveAISettings(ollama): %v", err)
	}

	res, err := c.WorkspaceService.AISummarize(ctx, "Transcript text", false)
	if err != nil {
		t.Fatalf("expected Ollama on loopback to succeed with BuildContainer's client, got: %v", err)
	}
	if res.Summary != "- Local Ollama summary" {
		t.Fatalf("unexpected summary: %+v", res)
	}
}
