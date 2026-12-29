package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"embed"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	remoteadapter "github.com/darin/braindump/internal/adapters/remote"
	"github.com/darin/braindump/internal/adapters/system"
	"github.com/darin/braindump/internal/bootstrap"
	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/fsutil"
	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/semantic"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/updater"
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
	mu               sync.Mutex
	app              *application.App
	windows          map[string]*application.WebviewWindow
	lastGeom         map[string]session.WindowGeometry
	suppressSnapshot map[string]bool
	persistTimers    map[string]*time.Timer
	onGeometryChange func(session.WindowGeometry)
	onFilesDropped   func(windowID string, files []string, x, y int)
	onDetachedClosed func(windowID string)
	shuttingDown     atomic.Bool
}

func newWailsWindowDriver() *wailsWindowDriver {
	return &wailsWindowDriver{
		windows:          make(map[string]*application.WebviewWindow),
		lastGeom:         make(map[string]session.WindowGeometry),
		suppressSnapshot: make(map[string]bool),
		persistTimers:    make(map[string]*time.Timer),
	}
}

func (d *wailsWindowDriver) attach(app *application.App) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.app = app
}

func (d *wailsWindowDriver) setGeometryHandler(fn func(session.WindowGeometry)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.onGeometryChange = fn
}

func (d *wailsWindowDriver) setFilesDroppedHandler(fn func(windowID string, files []string, x, y int)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.onFilesDropped = fn
}

func (d *wailsWindowDriver) setDetachedClosedHandler(fn func(windowID string)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.onDetachedClosed = fn
}

