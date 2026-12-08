package session

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/darin/braindump/internal/ports"
)

// SpawnWindowOptions specifies parameters for spawning a native OS WebviewWindow.
type SpawnWindowOptions struct {
	Geometry WindowGeometry
	Title    string
	URL      string
}

// NativeWindowDriver abstracts Wails v3 native OS multi-window creation, closing, focusing, and monitor bounds.
type NativeWindowDriver interface {
	SpawnWindow(ctx context.Context, opts SpawnWindowOptions) error
	CloseWindow(ctx context.Context, windowID string) error
	FocusWindow(ctx context.Context, windowID string) error
	ListDisplays(ctx context.Context) ([]DisplayBounds, error)
}

// UndockRequest tears a pane or subset of tabs out into a detached OS window.
type UndockRequest struct {
	SourceWindowID string          `json:"sourceWindowId"`
	SourcePaneID   string          `json:"sourcePaneId"`
	TabIDs         []string        `json:"tabIds,omitempty"`
	TargetWindowID string          `json:"targetWindowId,omitempty"`
	Geometry       WindowGeometry  `json:"geometry"`
	DockviewLayout json.RawMessage `json:"dockviewLayout,omitempty"`
}

// FileMoveEvent represents a link-aware file or folder move emitted on refactor.moved.
type FileMoveEvent struct {
	OldPath string `json:"oldPath"`
	NewPath string `json:"newPath"`
}

// WindowUndockedEvent is broadcast when a tab group is torn out into a new OS window.
type WindowUndockedEvent struct {
	WindowGeometry WindowGeometry    `json:"windowGeometry"`
	WindowLayout   WindowLayoutState `json:"windowLayout"`
	SourceWindowID string            `json:"sourceWindowId"`
}

// WindowRedockedEvent is broadcast when a detached OS window or tab is merged into another window.
type WindowRedockedEvent struct {
	ClosedWindowID string            `json:"closedWindowId"`
	TargetWindowID string            `json:"targetWindowId"`
	MainLayout     WindowLayoutState `json:"mainLayout"`
}

// OpenWindowSummary describes an open application window for multi-window merge/move pickers.
type OpenWindowSummary struct {
	WindowID       string `json:"windowId"`
	IsPrimary      bool   `json:"isPrimary"`
	ActiveTabTitle string `json:"activeTabTitle"`
	TabCount       int    `json:"tabCount"`
}

// WorkspaceTabsUpdatedEvent is broadcast to all open windows when refactor.moved updates open tab paths.
type WorkspaceTabsUpdatedEvent struct {
	MindPath     string                       `json:"mindPath"`
	OldPath      string                       `json:"oldPath"`
	NewPath      string                       `json:"newPath"`
	UpdatedCount int                          `json:"updatedCount"`
	Windows      map[string]WindowLayoutState `json:"windows"`
}

const detachedWindowTitle = "Brain Dump — Detached Workspace"

// CoordinatorConfig wires dependencies into WindowCoordinator.
type CoordinatorConfig struct {
	SessionManager *SessionManager
	Driver         NativeWindowDriver
	EventBus       ports.WindowEventBus
	Clock          ports.Clock
	Logger         *slog.Logger
}

// WindowCoordinator orchestrates multi-window tear-out, re-docking, session restore, and refactor.moved tab sync.
type WindowCoordinator struct {
	mgr     *SessionManager
	driver  NativeWindowDriver
	bus     ports.WindowEventBus
	clock   ports.Clock
	logger  *slog.Logger
	unsubFn func()

	persistMu sync.Mutex // serializes disk persists; always acquired before mu
	mu        sync.Mutex
	undockSeq uint64
	global    UISession
	workspace MindWorkspace
}

// NewWindowCoordinator validates dependencies fail-fast and subscribes to refactor.moved events.
func NewWindowCoordinator(cfg CoordinatorConfig) (*WindowCoordinator, error) {
	if cfg.SessionManager == nil {
		return nil, fmt.Errorf("%w: SessionManager is required", ErrInvalidConfig)
	}
	if cfg.Driver == nil {
		return nil, fmt.Errorf("%w: Driver is required", ErrInvalidConfig)
	}
	if cfg.EventBus == nil {
		return nil, fmt.Errorf("%w: EventBus is required", ErrInvalidConfig)
	}
	if cfg.Clock == nil {
		return nil, fmt.Errorf("%w: Clock is required", ErrInvalidConfig)
	}

	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	nowStr := cfg.Clock.Now().UTC().Format(time.RFC3339)
	c := &WindowCoordinator{
		mgr:    cfg.SessionManager,
		driver: cfg.Driver,
		bus:    cfg.EventBus,
		clock:  cfg.Clock,
		logger: logger,
		global: UISession{
			SchemaVersion: CurrentSchemaVersion,
			UpdatedAt:     nowStr,
			Windows:       []WindowGeometry{defaultPrimaryGeometry()},
		},
		workspace: DefaultMindWorkspace(nowStr),
	}

	c.unsubFn = cfg.EventBus.Subscribe(TopicRefactorMoved, func(payload any) {
		oldPath, newPath, ok := extractMovePaths(payload)
		if !ok {
			return
		}
		if _, err := c.ApplyFileMove(context.Background(), oldPath, newPath); err != nil {
			c.emitError("apply file move", err)
		}
	})
	cfg.SessionManager.SetFlushErrorHandler(func(err error) { c.emitError("flush session", err) })
	return c, nil
}

