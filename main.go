package main

import (
	"context"
	"embed"
	"log"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/adapters/system"
	"github.com/darin/braindump/internal/bootstrap"
	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/testkit"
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

	bus := newWailsEventBusAdapter()

	container, err := bootstrap.BuildContainer(ctx, cfg, bootstrap.Dependencies{
		Clock:         system.NewRealClock(),
		SecretStore:   secretStore,
		EventBus:      bus,
		BrowserOpener: system.NewOSBrowserOpener(),
		MindFSFactory: localfs.NewSandboxedMindFS,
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

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "Brain Dump",
		Width:            1280,
		Height:           820,
		BackgroundColour: application.NewRGB(24, 26, 31),
		URL:              "/",
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