func (d *wailsWindowDriver) snapshotWindow(id string, win *application.WebviewWindow, immediate bool) {
	if win == nil {
		return
	}
	installCtrlTabInterceptor(win)
	x, y := win.Position()
	w, h := win.Size()

	d.mu.Lock()
	suppressed := d.suppressSnapshot[id]
	fn := d.onGeometryChange
	prev := d.lastGeom[id]
	if suppressed || fn == nil {
		d.mu.Unlock()
		return
	}
	var ok bool
	w, h, ok = normalizeSnapshotSize(x, y, w, h, prev)
	if !ok {
		d.mu.Unlock()
		return
	}
	geom := session.WindowGeometry{
		WindowID:   id,
		X:          x,
		Y:          y,
		Width:      w,
		Height:     h,
		Maximized:  win.IsMaximised(),
		FullScreen: win.IsFullscreen(),
	}
	d.lastGeom[id] = geom
	if timer, ok := d.persistTimers[id]; ok {
		timer.Stop()
		delete(d.persistTimers, id)
	}
	if !immediate {
		d.persistTimers[id] = time.AfterFunc(300*time.Millisecond, func() {
			d.mu.Lock()
			latest := d.lastGeom[id]
			cb := d.onGeometryChange
			delete(d.persistTimers, id)
			d.mu.Unlock()
			if cb != nil && latest.Width > 0 && latest.Height > 0 {
				cb(latest)
			}
		})
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()

	fn(geom)
}

func normalizeSnapshotSize(x, y, w, h int, prev session.WindowGeometry) (int, int, bool) {
	// On GTK4 WindowClosing/OnShutdown or before initial map, Size() may be (0,0) or (1,1).
	// Ignore completely destroyed (0,0,0,0) reads, and preserve last known W/H if valid.
	if x == 0 && y == 0 && w == 0 && h == 0 {
		return 0, 0, false
	}
	if w < session.MinWindowWidth || h < session.MinWindowHeight {
		if prev.Width >= session.MinWindowWidth && prev.Height >= session.MinWindowHeight {
			return prev.Width, prev.Height, true
		}
		return 0, 0, false
	}
	return w, h, true
}

func (d *wailsWindowDriver) snapshotAll() {
	d.mu.Lock()
	pairs := make([]struct {
		id  string
		win *application.WebviewWindow
	}, 0, len(d.windows))
	for id, win := range d.windows {
		pairs = append(pairs, struct {
			id  string
			win *application.WebviewWindow
		}{id: id, win: win})
	}
	d.mu.Unlock()
	for _, p := range pairs {
		d.snapshotWindow(p.id, p.win, true)
	}
}

func (d *wailsWindowDriver) registerWindow(id string, win *application.WebviewWindow) {
	d.mu.Lock()
	d.windows[id] = win
	d.mu.Unlock()
	if win == nil {
		return
	}
	installCtrlTabInterceptor(win)
	for _, ev := range []events.WindowEventType{
		events.Common.WindowDidMove,
		events.Common.WindowDidResize,
		events.Common.WindowFocus,
		events.Common.WindowLostFocus,
	} {
		win.OnWindowEvent(ev, func(_ *application.WindowEvent) {
			d.snapshotWindow(id, win, false)
		})
	}
	win.OnWindowEvent(events.Common.WindowClosing, func(_ *application.WindowEvent) {
		if id == session.PrimaryWindowID {
			d.shuttingDown.Store(true)
			d.snapshotAll()
			d.mu.Lock()
			app := d.app
			others := make([]*application.WebviewWindow, 0, len(d.windows))
			for otherID, otherWin := range d.windows {
				if otherID != id && otherWin != nil {
					others = append(others, otherWin)
				}
				delete(d.windows, otherID)
			}
			d.mu.Unlock()
			for _, otherWin := range others {
				otherWin.Close()
			}
			if app != nil {
				app.Quit()
			}
			return
		}
		d.handleDetachedWindowClosing(id, win)
	})
	win.OnWindowEvent(events.Common.WindowFilesDropped, func(ev *application.WindowEvent) {
		if ev == nil || ev.Context() == nil {
			return
		}
		files := ev.Context().DroppedFiles()
		if len(files) == 0 {
			return
		}
		details := ev.Context().DropTargetDetails()
		x, y := 0, 0
		if details != nil {
			x, y = details.X, details.Y
		}
		d.mu.Lock()
		fn := d.onFilesDropped
		d.mu.Unlock()
		if fn != nil {
			go fn(id, files, x, y)
		}
	})
}

func (d *wailsWindowDriver) handleDetachedWindowClosing(id string, win *application.WebviewWindow) {
	d.mu.Lock()
	trackedWin, exists := d.windows[id]
	wasTracked := exists && trackedWin == win
	if wasTracked {
		delete(d.windows, id)
	}
	shuttingDown := d.shuttingDown.Load()
	onClosed := d.onDetachedClosed
	d.mu.Unlock()
	if !wasTracked {
		return
	}
	d.snapshotWindow(id, win, true)
	if !shuttingDown && onClosed != nil {
		go onClosed(id)
	}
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
		targetX, targetY := opts.Geometry.X, opts.Geometry.Y
		d.mu.Lock()
		d.suppressSnapshot[opts.Geometry.WindowID] = true
		d.lastGeom[opts.Geometry.WindowID] = opts.Geometry
		d.mu.Unlock()

		if opts.Geometry.Width > 0 && opts.Geometry.Height > 0 {
			existing.SetSize(opts.Geometry.Width, opts.Geometry.Height)
		}
		existing.SetPosition(targetX, targetY)
		existing.Show()
		if !opts.Geometry.Maximized && !opts.Geometry.FullScreen {
			if ax, ay := existing.Position(); ax != targetX || ay != targetY {
				existing.SetPosition(targetX, targetY)
			}
		}
		if opts.Geometry.Maximized {
			existing.Maximise()
		}
		if opts.Geometry.FullScreen {
			existing.Fullscreen()
		}
		existing.Focus()

		d.schedulePostShowGeometryCleanup(opts.Geometry.WindowID, existing, opts.Geometry)
		return nil
	}

	winID := opts.Geometry.WindowID
	d.mu.Lock()
	d.suppressSnapshot[winID] = true
	d.lastGeom[winID] = opts.Geometry
	d.mu.Unlock()

	if d.shuttingDown.Load() {
		d.mu.Lock()
		delete(d.suppressSnapshot, winID)
		d.mu.Unlock()
		return nil
	}
	minW := opts.Geometry.Width
	if minW < session.MinWindowWidth {
		minW = session.MinWindowWidth
	}
	minH := opts.Geometry.Height
	if minH < session.MinWindowHeight {
		minH = session.MinWindowHeight
	}
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             winID,
		Title:            opts.Title,
		InitialPosition:  application.WindowXY,
		X:                opts.Geometry.X,
		Y:                opts.Geometry.Y,
		Width:            opts.Geometry.Width,
		Height:           opts.Geometry.Height,
		MinWidth:         minW,
		MinHeight:        minH,
		EnableFileDrop:   true,
		BackgroundColour: application.NewRGB(24, 26, 31),
		URL:              opts.URL,
	})
	d.registerWindow(winID, win)
	win.SetPosition(opts.Geometry.X, opts.Geometry.Y)
	if opts.Geometry.Maximized {
		win.Maximise()
	}
	if opts.Geometry.FullScreen {
		win.Fullscreen()
	}
	d.schedulePostShowGeometryCleanup(winID, win, opts.Geometry)
	return nil
}

