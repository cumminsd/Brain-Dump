package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/darin/braindump/internal/ports"
)

const defaultDebounceInterval = 300 * time.Millisecond

// ManagerConfig wires explicit dependencies into SessionManager.
type ManagerConfig struct {
	GlobalStore      GlobalSessionStore
	MindFSFactory    ports.MindFSFactory
	Clock            ports.Clock
	Logger           *slog.Logger
	DebounceInterval time.Duration
}

type pendingSnapshot struct {
	mindPath string
	ws       MindWorkspace
	global   UISession
}

// SessionManager manages global ui-session.json and per-Mind .braindump/workspace.json persistence.
type SessionManager struct {
	globalStore      GlobalSessionStore
	mindFSFactory    ports.MindFSFactory
	clock            ports.Clock
	logger           *slog.Logger
	debounceInterval time.Duration

	// flushMu serializes Flush end-to-end (take snapshot + write) so a slower, older flush can
	// never overwrite the result of a newer one.
	flushMu  sync.Mutex
	wsFileMu sync.Mutex

	mu           sync.Mutex
	timer        *time.Timer
	pending      *pendingSnapshot
	onFlushError func(error)
}

// NewSessionManager validates dependencies fail-fast and constructs a SessionManager.
func NewSessionManager(cfg ManagerConfig) (*SessionManager, error) {
	if cfg.GlobalStore == nil {
		return nil, fmt.Errorf("%w: GlobalStore is required", ErrInvalidConfig)
	}
	if cfg.MindFSFactory == nil {
		return nil, fmt.Errorf("%w: MindFSFactory is required", ErrInvalidConfig)
	}
	if cfg.Clock == nil {
		return nil, fmt.Errorf("%w: Clock is required", ErrInvalidConfig)
	}
	interval := cfg.DebounceInterval
	if interval <= 0 {
		interval = defaultDebounceInterval
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &SessionManager{
		globalStore:      cfg.GlobalStore,
		mindFSFactory:    cfg.MindFSFactory,
		clock:            cfg.Clock,
		logger:           logger,
		debounceInterval: interval,
	}, nil
}

// SetLogger sets an optional structured logger on the SessionManager.
func (m *SessionManager) SetLogger(logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logger = logger
}

func (m *SessionManager) getLogger() *slog.Logger {
	m.mu.Lock()
	l := m.logger
	m.mu.Unlock()
	if l == nil {
		return slog.New(slog.DiscardHandler)
	}
	return l
}

func (m *SessionManager) SaveGlobalSession(ctx context.Context, s UISession) error {
	normalized := cloneUISession(s)
	if normalized.SchemaVersion <= 0 {
		normalized.SchemaVersion = CurrentSchemaVersion
	}
	normalized.UpdatedAt = m.clock.Now().UTC().Format(time.RFC3339)
	if len(normalized.Windows) == 0 {
		normalized.Windows = []WindowGeometry{defaultPrimaryGeometry()}
	}
	return m.globalStore.SaveGlobalSession(ctx, normalized)
}

func (m *SessionManager) LoadGlobalSession(ctx context.Context) (UISession, error) {
	return m.globalStore.LoadGlobalSession(ctx)
}

func (m *SessionManager) SaveMindWorkspace(ctx context.Context, mindPath string, ws MindWorkspace) error {
	if strings.TrimSpace(mindPath) == "" {
		return fmt.Errorf("%w: mindPath must not be empty", ErrInvalidConfig)
	}
	m.wsFileMu.Lock()
	defer m.wsFileMu.Unlock()

	mindFS, err := m.mindFSFactory(mindPath)
	if err != nil {
		return fmt.Errorf("open MindFS for workspace save: %w", err)
	}
	nowStr := m.clock.Now().UTC().Format(time.RFC3339)
	normalized := normalizeWorkspace(ws, nowStr)

	encoded, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal workspace.json: %w", err)
	}
	if err := mindFS.WriteFileAtomic(ctx, WorkspaceRelPath, encoded, ports.WriteScopeSystem); err != nil {
		return fmt.Errorf("write workspace.json: %w", err)
	}
	return nil
}

