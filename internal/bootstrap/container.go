package bootstrap

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/migrate"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/recorder"
	"github.com/darin/braindump/internal/refactor"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/templates"
	"github.com/darin/braindump/internal/transcriber"
	"github.com/darin/braindump/internal/updater"
	"github.com/darin/braindump/internal/weblinks"
)

// AppVersion is injected at build time via -ldflags "-X github.com/darin/braindump/internal/bootstrap.AppVersion=...".
var AppVersion = "dev"

// AppUpdatePublicKey is an optional base64-encoded 32-byte Ed25519 public key injected at build time for signed GitHub Release updates.
var AppUpdatePublicKey = ""

// UpdaterDeps wires the signed GitHub Releases auto-updater when configured in the composition root.
type UpdaterDeps struct {
	ManifestClient updater.ReleaseManifestClient
	Downloader     updater.ArtifactDownloader
	Applier        updater.BinaryApplier
	PublicKey      ed25519.PublicKey
	StagingDir     string
	CurrentVersion string
	TargetOS       string
	TargetArch     string
}

// DialogDriver abstracts native OS file and folder selection dialogs.
type DialogDriver interface {
	SelectDirectory(ctx context.Context, title string) (string, error)
	SelectFile(ctx context.Context, title string) (string, error)
	SaveFile(ctx context.Context, title, defaultFilename, initialDir, filterDisplay, filterPattern string) (string, error)
}

// PDFPrinter renders the active WebView document directly to a PDF file on disk.
type PDFPrinter interface {
	PrintToPDF(ctx context.Context, outputPath string) error
}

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
	RemoteStoreFactory RemoteStoreFactory
	WatcherFactory     func() (index.FSWatcher, error)
	S3RegionEndpoint   string
	S3RegionClient     *http.Client
	Updater            *UpdaterDeps
	Dialog             DialogDriver
	PDFPrinter         PDFPrinter
	RestartApp         func() error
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
	AppName      string `json:"appName"`
	Version      string `json:"version"`
	Ready        bool   `json:"ready"`
	CheckedAt    string `json:"checkedAt"`
	Detail       string `json:"detail,omitempty"`
	ActiveMindID string `json:"activeMindId,omitempty"`
	SQLiteOK     *bool  `json:"sqliteOk,omitempty"`
	SyncState    string `json:"syncState,omitempty"`
}

// SystemServiceDeps groups explicit dependencies for SystemService.
type SystemServiceDeps struct {
	Clock      ports.Clock
	Registry   mind.RegistryStore
	Sessions   session.GlobalSessionStore
	Updater    *updater.Service
	Dialog     DialogDriver
	PDFPrinter PDFPrinter
	RestartApp func() error
	Logger     *slog.Logger
	Workspace  *WorkspaceService
}

// SystemService exposes application lifecycle and health endpoints to Wails v3 bindings.
type SystemService struct {
	clock            ports.Clock
	registry         mind.RegistryStore
	sessions         session.GlobalSessionStore
	updater          *updater.Service
	dialog           DialogDriver
	pdfPrinter       PDFPrinter
	pdfExportMu      sync.Mutex
	lastPDFExportDir string
	restartApp       func() error
	logger           *slog.Logger
	workspace        *WorkspaceService
}

func NewSystemService(deps SystemServiceDeps) *SystemService {
	return &SystemService{
		clock:      deps.Clock,
		registry:   deps.Registry,
		sessions:   deps.Sessions,
		updater:    deps.Updater,
		dialog:     deps.Dialog,
		pdfPrinter: deps.PDFPrinter,
		restartApp: deps.RestartApp,
		logger:     deps.Logger,
		workspace:  deps.Workspace,
	}
}

// GetUpdateStatus returns the latest cached auto-updater state.
func (s *SystemService) GetUpdateStatus() updater.StatusEvent {
	if s.updater == nil {
		return updater.StatusEvent{
			State:          updater.StateUpToDate,
			CurrentVersion: AppVersion,
		}
	}
	return s.updater.CurrentStatus()
}

// CheckForUpdates checks GitHub Releases for a newer signed update and stages it if available.
func (s *SystemService) CheckForUpdates(ctx context.Context) (updater.StatusEvent, error) {
	if s.updater == nil {
		return s.GetUpdateStatus(), nil
	}
	if _, err := s.updater.CheckAndStage(ctx); err != nil {
		return s.updater.CurrentStatus(), err
	}
	return s.updater.CurrentStatus(), nil
}