func (d *wailsWindowDriver) schedulePostShowGeometryCleanup(winID string, win *application.WebviewWindow, geom session.WindowGeometry) {
	isNormal := !geom.Maximized && !geom.FullScreen
	time.AfterFunc(150*time.Millisecond, func() {
		d.mu.Lock()
		stillOpen := d.windows[winID] == win
		d.mu.Unlock()
		if stillOpen && isNormal {
			win.SetMinSize(session.MinWindowWidth, session.MinWindowHeight)
			ax, ay := win.Position()
			dx := geom.X - ax
			dy := geom.Y - ay
			if dx != 0 || dy != 0 {
				if dx >= -16 && dx <= 16 && dy >= -64 && dy <= 64 {
					win.SetPosition(geom.X+dx, geom.Y+dy)
				} else {
					win.SetPosition(geom.X, geom.Y)
				}
			}
		}
		d.mu.Lock()
		delete(d.suppressSnapshot, winID)
		d.mu.Unlock()
	})
}

func (d *wailsWindowDriver) closeAllWindows() {
	d.mu.Lock()
	wins := make([]*application.WebviewWindow, 0, len(d.windows))
	for id, win := range d.windows {
		if win != nil {
			wins = append(wins, win)
		}
		delete(d.windows, id)
	}
	d.mu.Unlock()
	for _, win := range wins {
		win.Close()
	}
}

func (d *wailsWindowDriver) CloseWindow(_ context.Context, windowID string) error {
	d.mu.Lock()
	win, ok := d.windows[windowID]
	delete(d.windows, windowID)
	delete(d.lastGeom, windowID)
	delete(d.suppressSnapshot, windowID)
	if timer, hasTimer := d.persistTimers[windowID]; hasTimer {
		timer.Stop()
		delete(d.persistTimers, windowID)
	}
	d.mu.Unlock()
	if ok && win != nil {
		win.Close()
	}
	return nil
}

