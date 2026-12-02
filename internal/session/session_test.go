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
