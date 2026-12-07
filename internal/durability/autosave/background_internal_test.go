package autosave

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darin/braindump/internal/durability/wal"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type failingWriteFS struct {
	ports.MindFS
	err error
}

func (f failingWriteFS) WriteFileAtomic(ctx context.Context, rel string, data []byte, scope ports.WriteScope) error {
	if f.err != nil && rel == "Notes/a.md" {
		return f.err
	}
	return f.MindFS.WriteFileAtomic(ctx, rel, data, scope)
}

func newTestCoordinator(t *testing.T, fs ports.MindFS, clock *testkit.FixedClock, bus *testkit.InMemoryEventBus) *Coordinator {
	t.Helper()
	journal, err := wal.NewJournal(fs, clock)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}
	c, err := NewCoordinator(Config{
		FS: fs, WAL: journal, Clock: clock, EventBus: bus,
		WALDelay: time.Millisecond, IdleFlushDelay: 5 * time.Millisecond, MaxFlushInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewCoordinator: %v", err)
	}
	return c
}

func TestCoordinator_CleanFlushReleasesContentAndIOLocks(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	c := newTestCoordinator(t, fs, clock, testkit.NewInMemoryEventBus())

	if err := c.UpdateBuffer(ctx, "Notes/a.md", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := c.FlushFile(ctx, "Notes/a.md"); err != nil {
		t.Fatal(err)
	}

	c.mu.Lock()
	content := c.buffers["Notes/a.md"].content
	c.mu.Unlock()
	if content != nil {
		t.Fatalf("clean buffer still pins %d bytes of content", len(content))
	}
	c.ioMu.Lock()
	locks := len(c.ioLocks)
	c.ioMu.Unlock()
	if locks != 0 {
		t.Fatalf("expected idle ioLocks to be evicted, got %d", locks)
	}
	_ = c.Close(ctx)
}

func TestCoordinator_BackgroundFailureEmitsSaveError(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("disk full")
	fs := failingWriteFS{MindFS: testkit.NewInMemoryMindFS(), err: boom}
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	got := make(chan ErrorEvent, 4)
	bus.Subscribe(TopicSaveError, func(p any) {
		if ev, ok := p.(ErrorEvent); ok {
			got <- ev
		}
	})
	c := newTestCoordinator(t, fs, clock, bus)

	if err := c.UpdateBuffer(ctx, "Notes/a.md", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Second) // make buffer due so the real timer's Tick flushes

	select {
	case ev := <-got:
		if ev.Path != "Notes/a.md" || ev.Err == "" {
			t.Fatalf("unexpected error event %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("background save failure was not surfaced on EventBus")
	}
	fs.err = nil
}

func TestCoordinator_CloseWaitsForInFlightBackgroundTicks(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	entered := make(chan struct{})
	release := make(chan struct{})
	var once atomic.Bool
	bus.Subscribe(TopicSaved, func(any) {
		if once.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
	})
	c := newTestCoordinator(t, fs, clock, bus)

	if err := c.UpdateBuffer(ctx, "Notes/b.md", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Second)
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("background tick never ran")
	}

	closed := make(chan struct{})
	go func() { _ = c.Close(ctx); close(closed) }()
	select {
	case <-closed:
		t.Fatal("Close returned while a background tick was still in flight")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not return after tick finished")
	}
}

type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestCoordinator_LogsBackgroundSaveErrors(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("disk full")
	fs := failingWriteFS{MindFS: testkit.NewInMemoryMindFS(), err: boom}
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	got := make(chan ErrorEvent, 4)
	bus.Subscribe(TopicSaveError, func(p any) {
		if ev, ok := p.(ErrorEvent); ok {
			got <- ev
		}
	})
	c := newTestCoordinator(t, fs, clock, bus)
	var logOut syncBuf
	c.SetLogger(slog.New(slog.NewJSONHandler(&logOut, nil)))

	if err := c.UpdateBuffer(ctx, "Notes/a.md", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Second)

	select {
	case <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("background save failure was not surfaced on EventBus")
	}
	logged := logOut.String()
	if !strings.Contains(logged, "Notes/a.md") || !strings.Contains(logged, "disk full") {
		t.Fatalf("expected structured log with path and err, got: %s", logged)
	}
	fs.err = nil
}
