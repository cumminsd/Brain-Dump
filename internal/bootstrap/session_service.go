package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/darin/braindump/internal/session"
)

// UndockPaneRequest describes a frontend request to tear a pane's tabs out into a new OS window.
type UndockPaneRequest struct {
	SourceWindowID string   `json:"sourceWindowId"`
	SourcePaneID   string   `json:"sourcePaneId"`
	TabIDs         []string `json:"tabIds,omitempty"`
}

// UndockPaneResult returns the newly spawned OS window ID.
type UndockPaneResult struct {
	WindowID string `json:"windowId"`
}

// SaveWorkspaceSessionRequest carries a window's Dockview layout, pane tabs, and tool panel state.
type SaveWorkspaceSessionRequest struct {
	WindowID       string                     `json:"windowId"`
	MindPath       string                     `json:"mindPath"`
	DockviewLayout json.RawMessage            `json:"dockviewLayout,omitempty"`
	Panes          []session.PaneState        `json:"panes"`
	ToolPanel      session.LeftToolPanelState `json:"toolPanel"`
}

// LoadWorkspaceSessionResult returns a window's persisted layout, tabs, and tool panel state.
type LoadWorkspaceSessionResult struct {
	WindowID       string                     `json:"windowId"`
	DockviewLayout json.RawMessage            `json:"dockviewLayout,omitempty"`
	Panes          []session.PaneState        `json:"panes"`
	ToolPanel      session.LeftToolPanelState `json:"toolPanel"`
}

// SessionAppService exposes WindowCoordinator session, undock, and redock operations to Wails.
type SessionAppService struct {
	coordinator *session.WindowCoordinator
}

// NewSessionAppService constructs a SessionAppService backed by a non-nil WindowCoordinator.
func NewSessionAppService(coordinator *session.WindowCoordinator) (*SessionAppService, error) {
	if coordinator == nil {
		return nil, errors.New("bootstrap: WindowCoordinator is required")
	}
	return &SessionAppService{coordinator: coordinator}, nil
}

// UndockPaneToNewWindow detaches a pane or tab selection into a new native OS window.
func (s *SessionAppService) UndockPaneToNewWindow(ctx context.Context, req UndockPaneRequest) (UndockPaneResult, error) {
	geom, _, err := s.coordinator.UndockGroupToNewWindow(ctx, session.UndockRequest{
		SourceWindowID: strings.TrimSpace(req.SourceWindowID),
		SourcePaneID:   strings.TrimSpace(req.SourcePaneID),
		TabIDs:         req.TabIDs,
	})
	if err != nil {
		return UndockPaneResult{}, err
	}
	return UndockPaneResult{WindowID: geom.WindowID}, nil
}

// RedockWindowToMain merges an undocked OS window's tabs back into the primary window and closes it.
func (s *SessionAppService) RedockWindowToMain(ctx context.Context, undockedWindowID string) error {
	_, err := s.coordinator.RedockWindowToMain(ctx, undockedWindowID, "")
	return err
}

// MergeWindows merges all open tabs from sourceWindowID into targetWindowID and closes sourceWindowID.
func (s *SessionAppService) MergeWindows(ctx context.Context, sourceWindowID, targetWindowID string) error {
	_, err := s.coordinator.MergeWindows(ctx, sourceWindowID, targetWindowID, "")
	return err
}

// MoveTabToWindow moves a single tab from sourceWindowID into targetWindowID.
func (s *SessionAppService) MoveTabToWindow(ctx context.Context, sourceWindowID, sourcePaneID, tabID, targetWindowID string) error {
	return s.coordinator.MoveTabToWindow(ctx, sourceWindowID, sourcePaneID, tabID, targetWindowID)
}

// ListOpenWindows returns summaries of all currently open windows.
func (s *SessionAppService) ListOpenWindows(_ context.Context) []session.OpenWindowSummary {
	return s.coordinator.ListOpenWindows()
}

// LoadWorkspaceSession loads the persisted layout, tabs, and tool panel state for mindPath and windowID.
func (s *SessionAppService) LoadWorkspaceSession(ctx context.Context, mindPath, windowID string) (LoadWorkspaceSessionResult, error) {
	trimmedMind := strings.TrimSpace(mindPath)
	trimmedWin := strings.TrimSpace(windowID)
	if trimmedWin == "" {
		trimmedWin = session.PrimaryWindowID
	}
	if trimmedMind == "" {
		return LoadWorkspaceSessionResult{WindowID: trimmedWin}, nil
	}
	ws, err := s.coordinator.LoadMindWorkspace(ctx, trimmedMind)
	if err != nil {
		return LoadWorkspaceSessionResult{}, err
	}
	winLayout := ws.Windows[trimmedWin]
	return LoadWorkspaceSessionResult{
		WindowID:       trimmedWin,
		DockviewLayout: winLayout.DockviewLayout,
		Panes:          winLayout.Panes,
		ToolPanel:      ws.ToolPanel,
	}, nil
}

// SaveWorkspaceSession persists the window's pane layout, tabs, and tool panel state via WindowCoordinator.
func (s *SessionAppService) SaveWorkspaceSession(ctx context.Context, req SaveWorkspaceSessionRequest) error {
	mindPath := strings.TrimSpace(req.MindPath)
	if mindPath == "" {
		return nil
	}
	windowID := strings.TrimSpace(req.WindowID)
	if windowID == "" {
		windowID = session.PrimaryWindowID
	}
	global, currentWS := s.coordinator.Snapshot()
	if strings.TrimSpace(global.ActiveMindPath) != mindPath {
		if loadedWS, err := s.coordinator.LoadMindWorkspace(ctx, mindPath); err == nil {
			currentWS = loadedWS
		}
	}
	windows := make(map[string]session.WindowLayoutState, len(currentWS.Windows)+1)
	for id, layout := range currentWS.Windows {
		windows[id] = layout
	}
	windows[windowID] = session.WindowLayoutState{
		WindowID:       windowID,
		DockviewLayout: req.DockviewLayout,
		Panes:          req.Panes,
	}
	nextWS := session.MindWorkspace{
		SchemaVersion: currentWS.SchemaVersion,
		Windows:       windows,
		ToolPanel:     req.ToolPanel,
	}
	return s.coordinator.SetWorkspaceState(ctx, mindPath, nextWS, nil)
}