func (d *wailsWindowDriver) activeWebviewWindow() *application.WebviewWindow {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, win := range d.windows {
		if win != nil && win.IsFocused() {
			return win
		}
	}
	if mainWin, ok := d.windows["main"]; ok && mainWin != nil {
		return mainWin
	}
	for _, win := range d.windows {
		if win != nil {
			return win
		}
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

func (d *wailsWindowDriver) ListDisplays(ctx context.Context) ([]session.DisplayBounds, error) {
	d.mu.Lock()
	app := d.app
	d.mu.Unlock()
	if app == nil {
		return nil, errors.New("wails application not attached to window driver")
	}

	// On Linux GTK, Wails' processAndCacheScreens runs asynchronously on Linux.ApplicationStartup
	// alongside Common.ApplicationStarted; wait briefly for ScreenManager to finish populating.
	screens := app.Screen.GetAll()
	for attempt := 0; len(screens) == 0 && attempt < 20; attempt++ {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
		screens = app.Screen.GetAll()
	}
	if len(screens) == 0 {
		if primary := app.Screen.GetPrimary(); primary != nil {
			screens = []*application.Screen{primary}
		}
	}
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

func cleanupStartupArtifacts(appDataDir, currentVersion string, logger *slog.Logger) {
	if removed, err := system.CleanupStaleTempFiles(appDataDir); err != nil {
		logger.Warn("startup temp file cleanup failed", "dir", appDataDir, "removed", removed, "error", err)
	} else if removed > 0 {
		logger.Info("cleaned stale temp files", "dir", appDataDir, "removed", removed)
	}

	updatesDir := filepath.Join(appDataDir, "updates")
	if removed, err := updater.CleanupStagedUpdates(updatesDir, currentVersion); err != nil {
		logger.Warn("startup staged update cleanup failed", "dir", updatesDir, "removed", removed, "error", err)
	} else if removed > 0 {
		logger.Info("cleaned stale staged updates", "dir", updatesDir, "removed", removed)
	}

	if exePath, exeErr := os.Executable(); exeErr == nil {
		oldExe := exePath + ".old"
		if err := fsutil.RemoveWithRetry(oldExe); err == nil {
			logger.Info("cleaned previous executable backup", "path", oldExe)
		} else if !errors.Is(err, os.ErrNotExist) {
			logger.Warn("failed cleaning previous executable backup", "path", oldExe, "error", err)
		}
	}
}

func parseSlogLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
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

const (
	persistentLogMaxBytes   = 5 * 1024 * 1024 // 5 MiB per rotated log file
	persistentLogMaxBackups = 3
)

func initAppLogger(appDataDir, level string) (*slog.Logger, func()) {
	slogLevel := parseSlogLevel(level)
	opts := &slog.HandlerOptions{Level: slogLevel}

	logPath := filepath.Join(appDataDir, "logs", "braindump.log")
	rotWriter, err := system.NewRotatingFileWriter(logPath, persistentLogMaxBytes, persistentLogMaxBackups)
	if err != nil {
		logger := slog.New(slog.NewTextHandler(os.Stderr, opts))
		logger.Warn("persistent log file initialization failed; logging to stderr only", "path", logPath, "error", err)
		return logger, func() {}
	}

	mw := io.MultiWriter(os.Stderr, rotWriter)
	logger := slog.New(slog.NewTextHandler(mw, opts))
	return logger, func() {
		_ = rotWriter.Close()
	}
}

func logStartupBanner(logger *slog.Logger, cfg config.AppConfig) {
	if logger == nil {
		return
	}
	logger.Info(
		"braindump starting",
		"version", bootstrap.AppVersion,
		"logLevel", cfg.LogLevel,
		"appDataDir", cfg.AppDataDir,
		"defaultMindsDir", cfg.DefaultMindsDir,
		"updaterConfigured", strings.TrimSpace(bootstrap.AppUpdatePublicKey) != "",
		"goos", runtime.GOOS,
		"goarch", runtime.GOARCH,
	)
}

func main() {
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	var updateWG sync.WaitGroup
	runDone := make(chan struct{})
	closeRunDone := sync.OnceFunc(func() { close(runDone) })

	cfg, err := config.LoadDesktopConfig()
	if err != nil {
		slog.Error("startup failed", "error", err)
		os.Exit(1)
	}

	logger, closeLog := initAppLogger(cfg.AppDataDir, cfg.LogLevel)
	defer closeLog()
	slog.SetDefault(logger)
	logStartupBanner(logger, cfg)

	secretStore, err := system.NewKeychainSealedSecretStore(
		cfg.AppDataDir,
		system.NewOSKeyringBackend(),
		system.DefaultKeyringService,
		system.DefaultKeyringAccount,
	)
	if err != nil {
		logger.Error("secret store initialization failed", "error", err)
		os.Exit(1)
	}

	mindsSystemDir := filepath.Join(cfg.DefaultMindsDir, ".braindump")
	if migErr := mind.MigrateRegistryIfMissing(cfg.AppDataDir, mindsSystemDir); migErr != nil {
		logger.Warn("Mind registry migration warning", "from", cfg.AppDataDir, "to", mindsSystemDir, "error", migErr)
	}
	mindRegistry, err := mind.NewConsolidatedFileRegistryStore(mindsSystemDir, cfg.DefaultMindsDir)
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
	dialogDriver := &wailsDialogDriver{}
	pdfPrinter := &wailsPDFPrinter{winDriver: winDriver}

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

	var app *application.App
	clock := system.NewRealClock()
	container, err := bootstrap.BuildContainer(ctx, cfg, bootstrap.Dependencies{
		Clock:              clock,
		SecretStore:        secretStore,
		EventBus:           bus,
		BrowserOpener:      system.NewOSBrowserOpener(),
		MindFSFactory:      localfs.NewSandboxedMindFS,
		MindScaffolder:     mind.NewOSDirScaffolder(),
		MindRegistry:       mindRegistry,
		GlobalSessionStore: globalSessionStore,
		WindowDriver:       winDriver,
		WebPageFetcher:     webPageFetcher,
		RemoteStoreFactory: remoteadapter.NewDefaultRemoteStoreFactory(clock),
		WatcherFactory:     index.NewFSNotifyWatcher,
		Updater:            buildUpdaterDeps(cfg, logger),
		Dialog:             dialogDriver,
		PDFPrinter:         pdfPrinter,
		RestartApp: func() error {
			exePath, exeErr := os.Executable()
			if exeErr != nil {
				return exeErr
			}
			cmd := exec.Command(exePath, os.Args[1:]...)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if startErr := cmd.Start(); startErr != nil {
				return startErr
			}
			if app != nil {
				app.Quit()
			}
			return nil
		},
		Logger: logger,
	})
	if err != nil {
		logger.Error("composition root wiring failed", "error", err)
		os.Exit(1)
	}

	app = application.New(application.Options{
		Name:        "Brain Dump",
		Description: "Local-first Markdown knowledge, event, and task workspace",
		Logger:      logger,
		LogLevel:    parseSlogLevel(cfg.LogLevel),
		Services: []application.Service{
			application.NewService(container.SystemService),
			application.NewService(container.WorkspaceService),
			application.NewService(container.SessionService),
		},
		Assets: application.AssetOptions{
			Handler: newMindAssetHandler(application.AssetFileServerFS(assets), container.WorkspaceService),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		Windows: application.WindowsOptions{
			WebviewUserDataPath: filepath.Join(cfg.AppDataDir, "webview2"),
		},
		OnShutdown: func() {
			winDriver.shuttingDown.Store(true)
			closeRunDone()
			stopSignals()
			waitGroupWithTimeout(&updateWG, 1*time.Second)
			winDriver.snapshotAll()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			if err := container.Close(shutdownCtx); err != nil {
				logger.Error("graceful shutdown error", "error", err)
			}
			winDriver.closeAllWindows()
		},
	})
	go watchShutdownSignal(ctx, runDone, logger, app.Quit)
	bus.attach(app)
	winDriver.attach(app)
	dialogDriver.attach(app)
	winDriver.setGeometryHandler(func(geom session.WindowGeometry) {
		geomCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := container.WindowCoordinator.UpdateWindowGeometry(geomCtx, geom); err != nil {
			logger.Warn("window geometry update failed", "windowId", geom.WindowID, "error", err)
		}
	})
	winDriver.setDetachedClosedHandler(func(winID string) {
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := container.WindowCoordinator.CloseDetachedWindow(closeCtx, winID); err != nil {
			logger.Warn("close detached window persist failed", "windowId", winID, "error", err)
		}
	})
	winDriver.setFilesDroppedHandler(func(winID string, files []string, x, y int) {
		imported, err := container.WorkspaceService.ImportLocalFiles(ctx, files)
		if err != nil {
			logger.Warn("file drop import failed", "windowId", winID, "error", err)
			app.Event.Emit("editor.filesDropped", map[string]any{
				"windowId": winID,
				"x":        x,
				"y":        y,
				"links":    []string{},
				"error":    err.Error(),
			})
			return
		}
		links := make([]string, 0, len(imported))
		for _, item := range imported {
			links = append(links, item.LinkMarkdown)
		}
		app.Event.Emit("editor.filesDropped", map[string]any{
			"windowId": winID,
			"x":        x,
			"y":        y,
			"links":    links,
		})
	})

	mainOpts := application.WebviewWindowOptions{
		Name:             "main",
		Title:            "Brain Dump",
		Width:            1280,
		Height:           820,
		MinWidth:         session.MinWindowWidth,
		MinHeight:        session.MinWindowHeight,
		Hidden:           true,
		EnableFileDrop:   true,
		BackgroundColour: application.NewRGB(24, 26, 31),
		URL:              "/",
	}
	if savedSession, loadErr := globalSessionStore.LoadGlobalSession(ctx); loadErr == nil {
		for _, w := range savedSession.Windows {
			if w.WindowID == session.PrimaryWindowID || w.IsPrimary {
				if w.Width >= session.MinWindowWidth && w.Height >= session.MinWindowHeight {
					mainOpts.Width = w.Width
					mainOpts.Height = w.Height
				}
				mainOpts.InitialPosition = application.WindowXY
				mainOpts.X = w.X
				mainOpts.Y = w.Y
				break
			}
		}
	}
	mainWin := app.Window.NewWithOptions(mainOpts)
	winDriver.registerWindow("main", mainWin)

	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
		go func() {
			if _, err := container.WindowCoordinator.Bootstrap(ctx); err != nil {
				logger.Error("window session bootstrap failed", "error", err)
				mainWin.Show()
				mainWin.Focus()
			}
			cleanupStartupArtifacts(cfg.AppDataDir, bootstrap.AppVersion, logger)
			if embModel := loadLocalEmbeddingModel(cfg.AppDataDir, mindsSystemDir, logger); embModel != nil {
				container.WorkspaceService.SetEmbeddingProvider(embModel)
			}
			container.WorkspaceService.RunStartupChecksAsync(ctx, cfg.AppDataDir)
			if container.UpdaterService != nil {
				startPeriodicUpdateChecks(ctx, &updateWG, defaultUpdateCheckInterval, logger, func(checkCtx context.Context) error {
					_, err := container.UpdaterService.CheckAndStage(checkCtx)
					return err
				})
			}
		}()
	})

	if err := app.Run(); err != nil {
		closeRunDone()
		stopSignals()
		waitGroupWithTimeout(&updateWG, 1*time.Second)
		logger.Error("application run failed", "error", err)
		os.Exit(1)
	}
	closeRunDone()
	stopSignals()
	waitGroupWithTimeout(&updateWG, 1*time.Second)
}

type mindAssetReader interface {
	ReadHTMLAssetBytes(ctx context.Context, relPath string) ([]byte, error)
	ReadAudioAssetBytes(ctx context.Context, relPath string) ([]byte, error)
}

func audioContentType(relPath string) string {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(relPath))) {
	case ".flac":
		return "audio/flac"
	case ".wav":
		return "audio/wav"
	case ".mp3":
		return "audio/mpeg"
	case ".ogg", ".opus":
		return "audio/ogg"
	case ".m4a":
		return "audio/mp4"
	case ".aac":
		return "audio/aac"
	case ".webm":
		return "audio/webm"
	default:
		return "application/octet-stream"
	}
}

