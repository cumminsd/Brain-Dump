//go:build regression

package regression_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
)

func TestRegression_NegativeMonitorCoords_UnicodeFolderMove_AndCorruptGeometry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("negative multi-monitor coordinates above and left of primary origin", func(t *testing.T) {
		displays := []session.DisplayBounds{
			{ID: "primary", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
			{ID: "left-vertical", X: -1080, Y: -420, Width: 1080, Height: 1920, IsPrimary: false},
		}
		// Valid window positioned on negative-coordinate vertical monitor stays untouched when connected
		validNeg := session.WindowGeometry{
			WindowID:  "undock-vert",
			X:         -980,
			Y:         -300,
			Width:     900,
			Height:    1400,
			MonitorID: "left-vertical",
		}
		gotConnected := session.ClampWindowGeometry(validNeg, displays)
		if gotConnected.X != -980 || gotConnected.Y != -300 || gotConnected.Height != 1400 {
			t.Fatalf("expected negative-coord monitor geometry preserved while connected, got %+v", gotConnected)
		}

		// Unplug left-vertical monitor -> clamps onto primary and shrinks height 1400 -> 1080
		gotUnplugged := session.ClampWindowGeometry(validNeg, displays[:1])
		if gotUnplugged.X < 0 || gotUnplugged.Y < 0 || gotUnplugged.Height != 1080 || gotUnplugged.Width != 900 {
			t.Fatalf("expected negative-coord window clamped to primary (900x1080), got %+v", gotUnplugged)
		}

		// Corrupt zero/negative dimensions never produce 0x0 invisible window
		corrupt := session.WindowGeometry{WindowID: "main", X: -99999, Y: -99999, Width: -50, Height: 0}
		gotCorrupt := session.ClampWindowGeometry(corrupt, displays[:1])
		if gotCorrupt.Width < session.MinWindowWidth || gotCorrupt.Height < session.MinWindowHeight {
			t.Fatalf("expected corrupt dimensions sanitized >= min size, got %+v", gotCorrupt)
		}
	})

	t.Run("directory move with spaces and unicode updates open tabs and Dockview JSON across windows without touching unrelated prefixes", func(t *testing.T) {
		clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 16, 0, 0, 0, time.UTC))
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

		driver := session.NewFakeNativeWindowDriver([]session.DisplayBounds{
			{ID: "p", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
		})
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

		ws := session.MindWorkspace{
			Windows: map[string]session.WindowLayoutState{
				"main": {
					WindowID:       "main",
					DockviewLayout: json.RawMessage(`{"panels":{"p1":{"params":{"uri":"People & Teams/Søren Kierkegaard.md"}}}}`),
					Panes: []session.PaneState{
						{
							PaneID: "p1",
							Tabs: []session.TabState{
								{
									TabID:     "t-unicode",
									URI:       "People & Teams/Søren Kierkegaard.md",
									Title:     "Søren Kierkegaard.md",
									Pinned:    true,
									IsActive:  true,
									Cursor:    session.CursorPosition{Line: 7, Column: 3},
									ScrollTop: 55,
								},
								{
									// Prefix lookalike ("People & Teams Archive/...") MUST NOT be mutated!
									TabID: "t-lookalike",
									URI:   "People & Teams Archive/Other.md",
									Title: "Other.md",
								},
								{
									// Virtual daily note URI MUST NOT be mutated!
									TabID: "t-daily",
									URI:   "daily://2026-11-28",
									Title: "2026-11-28",
								},
							},
						},
					},
				},
			},
			ToolPanel: session.LeftToolPanelState{Expanded: true, DrawerWidth: 260, ActiveTool: "explorer"},
		}
		if err := coord.SetWorkspaceState(ctx, "/minds/reg", ws, []session.WindowGeometry{
			{WindowID: "main", IsPrimary: true, Width: 1280, Height: 800},
		}); err != nil {
			t.Fatalf("SetWorkspaceState: %v", err)
		}

		// Emit map-shaped refactor.moved payload (simulating generic cross-module bus payload)
		bus.Emit(session.TopicRefactorMoved, map[string]any{
			"oldPath": "People & Teams",
			"newPath": "Collaborators 🚀/Core Team",
		})

		_, updated := coord.Snapshot()
		tabs := updated.Windows["main"].Panes[0].Tabs
		if tabs[0].URI != "Collaborators 🚀/Core Team/Søren Kierkegaard.md" {
			t.Fatalf("expected unicode folder move applied, got %q", tabs[0].URI)
		}
		if !tabs[0].Pinned || tabs[0].Cursor.Line != 7 || tabs[0].ScrollTop != 55 {
			t.Fatalf("expected pinned/cursor/scrollTop preserved, got %+v", tabs[0])
		}
		if tabs[1].URI != "People & Teams Archive/Other.md" {
			t.Fatalf("prefix lookalike tab was wrongly rewritten: %q", tabs[1].URI)
		}
		if tabs[2].URI != "daily://2026-11-28" {
			t.Fatalf("virtual daily note tab was wrongly rewritten: %q", tabs[2].URI)
		}
	})
}
