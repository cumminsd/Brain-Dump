package session

import (
	"context"
	"sync"
)

// InMemoryGlobalSessionStore implements GlobalSessionStore in memory for fast unit tests.
type InMemoryGlobalSessionStore struct {
	mu      sync.RWMutex
	hasData bool
	session UISession
}

func NewInMemoryGlobalSessionStore() *InMemoryGlobalSessionStore {
	return &InMemoryGlobalSessionStore{}
}

func (s *InMemoryGlobalSessionStore) LoadGlobalSession(_ context.Context) (UISession, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.hasData {
		return UISession{}, ErrNoSavedSession
	}
	return cloneUISession(s.session), nil
}

func (s *InMemoryGlobalSessionStore) SaveGlobalSession(_ context.Context, session UISession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.session = cloneUISession(session)
	s.hasData = true
	return nil
}

// FakeNativeWindowDriver implements NativeWindowDriver headlessly for unit/integration/load tests.
type FakeNativeWindowDriver struct {
	mu       sync.Mutex
	displays []DisplayBounds
	spawned  map[string]SpawnWindowOptions
	closed   []string
	focused  []string
	spawnErr error
	closeErr error
	focusErr error
}

func NewFakeNativeWindowDriver(displays []DisplayBounds) *FakeNativeWindowDriver {
	cp := make([]DisplayBounds, len(displays))
	copy(cp, displays)
	return &FakeNativeWindowDriver{
		displays: cp,
		spawned:  make(map[string]SpawnWindowOptions),
	}
}

func (d *FakeNativeWindowDriver) SetDisplays(displays []DisplayBounds) {
	d.mu.Lock()
	defer d.mu.Unlock()
	cp := make([]DisplayBounds, len(displays))
	copy(cp, displays)
	d.displays = cp
}

func (d *FakeNativeWindowDriver) SetSpawnError(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.spawnErr = err
}

func (d *FakeNativeWindowDriver) SpawnWindow(_ context.Context, opts SpawnWindowOptions) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.spawnErr != nil {
		return d.spawnErr
	}
	d.spawned[opts.Geometry.WindowID] = opts
	return nil
}

func (d *FakeNativeWindowDriver) CloseWindow(_ context.Context, windowID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closeErr != nil {
		return d.closeErr
	}
	delete(d.spawned, windowID)
	d.closed = append(d.closed, windowID)
	return nil
}

func (d *FakeNativeWindowDriver) FocusWindow(_ context.Context, windowID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.focusErr != nil {
		return d.focusErr
	}
	d.focused = append(d.focused, windowID)
	return nil
}

func (d *FakeNativeWindowDriver) ListDisplays(_ context.Context) ([]DisplayBounds, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	cp := make([]DisplayBounds, len(d.displays))
	copy(cp, d.displays)
	return cp, nil
}

func (d *FakeNativeWindowDriver) SpawnedWindows() map[string]SpawnWindowOptions {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]SpawnWindowOptions, len(d.spawned))
	for k, v := range d.spawned {
		out[k] = v
	}
	return out
}

func (d *FakeNativeWindowDriver) ClosedWindows() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	cp := make([]string, len(d.closed))
	copy(cp, d.closed)
	return cp
}

func (d *FakeNativeWindowDriver) FocusedWindows() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	cp := make([]string, len(d.focused))
	copy(cp, d.focused)
	return cp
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
