package session

import (
	"encoding/json"
	"errors"
	"path"
	"strings"
)

const (
	CurrentSchemaVersion = 1
	PrimaryWindowID      = "main"
	WorkspaceRelPath     = ".braindump/workspace.json"
	GlobalSessionFile    = "ui-session.json"

	MinVisibleTitlebarPx = 64
	MinWindowWidth       = 320
	MinWindowHeight      = 240
	DefaultWindowWidth   = 1280
	DefaultWindowHeight  = 800

	MinDrawerWidth     = 240
	MaxDrawerWidth     = 400
	DefaultDrawerWidth = 260

	TopicRefactorMoved        = "refactor.moved"
	TopicWindowUndocked       = "workspace.window.undocked"
	TopicWindowRedocked       = "workspace.window.redocked"
	TopicWindowsChanged       = "workspace.windows.changed"
	TopicWorkspaceTabsUpdated = "workspace.tabs.updated"
	TopicSessionRestored      = "workspace.session.restored"
	TopicSessionError         = "session.error"
)

var (
	ErrNoSavedSession   = errors.New("no saved UI session found")
	ErrInvalidConfig    = errors.New("invalid session configuration")
	ErrWindowNotFound   = errors.New("window not found")
	ErrPaneNotFound     = errors.New("pane not found")
	ErrCannotRedockMain = errors.New("cannot redock primary main window")
	ErrEmptyUndockGroup = errors.New("cannot undock an empty tab group")
)

// DisplayBounds describes a connected OS monitor in virtual desktop coordinates.
type DisplayBounds struct {
	ID        string `json:"id"`
	X         int    `json:"x"`
	Y         int    `json:"y"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	IsPrimary bool   `json:"isPrimary"`
}

// WindowGeometry captures native OS window coordinates, monitor affinity, and flags.
type WindowGeometry struct {
	WindowID   string `json:"windowId"`
	IsPrimary  bool   `json:"isPrimary"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Maximized  bool   `json:"maximized"`
	FullScreen bool   `json:"fullScreen"`
	MonitorID  string `json:"monitorId"`
	ZOrder     int    `json:"zOrder"`
}

// UISession represents global <AppDataDir>/ui-session.json state.
type UISession struct {
	SchemaVersion  int              `json:"schemaVersion"`
	ActiveMindPath string           `json:"activeMindPath"`
	RecentMinds    []string         `json:"recentMinds,omitempty"`
	UpdatedAt      string           `json:"updatedAt"`
	Windows        []WindowGeometry `json:"windows"`
}

// CursorPosition tracks 1-based or 0-based editor line and column coordinates.
type CursorPosition struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

// LineRange represents a folded code/heading range in a Markdown buffer.
type LineRange struct {
	StartLine int `json:"startLine"`
	EndLine   int `json:"endLine"`
}

// ViewerState captures read-only document renderer viewport state (PDF, Office).
type ViewerState struct {
	PDFPage     int     `json:"pdfPage,omitempty"`
	Zoom        float64 `json:"zoom,omitempty"`
	ActiveSheet string  `json:"activeSheet,omitempty"`
}

// TabState stores per-tab metadata, pin status, and viewport scroll/cursor state.
type TabState struct {
	TabID        string         `json:"tabId"`
	URI          string         `json:"uri"`
	Title        string         `json:"title"`
	Pinned       bool           `json:"pinned"`
	IsActive     bool           `json:"isActive"`
	Cursor       CursorPosition `json:"cursor"`
	ScrollTop    float64        `json:"scrollTop"`
	FoldedRanges []LineRange    `json:"foldedRanges,omitempty"`
	Viewer       ViewerState    `json:"viewer"`
}

// PaneState lists open tabs inside a single Dockview group/pane.
type PaneState struct {
	PaneID string     `json:"paneId"`
	Tabs   []TabState `json:"tabs"`
}

// WindowLayoutState stores serialized Dockview layout and pane tabs for one OS window.
type WindowLayoutState struct {
	WindowID       string          `json:"windowId"`
	DockviewLayout json.RawMessage `json:"dockviewLayout,omitempty"`
	Panes          []PaneState     `json:"panes"`
}

