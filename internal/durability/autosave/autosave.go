package autosave

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/darin/braindump/internal/durability/wal"
	"github.com/darin/braindump/internal/ports"
)

const (
	// DefaultWALDelay is the maximum delay before uncommitted edits hit .braindump/wal/.
	DefaultWALDelay = 150 * time.Millisecond
	// DefaultIdleFlushDelay is the typing-idle debounce before flushing to the target Markdown file.
	DefaultIdleFlushDelay = 500 * time.Millisecond
	// DefaultMaxFlushInterval bounds continuous typing so disk saves are never starved.
	DefaultMaxFlushInterval = 2500 * time.Millisecond

	// TopicWALActive is emitted on WindowEventBus when a buffer mutation is recorded in WAL.
	TopicWALActive = "durability.wal_active"
	// TopicSaved is emitted on WindowEventBus when a buffer is atomically saved to disk.
	TopicSaved = "durability.saved"
)

var (
	// ErrInvalidConfig indicates missing required dependencies or invalid timing thresholds.
	ErrInvalidConfig = errors.New("autosave: invalid coordinator configuration")
	// ErrCoordinatorClosed indicates an edit arrived after the coordinator shut down.
	ErrCoordinatorClosed = errors.New("autosave: coordinator is closed")
	// ErrReservedSystemPath indicates an attempt to auto-save internal .braindump metadata.
	ErrReservedSystemPath = errors.New("autosave: cannot auto-save internal .braindump system path")
)

// WALJournal defines the narrow WAL interface consumed by the Auto-Save Coordinator.
type WALJournal interface {
	RecordBuffer(ctx context.Context, relPath string, content []byte) (wal.Entry, error)
	AckSaved(ctx context.Context, relPath string, savedSHA256 string) (bool, error)
}

// StatusEvent is broadcast on WindowEventBus for durability status indicators.
type StatusEvent struct {
	Topic     string    `json:"topic"`
	RelPath   string    `json:"relPath"`
	SHA256    string    `json:"sha256"`
	Timestamp time.Time `json:"timestamp"`
}

// Config configures the Auto-Save Coordinator with explicit dependencies.
type Config struct {
	FS               ports.MindFS
	WAL              WALJournal
	Clock            ports.Clock
	EventBus         ports.WindowEventBus
	WALDelay         time.Duration
	IdleFlushDelay   time.Duration
	MaxFlushInterval time.Duration
}

type bufferState struct {
	relPath         string
	content         []byte
	sha256          string
	rev             uint64
	walSyncedRev    uint64
	diskFlushedRev  uint64
	dirty           bool
	firstDirtyAt    time.Time
	firstUnwalledAt time.Time
	lastEditAt      time.Time
	walTimer        *time.Timer
	idleTimer       *time.Timer
	maxTimer        *time.Timer
}

func (b *bufferState) stopTimers() {
	if b.walTimer != nil {
		b.walTimer.Stop()
		b.walTimer = nil
	}
	if b.idleTimer != nil {
		b.idleTimer.Stop()
		b.idleTimer = nil
	}
	if b.maxTimer != nil {
		b.maxTimer.Stop()
		b.maxTimer = nil
	}
}

// Coordinator orchestrates 150ms WAL recording, 500ms idle saves, 2.5s max-interval saves,
// and synchronous flushes across open editor buffers.
type Coordinator struct {
	fs          ports.MindFS
	wal         WALJournal
	clock       ports.Clock
	bus         ports.WindowEventBus
	walDelay    time.Duration
	idleDelay   time.Duration
	maxInterval time.Duration

	mu      sync.Mutex
	closed  bool
	buffers map[string]*bufferState

	ioMu    sync.Mutex
	ioLocks map[string]*sync.Mutex
}

