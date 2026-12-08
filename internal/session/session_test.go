package session_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
)

func TestClampWindowGeometry_UnpluggedAndVisibleMonitors(t *testing.T) {
	t.Parallel()

	primary := session.DisplayBounds{
		ID:        "disp-laptop",
		X:         0,
		Y:         0,
		Width:     1920,
		Height:    1080,
		IsPrimary: true,
	}
	externalRight := session.DisplayBounds{
		ID:        "disp-4k",
		X:         1920,
		Y:         0,
		Width:     3840,
		Height:    2160,
		IsPrimary: false,
	}

	t.Run("preserves geometry when window is on connected external monitor", func(t *testing.T) {
		win := session.WindowGeometry{
			WindowID:  "undock-1",
			X:         2200,
			Y:         120,
			Width:     1600,
			Height:    1200,
			MonitorID: "disp-4k",
		}
		got := session.ClampWindowGeometry(win, []session.DisplayBounds{primary, externalRight})
		if got.X != 2200 || got.Y != 120 || got.Width != 1600 || got.Height != 1200 {
			t.Fatalf("unexpected clamped geometry: %+v", got)
		}
		if got.MonitorID != "disp-4k" {
			t.Fatalf("expected monitorId disp-4k, got %q", got.MonitorID)
		}
	})

	t.Run("clamps off-screen window from unplugged monitor onto primary display while preserving valid dimensions", func(t *testing.T) {
		win := session.WindowGeometry{
			WindowID:  "undock-1",
			X:         2400,
			Y:         150,
			Width:     1200,
			Height:    800,
			MonitorID: "disp-4k",
		}
		got := session.ClampWindowGeometry(win, []session.DisplayBounds{primary})
		if got.Width != 1200 || got.Height != 800 {
			t.Fatalf("expected dimensions 1200x800 preserved, got %dx%d", got.Width, got.Height)
		}
		if got.X < 0 || got.X+got.Width > primary.Width || got.Y < 0 || got.Y+got.Height > primary.Height {
			t.Fatalf("expected window clamped within primary display, got %+v", got)
		}
		if got.MonitorID != "disp-laptop" {
			t.Fatalf("expected MonitorID updated to disp-laptop, got %q", got.MonitorID)
		}
	})

	t.Run("clamps window when fewer than 64px of titlebar are visible horizontally or vertically", func(t *testing.T) {
		// Only 40px horizontally visible on 1920x1080 display
		barelyVisibleHoriz := session.WindowGeometry{
			WindowID: "main",
			X:        1880,
			Y:        100,
			Width:    1000,
			Height:   700,
		}
		gotH := session.ClampWindowGeometry(barelyVisibleHoriz, []session.DisplayBounds{primary})
		if gotH.X+gotH.Width > primary.Width || gotH.X < 0 {
			t.Fatalf("expected horizontal sliver clamped inside display, got %+v", gotH)
		}

		// Only 30px vertically visible at bottom of 1080p display
		barelyVisibleVert := session.WindowGeometry{
			WindowID: "main",
			X:        200,
			Y:        1050,
			Width:    1000,
			Height:   700,
		}
		gotV := session.ClampWindowGeometry(barelyVisibleVert, []session.DisplayBounds{primary})
		if gotV.Y+gotV.Height > primary.Height || gotV.Y < 0 {
			t.Fatalf("expected vertical sliver clamped inside display, got %+v", gotV)
		}
	})

	t.Run("shrinks oversized 4K window dimensions to fit smaller laptop screen", func(t *testing.T) {
		huge := session.WindowGeometry{
			WindowID: "main",
			X:        2000,
			Y:        50,
			Width:    3200,
			Height:   1800,
		}
		got := session.ClampWindowGeometry(huge, []session.DisplayBounds{primary})
		if got.Width != 1920 || got.Height != 1080 || got.X != 0 || got.Y != 0 {
			t.Fatalf("expected oversized window clamped to 1920x1080@(0,0), got %+v", got)
		}
	})
}

