package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/migrate"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/recorder"
	"github.com/darin/braindump/internal/refactor"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/templates"
	"github.com/darin/braindump/internal/transcriber"
	"github.com/darin/braindump/internal/weblinks"
)

// AppVersion can be overridden at build time via -ldflags "-X github.com/darin/braindump/internal/bootstrap.AppVersion=...".
var AppVersion = "0.1.0"

// Dependencies groups all explicit external ports injected into the composition root.
type Dependencies struct {
	Clock              ports.Clock
	SecretStore        ports.SecretStore
	EventBus           ports.WindowEventBus
	BrowserOpener      ports.BrowserOpener
	MindFSFactory      ports.MindFSFactory
	MindScaffolder     mind.DirScaffolder
	MindRegistry       mind.RegistryStore
	GlobalSessionStore session.GlobalSessionStore
	WindowDriver       session.NativeWindowDriver
	WebPageFetcher     weblinks.PageFetcher
	Logger             *slog.Logger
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
	if d.MindScaffolder == nil {
		return errors.New("MindScaffolder dependency is required")
	}
	if d.MindRegistry == nil {
		return errors.New("MindRegistry dependency is required")
	}
	if d.GlobalSessionStore == nil {
		return errors.New("GlobalSessionStore dependency is required")
	}
	if d.WindowDriver == nil {
		return errors.New("WindowDriver dependency is required")
	}
	if d.WebPageFetcher == nil {
		return errors.New("WebPageFetcher dependency is required")
	}
	return nil
}

// HealthReport describes the runtime status exposed to Wails frontend windows.
type HealthReport struct {
	AppName   string `json:"appName"`
	Version   string `json:"version"`
	Ready     bool   `json:"ready"`
	CheckedAt string `json:"checkedAt"`
	Detail    string `json:"detail,omitempty"`
}

// SystemService exposes application lifecycle and health endpoints to Wails v3 bindings.
type SystemService struct {
	clock    ports.Clock
	registry mind.RegistryStore
	sessions session.GlobalSessionStore
}

func NewSystemService(clock ports.Clock, registry mind.RegistryStore, sessions session.GlobalSessionStore) *SystemService {
	return &SystemService{
		clock:    clock,
		registry: registry,
		sessions: sessions,
	}
}

// HealthStatus checks core subsystem readiness instead of returning a hardcoded stub.
func (s *SystemService) HealthStatus() HealthReport {
	report := HealthReport{
		AppName:   "Brain Dump",
		Version:   AppVersion,
		Ready:     true,
		CheckedAt: s.clock.Now().Format(time.RFC3339),
	}
	if s.registry == nil || s.sessions == nil {
		report.Ready = false
		report.Detail = "core stores unavailable"
		return report
	}
	if _, err := s.registry.Load(context.Background()); err != nil {
		report.Ready = false
		report.Detail = "mind registry unreadable"
		return report
	}
	return report
}

// Container holds the validated, wired core services for Brain Dump.
type Container struct {
	Config            config.AppConfig
	Logger            *slog.Logger
	Clock             ports.Clock
	SecretStore       ports.SecretStore
	EventBus          ports.WindowEventBus
	BrowserOpener     ports.BrowserOpener
	MindFSFactory     ports.MindFSFactory
	WebPageFetcher    weblinks.PageFetcher
	SystemService     *SystemService
	WorkspaceService  *WorkspaceService
	MindService       *mind.Service
	EventService      *events.Service
	RefactorService   *refactor.Service
	TemplateService   *templates.Service
	SessionManager    *session.SessionManager
	WindowCoordinator *session.WindowCoordinator
}

// Close flushes pending session/window state cleanly on application shutdown.
func (c *Container) Close(ctx context.Context) error {
	if c == nil {
		return nil
	}
	if c.Logger != nil {
		c.Logger.Info("shutting down Brain Dump container")
	}
	var errs []error
	if c.WorkspaceService != nil {
		if err := c.WorkspaceService.Close(ctx); err != nil {
			errs = append(errs, fmt.Errorf("close WorkspaceService: %w", err))
		}
	}
	if c.WindowCoordinator != nil {
		c.WindowCoordinator.Close()
	}
	if c.SessionManager != nil {
		if err := c.SessionManager.Flush(ctx); err != nil {
			errs = append(errs, fmt.Errorf("flush SessionManager: %w", err))
		}
	}
	return errors.Join(errs...)
}