func newMindAssetHandler(fsHandler http.Handler, ws mindAssetReader) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/__mind_html__" {
			relPath := r.URL.Query().Get("path")
			data, err := ws.ReadHTMLAssetBytes(r.Context(), relPath)
			if err != nil {
				http.Error(w, err.Error(), http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(data)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/__mind_audio__" {
			relPath := r.URL.Query().Get("path")
			data, err := ws.ReadAudioAssetBytes(r.Context(), relPath)
			if err != nil {
				http.Error(w, err.Error(), http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", audioContentType(relPath))
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "no-store")
			http.ServeContent(w, r, filepath.Base(relPath), time.Time{}, bytes.NewReader(data))
			return
		}
		fsHandler.ServeHTTP(w, r)
	})
}

func waitGroupWithTimeout(wg *sync.WaitGroup, timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

func watchShutdownSignal(ctx context.Context, done <-chan struct{}, logger *slog.Logger, quit func()) {
	select {
	case <-done:
		return
	case <-ctx.Done():
		select {
		case <-done:
			return
		default:
		}
		if logger != nil {
			logger.Info("received shutdown signal; quitting application")
		}
		if quit != nil {
			quit()
		}
	}
}

const defaultUpdateCheckInterval = 4 * time.Hour

func runSingleUpdateCheck(ctx context.Context, logger *slog.Logger, checkFn func(context.Context) error) {
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := checkFn(checkCtx); err != nil && !errors.Is(err, context.Canceled) && logger != nil {
		logger.Warn("background update check failed", "error", err)
	}
}

func startPeriodicUpdateChecks(
	ctx context.Context,
	wg *sync.WaitGroup,
	interval time.Duration,
	logger *slog.Logger,
	checkFn func(context.Context) error,
) {
	if checkFn == nil {
		return
	}
	if interval <= 0 {
		interval = defaultUpdateCheckInterval
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		runSingleUpdateCheck(ctx, logger, checkFn)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runSingleUpdateCheck(ctx, logger, checkFn)
			}
		}
	}()
}