func TestClampDrawerWidth_Bounds240To400(t *testing.T) {
	t.Parallel()
	if got := session.ClampDrawerWidth(0); got != session.DefaultDrawerWidth {
		t.Fatalf("got %d, want default %d", got, session.DefaultDrawerWidth)
	}
	if got := session.ClampDrawerWidth(120); got != 240 {
		t.Fatalf("got %d, want 240", got)
	}
	if got := session.ClampDrawerWidth(310); got != 310 {
		t.Fatalf("got %d, want 310", got)
	}
	if got := session.ClampDrawerWidth(999); got != 400 {
		t.Fatalf("got %d, want 400", got)
	}
}

func TestSessionManager_FailFastValidationAndWorkspaceRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC))

	// Fail fast when dependencies are missing
	if _, err := session.NewSessionManager(session.ManagerConfig{}); err == nil {
		t.Fatal("expected error for missing dependencies")
	}

	minds := map[string]*testkit.InMemoryMindFS{
		"/minds/work":     testkit.NewInMemoryMindFS(),
		"/minds/personal": testkit.NewInMemoryMindFS(),
	}
	factory := func(mindRootDir string) (ports.MindFS, error) {
		fs, ok := minds[mindRootDir]
		if !ok {
			return nil, errors.New("unknown mind")
		}
		return fs, nil
	}

	globalStore := session.NewInMemoryGlobalSessionStore()
	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:   globalStore,
		MindFSFactory: factory,
		Clock:         clock,
	})
	if err != nil {
		t.Fatalf("NewSessionManager failed: %v", err)
	}

	ws := session.MindWorkspace{
		Windows: map[string]session.WindowLayoutState{
			"main": {
				WindowID:       "main",
				DockviewLayout: json.RawMessage(`{"grid":{"orientation":"HORIZONTAL"}}`),
				Panes: []session.PaneState{
					{
						PaneID: "pane-1",
						Tabs: []session.TabState{
							{
								TabID:     "tab-alpha",
								URI:       "Projects/Project-Alpha.md",
								Title:     "Project-Alpha.md",
								Pinned:    true,
								IsActive:  true,
								Cursor:    session.CursorPosition{Line: 42, Column: 8},
								ScrollTop: 312.5,
								FoldedRanges: []session.LineRange{
									{StartLine: 10, EndLine: 20},
								},
							},
							{
								TabID:  "tab-spec",
								URI:    "assets/pdfs/Spec.pdf",
								Title:  "Spec.pdf",
								Viewer: session.ViewerState{PDFPage: 3, Zoom: 1.25},
							},
						},
					},
				},
			},
		},
		ToolPanel: session.LeftToolPanelState{
			Expanded:            true,
			DrawerWidth:         520, // out-of-range -> must clamp to 400
			ActiveTool:          "explorer",
			ExpandedFolders:     []string{"Projects", "assets"},
			TodoFilterState:     session.TodoFilterState{GroupBy: "category", FilterMode: "open"},
			BacklinksDrawerOpen: true,
			HistoryDrawerOpen:   false,
		},
	}

	if err := mgr.SaveMindWorkspace(ctx, "/minds/work", ws); err != nil {
		t.Fatalf("SaveMindWorkspace failed: %v", err)
	}

	loaded, err := mgr.LoadMindWorkspace(ctx, "/minds/work")
	if err != nil {
		t.Fatalf("LoadMindWorkspace failed: %v", err)
	}
	if loaded.ToolPanel.DrawerWidth != 400 {
		t.Fatalf("expected DrawerWidth clamped to 400, got %d", loaded.ToolPanel.DrawerWidth)
	}
	gotTab := loaded.Windows["main"].Panes[0].Tabs[0]
	if !gotTab.Pinned || gotTab.Cursor.Line != 42 || gotTab.ScrollTop != 312.5 {
		t.Fatalf("unexpected restored tab state: %+v", gotTab)
	}
	gotPDF := loaded.Windows["main"].Panes[0].Tabs[1]
	if gotPDF.Viewer.PDFPage != 3 || gotPDF.Viewer.Zoom != 1.25 {
		t.Fatalf("unexpected restored viewer state: %+v", gotPDF.Viewer)
	}
}

