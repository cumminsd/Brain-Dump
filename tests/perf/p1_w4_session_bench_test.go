//go:build perf

package perf_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
)

func BenchmarkClampWindowGeometry_MultiMonitor(b *testing.B) {
	displays := []session.DisplayBounds{
		{ID: "d0", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
		{ID: "d1", X: 1920, Y: 0, Width: 2560, Height: 1440},
		{ID: "d2", X: -1080, Y: -300, Width: 1080, Height: 1920},
	}
	win := session.WindowGeometry{
		WindowID: "undock-bench",
		X:        5200,
		Y:        400,
		Width:    1280,
		Height:   800,
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = session.ClampWindowGeometry(win, displays)
	}
}

func BenchmarkApplyFileMove_200OpenTabsAcrossWindows(b *testing.B) {
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 17, 0, 0, 0, time.UTC))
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
		b.Fatalf("NewSessionManager: %v", err)
	}
	driver := session.NewFakeNativeWindowDriver([]session.DisplayBounds{
		{ID: "p", X: 0, Y: 0, Width: 2560, Height: 1440, IsPrimary: true},
	})
	coord, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr,
		Driver:         driver,
		EventBus:       bus,
		Clock:          clock,
	})
	if err != nil {
		b.Fatalf("NewWindowCoordinator: %v", err)
	}
	defer coord.Close()

	windows := make(map[string]session.WindowLayoutState, 4)
	geoms := make([]session.WindowGeometry, 0, 4)
	for w := 0; w < 4; w++ {
		winID := "main"
		if w > 0 {
			winID = fmt.Sprintf("undock-%d", w)
		}
		geoms = append(geoms, session.WindowGeometry{
			WindowID:  winID,
			IsPrimary: w == 0,
			Width:     1280,
			Height:    800,
		})
		tabs := make([]session.TabState, 50)
		for t := 0; t < 50; t++ {
			tabs[t] = session.TabState{
				TabID:  fmt.Sprintf("w%d-t%d", w, t),
				URI:    fmt.Sprintf("Projects/Team-%d/Note-%d.md", w, t),
				Title:  fmt.Sprintf("Note-%d.md", t),
				Pinned: t < 5,
			}
		}
		windows[winID] = session.WindowLayoutState{
			WindowID: winID,
			Panes:    []session.PaneState{{PaneID: "p1", Tabs: tabs}},
		}
	}
	if err := coord.SetWorkspaceState(ctx, "/minds/perf", session.MindWorkspace{
		Windows:   windows,
		ToolPanel: session.LeftToolPanelState{Expanded: true, DrawerWidth: 260, ActiveTool: "explorer"},
	}, geoms); err != nil {
		b.Fatalf("SetWorkspaceState: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%2 == 0 {
			_, _ = coord.ApplyFileMove(ctx, "Projects/Team-0", "Projects/Renamed-0")
		} else {
			_, _ = coord.ApplyFileMove(ctx, "Projects/Renamed-0", "Projects/Team-0")
		}
	}
}