// Bootstrap restores global and per-Mind sessions, clamps windows to connected displays, and spawns native windows.
func (c *WindowCoordinator) Bootstrap(ctx context.Context) (RestoredSession, error) {
	displays, err := c.driver.ListDisplays(ctx)
	if err != nil {
		return RestoredSession{}, fmt.Errorf("list displays: %w", err)
	}

	restored, err := c.mgr.Restore(ctx, displays)
	if err != nil {
		return RestoredSession{}, err
	}

	// Prune any orphaned or empty detached windows before spawning native OS windows.
	validWindows := make([]WindowGeometry, 0, len(restored.Global.Windows))
	for _, win := range restored.Global.Windows {
		if win.IsPrimary || win.WindowID == PrimaryWindowID {
			validWindows = append(validWindows, win)
			continue
		}
		layout, hasLayout := restored.Workspace.Windows[win.WindowID]
		hasTabs := false
		if hasLayout {
			for _, p := range layout.Panes {
				if len(p.Tabs) > 0 {
					hasTabs = true
					break
				}
			}
		}
		if hasTabs {
			validWindows = append(validWindows, win)
		} else {
			delete(restored.Workspace.Windows, win.WindowID)
		}
	}
	restored.Global.Windows = validWindows

	for _, win := range restored.Global.Windows {
		title := "Brain Dump"
		if !win.IsPrimary {
			title = detachedWindowTitle
		}
		if err := c.driver.SpawnWindow(ctx, SpawnWindowOptions{
			Geometry: win,
			Title:    title,
			URL:      windowURL(win.WindowID),
		}); err != nil {
			return RestoredSession{}, fmt.Errorf("spawn window %q: %w", win.WindowID, err)
		}
	}

	c.mu.Lock()
	c.global = cloneUISession(restored.Global)
	c.workspace = cloneMindWorkspace(restored.Workspace)
	c.mu.Unlock()

	if err := c.persist(ctx); err != nil {
		return RestoredSession{}, err
	}
	emitPayload := c.restoredSnapshot()
	c.bus.Emit(TopicSessionRestored, emitPayload)
	return emitPayload, nil
}

// SetWorkspaceState updates and persists the active Mind path, workspace layout, and window geometries.
func (c *WindowCoordinator) SetWorkspaceState(ctx context.Context, mindPath string, ws MindWorkspace, windows []WindowGeometry) error {
	displays, err := c.driver.ListDisplays(ctx)
	if err != nil {
		return fmt.Errorf("list displays: %w", err)
	}

	c.mu.Lock()
	nowStr := c.clock.Now().UTC().Format(time.RFC3339)
	c.workspace = normalizeWorkspace(ws, nowStr)
	c.global.ActiveMindPath = mindPath
	if mindPath != "" {
		c.global.RecentMinds = prependUnique(c.global.RecentMinds, mindPath)
	}
	if len(windows) > 0 {
		c.global.Windows = clampAllWindows(windows, displays)
	} else {
		c.global.Windows = clampAllWindows(c.global.Windows, displays)
	}
	c.mu.Unlock()

	return c.persist(ctx)
}

// Snapshot returns an immutable copy of current global and Mind workspace states.
func (c *WindowCoordinator) Snapshot() (UISession, MindWorkspace) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneUISession(c.global), cloneMindWorkspace(c.workspace)
}

// LoadMindWorkspace loads the persisted workspace layout and tool-panel state for mindPath.
func (c *WindowCoordinator) LoadMindWorkspace(ctx context.Context, mindPath string) (MindWorkspace, error) {
	return c.mgr.LoadMindWorkspace(ctx, mindPath)
}

// undockPlan is the immutable result of validating an UndockRequest under c.mu.
type undockPlan struct {
	srcWindowID    string
	targetWindowID string
	geometry       WindowGeometry
}

