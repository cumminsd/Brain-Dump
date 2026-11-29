package main

import (
	"context"
	"embed"
	"log"
	"sync"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/adapters/system"
	"github.com/darin/braindump/internal/bootstrap"
	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/weblinks"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

type wailsEventBusAdapter struct {
	app   *application.App
	local *testkit.InMemoryEventBus
}

func newWailsEventBusAdapter() *wailsEventBusAdapter {
	return &wailsEventBusAdapter{local: testkit.NewInMemoryEventBus()}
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

func (d *wailsWindowDriver) registerWindow(id string, win *application.WebviewWindow) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.windows[id] = win
}

func (d *wailsWindowDriver) SpawnWindow(_ context.Context, opts session.SpawnWindowOptions) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.app == nil {
		return nil
	}
	win := d.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             opts.Geometry.WindowID,
		Title:            opts.Title,
		X:                opts.Geometry.X,
		Y:                opts.Geometry.Y,
		Width:            opts.Geometry.Width,
		Height:           opts.Geometry.Height,
		BackgroundColour: application.NewRGB(24, 26, 31),
		URL:              opts.URL,
	})
	d.windows[opts.Geometry.WindowID] = win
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
	if app != nil {
		screens := app.Screen.GetAll()
		if len(screens) > 0 {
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
	}
	return []session.DisplayBounds{
		{ID: "primary", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
	}, nil
}

func main() {
	ctx := context.Background()

	cfg, err := config.LoadDesktopConfig()
	if err != nil {
		log.Fatalf("startup failed: %v", err)
	}

	secretStore, err := system.NewLocalVaultSecretStore(cfg.AppDataDir)
	if err != nil {
		log.Fatalf("secret store initialization failed: %v", err)
	}

	mindRegistry, err := mind.NewFileRegistryStore(cfg.AppDataDir)
	if err != nil {
		log.Fatalf("Mind registry initialization failed: %v", err)
	}

	globalSessionStore, err := session.NewFileGlobalSessionStore(cfg.AppDataDir)
	if err != nil {
		log.Fatalf("global UI session store initialization failed: %v", err)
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
		log.Fatalf("web page fetcher initialization failed: %v", err)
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
	})
	if err != nil {
		log.Fatalf("composition root wiring failed: %v", err)
	}

	app := application.New(application.Options{
		Name:        "Brain Dump",
		Description: "Local-first Markdown knowledge, event, and task workspace",
		Services: []application.Service{
			application.NewService(container.SystemService),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})
	bus.attach(app)
	winDriver.attach(app)

	mainWin := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "Brain Dump",
		Width:            1280,
		Height:           820,
		BackgroundColour: application.NewRGB(24, 26, 31),
		URL:              "/",
	})
	winDriver.registerWindow("main", mainWin)

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
