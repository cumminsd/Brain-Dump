package session_test

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
)

const opTimeout = 3 * time.Second

var errBoom = errors.New("boom")

// scriptedDriver wraps a NativeWindowDriver, runs a hook on every call (to simulate drivers that
// synchronously call back into the coordinator) and injects per-method errors.
type scriptedDriver struct {
	session.NativeWindowDriver
	onCall   func()
	spawnErr error
	closeErr error
	focusErr error
}

func (d *scriptedDriver) hook() {
	if d.onCall != nil {
		d.onCall()
	}
}

func (d *scriptedDriver) SpawnWindow(ctx context.Context, o session.SpawnWindowOptions) error {
	d.hook()
	if d.spawnErr != nil {
		return d.spawnErr
	}
	return d.NativeWindowDriver.SpawnWindow(ctx, o)
}

func (d *scriptedDriver) CloseWindow(ctx context.Context, id string) error {
	d.hook()
	if d.closeErr != nil {
		return d.closeErr
	}
	return d.NativeWindowDriver.CloseWindow(ctx, id)
}

func (d *scriptedDriver) FocusWindow(ctx context.Context, id string) error {
	d.hook()
	if d.focusErr != nil {
		return d.focusErr
	}
	return d.NativeWindowDriver.FocusWindow(ctx, id)
}

// switchableFS fails WriteFileAtomic on demand.
type switchableFS struct {
	ports.MindFS
	mu      sync.Mutex
	failing bool
}

func (f *switchableFS) setFailing(v bool) {
	f.mu.Lock()
	f.failing = v
	f.mu.Unlock()
}

func (f *switchableFS) WriteFileAtomic(ctx context.Context, rel string, data []byte, scope ports.WriteScope) error {
	f.mu.Lock()
	failing := f.failing
	f.mu.Unlock()
	if failing {
		return errBoom
	}
	return f.MindFS.WriteFileAtomic(ctx, rel, data, scope)
}

type coordHarness struct {
	coord  *session.WindowCoordinator
	mgr    *session.SessionManager
	driver *scriptedDriver
	bus    *testkit.InMemoryEventBus
	fsFor  func(mindPath string) *switchableFS
	errs   func() []session.SessionErrorEvent
	errCh  chan session.SessionErrorEvent
}

func newCoordHarness(t *testing.T) *coordHarness {
	t.Helper()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 30, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	fsByPath := map[string]*switchableFS{}
	var fsMu sync.Mutex
	h := &coordHarness{fsFor: func(p string) *switchableFS {
		fsMu.Lock()
		defer fsMu.Unlock()
		if fsByPath[p] == nil {
			fsByPath[p] = &switchableFS{MindFS: testkit.NewInMemoryMindFS()}
		}
		return fsByPath[p]
	}}
	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:      session.NewInMemoryGlobalSessionStore(),
		MindFSFactory:    func(p string) (ports.MindFS, error) { return h.fsFor(p), nil },
		Clock:            clock,
		DebounceInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}
	driver := &scriptedDriver{NativeWindowDriver: session.NewFakeNativeWindowDriver([]session.DisplayBounds{
		{ID: "primary", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
	})}
	coord, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr, Driver: driver, EventBus: bus, Clock: clock,
	})
	if err != nil {
		t.Fatalf("NewWindowCoordinator: %v", err)
	}
	t.Cleanup(func() { _ = coord.Close() })

	var mu sync.Mutex
	var got []session.SessionErrorEvent
	errCh := make(chan session.SessionErrorEvent, 16)
	unsub := bus.Subscribe(session.TopicSessionError, func(p any) {
		if ev, ok := p.(session.SessionErrorEvent); ok {
			mu.Lock()
			got = append(got, ev)
			mu.Unlock()
			select {
			case errCh <- ev:
			default:
			}
		}
	})
	t.Cleanup(unsub)

	h.coord, h.mgr, h.driver, h.bus, h.errCh = coord, mgr, driver, bus, errCh
	h.errs = func() []session.SessionErrorEvent {
		mu.Lock()
		defer mu.Unlock()
		return append([]session.SessionErrorEvent(nil), got...)
	}
	return h
}

