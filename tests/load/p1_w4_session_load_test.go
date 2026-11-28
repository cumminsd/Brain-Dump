//go:build load

package load_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
)

func TestLoad_ConcurrentSessionUndockRedockAndRefactorEvents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	tempDir := t.TempDir()
	appDataDir := tempDir + "/appdata"
	mindDir := tempDir + "/mind"

	globalStore, err := session.NewFileGlobalSessionStore(appDataDir)
	if err != nil {
		t.Fatalf("NewFileGlobalSessionStore: %v", err)
	}
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 18, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:   globalStore,
		MindFSFactory: localfs.NewSandboxedMindFS,
		Clock:         clock,
	})
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}
	driver := session.NewFakeNativeWindowDriver([]session.DisplayBounds{
		{ID: "primary", X: 0, Y: 0, Width: 2560, Height: 1440, IsPrimary: true},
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

	const paneWorkers = 16
	panes := make([]session.PaneState, 0, paneWorkers+1)
	panes = append(panes, session.PaneState{
		PaneID: "pane-anchor",
		Tabs: []session.TabState{
			{TabID: "anchor", URI: "Anchor.md", Title: "Anchor.md", Pinned: true, IsActive: true},
		},
	})
	for i := 0; i < paneWorkers; i++ {
		panes = append(panes, session.PaneState{
			PaneID: fmt.Sprintf("pane-%02d", i),
			Tabs: []session.TabState{
				{
					TabID:    fmt.Sprintf("tab-%02d", i),
					URI:      fmt.Sprintf("Notes/item-%02d.md", i),
					Title:    fmt.Sprintf("item-%02d.md", i),
					Pinned:   i%2 == 0,
					IsActive: true,
				},
			},
		})
	}

	if err := coord.SetWorkspaceState(ctx, mindDir, session.MindWorkspace{
		Windows: map[string]session.WindowLayoutState{
			"main": {WindowID: "main", Panes: panes},
		},
		ToolPanel: session.LeftToolPanelState{Expanded: true, DrawerWidth: 280, ActiveTool: "explorer"},
	}, []session.WindowGeometry{
		{WindowID: "main", IsPrimary: true, Width: 1600, Height: 1000},
	}); err != nil {
		t.Fatalf("SetWorkspaceState: %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, paneWorkers*4)

	for i := 0; i < paneWorkers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			winID := fmt.Sprintf("undock-%02d", idx)
			paneID := fmt.Sprintf("pane-%02d", idx)

			if _, _, err := coord.UndockGroupToNewWindow(ctx, session.UndockRequest{
				SourceWindowID: "main",
				SourcePaneID:   paneID,
				TargetWindowID: winID,
				Geometry:       session.WindowGeometry{X: 3000 + idx*20, Y: 100, Width: 800, Height: 600},
			}); err != nil {
				errCh <- fmt.Errorf("undock %d: %w", idx, err)
				return
			}

			bus.Emit(session.TopicRefactorMoved, session.FileMoveEvent{
				OldPath: fmt.Sprintf("Notes/item-%02d.md", idx),
				NewPath: fmt.Sprintf("Archive/item-%02d.md", idx),
			})

			if _, err := coord.RedockWindowToMain(ctx, winID, "pane-anchor"); err != nil {
				errCh <- fmt.Errorf("redock %d: %w", idx, err)
				return
			}
		}(i)
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent session operation failed: %v", err)
	}

	globalSnap, wsSnap := coord.Snapshot()
	if len(globalSnap.Windows) != 1 || globalSnap.Windows[0].WindowID != "main" {
		t.Fatalf("expected all undocked windows redocked back to main, got %+v", globalSnap.Windows)
	}
	anchorTabs := wsSnap.Windows["main"].Panes[0].Tabs
	if len(anchorTabs) != paneWorkers+1 {
		t.Fatalf("expected %d tabs in main anchor pane after concurrent redock, got %d", paneWorkers+1, len(anchorTabs))
	}
}
