package system_test

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/darin/braindump/internal/adapters/system"
	"github.com/darin/braindump/internal/ports"
)

var _ ports.WindowEventBus = (*system.InProcessEventBus)(nil)

func TestInProcessEventBus_DeliversToTopicSubscribersOnly(t *testing.T) {
	t.Parallel()
	bus := system.NewInProcessEventBus()

	var a, b []any
	bus.Subscribe("a", func(p any) { a = append(a, p) })
	bus.Subscribe("b", func(p any) { b = append(b, p) })

	bus.Emit("a", 1)
	bus.Emit("a", 2)
	bus.Emit("none", 3) // no subscribers: must not panic

	if len(a) != 2 || a[0] != 1 || a[1] != 2 || len(b) != 0 {
		t.Fatalf("a=%v b=%v", a, b)
	}
}

func TestInProcessEventBus_MultipleSubscribersAndUnsubscribe(t *testing.T) {
	t.Parallel()
	bus := system.NewInProcessEventBus()

	var one, two int
	unsub1 := bus.Subscribe("t", func(any) { one++ })
	bus.Subscribe("t", func(any) { two++ })

	bus.Emit("t", nil)
	unsub1()
	unsub1() // idempotent
	bus.Emit("t", nil)

	if one != 1 || two != 2 {
		t.Fatalf("one=%d two=%d", one, two)
	}
}

func TestInProcessEventBus_NilHandlerIsNoop(t *testing.T) {
	t.Parallel()
	bus := system.NewInProcessEventBus()
	unsub := bus.Subscribe("t", nil)
	bus.Emit("t", nil)
	unsub()
}

func TestInProcessEventBus_HandlerMayReenterBus(t *testing.T) {
	t.Parallel()
	bus := system.NewInProcessEventBus()

	var got atomic.Int32
	bus.Subscribe("inner", func(any) { got.Add(1) })
	bus.Subscribe("outer", func(any) {
		bus.Emit("inner", nil)
		bus.Subscribe("late", func(any) {})
	})

	bus.Emit("outer", nil) // would deadlock if Emit held the lock while calling handlers
	if got.Load() != 1 {
		t.Fatalf("inner handler calls = %d", got.Load())
	}
}

func TestInProcessEventBus_ConcurrentUse(t *testing.T) {
	t.Parallel()
	bus := system.NewInProcessEventBus()

	var delivered atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unsub := bus.Subscribe("t", func(any) { delivered.Add(1) })
			for j := 0; j < 50; j++ {
				bus.Emit("t", j)
			}
			unsub()
		}()
	}
	wg.Wait()
	if delivered.Load() == 0 {
		t.Fatal("expected deliveries")
	}
}