// UndockGroupToNewWindow tears a pane or tab selection out of source window into a new native OS window.
//
// State is committed and persisted before spawning the native window so the newly loaded WebView
// immediately reads its tabs via LoadWorkspaceSession; if SpawnWindow fails, state is rolled back.
func (c *WindowCoordinator) UndockGroupToNewWindow(ctx context.Context, req UndockRequest) (WindowGeometry, WindowLayoutState, error) {
	displays, err := c.driver.ListDisplays(ctx)
	if err != nil {
		return WindowGeometry{}, WindowLayoutState{}, fmt.Errorf("list displays: %w", err)
	}

	plan, err := c.planUndock(req, displays)
	if err != nil {
		return WindowGeometry{}, WindowLayoutState{}, err
	}

	prevGlobal, prevWS := c.Snapshot()
	layout, err := c.commitUndock(req, plan)
	if err != nil {
		return WindowGeometry{}, WindowLayoutState{}, err
	}
	if err := c.persist(ctx); err != nil {
		c.restoreSnapshot(prevGlobal, prevWS)
		return WindowGeometry{}, WindowLayoutState{}, err
	}

	if err := c.driver.SpawnWindow(ctx, SpawnWindowOptions{
		Geometry: plan.geometry,
		Title:    detachedWindowTitle,
		URL:      windowURL(plan.targetWindowID),
	}); err != nil {
		c.restoreSnapshot(prevGlobal, prevWS)
		if rbErr := c.persist(ctx); rbErr != nil {
			c.emitError("rollback undock persist", rbErr)
		}
		return WindowGeometry{}, WindowLayoutState{}, fmt.Errorf("spawn detached window: %w", err)
	}

	c.bus.Emit(TopicWindowUndocked, WindowUndockedEvent{
		WindowGeometry: plan.geometry,
		WindowLayout:   layout,
		SourceWindowID: plan.srcWindowID,
	})
	c.emitWindowsChanged()
	return plan.geometry, cloneWindowLayout(layout), nil
}

func (c *WindowCoordinator) restoreSnapshot(global UISession, ws MindWorkspace) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.global = cloneUISession(global)
	c.workspace = cloneMindWorkspace(ws)
}

func (c *WindowCoordinator) planUndock(req UndockRequest, displays []DisplayBounds) (undockPlan, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	src, err := c.locateUndockSourceLocked(req)
	if err != nil {
		return undockPlan{}, err
	}

	c.undockSeq++
	targetWindowID := strings.TrimSpace(req.TargetWindowID)
	if targetWindowID == "" || targetWindowID == PrimaryWindowID {
		targetWindowID = fmt.Sprintf("undock-%d", c.undockSeq)
	}

	geom := req.Geometry
	if geom.Width <= 0 && geom.Height <= 0 && geom.X == 0 && geom.Y == 0 {
		geom = c.centeredGeometryForWindowLocked(src.windowID, displays)
	}
	geom.WindowID = targetWindowID
	geom.IsPrimary = false
	geom.ZOrder = len(c.global.Windows)
	return undockPlan{
		srcWindowID:    src.windowID,
		targetWindowID: targetWindowID,
		geometry:       ClampWindowGeometry(geom, displays),
	}, nil
}

func (c *WindowCoordinator) centeredGeometryForWindowLocked(srcWindowID string, displays []DisplayBounds) WindowGeometry {
	geom := WindowGeometry{
		Width:  DefaultWindowWidth,
		Height: DefaultWindowHeight,
	}
	if len(displays) == 0 {
		return geom
	}
	var srcGeom WindowGeometry
	if idx, ok := c.findWindowGeometryIndexLocked(srcWindowID); ok {
		srcGeom = c.global.Windows[idx]
	}
	target := selectTargetDisplay(srcGeom, displays)
	geom.X = target.X + maxInt(0, (target.Width-geom.Width)/2)
	geom.Y = target.Y + maxInt(0, (target.Height-geom.Height)/2)
	geom.MonitorID = target.ID
	return geom
}

// commitUndock re-validates the source against current state and applies the tear-out.
func (c *WindowCoordinator) commitUndock(req UndockRequest, plan undockPlan) (WindowLayoutState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	src, err := c.locateUndockSourceLocked(req)
	if err != nil {
		return WindowLayoutState{}, err
	}

	updatedSrc := cloneWindowLayout(src.layout)
	if len(src.remaining) == 0 && len(updatedSrc.Panes) > 1 {
		updatedSrc.Panes = append(updatedSrc.Panes[:src.paneIdx], updatedSrc.Panes[src.paneIdx+1:]...)
	} else {
		ensureActiveTab(src.remaining)
		updatedSrc.Panes[src.paneIdx].Tabs = OrderTabsPinnedFirst(src.remaining)
	}

	newLayout := WindowLayoutState{
		WindowID:       plan.targetWindowID,
		DockviewLayout: append(json.RawMessage(nil), req.DockviewLayout...),
		Panes:          []PaneState{{PaneID: req.SourcePaneID, Tabs: src.tornOut}},
	}

	c.workspace.Windows[plan.srcWindowID] = updatedSrc
	c.workspace.Windows[plan.targetWindowID] = newLayout
	c.upsertWindowGeometryLocked(plan.geometry)
	return cloneWindowLayout(newLayout), nil
}