func (m *SessionManager) LoadMindWorkspace(ctx context.Context, mindPath string) (MindWorkspace, error) {
	if strings.TrimSpace(mindPath) == "" {
		return MindWorkspace{}, fmt.Errorf("%w: mindPath must not be empty", ErrInvalidConfig)
	}
	m.wsFileMu.Lock()
	defer m.wsFileMu.Unlock()

	mindFS, err := m.mindFSFactory(mindPath)
	if err != nil {
		return MindWorkspace{}, fmt.Errorf("open MindFS for workspace load: %w", err)
	}
	nowStr := m.clock.Now().UTC().Format(time.RFC3339)
	raw, err := mindFS.ReadFile(ctx, WorkspaceRelPath)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			return DefaultMindWorkspace(nowStr), nil
		}
		return MindWorkspace{}, fmt.Errorf("read workspace.json: %w", err)
	}

	var parsed MindWorkspace
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return MindWorkspace{}, fmt.Errorf("parse workspace.json: %w", err)
	}
	return normalizeWorkspace(parsed, nowStr), nil
}

// Restore loads global UI session and active Mind workspace, clamping all saved window geometries
// against currently connected OS display bounds.
func (m *SessionManager) Restore(ctx context.Context, displays []DisplayBounds) (RestoredSession, error) {
	nowStr := m.clock.Now().UTC().Format(time.RFC3339)
	global, err := m.globalStore.LoadGlobalSession(ctx)
	if err != nil {
		if !errors.Is(err, ErrNoSavedSession) {
			return RestoredSession{}, err
		}
		global = UISession{
			SchemaVersion: CurrentSchemaVersion,
			UpdatedAt:     nowStr,
			Windows:       []WindowGeometry{ClampWindowGeometry(defaultPrimaryGeometry(), displays)},
		}
	} else {
		global.Windows = clampAllWindows(global.Windows, displays)
	}

	ws := DefaultMindWorkspace(nowStr)
	if strings.TrimSpace(global.ActiveMindPath) != "" {
		loadedWS, err := m.LoadMindWorkspace(ctx, global.ActiveMindPath)
		if err != nil {
			return RestoredSession{}, err
		}
		ws = loadedWS
	}
	return RestoredSession{
		Global:    global,
		Workspace: ws,
	}, nil
}

// SwitchMind persists the outgoing Mind's workspace and restores the incoming Mind's workspace and window list.
func (m *SessionManager) SwitchMind(
	ctx context.Context,
	outgoingMindPath string,
	outgoingWS MindWorkspace,
	outgoingWindows []WindowGeometry,
	incomingMindPath string,
	displays []DisplayBounds,
) (RestoredSession, error) {
	if strings.TrimSpace(incomingMindPath) == "" {
		return RestoredSession{}, fmt.Errorf("%w: incomingMindPath must not be empty", ErrInvalidConfig)
	}

	if strings.TrimSpace(outgoingMindPath) != "" {
		if err := m.SaveMindWorkspace(ctx, outgoingMindPath, outgoingWS); err != nil {
			return RestoredSession{}, fmt.Errorf("save outgoing Mind workspace: %w", err)
		}
	}

	incomingWS, err := m.LoadMindWorkspace(ctx, incomingMindPath)
	if err != nil {
		return RestoredSession{}, fmt.Errorf("load incoming Mind workspace: %w", err)
	}

	// Preserve primary window geometry and reconcile undocked windows defined in incomingWS.
	primary := defaultPrimaryGeometry()
	existingByID := make(map[string]WindowGeometry, len(outgoingWindows))
	for _, w := range outgoingWindows {
		existingByID[w.WindowID] = w
		if w.IsPrimary || w.WindowID == PrimaryWindowID {
			primary = w
			primary.WindowID = PrimaryWindowID
			primary.IsPrimary = true
		}
	}

	nextWindows := []WindowGeometry{ClampWindowGeometry(primary, displays)}
	zIdx := 1
	winIDs := make([]string, 0, len(incomingWS.Windows))
	for winID := range incomingWS.Windows {
		winIDs = append(winIDs, winID)
	}
	sort.Strings(winIDs) // deterministic z-order and cascade offsets

	for _, winID := range winIDs {
		if winID == PrimaryWindowID {
			continue
		}
		cand, ok := existingByID[winID]
		if !ok {
			cand = WindowGeometry{
				WindowID:  winID,
				IsPrimary: false,
				X:         primary.X + 40*zIdx,
				Y:         primary.Y + 40*zIdx,
				Width:     960,
				Height:    720,
				ZOrder:    zIdx,
			}
		}
		nextWindows = append(nextWindows, ClampWindowGeometry(cand, displays))
		zIdx++
	}

	global, err := m.globalStore.LoadGlobalSession(ctx)
	if err != nil && !errors.Is(err, ErrNoSavedSession) {
		return RestoredSession{}, err
	}
	global.ActiveMindPath = incomingMindPath
	global.RecentMinds = prependUnique(global.RecentMinds, incomingMindPath)
	global.Windows = nextWindows
	if err := m.SaveGlobalSession(ctx, global); err != nil {
		return RestoredSession{}, err
	}

	return RestoredSession{
		Global:    global,
		Workspace: incomingWS,
	}, nil
}

