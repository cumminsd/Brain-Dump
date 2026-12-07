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
