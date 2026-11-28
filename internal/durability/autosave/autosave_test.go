package autosave_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/durability/autosave"
	"github.com/darin/braindump/internal/durability/wal"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestNewCoordinator_FailFastOnInvalidDependencies(t *testing.T) {
	t.Parallel()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	journal, err := wal.NewJournal(fs, clock)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	cases := []autosave.Config{
		{WAL: journal, Clock: clock, EventBus: bus},
		{FS: fs, Clock: clock, EventBus: bus},
		{FS: fs, WAL: journal, EventBus: bus},
		{FS: fs, WAL: journal, Clock: clock},
		{FS: fs, WAL: journal, Clock: clock, EventBus: bus, WALDelay: -1 * time.Millisecond},
	}
	for i, cfg := range cases {
		if _, err := autosave.NewCoordinator(cfg); err == nil {
			t.Fatalf("case %d: expected fail-fast error, got nil", i)
		}
	}
}

func TestCoordinator_150msWAL_And_500msIdleSave_WithEvents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	journal, err := wal.NewJournal(fs, clock)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	var mu sync.Mutex
	var walEvents []autosave.StatusEvent
	var savedEvents []autosave.StatusEvent

	unsubWAL := bus.Subscribe(autosave.TopicWALActive, func(payload any) {
		mu.Lock()
		defer mu.Unlock()
		if ev, ok := payload.(autosave.StatusEvent); ok {
			walEvents = append(walEvents, ev)
		}
	})
	defer unsubWAL()

	unsubSaved := bus.Subscribe(autosave.TopicSaved, func(payload any) {
		mu.Lock()
		defer mu.Unlock()
		if ev, ok := payload.(autosave.StatusEvent); ok {
			savedEvents = append(savedEvents, ev)
		}
	})
	defer unsubSaved()

	coord, err := autosave.NewCoordinator(autosave.Config{
		FS:       fs,
		WAL:      journal,
		Clock:    clock,
		EventBus: bus,
	})
	if err != nil {
		t.Fatalf("NewCoordinator: %v", err)
	}
	defer func() { _ = coord.Close(ctx) }()

	body := []byte("# Alpha Note\n\nTyping in progress...\n")
	if err := coord.UpdateBuffer(ctx, "Projects/Alpha.md", body); err != nil {
		t.Fatalf("UpdateBuffer: %v", err)
	}

	// At 149ms: neither WAL nor target .md file written yet.
	clock.Advance(149 * time.Millisecond)
	if err := coord.Tick(ctx); err != nil {
		t.Fatalf("Tick 149ms: %v", err)
	}
	if _, err := journal.ReadEntry(ctx, "Projects/Alpha.md"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected WAL not written at 149ms, got %v", err)
	}

	// At 150ms: WAL written and durability.wal_active emitted; target .md still unwritten.
	clock.Advance(1 * time.Millisecond)
	if err := coord.Tick(ctx); err != nil {
		t.Fatalf("Tick 150ms: %v", err)
	}
	walEntry, err := journal.ReadEntry(ctx, "Projects/Alpha.md")
	if err != nil || !bytes.Equal(walEntry.Content, body) {
		t.Fatalf("expected WAL entry at 150ms, got err=%v", err)
	}
	if _, err := fs.ReadFile(ctx, "Projects/Alpha.md"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected target file not written at 150ms, got %v", err)
	}

	mu.Lock()
	if len(walEvents) != 1 || walEvents[0].RelPath != "Projects/Alpha.md" {
		t.Fatalf("expected 1 durability.wal_active event, got %+v", walEvents)
	}
	if len(savedEvents) != 0 {
		t.Fatalf("expected 0 durability.saved events at 150ms, got %+v", savedEvents)
	}
	mu.Unlock()

	// At 499ms idle: still not flushed to target .md.
	clock.Advance(349 * time.Millisecond)
	if err := coord.Tick(ctx); err != nil {
		t.Fatalf("Tick 499ms: %v", err)
	}
	if _, err := fs.ReadFile(ctx, "Projects/Alpha.md"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected target file not written at 499ms, got %v", err)
	}

	// At 500ms idle: flushed via WriteFileAtomic, WAL cleared, durability.saved emitted.
	clock.Advance(1 * time.Millisecond)
	if err := coord.Tick(ctx); err != nil {
		t.Fatalf("Tick 500ms: %v", err)
	}
	onDisk, err := fs.ReadFile(ctx, "Projects/Alpha.md")
	if err != nil || !bytes.Equal(onDisk, body) {
		t.Fatalf("expected target file flushed at 500ms, got %q, err=%v", string(onDisk), err)
	}
	if _, err := journal.ReadEntry(ctx, "Projects/Alpha.md"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("expected WAL cleared after 500ms save, got %v", err)
	}

	mu.Lock()
	if len(savedEvents) != 1 || savedEvents[0].RelPath != "Projects/Alpha.md" {
		t.Fatalf("expected 1 durability.saved event, got %+v", savedEvents)
	}
	mu.Unlock()
}

