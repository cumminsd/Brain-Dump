package bootstrap_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/darin/braindump/internal/bootstrap"
	"github.com/darin/braindump/internal/session"
)

func TestNewSessionAppService_RequiresCoordinator(t *testing.T) {
	t.Parallel()
	if _, err := bootstrap.NewSessionAppService(nil); err == nil {
		t.Fatal("expected NewSessionAppService(nil) to fail fast")
	}
}

func TestSessionAppService_SaveUndockAndRedock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	c := newTestWorkspaceContainer(t)
	ws := c.WorkspaceService
	state, err := ws.CreateMind(ctx, "SessionMind")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.WindowCoordinator.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}

	sessSvc := c.SessionService
	if sessSvc == nil {
		t.Fatal("expected Container.SessionService to be wired")
	}

	req := bootstrap.SaveWorkspaceSessionRequest{
		WindowID:       session.PrimaryWindowID,
		MindPath:       state.ActiveMind.RootDir,
		DockviewLayout: json.RawMessage(`{"layoutTree":null,"paneOrder":["pane-main"]}`),
		Panes: []session.PaneState{
			{
				PaneID: "pane-main",
				Tabs: []session.TabState{
					{
						TabID:    "tab-1",
						URI:      "notes/Alpha.md",
						Title:    "Alpha",
						IsActive: true,
					},
				},
			},
			{
				PaneID: "pane-right",
				Tabs: []session.TabState{
					{
						TabID:    "tab-2",
						URI:      "notes/Beta.md",
						Title:    "Beta",
						IsActive: true,
					},
				},
			},
		},
		ToolPanel: session.LeftToolPanelState{
			Expanded:    true,
			DrawerWidth: 280,
			ActiveTool:  "files",
		},
	}
	if err := sessSvc.SaveWorkspaceSession(ctx, req); err != nil {
		t.Fatalf("SaveWorkspaceSession error: %v", err)
	}

	undocked, err := sessSvc.UndockPaneToNewWindow(ctx, bootstrap.UndockPaneRequest{
		SourceWindowID: session.PrimaryWindowID,
		SourcePaneID:   "pane-right",
		TabIDs:         []string{"tab-2"},
	})
	if err != nil {
		t.Fatalf("UndockPaneToNewWindow error: %v", err)
	}
	if undocked.WindowID == "" || undocked.WindowID == session.PrimaryWindowID {
		t.Fatalf("expected non-main undocked window ID, got %q", undocked.WindowID)
	}

	if err := sessSvc.RedockWindowToMain(ctx, undocked.WindowID); err != nil {
		t.Fatalf("RedockWindowToMain error: %v", err)
	}
}

func TestSessionAppService_LoadWorkspaceSession_RestoresSavedTabsAndToolPanel(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	c := newTestWorkspaceContainer(t)
	ws := c.WorkspaceService
	state, err := ws.CreateMind(ctx, "RestoreMind")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.WindowCoordinator.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}

	sessSvc := c.SessionService
	req := bootstrap.SaveWorkspaceSessionRequest{
		WindowID:       session.PrimaryWindowID,
		MindPath:       state.ActiveMind.RootDir,
		DockviewLayout: json.RawMessage(`{"paneOrder":["pane-1"]}`),
		Panes: []session.PaneState{
			{
				PaneID: "pane-1",
				Tabs: []session.TabState{
					{
						TabID:    "tab-1",
						URI:      "notes/Welcome.md",
						Title:    "Welcome",
						IsActive: true,
					},
				},
			},
		},
		ToolPanel: session.LeftToolPanelState{
			Expanded:    true,
			DrawerWidth: 310,
			ActiveTool:  "search",
		},
	}
	if err := sessSvc.SaveWorkspaceSession(ctx, req); err != nil {
		t.Fatalf("SaveWorkspaceSession error: %v", err)
	}

	loaded, err := sessSvc.LoadWorkspaceSession(ctx, state.ActiveMind.RootDir, "")
	if err != nil {
		t.Fatalf("LoadWorkspaceSession error: %v", err)
	}
	if loaded.WindowID != session.PrimaryWindowID {
		t.Fatalf("expected windowId=%q, got %q", session.PrimaryWindowID, loaded.WindowID)
	}
	if len(loaded.Panes) != 1 || len(loaded.Panes[0].Tabs) != 1 || loaded.Panes[0].Tabs[0].URI != "notes/Welcome.md" {
		t.Fatalf("expected restored tab notes/Welcome.md, got %+v", loaded.Panes)
	}
	if loaded.ToolPanel.ActiveTool != "search" || loaded.ToolPanel.DrawerWidth != 310 {
		t.Fatalf("expected restored toolPanel, got %+v", loaded.ToolPanel)
	}

	emptyLoaded, err := sessSvc.LoadWorkspaceSession(ctx, "", "")
	if err != nil {
		t.Fatalf("LoadWorkspaceSession with empty mindPath error: %v", err)
	}
	if len(emptyLoaded.Panes) != 0 {
		t.Fatalf("expected 0 panes for empty mindPath, got %+v", emptyLoaded.Panes)
	}
	if err := sessSvc.SaveWorkspaceSession(ctx, bootstrap.SaveWorkspaceSessionRequest{}); err != nil {
		t.Fatalf("expected SaveWorkspaceSession with empty mindPath to be no-op, got %v", err)
	}
}