type undockSource struct {
	windowID  string
	layout    WindowLayoutState
	paneIdx   int
	tornOut   []TabState
	remaining []TabState
}

func (c *WindowCoordinator) locateUndockSourceLocked(req UndockRequest) (undockSource, error) {
	srcWindowID := req.SourceWindowID
	if srcWindowID == "" {
		srcWindowID = PrimaryWindowID
	}
	layout, ok := c.workspace.Windows[srcWindowID]
	if !ok {
		return undockSource{}, fmt.Errorf("%w: %s", ErrWindowNotFound, srcWindowID)
	}

	paneIdx := -1
	for i, p := range layout.Panes {
		if p.PaneID == req.SourcePaneID {
			paneIdx = i
			break
		}
	}
	if paneIdx < 0 {
		return undockSource{}, fmt.Errorf("%w: %s", ErrPaneNotFound, req.SourcePaneID)
	}

	tornOut, remaining := partitionTabsForUndock(layout.Panes[paneIdx].Tabs, req.TabIDs)
	if len(tornOut) == 0 {
		return undockSource{}, ErrEmptyUndockGroup
	}
	ensureActiveTab(tornOut)
	return undockSource{
		windowID:  srcWindowID,
		layout:    layout,
		paneIdx:   paneIdx,
		tornOut:   OrderTabsPinnedFirst(tornOut),
		remaining: remaining,
	}, nil
}

// RedockWindowToMain merges all open tabs from an undocked OS window back into the primary window and closes it.
func (c *WindowCoordinator) RedockWindowToMain(ctx context.Context, undockedWindowID string, targetPaneID string) (WindowLayoutState, error) {
	return c.MergeWindows(ctx, undockedWindowID, PrimaryWindowID, targetPaneID)
}

// MergeWindows merges all open tabs from sourceWindowID into targetWindowID and closes sourceWindowID.
func (c *WindowCoordinator) MergeWindows(ctx context.Context, sourceWindowID, targetWindowID, targetPaneID string) (WindowLayoutState, error) {
	sourceID := strings.TrimSpace(sourceWindowID)
	if sourceID == "" || sourceID == PrimaryWindowID {
		return WindowLayoutState{}, ErrCannotRedockMain
	}
	targetID := strings.TrimSpace(targetWindowID)
	if targetID == "" {
		targetID = PrimaryWindowID
	}
	if sourceID == targetID {
		return WindowLayoutState{}, fmt.Errorf("cannot merge window %q into itself", sourceID)
	}

	targetCopy, err := c.commitMerge(sourceID, targetID, targetPaneID)
	if err != nil {
		return WindowLayoutState{}, err
	}
	if err := c.persist(ctx); err != nil {
		return WindowLayoutState{}, err
	}

	c.bus.Emit(TopicWindowRedocked, WindowRedockedEvent{
		ClosedWindowID: sourceID,
		TargetWindowID: targetID,
		MainLayout:     targetCopy,
	})
	c.emitWindowsChanged()

	if err := c.driver.CloseWindow(ctx, sourceID); err != nil {
		c.emitError("close window", err)
	}
	if err := c.driver.FocusWindow(ctx, targetID); err != nil {
		c.emitError("focus window", err)
	}

	return targetCopy, nil
}

// MoveTabToWindow moves a single tab from sourceWindowID into targetWindowID, closing sourceWindowID if it was a detached window with no remaining tabs.
func (c *WindowCoordinator) MoveTabToWindow(ctx context.Context, sourceWindowID, sourcePaneID, tabID, targetWindowID string) error {
	sourceID := strings.TrimSpace(sourceWindowID)
	targetID := strings.TrimSpace(targetWindowID)
	trimmedTabID := strings.TrimSpace(tabID)
	if sourceID == "" || targetID == "" || trimmedTabID == "" {
		return fmt.Errorf("%w: sourceWindowId, tabId, and targetWindowId are required", ErrInvalidConfig)
	}
	if sourceID == targetID {
		return fmt.Errorf("cannot move tab %q within the same window %q", trimmedTabID, sourceID)
	}

	targetCopy, closeSource, err := c.commitMoveTab(sourceID, strings.TrimSpace(sourcePaneID), trimmedTabID, targetID)
	if err != nil {
		return err
	}
	if err := c.persist(ctx); err != nil {
		return err
	}

	closedID := ""
	if closeSource {
		closedID = sourceID
	}
	c.bus.Emit(TopicWindowRedocked, WindowRedockedEvent{
		ClosedWindowID: closedID,
		TargetWindowID: targetID,
		MainLayout:     targetCopy,
	})
	c.emitWindowsChanged()

	if closeSource {
		if err := c.driver.CloseWindow(ctx, sourceID); err != nil {
			c.emitError("close window", err)
		}
	}
	if err := c.driver.FocusWindow(ctx, targetID); err != nil {
		c.emitError("focus window", err)
	}
	return nil
}

