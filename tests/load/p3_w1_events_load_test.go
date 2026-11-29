//go:build load

package load_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestPhase3W1_Load_ConcurrentSameSecondCreateEvent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 30, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	svc, err := events.NewService(clk, bus)
	if err != nil {
		t.Fatal(err)
	}
	fs := testkit.NewInMemoryMindFSWithClock(clk)

	if err := fs.WriteFileAtomic(ctx, "Projects/Shared.md", []byte("# Shared\n"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}

	const workers = 64
	var wg sync.WaitGroup
	paths := make([]string, workers)
	errs := make([]error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec, err := svc.CreateEvent(ctx, fs, events.CreateEventRequest{
				Title: fmt.Sprintf("Event %d", idx),
				Body:  "Linked to [[Projects/Shared]].",
			})
			paths[idx] = rec.RelPath
			errs[idx] = err
		}(i)
	}
	wg.Wait()

	seen := make(map[string]struct{}, workers)
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d failed: %v", i, errs[i])
		}
		if _, dup := seen[paths[i]]; dup {
			t.Fatalf("duplicate event path produced: %q", paths[i])
		}
		seen[paths[i]] = struct{}{}
	}

	daily, err := svc.CompileDailyNote(ctx, fs, "2026-11-28")
	if err != nil {
		t.Fatal(err)
	}
	if len(daily.Cards) != workers {
		t.Fatalf("expected %d daily cards, got %d", workers, len(daily.Cards))
	}
}

func TestPhase3W1_Load_ConcurrentStreamAndVerify(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 30, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()
	svc, err := events.NewService(clk, bus)
	if err != nil {
		t.Fatal(err)
	}
	fs := testkit.NewInMemoryMindFSWithClock(clk)
	_ = fs.WriteFileAtomic(ctx, "Notes/Target.md", []byte("# Target\n"), ports.WriteScopeUser)

	const workers = 32
	var busMu sync.Mutex
	var deliveries int
	unsub := bus.Subscribe(events.TopicEventLivePreview, func(payload any) {
		if _, ok := payload.(events.LivePreviewPayload); ok {
			busMu.Lock()
			deliveries++
			busMu.Unlock()
		}
	})
	defer unsub()

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			raw := fmt.Sprintf("---\ntype: event\nid: evt_%d\ncreated_at: 2026-11-28T14:30:00Z\ntitle: Live %d\n---\n\n[[Notes/Target]]\n", idx, idx)
			payloads, err := svc.StreamEventBufferDelta(ctx, "events/2026-11-28T14-30-00.md", raw)
			if err != nil {
				t.Errorf("StreamEventBufferDelta %d failed: %v", idx, err)
				return
			}
			if len(payloads) != 1 || payloads[0].TargetNote != "Notes/Target.md" {
				t.Errorf("unexpected payloads for %d: %+v", idx, payloads)
			}
		}(i)
	}
	wg.Wait()

	busMu.Lock()
	defer busMu.Unlock()
	if deliveries != workers {
		t.Fatalf("expected %d live preview deliveries, got %d", workers, deliveries)
	}
}