func startTrackedUpdateCheck(
	ctx context.Context,
	wg *sync.WaitGroup,
	logger *slog.Logger,
	checkFn func(context.Context) error,
) {
	if checkFn == nil {
		return
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		runSingleUpdateCheck(ctx, logger, checkFn)
	}()
}

func loadLocalEmbeddingModel(appDataDir, settingsDir string, logger *slog.Logger) semantic.EmbeddingProvider {
	modelsDir := filepath.Join(appDataDir, "models")
	if err := config.MigrateSettingsIfMissing(appDataDir, settingsDir); err != nil && logger != nil {
		logger.Warn("failed migrating settings.json into Minds .braindump directory", "from", appDataDir, "to", settingsDir, "error", err)
	}
	store := config.NewAppSettingsStore(settingsDir)
	if settings, err := store.MigrateLegacyActiveModels(modelsDir); err == nil {
		chosen := strings.TrimSpace(settings.SemanticModelID)
		if chosen != "" {
			candidate := filepath.Join(modelsDir, chosen)
			if semantic.IsModelInstalled(modelsDir, chosen) {
				model, loadErr := semantic.LoadSafetensorsModel(candidate, chosen)
				if loadErr == nil {
					logger.Info("loaded local pure-Go embedding model", "modelId", model.ModelID(), "dimensions", model.Dimensions())
					return model
				}
				logger.Warn("failed loading active local embedding model", "modelDir", candidate, "error", loadErr)
			}
		} else if _, statErr := os.Stat(filepath.Join(settingsDir, config.SettingsFileName)); statErr == nil {
			// settings.json exists and SemanticModelID is explicitly empty (disabled).
			return nil
		}
	}
	entries, err := os.ReadDir(modelsDir)
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if !semantic.IsModelInstalled(modelsDir, entry.Name()) {
			continue
		}
		candidate := filepath.Join(modelsDir, entry.Name())
		model, loadErr := semantic.LoadSafetensorsModel(candidate, entry.Name())
		if loadErr != nil {
			logger.Warn("failed loading local embedding model", "modelDir", candidate, "error", loadErr)
			continue
		}
		logger.Info("loaded local pure-Go embedding model", "modelId", model.ModelID(), "dimensions", model.Dimensions())
		return model
	}
	return nil
}