func TestWindowCoordinator_UndockRedockAndRefactorMoveSync(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 30, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	mindFS := testkit.NewInMemoryMindFS()

	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore: session.NewInMemoryGlobalSessionStore(),
		MindFSFactory: func(string) (ports.MindFS, error) {
			return mindFS, nil
		},
		Clock: clock,
	})
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}

	displays := []session.DisplayBounds{
		{ID: "primary", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
	}
	driver := session.NewFakeNativeWindowDriver(displays)

	coord, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr,
		Driver:         driver,
		EventBus:       bus,
		Clock:          clock,
	})
	if err != nil {
		t.Fatalf("NewWindowCoordinator: %v", err)
	}
	defer coord.Close()

	initialWS := session.MindWorkspace{
		Windows: map[string]session.WindowLayoutState{
			"main": {
				WindowID: "main",
				Panes: []session.PaneState{
					{
						PaneID: "pane-left",
						Tabs: []session.TabState{
							{TabID: "t1", URI: "Projects/Alpha.md", Title: "Alpha.md", Pinned: true, IsActive: true},
						},
					},
					{
						PaneID: "pane-right",
						Tabs: []session.TabState{
							{
								TabID:     "t2",
								URI:       "People/Sara.md",
								Title:     "Sara.md",
								Pinned:    true,
								IsActive:  true,
								Cursor:    session.CursorPosition{Line: 19, Column: 4},
								ScrollTop: 180,
							},
							{
								TabID: "t3",
								URI:   "events/2026-11-28T10-00-00.md",
								Title: "2026-11-28T10-00-00.md",
							},
						},
					},
				},
			},
		},
		ToolPanel: session.LeftToolPanelState{Expanded: true, DrawerWidth: 280, ActiveTool: "explorer"},
	}
	mainWin := session.WindowGeometry{
		WindowID:  "main",
		IsPrimary: true,
		X:         100,
		Y:         80,
		Width:     1400,
		Height:    900,
		MonitorID: "primary",
	}
	if err := coord.SetWorkspaceState(ctx, "/minds/work", initialWS, []session.WindowGeometry{mainWin}); err != nil {
		t.Fatalf("SetWorkspaceState: %v", err)
	}

	var undockedEvents int
	var redockedEvents int
	var movedEvents int
	unsub1 := bus.Subscribe(session.TopicWindowUndocked, func(any) { undockedEvents++ })
	defer unsub1()
	unsub2 := bus.Subscribe(session.TopicWindowRedocked, func(any) { redockedEvents++ })
	defer unsub2()
	unsub3 := bus.Subscribe(session.TopicWorkspaceTabsUpdated, func(any) { movedEvents++ })
	defer unsub3()

	// 1. Undock pane-right to a new OS window (requested off-screen X=5000 -> clamped to primary)
	undockGeom, undockLayout, err := coord.UndockGroupToNewWindow(ctx, session.UndockRequest{
		SourceWindowID: "main",
		SourcePaneID:   "pane-right",
		TargetWindowID: "undock-notes",
		Geometry: session.WindowGeometry{
			X:      5000,
			Y:      120,
			Width:  900,
			Height: 700,
		},
	})
	if err != nil {
		t.Fatalf("UndockGroupToNewWindow: %v", err)
	}
	if undockGeom.WindowID != "undock-notes" || undockGeom.X+undockGeom.Width > 1920 {
		t.Fatalf("expected clamped undock geometry, got %+v", undockGeom)
	}
	if len(undockLayout.Panes) != 1 || len(undockLayout.Panes[0].Tabs) != 2 {
		t.Fatalf("expected 2 torn-out tabs in new window, got %+v", undockLayout)
	}
	if _, ok := driver.SpawnedWindows()["undock-notes"]; !ok {
		t.Fatal("expected FakeNativeWindowDriver to spawn undock-notes")
	}
	if undockedEvents != 1 {
		t.Fatalf("expected 1 WindowUndocked event, got %d", undockedEvents)
	}

	// 2. Emit refactor.moved on EventBus and verify open tab in undocked window updates live
	bus.Emit(session.TopicRefactorMoved, session.FileMoveEvent{
		OldPath: "People/Sara.md",
		NewPath: "Coworkers/Sara-Chen.md",
	})
	if movedEvents != 1 {
		t.Fatalf("expected 1 WorkspaceTabsUpdated event, got %d", movedEvents)
	}

	_, wsAfterMove := coord.Snapshot()
	movedTab := wsAfterMove.Windows["undock-notes"].Panes[0].Tabs[0]
	if movedTab.URI != "Coworkers/Sara-Chen.md" || movedTab.Title != "Sara-Chen.md" {
		t.Fatalf("expected tab URI/Title updated on refactor.moved, got %+v", movedTab)
	}
	if !movedTab.Pinned || movedTab.Cursor.Line != 19 || movedTab.ScrollTop != 180 {
		t.Fatalf("expected pinned/cursor/scrollTop preserved on refactor.moved, got %+v", movedTab)
	}

	// 3. Redock undock-notes back into main window's pane-left
	mainLayout, err := coord.RedockWindowToMain(ctx, "undock-notes", "pane-left")
	if err != nil {
		t.Fatalf("RedockWindowToMain: %v", err)
	}
	if redockedEvents != 1 {
		t.Fatalf("expected 1 WindowRedocked event, got %d", redockedEvents)
	}
	if len(driver.ClosedWindows()) != 1 || driver.ClosedWindows()[0] != "undock-notes" {
		t.Fatalf("expected undock-notes closed on driver, got %v", driver.ClosedWindows())
	}

	// Pinned tabs (Alpha.md and Sara-Chen.md) must sit to the left of unpinned event tab!
	tabs := mainLayout.Panes[0].Tabs
	if len(tabs) != 3 {
		t.Fatalf("expected 3 merged tabs in main pane-left, got %d", len(tabs))
	}
	if !tabs[0].Pinned || !tabs[1].Pinned || tabs[2].Pinned {
		t.Fatalf("expected pinned tabs ordered before unpinned tabs, got %+v", tabs)
	}
}