// ListOpenWindows returns summaries of all currently open windows in deterministic order.
func (c *WindowCoordinator) ListOpenWindows() []OpenWindowSummary {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.listOpenWindowsLocked()
}

func (c *WindowCoordinator) listOpenWindowsLocked() []OpenWindowSummary {
	out := make([]OpenWindowSummary, 0, len(c.global.Windows))
	for _, g := range c.global.Windows {
		layout := c.workspace.Windows[g.WindowID]
		activeTitle := ""
		tabCount := 0
		for _, p := range layout.Panes {
			tabCount += len(p.Tabs)
			for _, t := range p.Tabs {
				if t.IsActive && activeTitle == "" {
					activeTitle = t.Title
				}
			}
		}
		if activeTitle == "" {
			for _, p := range layout.Panes {
				if len(p.Tabs) > 0 {
					activeTitle = p.Tabs[0].Title
					break
				}
			}
		}
		out = append(out, OpenWindowSummary{
			WindowID:       g.WindowID,
			IsPrimary:      g.IsPrimary || g.WindowID == PrimaryWindowID,
			ActiveTabTitle: activeTitle,
			TabCount:       tabCount,
		})
	}
	return out
}

func (c *WindowCoordinator) emitWindowsChanged() {
	c.bus.Emit(TopicWindowsChanged, c.ListOpenWindows())
}

// CloseDetachedWindow removes a user-closed secondary window from global and Mind workspace state.
func (c *WindowCoordinator) CloseDetachedWindow(ctx context.Context, windowID string) error {
	trimmedID := strings.TrimSpace(windowID)
	if trimmedID == "" || trimmedID == PrimaryWindowID {
		return nil
	}
	c.mu.Lock()
	_, hasGeom := c.findWindowGeometryIndexLocked(trimmedID)
	_, hasLayout := c.workspace.Windows[trimmedID]
	if !hasGeom && !hasLayout {
		c.mu.Unlock()
		return nil
	}
	c.removeWindowGeometryLocked(trimmedID)
	delete(c.workspace.Windows, trimmedID)
	c.mu.Unlock()
	if err := c.persist(ctx); err != nil {
		return err
	}
	c.emitWindowsChanged()
	return nil
}

func (c *WindowCoordinator) findWindowGeometryIndexLocked(windowID string) (int, bool) {
	for i, w := range c.global.Windows {
		if w.WindowID == windowID {
			return i, true
		}
	}
	return -1, false
}

func (c *WindowCoordinator) hasWindowLayout(windowID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.workspace.Windows[windowID]
	return ok
}

func (c *WindowCoordinator) commitMerge(sourceID, targetID, targetPaneID string) (WindowLayoutState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	sourceLayout, ok := c.workspace.Windows[sourceID]
	if !ok {
		return WindowLayoutState{}, fmt.Errorf("%w: %s", ErrWindowNotFound, sourceID)
	}
	targetLayout, ok := c.workspace.Windows[targetID]
	if !ok {
		if targetID != PrimaryWindowID {
			return WindowLayoutState{}, fmt.Errorf("%w: %s", ErrWindowNotFound, targetID)
		}
		targetLayout = WindowLayoutState{
			WindowID: PrimaryWindowID,
			Panes:    []PaneState{{PaneID: "pane-main", Tabs: []TabState{}}},
		}
	}
	updatedTarget := cloneWindowLayout(targetLayout)
	if len(updatedTarget.Panes) == 0 {
		updatedTarget.Panes = []PaneState{{PaneID: "pane-main", Tabs: []TabState{}}}
	}

	destIdx := 0
	if targetPaneID != "" {
		for i, p := range updatedTarget.Panes {
			if p.PaneID == targetPaneID {
				destIdx = i
				break
			}
		}
	}

	mergedTabs := mergeTabsPreservingPinnedLeft(updatedTarget.Panes[destIdx].Tabs, collectAllTabs(sourceLayout.Panes))
	ensureActiveTab(mergedTabs)
	updatedTarget.Panes[destIdx].Tabs = mergedTabs

	c.workspace.Windows[targetID] = updatedTarget
	delete(c.workspace.Windows, sourceID)
	c.removeWindowGeometryLocked(sourceID)
	return cloneWindowLayout(updatedTarget), nil
}

