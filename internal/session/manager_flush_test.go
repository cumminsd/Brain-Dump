package session_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/session"
	"github.com/darin/braindump/internal/testkit"
)

// recordingStore records global session writes; the first write can be gated to force interleaving.
type recordingStore struct {
	mu      sync.Mutex
	writes  []string // ActiveMindPath of each write, in completion order
	entered chan string
	gate    chan struct{} // when non-nil, the first write blocks until closed
	gated   bool
}

func newRecordingStore() *recordingStore {
	return &recordingStore{entered: make(chan string, 16)}
}

func (s *recordingStore) LoadGlobalSession(context.Context) (session.UISession, error) {
	return session.UISession{}, session.ErrNoSavedSession
}

func (s *recordingStore) SaveGlobalSession(_ context.Context, u session.UISession) error {
	s.mu.Lock()
	block := s.gate != nil && !s.gated
	if block {
		s.gated = true
	}
	gate := s.gate
	s.mu.Unlock()

	s.entered <- u.ActiveMindPath
	if block {
		<-gate
	}
	s.mu.Lock()
	s.writes = append(s.writes, u.ActiveMindPath)
	s.mu.Unlock()
	return nil
}

func (s *recordingStore) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.writes...)
}

func newFlushManager(t *testing.T, store session.GlobalSessionStore, debounce time.Duration) *session.SessionManager {
	t.Helper()
	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:      store,
		MindFSFactory:    func(string) (ports.MindFS, error) { return testkit.NewInMemoryMindFS(), nil },
		Clock:            testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 30, 0, 0, time.UTC)),
		DebounceInterval: debounce,
	})
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}
	return mgr
}

func TestSessionManager_ScheduleSave_DebouncesToLatestSnapshot(t *testing.T) {
	store := newRecordingStore()
	mgr := newFlushManager(t, store, 30*time.Millisecond)

	for _, p := range []string{"/m/1", "/m/2", "/m/3"} {
		mgr.ScheduleSave("", session.MindWorkspace{}, session.UISession{ActiveMindPath: p})
	}

	select {
	case got := <-store.entered:
		if got != "/m/3" {
			t.Fatalf("debounced write persisted %q, want latest /m/3", got)
		}
	case <-time.After(opTimeout):
		t.Fatal("debounced save never fired")
	}

	if err := mgr.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if w := store.snapshot(); len(w) != 1 {
		t.Fatalf("expected exactly one coalesced write, got %v", w)
	}
}

func TestSessionManager_Flush_WritesImmediatelyAndCancelsTimer(t *testing.T) {
	store := newRecordingStore()
	mgr := newFlushManager(t, store, 30*time.Millisecond)

	mgr.ScheduleSave("", session.MindWorkspace{}, session.UISession{ActiveMindPath: "/m/flush"})
	if err := mgr.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got := <-store.entered; got != "/m/flush" {
		t.Fatalf("expected synchronous write of /m/flush, got %q", got)
	}

	select {
	case extra := <-store.entered:
		t.Fatalf("timer must not write again after Flush, got %q", extra)
	case <-time.After(100 * time.Millisecond):
	}
	if w := store.snapshot(); len(w) != 1 {
		t.Fatalf("timer must not write again after Flush, got %v", w)
	}
	if err := mgr.Flush(context.Background()); err != nil {
		t.Fatalf("Flush with nothing pending must be a no-op: %v", err)
	}
}

func TestSessionManager_ConcurrentFlushNeverWritesStaleSnapshotOverNewer(t *testing.T) {
	store := newRecordingStore()
	store.gate = make(chan struct{})
	mgr := newFlushManager(t, store, time.Hour)
	ctx := context.Background()

	mgr.ScheduleSave("", session.MindWorkspace{}, session.UISession{ActiveMindPath: "/m/old"})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _ = mgr.Flush(ctx) }()
	if got := <-store.entered; got != "/m/old" { // first flush is now blocked mid-write
		t.Fatalf("unexpected first write %q", got)
	}

	mgr.ScheduleSave("", session.MindWorkspace{}, session.UISession{ActiveMindPath: "/m/new"})
	go func() { defer wg.Done(); _ = mgr.Flush(ctx) }()

	// Without serialization the second flush writes /m/new while the first is still blocked.
	select {
	case <-store.entered:
	case <-time.After(150 * time.Millisecond):
	}
	close(store.gate)
	wg.Wait()

	w := store.snapshot()
	if len(w) != 2 || w[0] != "/m/old" || w[1] != "/m/new" {
		t.Fatalf("flush writes must complete in order [old new], got %v", w)
	}
}

type failingGlobalStore struct{}

func (failingGlobalStore) LoadGlobalSession(context.Context) (session.UISession, error) {
	return session.UISession{}, session.ErrNoSavedSession
}

func (failingGlobalStore) SaveGlobalSession(context.Context, session.UISession) error {
	return errors.New("global store write failed")
}

type syncSessionLogBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncSessionLogBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncSessionLogBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestSessionManagerAndCoordinator_LogErrorsWithSlog(t *testing.T) {
	mgr, err := session.NewSessionManager(session.ManagerConfig{
		GlobalStore:      failingGlobalStore{},
		MindFSFactory:    func(string) (ports.MindFS, error) { return testkit.NewInMemoryMindFS(), nil },
		Clock:            testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)),
		DebounceInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	var mgrLog syncSessionLogBuf
	mgr.SetLogger(slog.New(slog.NewJSONHandler(&mgrLog, nil)))

	flushErrCh := make(chan error, 1)
	mgr.SetFlushErrorHandler(func(err error) { flushErrCh <- err })
	mgr.ScheduleSave("", session.MindWorkspace{}, session.UISession{ActiveMindPath: "/m/fail"})

	select {
	case <-flushErrCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected debounced flush error callback")
	}
	if !strings.Contains(mgrLog.String(), "global store write failed") {
		t.Fatalf("expected manager flush error logged, got: %s", mgrLog.String())
	}

	bus := testkit.NewInMemoryEventBus()
	coord, err := session.NewWindowCoordinator(session.CoordinatorConfig{
		SessionManager: mgr,
		Driver:         &session.FakeNativeWindowDriver{},
		EventBus:       bus,
		Clock:          testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)),
	})
	if err != nil {
		t.Fatal(err)
	}
	var coordLog syncSessionLogBuf
	coord.SetLogger(slog.New(slog.NewJSONHandler(&coordLog, nil)))

	errEvCh := make(chan any, 1)
	unsub := bus.Subscribe(session.TopicSessionError, func(p any) { errEvCh <- p })
	defer unsub()

	mgr.ScheduleSave("", session.MindWorkspace{}, session.UISession{ActiveMindPath: "/m/fail2"})
	select {
	case <-errEvCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected TopicSessionError from coordinator")
	}
	if !strings.Contains(coordLog.String(), "global store write failed") {
		t.Fatalf("expected coordinator error logged, got: %s", coordLog.String())
	}
}