func TestDefaultMindWorkspace_DefaultsToCalendarTool(t *testing.T) {
	t.Parallel()
	ws := session.DefaultMindWorkspace("work")
	if ws.ToolPanel.ActiveTool != "calendar" {
		t.Fatalf("expected default ActiveTool 'calendar', got %q", ws.ToolPanel.ActiveTool)
	}
}

type spawnCheckingDriver struct {
	*session.FakeNativeWindowDriver
	onSpawn func(opts session.SpawnWindowOptions)
}

func (d *spawnCheckingDriver) SpawnWindow(ctx context.Context, opts session.SpawnWindowOptions) error {
	if d.onSpawn != nil {
		d.onSpawn(opts)
	}
	return d.FakeNativeWindowDriver.SpawnWindow(ctx, opts)
}

func TestWindowCoordinator_UndockPersistsBeforeSpawnWindow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	globalStore := session.NewInMemoryGlobalSessionStore()
	memFS := testkit.NewInMemoryMindFS()
	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:   globalStore,
		MindFSFactory: func(string) (ports.MindFS, error) { return memFS, nil },
		Clock:         clk,
	})
	if err != nil {
		t.Fatal(err)
	}

	baseDriver := session.NewFakeNativeWindowDriver([]session.DisplayBounds{{ID: "d1", Width: 1920, Height: 1080, IsPrimary: true}})
	var sawPersistedOnSpawn bool
	driver := &spawnCheckingDriver{
		FakeNativeWindowDriver: baseDriver,
		onSpawn: func(opts session.SpawnWindowOptions) {
			if opts.Geometry.WindowID == "main" {
				return
			}
			ws, loadErr := mgr.LoadMindWorkspace(ctx, "/minds/work")
			if loadErr == nil {
				if win, ok := ws.Windows[opts.Geometry.WindowID]; ok && len(win.Panes) == 1 && len(win.Panes[0].Tabs) == 1 {
					sawPersistedOnSpawn = true
				}
			}
		},
	}

	coord, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr,
		Driver:         driver,
		EventBus:       bus,
		Clock:          clk,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coord.Close() })

	ws := session.DefaultMindWorkspace("now")
	ws.Windows["main"] = session.WindowLayoutState{
		WindowID: "main",
		Panes: []session.PaneState{
			{PaneID: "pane-1", Tabs: []session.TabState{{TabID: "t1", URI: "a.md", Title: "a", IsActive: true}}},
			{PaneID: "pane-2", Tabs: []session.TabState{{TabID: "t2", URI: "b.md", Title: "b", IsActive: true}}},
		},
	}
	if err := coord.SetWorkspaceState(ctx, "/minds/work", ws, nil); err != nil {
		t.Fatal(err)
	}

	if _, _, err := coord.UndockGroupToNewWindow(ctx, session.UndockRequest{
		SourceWindowID: "main",
		SourcePaneID:   "pane-2",
		TargetWindowID: "undock-ready",
	}); err != nil {
		t.Fatalf("UndockGroupToNewWindow: %v", err)
	}
	if !sawPersistedOnSpawn {
		t.Fatal("expected undocked window layout to be persisted before SpawnWindow runs")
	}
}