func (c *WindowCoordinator) commitMoveTab(sourceID, sourcePaneID, tabID, targetID string) (WindowLayoutState, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	sourceLayout, ok := c.workspace.Windows[sourceID]
	if !ok {
		return WindowLayoutState{}, false, fmt.Errorf("%w: %s", ErrWindowNotFound, sourceID)
	}
	targetLayout, ok := c.workspace.Windows[targetID]
	if !ok {
		if targetID != PrimaryWindowID {
			return WindowLayoutState{}, false, fmt.Errorf("%w: %s", ErrWindowNotFound, targetID)
		}
		targetLayout = WindowLayoutState{
			WindowID: PrimaryWindowID,
			Panes:    []PaneState{{PaneID: "pane-main", Tabs: []TabState{}}},
		}
	}

	updatedSource := cloneWindowLayout(sourceLayout)
	var movedTab *TabState
	foundPaneIdx := -1
	for i := range updatedSource.Panes {
		if sourcePaneID != "" && updatedSource.Panes[i].PaneID != sourcePaneID {
			continue
		}
		for j, t := range updatedSource.Panes[i].Tabs {
			if t.TabID == tabID {
				copied := t
				movedTab = &copied
				foundPaneIdx = i
				updatedSource.Panes[i].Tabs = append(updatedSource.Panes[i].Tabs[:j], updatedSource.Panes[i].Tabs[j+1:]...)
				break
			}
		}
		if movedTab != nil {
			break
		}
	}
	if movedTab == nil {
		return WindowLayoutState{}, false, fmt.Errorf("tab %q not found in window %q", tabID, sourceID)
	}

	remainingTabs := 0
	for _, p := range updatedSource.Panes {
		remainingTabs += len(p.Tabs)
	}
	closeSource := sourceID != PrimaryWindowID && remainingTabs == 0
	if closeSource {
		delete(c.workspace.Windows, sourceID)
		c.removeWindowGeometryLocked(sourceID)
	} else {
		if len(updatedSource.Panes[foundPaneIdx].Tabs) == 0 && len(updatedSource.Panes) > 1 {
			updatedSource.Panes = append(updatedSource.Panes[:foundPaneIdx], updatedSource.Panes[foundPaneIdx+1:]...)
		} else {
			ensureActiveTab(updatedSource.Panes[foundPaneIdx].Tabs)
		}
		c.workspace.Windows[sourceID] = updatedSource
	}

	updatedTarget := cloneWindowLayout(targetLayout)
	if len(updatedTarget.Panes) == 0 {
		updatedTarget.Panes = []PaneState{{PaneID: "pane-main", Tabs: []TabState{}}}
	}
	mergedTabs := mergeTabsPreservingPinnedLeft(updatedTarget.Panes[0].Tabs, []TabState{*movedTab})
	ensureActiveTab(mergedTabs)
	updatedTarget.Panes[0].Tabs = mergedTabs
	c.workspace.Windows[targetID] = updatedTarget

	return cloneWindowLayout(updatedTarget), closeSource, nil
}

// ApplyFileMove updates open tab URIs and titles across main and all undocked windows when files/folders move.
func (c *WindowCoordinator) ApplyFileMove(ctx context.Context, oldPath, newPath string) (int, error) {
	updatedCount, mindPath, winSnap := c.rewriteTabsLocked(oldPath, newPath)
	if updatedCount == 0 {
		return 0, nil
	}

	if err := c.persist(ctx); err != nil {
		return updatedCount, err
	}

	c.bus.Emit(TopicWorkspaceTabsUpdated, WorkspaceTabsUpdatedEvent{
		MindPath:     mindPath,
		OldPath:      oldPath,
		NewPath:      newPath,
		UpdatedCount: updatedCount,
		Windows:      winSnap,
	})
	return updatedCount, nil
}

func (c *WindowCoordinator) rewriteTabsLocked(oldPath, newPath string) (int, string, map[string]WindowLayoutState) {
	c.mu.Lock()
	defer c.mu.Unlock()

	updatedCount := 0
	for winID, layout := range c.workspace.Windows {
		winChanged := false
		nextLayout := cloneWindowLayout(layout)
		for pIdx := range nextLayout.Panes {
			for tIdx := range nextLayout.Panes[pIdx].Tabs {
				tab := &nextLayout.Panes[pIdx].Tabs[tIdx]
				if nextURI, nextTitle, changed := RewriteMovedURI(tab.URI, tab.Title, oldPath, newPath); changed {
					tab.URI = nextURI
					tab.Title = nextTitle
					updatedCount++
					winChanged = true
				}
			}
		}
		if len(nextLayout.DockviewLayout) > 0 {
			rewrittenRaw := rewriteDockviewLayoutJSON(nextLayout.DockviewLayout, oldPath, newPath)
			if string(rewrittenRaw) != string(nextLayout.DockviewLayout) {
				nextLayout.DockviewLayout = rewrittenRaw
				winChanged = true
			}
		}
		if winChanged {
			c.workspace.Windows[winID] = nextLayout
		}
	}
	if updatedCount == 0 {
		return 0, "", nil
	}
	return updatedCount, c.global.ActiveMindPath, cloneMindWorkspace(c.workspace).Windows
}