// NewCoordinator validates dependencies and constructs an Auto-Save Coordinator.
func NewCoordinator(cfg Config) (*Coordinator, error) {
	if cfg.FS == nil || cfg.WAL == nil || cfg.Clock == nil || cfg.EventBus == nil {
		return nil, ErrInvalidConfig
	}
	if cfg.WALDelay < 0 || cfg.IdleFlushDelay < 0 || cfg.MaxFlushInterval < 0 {
		return nil, ErrInvalidConfig
	}

	walDelay := cfg.WALDelay
	if walDelay == 0 {
		walDelay = DefaultWALDelay
	}
	idleDelay := cfg.IdleFlushDelay
	if idleDelay == 0 {
		idleDelay = DefaultIdleFlushDelay
	}
	maxInterval := cfg.MaxFlushInterval
	if maxInterval == 0 {
		maxInterval = DefaultMaxFlushInterval
	}
	if maxInterval < idleDelay {
		return nil, ErrInvalidConfig
	}

	return &Coordinator{
		fs:          cfg.FS,
		wal:         cfg.WAL,
		clock:       cfg.Clock,
		bus:         cfg.EventBus,
		walDelay:    walDelay,
		idleDelay:   idleDelay,
		maxInterval: maxInterval,
		buffers:     make(map[string]*bufferState),
		ioLocks:     make(map[string]*sync.Mutex),
	}, nil
}

func validateBufferPath(relPath string) (string, error) {
	clean, err := ports.NormalizeMindPath(relPath, ports.WriteScopeSystem, true)
	if err != nil {
		return "", err
	}
	if clean == ".braindump" || strings.HasPrefix(clean, ".braindump/") {
		return "", ErrReservedSystemPath
	}
	return clean, nil
}

func targetScope(cleanRel string) ports.WriteScope {
	if cleanRel == "events" || strings.HasPrefix(cleanRel, "events/") {
		return ports.WriteScopeEventEngine
	}
	return ports.WriteScopeUser
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (c *Coordinator) pathLock(cleanRel string) *sync.Mutex {
	c.ioMu.Lock()
	defer c.ioMu.Unlock()
	lk, ok := c.ioLocks[cleanRel]
	if !ok {
		lk = &sync.Mutex{}
		c.ioLocks[cleanRel] = lk
	}
	return lk
}

// UpdateBuffer records an in-memory editor mutation and schedules WAL + auto-save timers.
func (c *Coordinator) UpdateBuffer(_ context.Context, relPath string, content []byte) error {
	cleanRel, err := validateBufferPath(relPath)
	if err != nil {
		return err
	}

	cp := make([]byte, len(content))
	copy(cp, content)
	sha := sha256Hex(cp)
	now := c.clock.Now().UTC()

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ErrCoordinatorClosed
	}

	buf, ok := c.buffers[cleanRel]
	if !ok {
		buf = &bufferState{relPath: cleanRel}
		c.buffers[cleanRel] = buf
	}

	wasDirty := buf.dirty
	hadUnwalled := buf.walSyncedRev < buf.rev

	buf.rev++
	buf.content = cp
	buf.sha256 = sha
	buf.lastEditAt = now
	buf.dirty = true

	if !wasDirty {
		buf.firstDirtyAt = now
	}
	if !hadUnwalled {
		buf.firstUnwalledAt = now
	}

	c.scheduleTimersLocked(buf)
	return nil
}

func (c *Coordinator) scheduleTimersLocked(buf *bufferState) {
	if buf.walTimer == nil {
		buf.walTimer = time.AfterFunc(c.walDelay, func() {
			_ = c.Tick(context.Background())
		})
	}
	if buf.idleTimer != nil {
		buf.idleTimer.Stop()
	}
	buf.idleTimer = time.AfterFunc(c.idleDelay, func() {
		_ = c.Tick(context.Background())
	})
	if buf.maxTimer == nil {
		buf.maxTimer = time.AfterFunc(c.maxInterval, func() {
			_ = c.Tick(context.Background())
		})
	}
}

