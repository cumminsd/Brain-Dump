package bootstrap_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/darin/braindump/internal/bootstrap"
	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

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

	t.Run("constructs container and SystemService with injected dependencies", func(t *testing.T) {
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

		status := container.SystemService.HealthStatus()
		if !status.Ready {
			t.Fatalf("expected SystemService.Ready = true")
		}
		if status.CheckedAt != fixedNow.Format(time.RFC3339) {
			t.Fatalf("got CheckedAt %q, want %q", status.CheckedAt, fixedNow.Format(time.RFC3339))
		}
	})
}