// ApplySignedUpdate re-verifies and atomically applies the staged update binary, then restarts the app if configured.
func (s *SystemService) ApplySignedUpdate(ctx context.Context) error {
	if s.updater == nil {
		return updater.ErrUpdateNotReady
	}
	if err := s.updater.ApplyUpdate(ctx); err != nil {
		return err
	}
	if s.restartApp != nil {
		go func() {
			time.Sleep(150 * time.Millisecond)
			if err := s.restartApp(); err != nil && s.logger != nil {
				s.logger.Error("failed restarting application after update", "error", err)
			}
		}()
	}
	return nil
}

// SelectDirectory opens a native directory selection dialog and returns the chosen path (empty if cancelled).
func (s *SystemService) SelectDirectory(ctx context.Context, title string) (string, error) {
	if s.dialog == nil {
		return "", errors.New("native folder dialog unavailable")
	}
	return s.dialog.SelectDirectory(ctx, title)
}

// SelectFile opens a native file selection dialog and returns the chosen path (empty if cancelled).
func (s *SystemService) SelectFile(ctx context.Context, title string) (string, error) {
	if s.dialog == nil {
		return "", errors.New("native file dialog unavailable")
	}
	return s.dialog.SelectFile(ctx, title)
}

// SaveFile opens a native save file dialog and returns the chosen path (empty if cancelled).
func (s *SystemService) SaveFile(ctx context.Context, title, defaultFilename, initialDir, filterDisplay, filterPattern string) (string, error) {
	if s.dialog == nil {
		return "", errors.New("native save dialog unavailable")
	}
	return s.dialog.SaveFile(ctx, title, defaultFilename, initialDir, filterDisplay, filterPattern)
}

