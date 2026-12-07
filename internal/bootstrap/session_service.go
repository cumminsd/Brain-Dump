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

// SaveWorkspaceSession persists the window's pane layout, tabs, and tool panel state via WindowCoordinator.
func (s *SessionAppService) SaveWorkspaceSession(ctx context.Context, req SaveWorkspaceSessionRequest) error {
	windowID := strings.TrimSpace(req.WindowID)
	if windowID == "" {
		windowID = session.PrimaryWindowID
	}
	_, currentWS := s.coordinator.Snapshot()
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
	return s.coordinator.SetWorkspaceState(ctx, strings.TrimSpace(req.MindPath), nextWS, nil)
}
