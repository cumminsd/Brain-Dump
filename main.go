package main

import (
	"context"
	"embed"
	"errors"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/adapters/system"
	"github.com/darin/braindump/internal/bootstrap"
	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/weblinks"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

type wailsEventBusAdapter struct {
	app   *application.App
	local *system.InProcessEventBus
}

func newWailsEventBusAdapter() *wailsEventBusAdapter {
	return &wailsEventBusAdapter{local: system.NewInProcessEventBus()}
}

func (w *wailsEventBusAdapter) attach(app *application.App) {
	w.app = app
}

func (w *wailsEventBusAdapter) Emit(topic string, payload any) {
	w.local.Emit(topic, payload)
	if w.app != nil {
		w.app.Event.Emit(topic, payload)
	}
}

func (w *wailsEventBusAdapter) Subscribe(topic string, handler func(any)) func() {
	return w.local.Subscribe(topic, handler)
}

type wailsWindowDriver struct {
	mu      sync.Mutex
	app     *application.App
	windows map[string]*application.WebviewWindow
}

func newWailsWindowDriver() *wailsWindowDriver {
	return &wailsWindowDriver{
		windows: make(map[string]*application.WebviewWindow),
	}
}

func (d *wailsWindowDriver) attach(app *application.App) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.app = app
}

func (d *wailsWindowDriver) SpawnWindow(_ context.Context, opts session.SpawnWindowOptions) error {
	d.mu.Lock()
	app := d.app
	existing := d.windows[opts.Geometry.WindowID]
	d.mu.Unlock()

	if app == nil {
		return errors.New("wails application not attached to window driver")
	}
	if existing != nil {
		existing.Show()
		existing.Focus()
		return nil
	}

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             opts.Geometry.WindowID,
		Title:            opts.Title,
		X:                opts.Geometry.X,
		Y:                opts.Geometry.Y,
		Width:            opts.Geometry.Width,
		Height:           opts.Geometry.Height,
		BackgroundColour: application.NewRGB(24, 26, 31),
		URL:              opts.URL,
	})
	d.mu.Lock()
	d.windows[opts.Geometry.WindowID] = win
	d.mu.Unlock()
	return nil
}

func (d *wailsWindowDriver) CloseWindow(_ context.Context, windowID string) error {
	d.mu.Lock()
	win, ok := d.windows[windowID]
	delete(d.windows, windowID)
	d.mu.Unlock()
	if ok && win != nil {
		win.Close()
	}
	return nil
}

func (d *wailsWindowDriver) FocusWindow(_ context.Context, windowID string) error {
	d.mu.Lock()
	win, ok := d.windows[windowID]
	d.mu.Unlock()
	if ok && win != nil {
		win.Focus()
	}
	return nil
}

func (d *wailsWindowDriver) ListDisplays(_ context.Context) ([]session.DisplayBounds, error) {
	d.mu.Lock()
	app := d.app
	d.mu.Unlock()
	if app == nil {
		return nil, errors.New("wails application not attached to window driver")
	}
	screens := app.Screen.GetAll()
	if len(screens) == 0 {
		return nil, errors.New("no connected displays reported by Wails screen service")
	}
	out := make([]session.DisplayBounds, 0, len(screens))
	for _, sc := range screens {
		out = append(out, session.DisplayBounds{
			ID:        sc.ID,
			X:         sc.X,
			Y:         sc.Y,
			Width:     sc.Size.Width,
			Height:    sc.Size.Height,
			IsPrimary: sc.IsPrimary,
		})
	}
	return out, nil
}

func parseSlogLevel(level string) slog.Level {
	switch level {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func main() {
	ctx := context.Background()

	cfg, err := config.LoadDesktopConfig()
	if err != nil {
		slog.Error("startup failed", "error", err)
		os.Exit(1)
	}

	slogLevel := parseSlogLevel(cfg.LogLevel)
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slogLevel}))
	slog.SetDefault(logger)

	secretStore, err := system.NewLocalVaultSecretStore(cfg.AppDataDir)
	if err != nil {
		logger.Error("secret store initialization failed", "error", err)
		os.Exit(1)
	}

	mindRegistry, err := mind.NewFileRegistryStore(cfg.AppDataDir)
	if err != nil {
		logger.Error("Mind registry initialization failed", "error", err)
		os.Exit(1)
	}

	globalSessionStore, err := session.NewFileGlobalSessionStore(cfg.AppDataDir)
	if err != nil {
		logger.Error("global UI session store initialization failed", "error", err)
		os.Exit(1)
	}

	bus := newWailsEventBusAdapter()
	winDriver := newWailsWindowDriver()

	webPageFetcher, err := weblinks.NewHTTPFetcher(
		weblinks.NewSafeHTTPClient(),
		weblinks.BlockPrivateHosts,
		10*time.Second,
		256*1024,
	)
	if err != nil {
		logger.Error("web page fetcher initialization failed", "error", err)
		os.Exit(1)
	}

	container, err := bootstrap.BuildContainer(ctx, cfg, bootstrap.Dependencies{
		Clock:              system.NewRealClock(),
		SecretStore:        secretStore,
		EventBus:           bus,
		BrowserOpener:      system.NewOSBrowserOpener(),
		MindFSFactory:      localfs.NewSandboxedMindFS,
		MindScaffolder:     mind.NewOSDirScaffolder(),
		MindRegistry:       mindRegistry,
		GlobalSessionStore: globalSessionStore,
		WindowDriver:       winDriver,
		WebPageFetcher:     webPageFetcher,
		Logger:             logger,
	})
	if err != nil {
		logger.Error("composition root wiring failed", "error", err)
		os.Exit(1)
	}

	var app *application.App
	app = application.New(application.Options{
		Name:        "Brain Dump",
		Description: "Local-first Markdown knowledge, event, and task workspace",
		Logger:      logger,
		LogLevel:    slogLevel,
		Services: []application.Service{
			application.NewService(container.SystemService),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		OnShutdown: func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := container.Close(shutdownCtx); err != nil {
				logger.Error("graceful shutdown error", "error", err)
			}
		},
	})
	bus.attach(app)
	winDriver.attach(app)

	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
		if _, err := container.WindowCoordinator.Bootstrap(ctx); err != nil {
			logger.Error("window session bootstrap failed", "error", err)
		}
	})

	if err := app.Run(); err != nil {
		logger.Error("application run failed", "error", err)
		os.Exit(1)
	}
}