// ExportPDF prompts for a destination .pdf path and writes the active WebView document directly to PDF.
// Returns an empty string without error when the user cancels the Save dialog.
func (s *SystemService) ExportPDF(ctx context.Context, defaultFilename, initialDir string) (string, error) {
	if s.dialog == nil {
		return "", errors.New("native save dialog unavailable")
	}
	if s.pdfPrinter == nil {
		return "", errors.New("native PDF printer unavailable")
	}
	name := strings.TrimSpace(defaultFilename)
	if name == "" {
		name = "document.pdf"
	} else if !strings.HasSuffix(strings.ToLower(name), ".pdf") {
		name += ".pdf"
	}

	dir := strings.TrimSpace(initialDir)
	if dir == "" {
		s.pdfExportMu.Lock()
		dir = s.lastPDFExportDir
		s.pdfExportMu.Unlock()
	}

	selected, err := s.dialog.SaveFile(ctx, "Export PDF", name, dir, "PDF Document", "*.pdf")
	if err != nil {
		return "", err
	}
	selected = strings.TrimSpace(selected)
	if selected == "" {
		return "", nil
	}
	if !strings.HasSuffix(strings.ToLower(selected), ".pdf") {
		selected += ".pdf"
	}
	if err := s.pdfPrinter.PrintToPDF(ctx, selected); err != nil {
		return "", err
	}
	s.pdfExportMu.Lock()
	s.lastPDFExportDir = filepath.Dir(selected)
	s.pdfExportMu.Unlock()
	return selected, nil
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
	if s.workspace != nil && s.workspace.mindSvc != nil {
		if active := s.workspace.mindSvc.ActiveMind(); active != nil {
			report.ActiveMindID = active.Manifest.MindID
			sqliteOK := true
			if s.workspace.search != nil {
				if _, err := s.workspace.search.ensureIndexer(context.Background(), active); err != nil {
					sqliteOK = false
					report.Ready = false
					report.Detail = "sqlite index unavailable"
				}
			}
			report.SQLiteOK = &sqliteOK
			if active.Manifest.Sync != nil && active.Manifest.Sync.Enabled {
				report.SyncState = "enabled"
			} else {
				report.SyncState = "disabled"
			}
		}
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
	SessionService    *SessionAppService
	UpdaterService    *updater.Service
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
		Logger:        logger,
	})
	if err != nil {
		return nil, fmt.Errorf("wire SessionManager: %w", err)
	}

	winCoord, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: sessionMgr,
		Driver:         deps.WindowDriver,
		EventBus:       deps.EventBus,
		Clock:          deps.Clock,
		Logger:         logger,
	})
	if err != nil {
		return nil, fmt.Errorf("wire WindowCoordinator: %w", err)
	}

	sessionSvc, err := NewSessionAppService(winCoord)
	if err != nil {
		return nil, fmt.Errorf("wire SessionAppService: %w", err)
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
		deps.RemoteStoreFactory,
		deps.Clock,
		deps.EventBus,
		cfg.DefaultMindsDir,
		logger,
		MediaDeps{
			CaptureDriver:    recorder.NewOSCaptureDriver(),
			CommandRunner:    transcriber.ExecCommandRunner{},
			HTTPClient:       newTrustedHTTPClient(defaultMediaHTTPTimeout),
			WebFetcher:       deps.WebPageFetcher,
			S3RegionEndpoint: deps.S3RegionEndpoint,
			S3RegionClient:   deps.S3RegionClient,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("wire WorkspaceService: %w", err)
	}
	if deps.WatcherFactory != nil {
		workspaceSvc.search.watcherFactory = deps.WatcherFactory
	}
	settingsDir := cfg.AppDataDir
	if strings.TrimSpace(cfg.DefaultMindsDir) != "" {
		settingsDir = filepath.Join(cfg.DefaultMindsDir, ".braindump")
		if migErr := config.MigrateSettingsIfMissing(cfg.AppDataDir, settingsDir); migErr != nil && logger != nil {
			logger.Warn("failed migrating settings.json into Minds .braindump directory", "from", cfg.AppDataDir, "to", settingsDir, "error", migErr)
		}
	}
	workspaceSvc.SetAppSettingsStore(config.NewAppSettingsStore(settingsDir))
	workspaceSvc.ConfigureSemanticModels(filepath.Join(cfg.AppDataDir, "models"), newTrustedHTTPClient(5*time.Minute), nil)

	var updaterSvc *updater.Service
	if deps.Updater != nil {
		updaterSvc, err = updater.NewService(
			updater.Config{
				CurrentVersion: deps.Updater.CurrentVersion,
				PublicKey:      deps.Updater.PublicKey,
				StagingDir:     deps.Updater.StagingDir,
				TargetOS:       deps.Updater.TargetOS,
				TargetArch:     deps.Updater.TargetArch,
			},
			updater.Dependencies{
				ManifestClient: deps.Updater.ManifestClient,
				Downloader:     deps.Updater.Downloader,
				Applier:        deps.Updater.Applier,
				EventBus:       deps.EventBus,
			},
		)
		if err != nil {
			return nil, fmt.Errorf("wire UpdaterService: %w", err)
		}
	}

	sysSvc := NewSystemService(SystemServiceDeps{
		Clock:      deps.Clock,
		Registry:   deps.MindRegistry,
		Sessions:   deps.GlobalSessionStore,
		Updater:    updaterSvc,
		Dialog:     deps.Dialog,
		PDFPrinter: deps.PDFPrinter,
		RestartApp: deps.RestartApp,
		Logger:     logger,
		Workspace:  workspaceSvc,
	})

	return &Container{
		Config:            cfg,
		Logger:            logger,
		Clock:             deps.Clock,
		SecretStore:       deps.SecretStore,
		EventBus:          deps.EventBus,
		BrowserOpener:     deps.BrowserOpener,
		MindFSFactory:     deps.MindFSFactory,
		WebPageFetcher:    deps.WebPageFetcher,
		SystemService:     sysSvc,
		WorkspaceService:  workspaceSvc,
		MindService:       mindSvc,
		EventService:      eventSvc,
		RefactorService:   refactorSvc,
		TemplateService:   templateSvc,
		SessionManager:    sessionMgr,
		WindowCoordinator: winCoord,
		SessionService:    sessionSvc,
		UpdaterService:    updaterSvc,
	}, nil
}

func newTrustedHTTPClient(timeout time.Duration) *http.Client {
	c := weblinks.NewSafeHTTPClient()
	c.Timeout = timeout
	if tr, ok := c.Transport.(*http.Transport); ok && tr != nil {
		tr.Proxy = http.ProxyFromEnvironment
	}
	return c
}