// TodoFilterState stores user filter/grouping selections in the Categorized Todo View.
type TodoFilterState struct {
	GroupBy     string `json:"groupBy,omitempty"`
	FilterMode  string `json:"filterMode,omitempty"`
	Category    string `json:"category,omitempty"`
	SearchQuery string `json:"searchQuery,omitempty"`
}

// LeftToolPanelState persists Activity Rail, collapsible drawer, and side inspector flags.
type LeftToolPanelState struct {
	Expanded            bool            `json:"expanded"`
	DrawerWidth         int             `json:"drawerWidth"`
	ActiveTool          string          `json:"activeTool"`
	ExpandedFolders     []string        `json:"expandedFolders,omitempty"`
	TodoFilterState     TodoFilterState `json:"todoFilterState"`
	BacklinksDrawerOpen bool            `json:"backlinksDrawerOpen"`
	HistoryDrawerOpen   bool            `json:"historyDrawerOpen"`
}

// MindWorkspace represents per-Mind device-local .braindump/workspace.json state.
type MindWorkspace struct {
	SchemaVersion int                          `json:"schemaVersion"`
	UpdatedAt     string                       `json:"updatedAt"`
	Windows       map[string]WindowLayoutState `json:"windows"`
	ToolPanel     LeftToolPanelState           `json:"toolPanel"`
}

// RestoredSession bundles global window geometries and active Mind workspace state.
type RestoredSession struct {
	Global    UISession     `json:"global"`
	Workspace MindWorkspace `json:"workspace"`
}

// DefaultMindWorkspace constructs a clean default workspace for a newly opened Mind.
func DefaultMindWorkspace(nowRFC3339 string) MindWorkspace {
	return MindWorkspace{
		SchemaVersion: CurrentSchemaVersion,
		UpdatedAt:     nowRFC3339,
		Windows: map[string]WindowLayoutState{
			PrimaryWindowID: {
				WindowID: PrimaryWindowID,
				Panes:    []PaneState{{PaneID: "pane-main", Tabs: []TabState{}}},
			},
		},
		ToolPanel: LeftToolPanelState{
			Expanded:    true,
			DrawerWidth: DefaultDrawerWidth,
			ActiveTool:  "calendar",
		},
	}
}

// OrderTabsPinnedFirst returns a copy of tabs with pinned tabs stably ordered before unpinned tabs.
func OrderTabsPinnedFirst(tabs []TabState) []TabState {
	if len(tabs) == 0 {
		return []TabState{}
	}
	out := make([]TabState, 0, len(tabs))
	for _, t := range tabs {
		if t.Pinned {
			out = append(out, cloneTabState(t))
		}
	}
	for _, t := range tabs {
		if !t.Pinned {
			out = append(out, cloneTabState(t))
		}
	}
	return out
}

// RewriteMovedURI updates a tab URI and title if affected by a file or folder move.
func RewriteMovedURI(uri, title, oldPath, newPath string) (string, string, bool) {
	if strings.Contains(uri, "://") {
		return uri, title, false
	}
	oldClean := normalizeRelForMove(oldPath)
	newClean := normalizeRelForMove(newPath)
	uriClean := normalizeRelForMove(uri)

	if oldClean == "" || newClean == "" || uriClean == "" || oldClean == newClean {
		return uri, title, false
	}

	if uriClean == oldClean {
		nextTitle := title
		if title == "" || title == path.Base(oldClean) || title == oldClean {
			nextTitle = path.Base(newClean)
		}
		return newClean, nextTitle, true
	}

	if strings.HasPrefix(uriClean, oldClean+"/") {
		suffix := uriClean[len(oldClean):]
		rewritten := newClean + suffix
		nextTitle := title
		if title == "" || title == uriClean {
			nextTitle = path.Base(rewritten)
		}
		return rewritten, nextTitle, true
	}

	return uri, title, false
}

func normalizeRelForMove(raw string) string {
	trimmed := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	trimmed = strings.Trim(trimmed, "/")
	if trimmed == "" {
		return ""
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return ""
	}
	return cleaned
}

// SessionErrorEvent is broadcast on TopicSessionError when a driver call, disk persist, or
// debounced flush fails somewhere that cannot return the error to a caller.
type SessionErrorEvent struct {
	Operation string `json:"operation"`
	Message   string `json:"message"`
}