func twoPaneWorkspace() session.MindWorkspace {
	return session.MindWorkspace{
		Windows: map[string]session.WindowLayoutState{
			"main": {
				WindowID: "main",
				Panes: []session.PaneState{
					{PaneID: "pane-left", Tabs: []session.TabState{{TabID: "t1", URI: "A.md", Title: "A.md", IsActive: true}}},
					{PaneID: "pane-right", Tabs: []session.TabState{{TabID: "t2", URI: "B.md", Title: "B.md", IsActive: true}}},
				},
			},
		},
	}
}

func primaryGeom() []session.WindowGeometry {
	return []session.WindowGeometry{{WindowID: "main", IsPrimary: true, X: 100, Y: 80, Width: 1400, Height: 900}}
}

// runWithTimeout fails the test (instead of hanging) when fn deadlocks.
func runWithTimeout(t *testing.T, name string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(opTimeout):
		t.Fatalf("%s deadlocked: driver callback into coordinator blocked", name)
	}
}

func TestWindowCoordinator_DriverCallbacksMayReenterCoordinator(t *testing.T) {
	ctx := context.Background()
	h := newCoordHarness(t)
	h.driver.onCall = func() { h.coord.Snapshot() } // would deadlock if c.mu were held across driver calls

	runWithTimeout(t, "Bootstrap", func() {
		if _, err := h.coord.Bootstrap(ctx); err != nil {
			t.Errorf("Bootstrap: %v", err)
		}
	})
	if err := h.coord.SetWorkspaceState(ctx, "/minds/a", twoPaneWorkspace(), primaryGeom()); err != nil {
		t.Fatalf("SetWorkspaceState: %v", err)
	}
	runWithTimeout(t, "Undock", func() {
		_, _, err := h.coord.UndockGroupToNewWindow(ctx, session.UndockRequest{
			SourceWindowID: "main", SourcePaneID: "pane-right", TargetWindowID: "undock-1",
			Geometry: session.WindowGeometry{X: 200, Y: 100, Width: 800, Height: 600},
		})
		if err != nil {
			t.Errorf("Undock: %v", err)
		}
	})
	runWithTimeout(t, "Redock", func() {
		if _, err := h.coord.RedockWindowToMain(ctx, "undock-1", "pane-left"); err != nil {
			t.Errorf("Redock: %v", err)
		}
	})
	runWithTimeout(t, "SwitchMind", func() {
		if _, err := h.coord.SwitchMind(ctx, "/minds/b"); err != nil {
			t.Errorf("SwitchMind: %v", err)
		}
	})
}