// Tick evaluates all open buffers against the injected Clock and runs any due WAL or disk flushes.
func (c *Coordinator) Tick(ctx context.Context) error {
	now := c.clock.Now().UTC()

	var toFlush []string
	var toWAL []string

	c.mu.Lock()
	for rel, buf := range c.buffers {
		if !buf.dirty {
			continue
		}
		idleDue := now.Sub(buf.lastEditAt) >= c.idleDelay
		maxDue := now.Sub(buf.firstDirtyAt) >= c.maxInterval
		if idleDue || maxDue {
			toFlush = append(toFlush, rel)
			continue
		}
		if buf.walSyncedRev < buf.rev && now.Sub(buf.firstUnwalledAt) >= c.walDelay {
			toWAL = append(toWAL, rel)
		}
	}
	c.mu.Unlock()

	sort.Strings(toWAL)
	sort.Strings(toFlush)

	var errs []error
	for _, rel := range toWAL {
		if err := c.syncWALForPath(ctx, rel); err != nil {
			errs = append(errs, err)
		}
	}
	for _, rel := range toFlush {
		if err := c.flushPath(ctx, rel); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (c *Coordinator) syncWALForPath(ctx context.Context, cleanRel string) error {
	lk := c.pathLock(cleanRel)
	lk.Lock()
	defer lk.Unlock()

	c.mu.Lock()
	buf, ok := c.buffers[cleanRel]
	if !ok || !buf.dirty || buf.walSyncedRev >= buf.rev {
		c.mu.Unlock()
		return nil
	}
	rev := buf.rev
	data := buf.content
	sha := buf.sha256
	c.mu.Unlock()

	if _, err := c.wal.RecordBuffer(ctx, cleanRel, data); err != nil {
		return err
	}

	c.mu.Lock()
	if buf.walSyncedRev < rev {
		buf.walSyncedRev = rev
		if buf.walTimer != nil {
			buf.walTimer.Stop()
			buf.walTimer = nil
		}
		if buf.rev > rev {
			buf.firstUnwalledAt = buf.lastEditAt
			buf.walTimer = time.AfterFunc(c.walDelay, func() {
				_ = c.Tick(context.Background())
			})
		}
	}
	c.mu.Unlock()

	c.bus.Emit(TopicWALActive, StatusEvent{
		Topic:     TopicWALActive,
		RelPath:   cleanRel,
		SHA256:    sha,
		Timestamp: c.clock.Now().UTC(),
	})
	return nil
}

func (c *Coordinator) flushPath(ctx context.Context, cleanRel string) error {
	lk := c.pathLock(cleanRel)
	lk.Lock()
	defer lk.Unlock()

	c.mu.Lock()
	buf, ok := c.buffers[cleanRel]
	if !ok || !buf.dirty {
		c.mu.Unlock()
		return nil
	}
	rev := buf.rev
	data := buf.content
	sha := buf.sha256
	c.mu.Unlock()

	if err := c.fs.WriteFileAtomic(ctx, cleanRel, data, targetScope(cleanRel)); err != nil {
		return err
	}
	if _, err := c.wal.AckSaved(ctx, cleanRel, sha); err != nil {
		return err
	}

	c.mu.Lock()
	if buf.walSyncedRev < rev {
		buf.walSyncedRev = rev
	}
	if buf.diskFlushedRev < rev {
		buf.diskFlushedRev = rev
	}
	if buf.rev == rev {
		buf.dirty = false
		buf.stopTimers()
	} else {
		buf.firstDirtyAt = buf.lastEditAt
		if buf.maxTimer != nil {
			buf.maxTimer.Stop()
			buf.maxTimer = nil
		}
		c.scheduleTimersLocked(buf)
	}
	c.mu.Unlock()

	c.bus.Emit(TopicSaved, StatusEvent{
		Topic:     TopicSaved,
		RelPath:   cleanRel,
		SHA256:    sha,
		Timestamp: c.clock.Now().UTC(),
	})
	return nil
}

// FlushFile synchronously flushes any dirty buffer for relPath to disk (tab switch, pane blur).
func (c *Coordinator) FlushFile(ctx context.Context, relPath string) error {
	cleanRel, err := validateBufferPath(relPath)
	if err != nil {
		return err
	}
	return c.flushPath(ctx, cleanRel)
}

// FlushAll synchronously flushes all dirty buffers across the Mind (Mind switch, window close, shutdown).
func (c *Coordinator) FlushAll(ctx context.Context) error {
	dirty := c.DirtyPaths()
	var errs []error
	for _, rel := range dirty {
		if err := c.flushPath(ctx, rel); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// DirtyPaths returns the sorted list of Mind-relative paths with unflushed buffer edits.
func (c *Coordinator) DirtyPaths() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := make([]string, 0, len(c.buffers))
	for rel, buf := range c.buffers {
		if buf.dirty {
			out = append(out, rel)
		}
	}
	sort.Strings(out)
	return out
}

// Close flushes all dirty buffers synchronously and stops all background timers.
func (c *Coordinator) Close(ctx context.Context) error {
	flushErr := c.FlushAll(ctx)

	c.mu.Lock()
	c.closed = true
	for _, buf := range c.buffers {
		buf.stopTimers()
	}
	c.mu.Unlock()

	return flushErr
}