func TestWindowCoordinator_CloseDetachedWindow_RemovesFromGlobalAndWorkspace(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 7, 15, 50, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	globalStore := session.NewInMemoryGlobalSessionStore()
	memFS := testkit.NewInMemoryMindFS()
	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:   globalStore,
		MindFSFactory: func(string) (ports.MindFS, error) { return memFS, nil },
		Clock:         clk,
	})
	if err != nil {
		t.Fatal(err)
	}
	driver := session.NewFakeNativeWindowDriver([]session.DisplayBounds{{ID: "d1", Width: 1920, Height: 1080, IsPrimary: true}})
	coord, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr,
		Driver:         driver,
		EventBus:       bus,
		Clock:          clk,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coord.Close() })

	ws := session.DefaultMindWorkspace("now")
	ws.Windows["main"] = session.WindowLayoutState{
		WindowID: "main",
		Panes: []session.PaneState{
			{PaneID: "pane-1", Tabs: []session.TabState{{TabID: "t1", URI: "a.md", Title: "a", IsActive: true}}},
			{PaneID: "pane-2", Tabs: []session.TabState{{TabID: "t2", URI: "b.md", Title: "b", IsActive: true}}},
		},
	}
	if err := coord.SetWorkspaceState(ctx, "/minds/work", ws, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := coord.UndockGroupToNewWindow(ctx, session.UndockRequest{
		SourceWindowID: "main",
		SourcePaneID:   "pane-2",
		TargetWindowID: "undock-x",
	}); err != nil {
		t.Fatal(err)
	}

	if err := coord.CloseDetachedWindow(ctx, "undock-x"); err != nil {
		t.Fatalf("CloseDetachedWindow: %v", err)
	}
	g, curWS := coord.Snapshot()
	for _, w := range g.Windows {
		if w.WindowID == "undock-x" {
			t.Fatalf("expected undock-x removed from global session, got %+v", g.Windows)
		}
	}
	if _, ok := curWS.Windows["undock-x"]; ok {
		t.Fatalf("expected undock-x removed from workspace windows")
	}
}

type closeCheckingDriver struct {
	*session.FakeNativeWindowDriver
	onClose func(windowID string)
}

func (d *closeCheckingDriver) CloseWindow(ctx context.Context, windowID string) error {
	if d.onClose != nil {
		d.onClose(windowID)
	}
	return d.FakeNativeWindowDriver.CloseWindow(ctx, windowID)
}

