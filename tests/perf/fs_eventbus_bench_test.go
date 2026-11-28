//go:build perf

package perf_test

import (
	"testing"
	"time"

	"github.com/darin/braindump/internal/testkit"
)

func BenchmarkEventBus_PublishSubscribe(b *testing.B) {
	bus := testkit.NewInMemoryEventBus()
	unsub := bus.Subscribe("event.live.delta", func(_ any) {})
	defer unsub()

	payload := map[string]string{
		"eventPath": "events/2026-11-28T13-15-00.md",
		"target":    "Projects/Project-Alpha.md",
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bus.Emit("event.live.delta", payload)
	}
}

func TestEventBus_KeystrokeLatencyBudget(t *testing.T) {
	bus := testkit.NewInMemoryEventBus()
	received := 0
	unsub := bus.Subscribe("event.live.delta", func(_ any) {
		received++
	})
	defer unsub()

	start := time.Now()
	const iterations = 1000
	for i := 0; i < iterations; i++ {
		bus.Emit("event.live.delta", i)
	}
	elapsed := time.Since(start)
	if received != iterations {
		t.Fatalf("received %d, want %d", received, iterations)
	}
	// 1,000 in-memory dispatches must finish well below the 16ms frame budget.
	if elapsed > 16*time.Millisecond {
		t.Fatalf("1,000 dispatches took %v, exceeds 16ms frame budget", elapsed)
	}
}