func buildUpdaterDeps(cfg config.AppConfig, logger *slog.Logger) *bootstrap.UpdaterDeps {
	encodedKey := strings.TrimSpace(bootstrap.AppUpdatePublicKey)
	if encodedKey == "" {
		return nil
	}
	pubBytes, err := base64.StdEncoding.DecodeString(encodedKey)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		logger.Error("invalid AppUpdatePublicKey configuration", "error", err)
		os.Exit(1)
	}
	httpClient := updater.NewSafeUpdaterHTTPClient(60 * time.Second)
	manifestClient, err := updater.NewGitHubReleaseManifestClient(
		httpClient,
		"https://github.com/cumminsd/Brain-Dump/releases/latest/download/manifest.json",
		"https://github.com/cumminsd/Brain-Dump/releases/latest/download/manifest.json.sig",
	)
	if err != nil {
		logger.Error("updater manifest client init failed", "error", err)
		os.Exit(1)
	}
	downloader, err := updater.NewHTTPArtifactDownloader(httpClient, 0)
	if err != nil {
		logger.Error("updater artifact downloader init failed", "error", err)
		os.Exit(1)
	}
	exePath, err := os.Executable()
	if err != nil {
		logger.Error("resolve executable path for updater failed", "error", err)
		os.Exit(1)
	}
	applier, err := updater.NewAtomicFileBinaryApplier(exePath)
	if err != nil {
		logger.Error("updater binary applier init failed", "error", err)
		os.Exit(1)
	}
	return &bootstrap.UpdaterDeps{
		ManifestClient: manifestClient,
		Downloader:     downloader,
		Applier:        applier,
		PublicKey:      ed25519.PublicKey(pubBytes),
		StagingDir:     filepath.Join(cfg.AppDataDir, "updates"),
		CurrentVersion: bootstrap.AppVersion,
		TargetOS:       runtime.GOOS,
		TargetArch:     runtime.GOARCH,
	}
}