// BuildContainer validates required configuration and secrets up front and wires core services.
func BuildContainer(ctx context.Context, cfg config.AppConfig, deps Dependencies) (*Container, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := deps.validate(); err != nil {
		return nil, fmt.Errorf("invalid bootstrap dependencies: %w", err)
	}

	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}

	if cfg.E2EEEnabled {
		if _, err := deps.SecretStore.GetSecret(ctx, cfg.E2EEKeyID); err != nil {
			return nil, fmt.Errorf("verify E2EE master key %q: %w", cfg.E2EEKeyID, err)
		}
	}

	mindSvc, err := mind.NewService(mind.Dependencies{
		Clock:           deps.Clock,
		EventBus:        deps.EventBus,
		SecretStore:     deps.SecretStore,
		MindFSFactory:   deps.MindFSFactory,
		Scaffolder:      deps.MindScaffolder,
		Registry:        deps.MindRegistry,
		DefaultMindsDir: cfg.DefaultMindsDir,
	})
	if err != nil {
		return nil, fmt.Errorf("wire MindService: %w", err)
	}

	refactorSvc, err := refactor.NewService(deps.EventBus)
	if err != nil {
		return nil, fmt.Errorf("wire RefactorService: %w", err)
	}

	sessionMgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:   deps.GlobalSessionStore,
		MindFSFactory: deps.MindFSFactory,
		Clock:         deps.Clock,
	})
	if err != nil {
		return nil, fmt.Errorf("wire SessionManager: %w", err)
	}

	winCoord, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: sessionMgr,
		Driver:         deps.WindowDriver,
		EventBus:       deps.EventBus,
		Clock:          deps.Clock,
	})
	if err != nil {
		return nil, fmt.Errorf("wire WindowCoordinator: %w", err)
	}

	templateSvc, err := templates.NewService(deps.Clock)
	if err != nil {
		return nil, fmt.Errorf("wire TemplateService: %w", err)
	}

	eventSvc, err := events.NewServiceWithTemplates(deps.Clock, deps.EventBus, templateSvc)
	if err != nil {
		return nil, fmt.Errorf("wire EventService: %w", err)
	}

	migrateSvc, err := migrate.NewService(eventSvc, deps.Clock)
	if err != nil {
		return nil, fmt.Errorf("wire MigrateService: %w", err)
	}

	workspaceSvc, err := NewWorkspaceServiceWithMedia(
		mindSvc,
		eventSvc,
		refactorSvc,
		migrateSvc,
		deps.SecretStore,
		DefaultRemoteStoreFactory,
		deps.Clock,
		deps.EventBus,
		cfg.DefaultMindsDir,
		logger,
		MediaDeps{
			CaptureDriver: recorder.NewOSCaptureDriver(),
			CommandRunner: transcriber.ExecCommandRunner{},
			HTTPClient:    &http.Client{Timeout: defaultMediaHTTPTimeout},
			WebFetcher:    deps.WebPageFetcher,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("wire WorkspaceService: %w", err)
	}

	return &Container{
		Config:            cfg,
		Logger:            logger,
		Clock:             deps.Clock,
		SecretStore:       deps.SecretStore,
		EventBus:          deps.EventBus,
		BrowserOpener:     deps.BrowserOpener,
		MindFSFactory:     deps.MindFSFactory,
		WebPageFetcher:    deps.WebPageFetcher,
		SystemService:     NewSystemService(deps.Clock, deps.MindRegistry, deps.GlobalSessionStore),
		WorkspaceService:  workspaceSvc,
		MindService:       mindSvc,
		EventService:      eventSvc,
		RefactorService:   refactorSvc,
		TemplateService:   templateSvc,
		SessionManager:    sessionMgr,
		WindowCoordinator: winCoord,
	}, nil
}