// SetFlushErrorHandler registers the callback that receives errors from debounced (timer-driven)
// flushes, which have no caller to return to. WindowCoordinator wires this to session.error.
func (m *SessionManager) SetFlushErrorHandler(fn func(error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onFlushError = fn
}

// ScheduleSave queues a 300ms debounced workspace + global session persistence.
func (m *SessionManager) ScheduleSave(mindPath string, ws MindWorkspace, global UISession) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snap := &pendingSnapshot{
		mindPath: mindPath,
		ws:       cloneMindWorkspace(ws),
		global:   cloneUISession(global),
	}
	m.pending = snap
	if m.timer != nil {
		m.timer.Stop()
	}
	m.timer = time.AfterFunc(m.debounceInterval, func() {
		if err := m.Flush(context.Background()); err != nil {
			m.getLogger().Error("session manager debounced flush failed", "mindId", snap.mindPath, "err", err)
			m.mu.Lock()
			handler := m.onFlushError
			m.mu.Unlock()
			if handler != nil {
				handler(err)
			}
		}
	})
}

// Flush synchronously writes any pending debounced session changes immediately.
func (m *SessionManager) Flush(ctx context.Context) error {
	m.flushMu.Lock()
	defer m.flushMu.Unlock()

	m.mu.Lock()
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	snap := m.pending
	m.pending = nil
	m.mu.Unlock()

	if snap == nil {
		return nil
	}
	if strings.TrimSpace(snap.mindPath) != "" {
		if err := m.SaveMindWorkspace(ctx, snap.mindPath, snap.ws); err != nil {
			return err
		}
	}
	return m.SaveGlobalSession(ctx, snap.global)
}

func defaultPrimaryGeometry() WindowGeometry {
	return WindowGeometry{
		WindowID:  PrimaryWindowID,
		IsPrimary: true,
		X:         80,
		Y:         60,
		Width:     DefaultWindowWidth,
		Height:    DefaultWindowHeight,
		ZOrder:    0,
	}
}

func clampAllWindows(windows []WindowGeometry, displays []DisplayBounds) []WindowGeometry {
	if len(windows) == 0 {
		return []WindowGeometry{ClampWindowGeometry(defaultPrimaryGeometry(), displays)}
	}
	out := make([]WindowGeometry, 0, len(windows))
	hasPrimary := false
	for _, w := range windows {
		if w.WindowID == PrimaryWindowID {
			w.IsPrimary = true
		}
		if w.IsPrimary {
			hasPrimary = true
		}
		out = append(out, ClampWindowGeometry(w, displays))
	}
	if !hasPrimary {
		out = append([]WindowGeometry{ClampWindowGeometry(defaultPrimaryGeometry(), displays)}, out...)
	}
	return out
}

func prependUnique(existing []string, item string) []string {
	out := make([]string, 0, len(existing)+1)
	out = append(out, item)
	for _, cur := range existing {
		if cur != item && cur != "" {
			out = append(out, cur)
		}
	}
	return out
}