type wailsDialogDriver struct {
	mu  sync.Mutex
	app *application.App
}

func (d *wailsDialogDriver) attach(app *application.App) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.app = app
}

func (d *wailsDialogDriver) SelectDirectory(_ context.Context, title string) (string, error) {
	d.mu.Lock()
	app := d.app
	d.mu.Unlock()
	if app == nil {
		return "", errors.New("application not initialized")
	}
	if strings.TrimSpace(title) == "" {
		title = "Select Folder"
	}
	return app.Dialog.OpenFile().
		SetTitle(title).
		CanChooseDirectories(true).
		CanChooseFiles(false).
		PromptForSingleSelection()
}

func (d *wailsDialogDriver) SelectFile(_ context.Context, title string) (string, error) {
	d.mu.Lock()
	app := d.app
	d.mu.Unlock()
	if app == nil {
		return "", errors.New("application not initialized")
	}
	if strings.TrimSpace(title) == "" {
		title = "Select File"
	}
	return app.Dialog.OpenFile().
		SetTitle(title).
		CanChooseDirectories(false).
		CanChooseFiles(true).
		PromptForSingleSelection()
}

func (d *wailsDialogDriver) SaveFile(_ context.Context, title, defaultFilename, initialDir, filterDisplay, filterPattern string) (string, error) {
	d.mu.Lock()
	app := d.app
	d.mu.Unlock()
	if app == nil {
		return "", errors.New("application not initialized")
	}
	if strings.TrimSpace(title) == "" {
		title = "Save File"
	}
	dlg := app.Dialog.SaveFile().
		SetMessage(title).
		CanCreateDirectories(true)
	if strings.TrimSpace(initialDir) != "" {
		dlg.SetDirectory(initialDir)
	}
	if strings.TrimSpace(defaultFilename) != "" {
		dlg.SetFilename(defaultFilename)
	}
	if strings.TrimSpace(filterDisplay) != "" && strings.TrimSpace(filterPattern) != "" {
		dlg.AddFilter(filterDisplay, filterPattern)
	}
	return dlg.PromptForSingleSelection()
}

type wailsPDFPrinter struct {
	winDriver *wailsWindowDriver
}

func (p *wailsPDFPrinter) PrintToPDF(ctx context.Context, outputPath string) error {
	if p.winDriver == nil {
		return errors.New("window driver unavailable")
	}
	win := p.winDriver.activeWebviewWindow()
	if win == nil {
		return errors.New("no active window available for PDF export")
	}
	return printWebviewToPDF(ctx, win, outputPath)
}