func TestWindowCoordinator_RedockCommitsAndEmitsBeforeCloseWindow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	globalStore := session.NewInMemoryGlobalSessionStore()
	memFS := testkit.NewInMemoryMindFS()
	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:   globalStore,
		MindFSFactory: func(string) (ports.MindFS, error) { return memFS, nil },
		Clock:         clk,
	})
	if err != nil {
		t.Fatal(err)
	}

	var coord *session.WindowCoordinator
	var redockedDuringClose int
	var redockedEvents int
	unsub := bus.Subscribe(session.TopicWindowRedocked, func(any) {
		redockedEvents++
	})
	t.Cleanup(unsub)

	driver := &closeCheckingDriver{
		FakeNativeWindowDriver: session.NewFakeNativeWindowDriver([]session.DisplayBounds{{ID: "d1", Width: 1920, Height: 1080, IsPrimary: true}}),
		onClose: func(windowID string) {
			redockedDuringClose = redockedEvents
			// Simulate native WindowClosing callback racing with CloseWindow:
			// if CloseDetachedWindow runs during CloseWindow, redock must already have succeeded.
			_ = coord.CloseDetachedWindow(context.Background(), windowID)
		},
	}

	coord, err = session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr,
		Driver:         driver,
		EventBus:       bus,
		Clock:          clk,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coord.Close() })

	ws := session.DefaultMindWorkspace("redock-order")
	ws.Windows["main"] = session.WindowLayoutState{
		WindowID: "main",
		Panes: []session.PaneState{
			{
				PaneID: "pane-1",
				Tabs: []session.TabState{
					{TabID: "t1", URI: "notes/a.md", Title: "a.md", IsActive: true},
					{TabID: "t2", URI: "notes/b.md", Title: "b.md", IsActive: false},
				},
			},
		},
	}
	if err := coord.SetWorkspaceState(ctx, "/minds/redock-order", ws, nil); err != nil {
		t.Fatal(err)
	}

	if _, _, err := coord.UndockGroupToNewWindow(ctx, session.UndockRequest{
		SourceWindowID: "main",
		SourcePaneID:   "pane-1",
		TargetWindowID: "undock-1",
		TabIDs:         []string{"t2"},
	}); err != nil {
		t.Fatal(err)
	}

	mainLayout, err := coord.RedockWindowToMain(ctx, "undock-1", "")
	if err != nil {
		t.Fatalf("RedockWindowToMain: %v", err)
	}
	if redockedDuringClose != 1 {
		t.Fatalf("expected TopicWindowRedocked emitted before CloseWindow, got %d during CloseWindow", redockedDuringClose)
	}
	if len(mainLayout.Panes) != 1 || len(mainLayout.Panes[0].Tabs) != 2 {
		t.Fatalf("expected both tabs merged back into main, got %+v", mainLayout)
	}
}

