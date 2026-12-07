package session_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
)

func TestWindowCoordinator_UpdateWindowGeometryPersistsAndRestores(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 17, 45, 0, 0, time.UTC))
	globalStore := session.NewInMemoryGlobalSessionStore()
	bus := testkit.NewInMemoryEventBus()
	displays := []session.DisplayBounds{
		{ID: "primary", X: 0, Y: 0, Width: 2560, Height: 1440, IsPrimary: true},
	}

	mgr1, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore: globalStore,
		MindFSFactory: func(_ string) (ports.MindFS, error) {
			return testkit.NewInMemoryMindFS(), nil
		},
		Clock: clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	coord1, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr1,
		Driver:         session.NewFakeNativeWindowDriver(displays),
		EventBus:       bus,
		Clock:          clock,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := coord1.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	wantGeom := session.WindowGeometry{
		WindowID: "main",
		X:        120,
		Y:        80,
		Width:    1440,
		Height:   900,
	}
	if err := coord1.UpdateWindowGeometry(ctx, wantGeom); err != nil {
		t.Fatalf("UpdateWindowGeometry failed: %v", err)
	}
	coord1.Close()
	if err := mgr1.Flush(ctx); err != nil {
		t.Fatal(err)
	}

	// Simulate app restart with a fresh SessionManager + WindowCoordinator reading the same GlobalSessionStore.
	driver2 := session.NewFakeNativeWindowDriver(displays)
	mgr2, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore: globalStore,
		MindFSFactory: func(_ string) (ports.MindFS, error) {
			return testkit.NewInMemoryMindFS(), nil
		},
		Clock: clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	coord2, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr2,
		Driver:         driver2,
		EventBus:       bus,
		Clock:          clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	restored, err := coord2.Bootstrap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.Global.Windows) != 1 {
		t.Fatalf("expected 1 restored window, got %d", len(restored.Global.Windows))
	}
	got := restored.Global.Windows[0]
	if got.X != 120 || got.Y != 80 || got.Width != 1440 || got.Height != 900 {
		t.Fatalf("restored geometry mismatch: got %+v, want %+v", got, wantGeom)
	}
}

func TestWindowCoordinator_UpdateWindowGeometryGuards(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 17, 45, 0, 0, time.UTC))
	globalStore := session.NewInMemoryGlobalSessionStore()
	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore: globalStore,
		MindFSFactory: func(_ string) (ports.MindFS, error) {
			return testkit.NewInMemoryMindFS(), nil
		},
		Clock: clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	coord, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr,
		Driver: session.NewFakeNativeWindowDriver([]session.DisplayBounds{
			{ID: "primary", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
		}),
		EventBus: testkit.NewInMemoryEventBus(),
		Clock:    clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer coord.Close()
	if _, err := coord.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}

	if err := coord.UpdateWindowGeometry(ctx, session.WindowGeometry{WindowID: "", Width: 800, Height: 600}); err == nil {
		t.Fatal("expected error for empty WindowID")
	}

	valid := session.WindowGeometry{WindowID: "main", X: 100, Y: 100, Width: 1200, Height: 800}
	if err := coord.UpdateWindowGeometry(ctx, valid); err != nil {
		t.Fatal(err)
	}
	// 0x0 unmap event must be ignored without overwriting valid geometry.
	if err := coord.UpdateWindowGeometry(ctx, session.WindowGeometry{WindowID: "main", X: 0, Y: 0, Width: 0, Height: 0}); err != nil {
		t.Fatal(err)
	}
	sess, _ := coord.Snapshot()
	if len(sess.Windows) != 1 || sess.Windows[0].Width != 1200 || sess.Windows[0].X != 100 {
		t.Fatalf("expected 0x0 update to preserve prior geometry, got %+v", sess.Windows)
	}
}

type countingGlobalStore struct {
	session.GlobalSessionStore
	saveCalls atomic.Int64
}

func (s *countingGlobalStore) SaveGlobalSession(ctx context.Context, state session.UISession) error {
	s.saveCalls.Add(1)
	return s.GlobalSessionStore.SaveGlobalSession(ctx, state)
}

func TestWindowCoordinator_UpdateWindowGeometry_DebouncesPersistence(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC))
	store := &countingGlobalStore{GlobalSessionStore: session.NewInMemoryGlobalSessionStore()}
	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:      store,
		DebounceInterval: 5 * time.Second,
		MindFSFactory: func(_ string) (ports.MindFS, error) {
			return testkit.NewInMemoryMindFS(), nil
		},
		Clock: clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	coord, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr,
		Driver: session.NewFakeNativeWindowDriver([]session.DisplayBounds{
			{ID: "primary", X: 0, Y: 0, Width: 1920, Height: 1080, IsPrimary: true},
		}),
		EventBus: testkit.NewInMemoryEventBus(),
		Clock:    clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer coord.Close()
	if _, err := coord.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}

	baselineSaves := store.saveCalls.Load()
	for i := 0; i < 20; i++ {
		if err := coord.UpdateWindowGeometry(ctx, session.WindowGeometry{
			WindowID: "main",
			X:        100 + i,
			Y:        50 + i,
			Width:    1200,
			Height:   800,
		}); err != nil {
			t.Fatalf("UpdateWindowGeometry(%d): %v", i, err)
		}
	}
	if got := store.saveCalls.Load() - baselineSaves; got != 0 {
		t.Fatalf("expected 0 synchronous GlobalSessionStore.Save calls during rapid geometry updates, got %d", got)
	}

	if err := mgr.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got := store.saveCalls.Load() - baselineSaves; got != 1 {
		t.Fatalf("expected 1 coalesced GlobalSessionStore.Save call on Flush, got %d", got)
	}
	saved, err := store.LoadGlobalSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Windows) != 1 || saved.Windows[0].X != 119 || saved.Windows[0].Y != 69 {
		t.Fatalf("expected latest geometry (119,69) to be persisted, got %+v", saved.Windows)
	}
}