// SwitchMind saves the outgoing Mind's workspace, reconciles OS windows, and restores the incoming Mind.
func (c *WindowCoordinator) SwitchMind(ctx context.Context, nextMindPath string) (RestoredSession, error) {
	displays, err := c.driver.ListDisplays(ctx)
	if err != nil {
		return RestoredSession{}, fmt.Errorf("list displays: %w", err)
	}

	c.mu.Lock()
	outgoingMind := c.global.ActiveMindPath
	outgoingWS := cloneMindWorkspace(c.workspace)
	prevWindows := append([]WindowGeometry(nil), c.global.Windows...)
	c.mu.Unlock()

	restored, err := c.mgr.SwitchMind(ctx, outgoingMind, outgoingWS, prevWindows, nextMindPath, displays)
	if err != nil {
		return RestoredSession{}, err
	}

	c.reconcileWindows(ctx, prevWindows, restored.Global.Windows)

	c.mu.Lock()
	c.global = cloneUISession(restored.Global)
	c.workspace = cloneMindWorkspace(restored.Workspace)
	c.mu.Unlock()

	emitPayload := c.restoredSnapshot()
	c.bus.Emit(TopicSessionRestored, emitPayload)
	return emitPayload, nil
}

// reconcileWindows closes undocked windows absent from the incoming Mind and spawns the incoming ones.
// Per-window driver failures are reported as session.error and do not abort the Mind switch.
func (c *WindowCoordinator) reconcileWindows(ctx context.Context, prev, next []WindowGeometry) {
	nextIDs := make(map[string]struct{}, len(next))
	for _, w := range next {
		nextIDs[w.WindowID] = struct{}{}
	}
	for _, oldWin := range prev {
		if oldWin.WindowID == PrimaryWindowID || oldWin.IsPrimary {
			continue
		}
		if _, keep := nextIDs[oldWin.WindowID]; !keep {
			if err := c.driver.CloseWindow(ctx, oldWin.WindowID); err != nil {
				c.emitError("close window", fmt.Errorf("window %q: %w", oldWin.WindowID, err))
			}
		}
	}
	for _, newWin := range next {
		if newWin.WindowID == PrimaryWindowID || newWin.IsPrimary {
			continue
		}
		if err := c.driver.SpawnWindow(ctx, SpawnWindowOptions{
			Geometry: newWin,
			Title:    detachedWindowTitle,
			URL:      windowURL(newWin.WindowID),
		}); err != nil {
			c.emitError("spawn window", fmt.Errorf("window %q: %w", newWin.WindowID, err))
		}
	}
}

// Close unsubscribes EventBus listeners and flushes any pending debounced writes.
func (c *WindowCoordinator) Close() error {
	if c.unsubFn != nil {
		c.unsubFn()
		c.unsubFn = nil
	}
	return c.mgr.Flush(context.Background())
}

// persist snapshots current state under c.mu, then writes it to disk with c.mu released.
// persistMu orders concurrent persists so an older snapshot can never land after a newer one.
func (c *WindowCoordinator) persist(ctx context.Context) error {
	c.persistMu.Lock()
	defer c.persistMu.Unlock()

	c.mu.Lock()
	nowStr := c.clock.Now().UTC().Format(time.RFC3339)
	c.workspace = normalizeWorkspace(c.workspace, nowStr)
	ws := cloneMindWorkspace(c.workspace)
	global := cloneUISession(c.global)
	c.mu.Unlock()

	if strings.TrimSpace(global.ActiveMindPath) != "" {
		if err := c.mgr.SaveMindWorkspace(ctx, global.ActiveMindPath, ws); err != nil {
			return err
		}
	}
	return c.mgr.SaveGlobalSession(ctx, global)
}

func (c *WindowCoordinator) restoredSnapshot() RestoredSession {
	g, ws := c.Snapshot()
	return RestoredSession{Global: g, Workspace: ws}
}

// SetLogger sets an optional structured logger on the WindowCoordinator.
func (c *WindowCoordinator) SetLogger(logger *slog.Logger) {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.logger = logger
}

func (c *WindowCoordinator) getLogger() *slog.Logger {
	c.mu.Lock()
	l := c.logger
	c.mu.Unlock()
	if l == nil {
		return slog.New(slog.DiscardHandler)
	}
	return l
}

// emitError reports a failure that has no caller to return to on the session.error topic.
func (c *WindowCoordinator) emitError(operation string, err error) {
	c.getLogger().Error("window coordinator error", "operation", operation, "err", err)
	c.bus.Emit(TopicSessionError, SessionErrorEvent{Operation: operation, Message: err.Error()})
}

func windowURL(windowID string) string { return fmt.Sprintf("/?windowId=%s", windowID) }

// UpdateWindowGeometry records live window bounds/state and schedules session persistence.
func (c *WindowCoordinator) UpdateWindowGeometry(_ context.Context, geom WindowGeometry) error {
	if geom.WindowID == "" {
		return fmt.Errorf("windowId is required")
	}
	if geom.Width < MinWindowWidth || geom.Height < MinWindowHeight {
		return nil
	}
	c.mu.Lock()
	c.upsertWindowGeometryLocked(geom)
	nowStr := c.clock.Now().UTC().Format(time.RFC3339)
	c.workspace = normalizeWorkspace(c.workspace, nowStr)
	ws := cloneMindWorkspace(c.workspace)
	global := cloneUISession(c.global)
	c.mu.Unlock()
	c.mgr.ScheduleSave(global.ActiveMindPath, ws, global)
	return nil
}