func TestWindowCoordinator_UpdateWindowGeometry_IgnoresSubMinimumSize(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 7, 16, 10, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	globalStore := session.NewInMemoryGlobalSessionStore()
	memFS := testkit.NewInMemoryMindFS()
	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:   globalStore,
		MindFSFactory: func(string) (ports.MindFS, error) { return memFS, nil },
		Clock:         clk,
	})
	if err != nil {
		t.Fatal(err)
	}
	driver := session.NewFakeNativeWindowDriver([]session.DisplayBounds{{ID: "d1", Width: 1920, Height: 1080, IsPrimary: true}})
	coord, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr,
		Driver:         driver,
		EventBus:       bus,
		Clock:          clk,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coord.Close() })

	ws := session.DefaultMindWorkspace("geom")
	ws.Windows["main"] = session.WindowLayoutState{
		WindowID: "main",
		Panes:    []session.PaneState{{PaneID: "pane-1", Tabs: []session.TabState{{TabID: "t1", URI: "a.md", Title: "a", IsActive: true}}}},
	}
	validGeom := session.WindowGeometry{WindowID: "undock-1", X: 200, Y: 150, Width: 900, Height: 700}
	if err := coord.SetWorkspaceState(ctx, "/minds/geom", ws, []session.WindowGeometry{
		{WindowID: "main", IsPrimary: true, X: 0, Y: 0, Width: 1280, Height: 820},
		validGeom,
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate GTK4 unmapped 1x1 size event: must not overwrite saved 900x700 geometry.
	if err := coord.UpdateWindowGeometry(ctx, session.WindowGeometry{
		WindowID: "undock-1",
		X:        200,
		Y:        150,
		Width:    1,
		Height:   1,
	}); err != nil {
		t.Fatal(err)
	}

	g, _ := coord.Snapshot()
	for _, w := range g.Windows {
		if w.WindowID == "undock-1" {
			if w.Width != 900 || w.Height != 700 {
				t.Fatalf("expected 900x700 preserved, got %dx%d", w.Width, w.Height)
			}
			return
		}
	}
	t.Fatalf("undock-1 missing from global windows")
}

func TestWindowCoordinator_UndockCentersOnDisplayWhenGeometryOmitted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 7, 19, 10, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	globalStore := session.NewInMemoryGlobalSessionStore()
	memFS := testkit.NewInMemoryMindFS()
	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:   globalStore,
		MindFSFactory: func(string) (ports.MindFS, error) { return memFS, nil },
		Clock:         clk,
	})
	if err != nil {
		t.Fatal(err)
	}
	driver := session.NewFakeNativeWindowDriver([]session.DisplayBounds{
		{ID: "d1", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
	})
	coord, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr,
		Driver:         driver,
		EventBus:       bus,
		Clock:          clk,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coord.Close() })

	ws := session.DefaultMindWorkspace("center")
	ws.Windows["main"] = session.WindowLayoutState{
		WindowID: "main",
		Panes: []session.PaneState{
			{
				PaneID: "pane-1",
				Tabs: []session.TabState{
					{TabID: "t1", URI: "a.md", Title: "a", IsActive: true},
					{TabID: "t2", URI: "b.md", Title: "b", IsActive: false},
				},
			},
		},
	}
	if err := coord.SetWorkspaceState(ctx, "/minds/center", ws, nil); err != nil {
		t.Fatal(err)
	}

	geom, _, err := coord.UndockGroupToNewWindow(ctx, session.UndockRequest{
		SourceWindowID: "main",
		SourcePaneID:   "pane-1",
		TabIDs:         []string{"t2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantX := (1920 - session.DefaultWindowWidth) / 2
	wantY := (1080 - session.DefaultWindowHeight) / 2
	if geom.X != wantX || geom.Y != wantY {
		t.Fatalf("expected centered (%d,%d), got (%d,%d)", wantX, wantY, geom.X, geom.Y)
	}
}

func TestWindowCoordinator_MergeWindows_MergesTwoSecondaryWindows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 7, 19, 20, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	globalStore := session.NewInMemoryGlobalSessionStore()
	memFS := testkit.NewInMemoryMindFS()
	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:   globalStore,
		MindFSFactory: func(string) (ports.MindFS, error) { return memFS, nil },
		Clock:         clk,
	})
	if err != nil {
		t.Fatal(err)
	}
	driver := session.NewFakeNativeWindowDriver([]session.DisplayBounds{{ID: "d1", Width: 1920, Height: 1080, IsPrimary: true}})
	coord, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr,
		Driver:         driver,
		EventBus:       bus,
		Clock:          clk,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coord.Close() })

	var redockEvents []session.WindowRedockedEvent
	unsub := bus.Subscribe(session.TopicWindowRedocked, func(p any) {
		if ev, ok := p.(session.WindowRedockedEvent); ok {
			redockEvents = append(redockEvents, ev)
		}
	})
	t.Cleanup(unsub)

	ws := session.DefaultMindWorkspace("merge")
	ws.Windows["main"] = session.WindowLayoutState{
		WindowID: "main",
		Panes: []session.PaneState{{
			PaneID: "pane-1",
			Tabs: []session.TabState{
				{TabID: "t1", URI: "a.md", Title: "Alpha", IsActive: true},
				{TabID: "t2", URI: "b.md", Title: "Beta", IsActive: false},
				{TabID: "t3", URI: "c.md", Title: "Gamma", IsActive: false},
			},
		}},
	}
	if err := coord.SetWorkspaceState(ctx, "/minds/merge", ws, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := coord.UndockGroupToNewWindow(ctx, session.UndockRequest{
		SourceWindowID: "main", SourcePaneID: "pane-1", TargetWindowID: "undock-1", TabIDs: []string{"t2"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := coord.UndockGroupToNewWindow(ctx, session.UndockRequest{
		SourceWindowID: "main", SourcePaneID: "pane-1", TargetWindowID: "undock-2", TabIDs: []string{"t3"},
	}); err != nil {
		t.Fatal(err)
	}

	targetLayout, err := coord.MergeWindows(ctx, "undock-2", "undock-1", "")
	if err != nil {
		t.Fatalf("MergeWindows: %v", err)
	}
	if targetLayout.WindowID != "undock-1" || len(targetLayout.Panes) != 1 || len(targetLayout.Panes[0].Tabs) != 2 {
		t.Fatalf("expected 2 merged tabs in undock-1, got %+v", targetLayout)
	}
	if len(redockEvents) != 1 || redockEvents[0].TargetWindowID != "undock-1" || redockEvents[0].ClosedWindowID != "undock-2" {
		t.Fatalf("expected WindowRedockedEvent targeting undock-1 closing undock-2, got %+v", redockEvents)
	}
	if _, curWS := coord.Snapshot(); curWS.Windows["undock-2"].WindowID != "" {
		t.Fatalf("expected undock-2 removed from workspace")
	}
	if got := driver.ClosedWindows(); len(got) != 1 || got[0] != "undock-2" {
		t.Fatalf("expected undock-2 closed on driver, got %v", got)
	}
}

func TestWindowCoordinator_MoveTabToWindow_MovesSingleTabAndClosesEmptyDetached(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 12, 7, 19, 20, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	globalStore := session.NewInMemoryGlobalSessionStore()
	memFS := testkit.NewInMemoryMindFS()
	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:   globalStore,
		MindFSFactory: func(string) (ports.MindFS, error) { return memFS, nil },
		Clock:         clk,
	})
	if err != nil {
		t.Fatal(err)
	}
	driver := session.NewFakeNativeWindowDriver([]session.DisplayBounds{{ID: "d1", Width: 1920, Height: 1080, IsPrimary: true}})
	coord, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr,
		Driver:         driver,
		EventBus:       bus,
		Clock:          clk,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coord.Close() })

	ws := session.DefaultMindWorkspace("move-tab")
	ws.Windows["main"] = session.WindowLayoutState{
		WindowID: "main",
		Panes: []session.PaneState{{
			PaneID: "pane-1",
			Tabs: []session.TabState{
				{TabID: "t1", URI: "a.md", Title: "Alpha", IsActive: true},
				{TabID: "t2", URI: "b.md", Title: "Beta", IsActive: false},
				{TabID: "t3", URI: "c.md", Title: "Gamma", IsActive: false},
			},
		}},
	}
	if err := coord.SetWorkspaceState(ctx, "/minds/move-tab", ws, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := coord.UndockGroupToNewWindow(ctx, session.UndockRequest{
		SourceWindowID: "main", SourcePaneID: "pane-1", TargetWindowID: "undock-1", TabIDs: []string{"t2"},
	}); err != nil {
		t.Fatal(err)
	}

	// Move t3 from main into undock-1: main keeps t1, undock-1 now has [t2, t3]
	if err := coord.MoveTabToWindow(ctx, "main", "pane-1", "t3", "undock-1"); err != nil {
		t.Fatalf("MoveTabToWindow main->undock-1: %v", err)
	}
	_, curWS := coord.Snapshot()
	if len(curWS.Windows["main"].Panes[0].Tabs) != 1 {
		t.Fatalf("expected 1 tab left in main, got %+v", curWS.Windows["main"])
	}
	if len(curWS.Windows["undock-1"].Panes[0].Tabs) != 2 {
		t.Fatalf("expected 2 tabs in undock-1, got %+v", curWS.Windows["undock-1"])
	}

	// Open undock-2 with t3? Move t3 from undock-1 to main, then move t2 from undock-1 to main (closes undock-1).
	if err := coord.MoveTabToWindow(ctx, "undock-1", "pane-1", "t3", "main"); err != nil {
		t.Fatalf("MoveTabToWindow undock-1->main (1 of 2): %v", err)
	}
	if len(driver.ClosedWindows()) != 0 {
		t.Fatalf("expected undock-1 still open while 1 tab remains, closed=%v", driver.ClosedWindows())
	}
	if err := coord.MoveTabToWindow(ctx, "undock-1", "pane-1", "t2", "main"); err != nil {
		t.Fatalf("MoveTabToWindow undock-1->main (last tab): %v", err)
	}
	if got := driver.ClosedWindows(); len(got) != 1 || got[0] != "undock-1" {
		t.Fatalf("expected undock-1 closed after last tab moved out, got %v", got)
	}
	windows := coord.ListOpenWindows()
	if len(windows) != 1 || windows[0].WindowID != "main" || windows[0].TabCount != 3 {
		t.Fatalf("expected only main with 3 tabs in ListOpenWindows, got %+v", windows)
	}
}
