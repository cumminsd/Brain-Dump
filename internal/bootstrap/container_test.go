package bootstrap_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/darin/braindump/internal/bootstrap"
	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/weblinks"
)

type fakePageFetcher struct{}

func (fakePageFetcher) Fetch(_ context.Context, rawURL string) (weblinks.Page, error) {
	return weblinks.Page{
		FinalURL: rawURL,
		HTML:     []byte("<html><head><title>Example</title></head></html>"),
	}, nil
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
			MindScaffolder:     mind.NewMemoryDirScaffolder(),
			MindRegistry:       mind.NewMemoryRegistryStore(),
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

	t.Run("fails fast when required dependency is nil", func(t *testing.T) {
		t.Parallel()
		cfg := config.AppConfig{
			AppDataDir:      "/data",
			DefaultMindsDir: "/minds",
			LogLevel:        "info",
		}
		deps := makeDeps(nil)
		deps.Clock = nil

		_, err := bootstrap.BuildContainer(ctx, cfg, deps)
		if err == nil {
			t.Fatal("expected error for nil Clock dependency, got nil")
		}
	})

	t.Run("constructs container with Phase 1 Mind, Refactor, and Session services", func(t *testing.T) {
		t.Parallel()
		cfg := config.AppConfig{
			AppDataDir:      "/data",
			DefaultMindsDir: "/minds",
			LogLevel:        "info",
			E2EEEnabled:     true,
			E2EEKeyID:       "mind_key_1",
		}

		container, err := bootstrap.BuildContainer(ctx, cfg, makeDeps(map[string]string{
			"mind_key_1": "age-secret-key-123",
		}))
		if err != nil {
			t.Fatalf("unexpected BuildContainer error: %v", err)
		}

		if container.MindService == nil {
			t.Fatal("expected MindService to be wired")
		}
		if container.RefactorService == nil {
			t.Fatal("expected RefactorService to be wired")
		}
		if container.SessionManager == nil {
			t.Fatal("expected SessionManager to be wired")
		}
		if container.WindowCoordinator == nil {
			t.Fatal("expected WindowCoordinator to be wired")
		}
		if container.TemplateService == nil {
			t.Fatal("expected TemplateService to be wired")
		}
		if container.WebPageFetcher == nil {
			t.Fatal("expected WebPageFetcher to be wired")
		}

		status := container.SystemService.HealthStatus()
		if !status.Ready {
			t.Fatalf("expected SystemService.Ready = true")
		}
		if status.CheckedAt != fixedNow.Format(time.RFC3339) {
			t.Fatalf("got CheckedAt %q, want %q", status.CheckedAt, fixedNow.Format(time.RFC3339))
		}
	})
}