func (c *WindowCoordinator) upsertWindowGeometryLocked(geom WindowGeometry) {
	for i, existing := range c.global.Windows {
		if existing.WindowID == geom.WindowID {
			c.global.Windows[i] = geom
			return
		}
	}
	c.global.Windows = append(c.global.Windows, geom)
}

func (c *WindowCoordinator) removeWindowGeometryLocked(windowID string) {
	filtered := make([]WindowGeometry, 0, len(c.global.Windows))
	for _, w := range c.global.Windows {
		if w.WindowID != windowID {
			filtered = append(filtered, w)
		}
	}
	c.global.Windows = filtered
}

func partitionTabsForUndock(tabs []TabState, tabIDs []string) ([]TabState, []TabState) {
	if len(tabs) == 0 {
		return nil, nil
	}
	if len(tabIDs) == 0 {
		torn := make([]TabState, len(tabs))
		for i, t := range tabs {
			torn[i] = cloneTabState(t)
		}
		return torn, nil
	}
	selected := make(map[string]struct{}, len(tabIDs))
	for _, id := range tabIDs {
		selected[id] = struct{}{}
	}
	var torn []TabState
	var rem []TabState
	for _, t := range tabs {
		if _, ok := selected[t.TabID]; ok {
			torn = append(torn, cloneTabState(t))
		} else {
			rem = append(rem, cloneTabState(t))
		}
	}
	return torn, rem
}

func collectAllTabs(panes []PaneState) []TabState {
	var all []TabState
	for _, p := range panes {
		for _, t := range p.Tabs {
			all = append(all, cloneTabState(t))
		}
	}
	return all
}

func mergeTabsPreservingPinnedLeft(existing []TabState, incoming []TabState) []TabState {
	byURI := make(map[string]int, len(existing)+len(incoming))
	combined := make([]TabState, 0, len(existing)+len(incoming))
	for _, t := range existing {
		cp := cloneTabState(t)
		byURI[cp.URI] = len(combined)
		combined = append(combined, cp)
	}
	for _, t := range incoming {
		cp := cloneTabState(t)
		if idx, dup := byURI[cp.URI]; dup {
			if cp.Pinned {
				combined[idx].Pinned = true
			}
			if cp.IsActive {
				for i := range combined {
					combined[i].IsActive = false
				}
				combined[idx].IsActive = true
			}
			continue
		}
		if cp.IsActive {
			for i := range combined {
				combined[i].IsActive = false
			}
		}
		byURI[cp.URI] = len(combined)
		combined = append(combined, cp)
	}
	return OrderTabsPinnedFirst(combined)
}

func ensureActiveTab(tabs []TabState) {
	if len(tabs) == 0 {
		return
	}
	found := false
	for i := range tabs {
		if tabs[i].IsActive {
			if !found {
				found = true
			} else {
				tabs[i].IsActive = false
			}
		}
	}
	if !found {
		tabs[0].IsActive = true
	}
}

func extractMovePaths(payload any) (string, string, bool) {
	switch v := payload.(type) {
	case FileMoveEvent:
		return v.OldPath, v.NewPath, v.OldPath != "" && v.NewPath != ""
	case *FileMoveEvent:
		if v == nil {
			return "", "", false
		}
		return v.OldPath, v.NewPath, v.OldPath != "" && v.NewPath != ""
	case map[string]string:
		oldP := firstNonEmpty(v["oldPath"], v["OldPath"], v["oldRelPath"], v["from"])
		newP := firstNonEmpty(v["newPath"], v["NewPath"], v["newRelPath"], v["to"])
		return oldP, newP, oldP != "" && newP != ""
	case map[string]any:
		oldP := firstStringFromMap(v, "oldPath", "OldPath", "oldRelPath", "from")
		newP := firstStringFromMap(v, "newPath", "NewPath", "newRelPath", "to")
		return oldP, newP, oldP != "" && newP != ""
	default:
		raw, err := json.Marshal(payload)
		if err != nil {
			return "", "", false
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			return "", "", false
		}
		oldP := firstStringFromMap(m, "oldPath", "OldPath", "oldRelPath", "from")
		newP := firstStringFromMap(m, "newPath", "NewPath", "newRelPath", "to")
		return oldP, newP, oldP != "" && newP != ""
	}
}

func firstNonEmpty(vals ...string) string {
	for _, s := range vals {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func firstStringFromMap(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if val, ok := m[k].(string); ok && strings.TrimSpace(val) != "" {
			return val
		}
	}
	return ""
}
