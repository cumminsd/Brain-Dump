package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/ports"
)

const AppVersion = "0.1.0"

// Dependencies groups all explicit external ports injected into the composition root.
type Dependencies struct {
	Clock         ports.Clock
	SecretStore   ports.SecretStore
	EventBus      ports.WindowEventBus
	BrowserOpener ports.BrowserOpener
	MindFSFactory ports.MindFSFactory
}

func (d Dependencies) validate() error {
	if d.Clock == nil {
		return errors.New("Clock dependency is required")
	}
	if d.SecretStore == nil {
		return errors.New("SecretStore dependency is required")
	}
	if d.EventBus == nil {
		return errors.New("EventBus dependency is required")
	}
	if d.BrowserOpener == nil {
		return errors.New("BrowserOpener dependency is required")
	}
	if d.MindFSFactory == nil {
		return errors.New("MindFSFactory dependency is required")
	}
	return nil
}

// HealthReport describes the runtime status exposed to Wails frontend windows.
type HealthReport struct {
	AppName   string `json:"appName"`
	Version   string `json:"version"`
	Ready     bool   `json:"ready"`
	CheckedAt string `json:"checkedAt"`
}

// SystemService exposes application lifecycle and health endpoints to Wails v3 bindings.
type SystemService struct {
	clock ports.Clock
}

func NewSystemService(clock ports.Clock) *SystemService {
	return &SystemService{clock: clock}
}

func (s *SystemService) HealthStatus() HealthReport {
	return HealthReport{
		AppName:   "Brain Dump",
		Version:   AppVersion,
		Ready:     true,
		CheckedAt: s.clock.Now().Format(time.RFC3339),
	}
}

// Container holds the validated, wired core services for Brain Dump.
type Container struct {
	Config        config.AppConfig
	Clock         ports.Clock
	SecretStore   ports.SecretStore
	EventBus      ports.WindowEventBus
	BrowserOpener ports.BrowserOpener
	MindFSFactory ports.MindFSFactory
	SystemService *SystemService
}

// BuildContainer validates required configuration and secrets up front and wires core services.
func BuildContainer(ctx context.Context, cfg config.AppConfig, deps Dependencies) (*Container, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := deps.validate(); err != nil {
		return nil, fmt.Errorf("invalid bootstrap dependencies: %w", err)
	}

	if cfg.E2EEEnabled {
		if _, err := deps.SecretStore.GetSecret(ctx, cfg.E2EEKeyID); err != nil {
			return nil, fmt.Errorf("verify E2EE master key %q: %w", cfg.E2EEKeyID, err)
		}
	}

	return &Container{
		Config:        cfg,
		Clock:         deps.Clock,
		SecretStore:   deps.SecretStore,
		EventBus:      deps.EventBus,
		BrowserOpener: deps.BrowserOpener,
		MindFSFactory: deps.MindFSFactory,
		SystemService: NewSystemService(deps.Clock),
	}, nil
}
