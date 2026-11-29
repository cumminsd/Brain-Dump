package system

import "sync"

// InProcessEventBus is a thread-safe, synchronous in-process ports.WindowEventBus.
// Handlers run on the emitting goroutine, outside the bus lock, so they may safely
// Emit, Subscribe, or unsubscribe re-entrantly.
type InProcessEventBus struct {
	mu          sync.RWMutex
	nextID      uint64
	subscribers map[string]map[uint64]func(any)
}

// NewInProcessEventBus returns an empty bus.
func NewInProcessEventBus() *InProcessEventBus {
	return &InProcessEventBus{subscribers: make(map[string]map[uint64]func(any))}
}

// Emit delivers payload to a snapshot of the topic's current subscribers.
func (b *InProcessEventBus) Emit(topic string, payload any) {
	b.mu.RLock()
	topicSubs := b.subscribers[topic]
	handlers := make([]func(any), 0, len(topicSubs))
	for _, fn := range topicSubs {
		handlers = append(handlers, fn)
	}
	b.mu.RUnlock()

	for _, fn := range handlers {
		fn(payload)
	}
}

// Subscribe registers handler for topic and returns an idempotent unsubscribe function.
// A nil handler is ignored.
func (b *InProcessEventBus) Subscribe(topic string, handler func(payload any)) func() {
	if handler == nil {
		return func() {}
	}

	b.mu.Lock()
	b.nextID++
	id := b.nextID
	if b.subscribers[topic] == nil {
		b.subscribers[topic] = make(map[uint64]func(any))
	}
	b.subscribers[topic][id] = handler
	b.mu.Unlock()

	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.subscribers[topic], id)
		if len(b.subscribers[topic]) == 0 {
			delete(b.subscribers, topic)
		}
	}
}