func TestWindowCoordinator_SurfacesDriverAndPersistErrorsAsSessionError(t *testing.T) {
	ctx := context.Background()

	t.Run("redock focus failure", func(t *testing.T) {
		h := newCoordHarness(t)
		_ = h.coord.SetWorkspaceState(ctx, "/minds/a", twoPaneWorkspace(), primaryGeom())
		if _, _, err := h.coord.UndockGroupToNewWindow(ctx, session.UndockRequest{
			SourceWindowID: "main", SourcePaneID: "pane-right", TargetWindowID: "undock-1",
			Geometry: session.WindowGeometry{X: 200, Y: 100, Width: 800, Height: 600},
		}); err != nil {
			t.Fatal(err)
		}
		h.driver.focusErr = errBoom
		if _, err := h.coord.RedockWindowToMain(ctx, "undock-1", ""); err != nil {
			t.Fatalf("focus failure must not fail redock: %v", err)
		}
		assertSessionError(t, h.errs(), "focus")
	})

	t.Run("switch mind close and spawn failures", func(t *testing.T) {
		h := newCoordHarness(t)
		_ = h.coord.SetWorkspaceState(ctx, "/minds/a", twoPaneWorkspace(), primaryGeom())
		if _, _, err := h.coord.UndockGroupToNewWindow(ctx, session.UndockRequest{
			SourceWindowID: "main", SourcePaneID: "pane-right", TargetWindowID: "undock-1",
			Geometry: session.WindowGeometry{X: 200, Y: 100, Width: 800, Height: 600},
		}); err != nil {
			t.Fatal(err)
		}
		h.driver.closeErr = errBoom
		// /minds/b has the default workspace, so undock-1 is absent from the incoming Mind and must be closed.
		if _, err := h.coord.SwitchMind(ctx, "/minds/b"); err != nil {
			t.Fatalf("SwitchMind: %v", err)
		}
		assertSessionError(t, h.errs(), "close")
	})

	t.Run("switch mind spawn failure", func(t *testing.T) {
		h := newCoordHarness(t)
		ws := twoPaneWorkspace()
		ws.Windows["undock-9"] = session.WindowLayoutState{WindowID: "undock-9", Panes: []session.PaneState{{PaneID: "p", Tabs: []session.TabState{{TabID: "x", URI: "X.md"}}}}}
		if err := h.mgr.SaveMindWorkspace(ctx, "/minds/b", ws); err != nil {
			t.Fatal(err)
		}
		h.driver.spawnErr = errBoom
		if _, err := h.coord.SwitchMind(ctx, "/minds/b"); err != nil {
			t.Fatalf("SwitchMind: %v", err)
		}
		assertSessionError(t, h.errs(), "spawn")
	})

	t.Run("refactor.moved persist failure", func(t *testing.T) {
		h := newCoordHarness(t)
		if err := h.coord.SetWorkspaceState(ctx, "/minds/a", twoPaneWorkspace(), primaryGeom()); err != nil {
			t.Fatal(err)
		}
		h.fsFor("/minds/a").setFailing(true)
		h.bus.Emit(session.TopicRefactorMoved, session.FileMoveEvent{OldPath: "A.md", NewPath: "Z.md"})
		assertSessionError(t, h.errs(), "file move")
	})

	t.Run("debounced flush failure", func(t *testing.T) {
		h := newCoordHarness(t)
		h.fsFor("/minds/a").setFailing(true)
		h.mgr.ScheduleSave("/minds/a", twoPaneWorkspace(), session.UISession{})
		select {
		case <-h.errCh:
		case <-time.After(opTimeout):
			t.Fatal("timed out waiting for debounced flush session.error")
		}
		assertSessionError(t, h.errs(), "flush")
	})
}

func assertSessionError(t *testing.T, got []session.SessionErrorEvent, opSubstr string) {
	t.Helper()
	for _, ev := range got {
		if strings.Contains(strings.ToLower(ev.Operation), opSubstr) && ev.Message != "" {
			return
		}
	}
	t.Fatalf("expected session.error with operation containing %q, got %+v", opSubstr, got)
}

func TestSessionManager_SwitchMindOrdersUndockedWindowsDeterministically(t *testing.T) {
	ctx := context.Background()
	h := newCoordHarness(t)
	ws := twoPaneWorkspace()
	want := []string{"main"}
	ids := []string{"undock-e", "undock-b", "undock-d", "undock-a", "undock-c", "undock-f"}
	for _, id := range ids {
		ws.Windows[id] = session.WindowLayoutState{WindowID: id, Panes: []session.PaneState{{PaneID: "p-" + id}}}
	}
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	want = append(want, sorted...)
	if err := h.mgr.SaveMindWorkspace(ctx, "/minds/b", ws); err != nil {
		t.Fatal(err)
	}
	displays := []session.DisplayBounds{{ID: "primary", Width: 1920, Height: 1080, IsPrimary: true}}

	for i := 0; i < 20; i++ {
		restored, err := h.mgr.SwitchMind(ctx, "", session.MindWorkspace{}, primaryGeom(), "/minds/b", displays)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, w := range restored.Global.Windows {
			got = append(got, w.WindowID)
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("iteration %d: window order %v, want %v", i, got, want)
		}
	}
}