func TestCoordinator_BoundedMaxInterval2500ms_PreventsContinuousTypingStarvation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	journal, _ := wal.NewJournal(fs, clock)

	savedCount := 0
	unsub := bus.Subscribe(autosave.TopicSaved, func(_ any) {
		savedCount++
	})
	defer unsub()

	coord, err := autosave.NewCoordinator(autosave.Config{
		FS:       fs,
		WAL:      journal,
		Clock:    clock,
		EventBus: bus,
	})
	if err != nil {
		t.Fatalf("NewCoordinator: %v", err)
	}
	defer func() { _ = coord.Close(ctx) }()

	// User types every 200ms (never idle for 500ms!).
	// t=0ms..2400ms: should NOT save to target .md yet, then at t=2600ms (>=2.5s since first dirty at t=0), MUST save!
	for step := 0; step <= 13; step++ {
		if step > 0 {
			clock.Advance(200 * time.Millisecond)
		}
		latest := []byte(fmt.Sprintf("# Continuous Typing Step %d\n", step))
		if err := coord.UpdateBuffer(ctx, "Notes/Stream.md", latest); err != nil {
			t.Fatalf("UpdateBuffer step %d: %v", step, err)
		}
		if err := coord.Tick(ctx); err != nil {
			t.Fatalf("Tick step %d: %v", step, err)
		}

		elapsed := time.Duration(step) * 200 * time.Millisecond
		if elapsed < 2500*time.Millisecond {
			if savedCount != 0 {
				t.Fatalf("saved prematurely at %v during continuous typing", elapsed)
			}
		} else {
			if savedCount != 1 {
				t.Fatalf("expected bounded 2.5s max-interval save at %v, got savedCount=%d", elapsed, savedCount)
			}
			onDisk, err := fs.ReadFile(ctx, "Notes/Stream.md")
			if err != nil || !bytes.Equal(onDisk, latest) {
				t.Fatalf("expected latest content on disk at %v, got %q, err=%v", elapsed, string(onDisk), err)
			}
		}
	}
}

func TestCoordinator_SynchronousFlushFile_And_FlushAll(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	journal, _ := wal.NewJournal(fs, clock)

	coord, err := autosave.NewCoordinator(autosave.Config{
		FS:       fs,
		WAL:      journal,
		Clock:    clock,
		EventBus: bus,
	})
	if err != nil {
		t.Fatalf("NewCoordinator: %v", err)
	}
	defer func() { _ = coord.Close(ctx) }()

	if err := coord.UpdateBuffer(ctx, "Notes/One.md", []byte("one")); err != nil {
		t.Fatalf("UpdateBuffer One: %v", err)
	}
	if err := coord.UpdateBuffer(ctx, "Notes/Two.md", []byte("two")); err != nil {
		t.Fatalf("UpdateBuffer Two: %v", err)
	}
	if err := coord.UpdateBuffer(ctx, "events/2026-11-28T12-00-00.md", []byte("event body")); err != nil {
		t.Fatalf("UpdateBuffer Event: %v", err)
	}

	// Synchronous FlushFile on tab switch (at t=0, zero delay).
	if err := coord.FlushFile(ctx, "Notes/One.md"); err != nil {
		t.Fatalf("FlushFile One: %v", err)
	}
	if b, err := fs.ReadFile(ctx, "Notes/One.md"); err != nil || string(b) != "one" {
		t.Fatalf("One.md not flushed: %q, err=%v", string(b), err)
	}
	if _, err := fs.ReadFile(ctx, "Notes/Two.md"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("Two.md should still be buffered prior to FlushAll")
	}

	// Synchronous FlushAll on Mind switch / shutdown.
	if err := coord.FlushAll(ctx); err != nil {
		t.Fatalf("FlushAll: %v", err)
	}
	if b, err := fs.ReadFile(ctx, "Notes/Two.md"); err != nil || string(b) != "two" {
		t.Fatalf("Two.md not flushed: %q, err=%v", string(b), err)
	}
	if b, err := fs.ReadFile(ctx, "events/2026-11-28T12-00-00.md"); err != nil || string(b) != "event body" {
		t.Fatalf("Event not flushed: %q, err=%v", string(b), err)
	}
	if len(coord.DirtyPaths()) != 0 {
		t.Fatalf("expected 0 dirty paths after FlushAll, got %v", coord.DirtyPaths())
	}
}
