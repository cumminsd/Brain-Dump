//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
)

func TestPhase1_W4_SessionPersistence_RestartAndUnpluggedMonitorRestore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	tempRoot := t.TempDir()
	appDataDir := filepath.Join(tempRoot, "appdata")
	workMindDir := filepath.Join(tempRoot, "minds", "work")
	personalMindDir := filepath.Join(tempRoot, "minds", "personal")

	if err := os.MkdirAll(workMindDir, 0o750); err != nil {
		t.Fatalf("mkdir workMindDir: %v", err)
	}
	if err := os.MkdirAll(personalMindDir, 0o750); err != nil {
		t.Fatalf("mkdir personalMindDir: %v", err)
	}

	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	dualDisplays := []session.DisplayBounds{
		{ID: "laptop-eDP1", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
		{ID: "ext-HDMI1", X: 1920, Y: 0, Width: 2560, Height: 1440, IsPrimary: false},
	}

	// --- Session 1: Dual monitor setup with undocked window on external HDMI monitor ---
	globalStore1, err := session.NewFileGlobalSessionStore(appDataDir)
	if err != nil {
		t.Fatalf("NewFileGlobalSessionStore: %v", err)
	}
	mgr1, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:   globalStore1,
		MindFSFactory: localfs.NewSandboxedMindFS,
		Clock:         clock,
	})
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}
	driver1 := session.NewFakeNativeWindowDriver(dualDisplays)
	coord1, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr1,
		Driver:         driver1,
		EventBus:       bus,
		Clock:          clock,
	})
	if err != nil {
		t.Fatalf("NewWindowCoordinator: %v", err)
	}

	workWS := session.MindWorkspace{
		Windows: map[string]session.WindowLayoutState{
			"main": {
				WindowID:       "main",
				DockviewLayout: json.RawMessage(`{"grid":{"root":{"type":"branch","size":1400}}}`),
				Panes: []session.PaneState{
					{
						PaneID: "pane-main",
						Tabs: []session.TabState{
							{
								TabID:     "tab-1",
								URI:       "Projects/Project-Alpha.md",
								Title:     "Project-Alpha.md",
								Pinned:    true,
								IsActive:  true,
								Cursor:    session.CursorPosition{Line: 88, Column: 12},
								ScrollTop: 640.0,
							},
						},
					},
					{
						PaneID: "pane-secondary",
						Tabs: []session.TabState{
							{
								TabID:  "tab-2",
								URI:    "assets/excel/Budget.xlsx",
								Title:  "Budget.xlsx",
								Viewer: session.ViewerState{ActiveSheet: "Q4-Forecast"},
							},
						},
					},
				},
			},
		},
		ToolPanel: session.LeftToolPanelState{
			Expanded:            true,
			DrawerWidth:         320,
			ActiveTool:          "todos",
			ExpandedFolders:     []string{"Projects", "assets/excel"},
			TodoFilterState:     session.TodoFilterState{GroupBy: "category", FilterMode: "open"},
			BacklinksDrawerOpen: true,
			HistoryDrawerOpen:   true,
		},
	}
	mainGeom := session.WindowGeometry{
		WindowID:  "main",
		IsPrimary: true,
		X:         80,
		Y:         60,
		Width:     1600,
		Height:    960,
		MonitorID: "laptop-eDP1",
		ZOrder:    0,
	}
	if err := coord1.SetWorkspaceState(ctx, workMindDir, workWS, []session.WindowGeometry{mainGeom}); err != nil {
		t.Fatalf("SetWorkspaceState: %v", err)
	}

	// Tear out pane-secondary onto the external HDMI monitor (X=2300, Y=120)
	_, _, err = coord1.UndockGroupToNewWindow(ctx, session.UndockRequest{
		SourceWindowID: "main",
		SourcePaneID:   "pane-secondary",
		TargetWindowID: "undock-budget",
		Geometry: session.WindowGeometry{
			X:         2300,
			Y:         120,
			Width:     1280,
			Height:    900,
			MonitorID: "ext-HDMI1",
		},
	})
	if err != nil {
		t.Fatalf("UndockGroupToNewWindow: %v", err)
	}
	_ = coord1.Close()

	// Verify both ui-session.json and .braindump/workspace.json exist on disk with zero leftover .tmp files
	if _, err := os.Stat(filepath.Join(appDataDir, session.GlobalSessionFile)); err != nil {
		t.Fatalf("expected ui-session.json on disk: %v", err)
	}
	if _, err := os.Stat(filepath.Join(workMindDir, ".braindump", "workspace.json")); err != nil {
		t.Fatalf("expected .braindump/workspace.json on disk: %v", err)
	}
	appEntries, err := os.ReadDir(appDataDir)
	if err != nil {
		t.Fatalf("ReadDir appDataDir: %v", err)
	}
	if len(appEntries) != 1 {
		t.Fatalf("expected only ui-session.json in appDataDir (no leftover tmp files), got %d entries", len(appEntries))
	}

	// --- Session 2: Restart with external monitor UNPLUGGED (only laptop display connected) ---
	laptopOnly := []session.DisplayBounds{dualDisplays[0]}
	globalStore2, err := session.NewFileGlobalSessionStore(appDataDir)
	if err != nil {
		t.Fatalf("NewFileGlobalSessionStore 2: %v", err)
	}
	mgr2, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:   globalStore2,
		MindFSFactory: localfs.NewSandboxedMindFS,
		Clock:         clock,
	})
	if err != nil {
		t.Fatalf("NewSessionManager 2: %v", err)
	}
	driver2 := session.NewFakeNativeWindowDriver(laptopOnly)
	coord2, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr2,
		Driver:         driver2,
		EventBus:       bus,
		Clock:          clock,
	})
	if err != nil {
		t.Fatalf("NewWindowCoordinator 2: %v", err)
	}
	defer coord2.Close()

	restored, err := coord2.Bootstrap(ctx)
	if err != nil {
		t.Fatalf("Bootstrap restore failed: %v", err)
	}
	if restored.Global.ActiveMindPath != workMindDir {
		t.Fatalf("got activeMindPath %q, want %q", restored.Global.ActiveMindPath, workMindDir)
	}
	if len(restored.Global.Windows) != 2 {
		t.Fatalf("expected 2 restored windows, got %d", len(restored.Global.Windows))
	}

	// Verify unplugged monitor window was clamped onto laptop-eDP1 while keeping 1280x900 size
	spawned := driver2.SpawnedWindows()
	undockedSpawn, ok := spawned["undock-budget"]
	if !ok {
		t.Fatal("expected undock-budget window to be spawned on restore")
	}
	if undockedSpawn.Geometry.Width != 1280 || undockedSpawn.Geometry.Height != 900 {
		t.Fatalf("expected 1280x900 preserved, got %+v", undockedSpawn.Geometry)
	}
	if undockedSpawn.Geometry.X < 0 || undockedSpawn.Geometry.X+undockedSpawn.Geometry.Width > 1920 {
		t.Fatalf("expected X clamped onto 1920px laptop screen, got %+v", undockedSpawn.Geometry)
	}
	if undockedSpawn.Geometry.MonitorID != "laptop-eDP1" {
		t.Fatalf("expected MonitorID laptop-eDP1, got %q", undockedSpawn.Geometry.MonitorID)
	}

	// Verify Mind switching saves outgoing workspace and switches cleanly
	switched, err := coord2.SwitchMind(ctx, personalMindDir)
	if err != nil {
		t.Fatalf("SwitchMind to personalMindDir failed: %v", err)
	}
	if switched.Global.ActiveMindPath != personalMindDir {
		t.Fatalf("expected ActiveMindPath %q, got %q", personalMindDir, switched.Global.ActiveMindPath)
	}

	// Switch back to workMindDir and verify exact tabs, pinned state, cursor, and viewer sheet remain intact
	backToWork, err := coord2.SwitchMind(ctx, workMindDir)
	if err != nil {
		t.Fatalf("SwitchMind back to workMindDir failed: %v", err)
	}
	alphaTab := backToWork.Workspace.Windows["main"].Panes[0].Tabs[0]
	if !alphaTab.Pinned || alphaTab.Cursor.Line != 88 || alphaTab.ScrollTop != 640.0 {
		t.Fatalf("expected exact Alpha tab state after Mind round-trip, got %+v", alphaTab)
	}
	budgetTab := backToWork.Workspace.Windows["undock-budget"].Panes[0].Tabs[0]
	if budgetTab.Viewer.ActiveSheet != "Q4-Forecast" {
		t.Fatalf("expected Excel sheet Q4-Forecast restored, got %+v", budgetTab.Viewer)
	}
}