func cloneUISession(in UISession) UISession {
	out := in
	if in.RecentMinds != nil {
		out.RecentMinds = append([]string(nil), in.RecentMinds...)
	}
	if in.Windows != nil {
		out.Windows = append([]WindowGeometry(nil), in.Windows...)
	}
	return out
}

func cloneTabState(in TabState) TabState {
	out := in
	if in.FoldedRanges != nil {
		out.FoldedRanges = append([]LineRange(nil), in.FoldedRanges...)
	}
	return out
}

func cloneWindowLayout(in WindowLayoutState) WindowLayoutState {
	out := WindowLayoutState{
		WindowID: in.WindowID,
	}
	if len(in.DockviewLayout) > 0 {
		out.DockviewLayout = append(json.RawMessage(nil), in.DockviewLayout...)
	}
	if in.Panes != nil {
		out.Panes = make([]PaneState, len(in.Panes))
		for i, p := range in.Panes {
			tabs := make([]TabState, len(p.Tabs))
			for j, t := range p.Tabs {
				tabs[j] = cloneTabState(t)
			}
			out.Panes[i] = PaneState{
				PaneID: p.PaneID,
				Tabs:   tabs,
			}
		}
	}
	return out
}

func cloneMindWorkspace(in MindWorkspace) MindWorkspace {
	out := MindWorkspace{
		SchemaVersion: in.SchemaVersion,
		UpdatedAt:     in.UpdatedAt,
		Windows:       make(map[string]WindowLayoutState, len(in.Windows)),
		ToolPanel:     in.ToolPanel,
	}
	if in.ToolPanel.ExpandedFolders != nil {
		out.ToolPanel.ExpandedFolders = append([]string(nil), in.ToolPanel.ExpandedFolders...)
	}
	for k, v := range in.Windows {
		out.Windows[k] = cloneWindowLayout(v)
	}
	return out
}

func normalizeWorkspace(in MindWorkspace, nowRFC3339 string) MindWorkspace {
	out := cloneMindWorkspace(in)
	if out.SchemaVersion <= 0 {
		out.SchemaVersion = CurrentSchemaVersion
	}
	out.UpdatedAt = nowRFC3339
	out.ToolPanel.DrawerWidth = ClampDrawerWidth(out.ToolPanel.DrawerWidth)
	if strings.TrimSpace(out.ToolPanel.ActiveTool) == "" {
		out.ToolPanel.ActiveTool = "calendar"
	}
	if out.Windows == nil {
		out.Windows = make(map[string]WindowLayoutState)
	}
	for winID, layout := range out.Windows {
		if layout.WindowID == "" {
			layout.WindowID = winID
		}
		for i := range layout.Panes {
			layout.Panes[i].Tabs = OrderTabsPinnedFirst(layout.Panes[i].Tabs)
		}
		out.Windows[winID] = layout
	}
	if _, ok := out.Windows[PrimaryWindowID]; !ok {
		out.Windows[PrimaryWindowID] = WindowLayoutState{
			WindowID: PrimaryWindowID,
			Panes:    []PaneState{{PaneID: "pane-main", Tabs: []TabState{}}},
		}
	}
	return out
}

func rewriteDockviewLayoutJSON(raw json.RawMessage, oldPath, newPath string) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return raw
	}
	if !rewriteJSONNode(decoded, oldPath, newPath) {
		return raw
	}
	encoded, err := json.Marshal(decoded)
	if err != nil {
		return raw
	}
	return encoded
}

func rewriteJSONNode(node any, oldPath, newPath string) bool {
	changed := false
	switch v := node.(type) {
	case map[string]any:
		if rawURI, ok := v["uri"].(string); ok {
			rawTitle, _ := v["title"].(string)
			if nextURI, nextTitle, updated := RewriteMovedURI(rawURI, rawTitle, oldPath, newPath); updated {
				v["uri"] = nextURI
				if _, hasTitle := v["title"]; hasTitle {
					v["title"] = nextTitle
				}
				changed = true
			}
		}
		for _, child := range v {
			if rewriteJSONNode(child, oldPath, newPath) {
				changed = true
			}
		}
	case []any:
		for _, elem := range v {
			if rewriteJSONNode(elem, oldPath, newPath) {
				changed = true
			}
		}
	}
	return changed
}
