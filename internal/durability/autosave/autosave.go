package autosave

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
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
	// TopicSaveError is emitted on WindowEventBus when a background WAL sync or save fails.
	TopicSaveError = "durability.error"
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

// ErrorEvent is broadcast on WindowEventBus when a background persistence step fails.
type ErrorEvent struct {
	Path string `json:"path"`
	Err  string `json:"err"`
}

// Config configures the Auto-Save Coordinator with explicit dependencies.
type Config struct {
	FS               ports.MindFS
	WAL              WALJournal
	Clock            ports.Clock
	EventBus         ports.WindowEventBus
	Logger           *slog.Logger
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
	logger      *slog.Logger
	walDelay    time.Duration
	idleDelay   time.Duration
	maxInterval time.Duration

	mu      sync.Mutex
	closed  bool
	buffers map[string]*bufferState

	// ticks tracks in-flight background timer callbacks so Close can drain them.
	ticks sync.WaitGroup

	ioMu    sync.Mutex
	ioLocks map[string]*pathLockEntry
}

// pathLockEntry is a per-path mutex with a reference count so idle entries can be evicted.
type pathLockEntry struct {
	mu   sync.Mutex
	refs int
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

	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Coordinator{
		fs:          cfg.FS,
		wal:         cfg.WAL,
		clock:       cfg.Clock,
		bus:         cfg.EventBus,
		logger:      logger,
		walDelay:    walDelay,
		idleDelay:   idleDelay,
		maxInterval: maxInterval,
		buffers:     make(map[string]*bufferState),
		ioLocks:     make(map[string]*pathLockEntry),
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

// lockPath acquires the per-path I/O lock and returns its release func, which also evicts
// the entry once no goroutine holds or awaits it.
func (c *Coordinator) lockPath(cleanRel string) func() {
	c.ioMu.Lock()
	lk, ok := c.ioLocks[cleanRel]
	if !ok {
		lk = &pathLockEntry{}
		c.ioLocks[cleanRel] = lk
	}
	lk.refs++
	c.ioMu.Unlock()

	lk.mu.Lock()
	return func() {
		lk.mu.Unlock()
		c.ioMu.Lock()
		lk.refs--
		if lk.refs == 0 {
			delete(c.ioLocks, cleanRel)
		}
		c.ioMu.Unlock()
	}
}

// SetLogger sets an optional structured logger on the Auto-Save Coordinator.
func (c *Coordinator) SetLogger(logger *slog.Logger) {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.logger = logger
}

func (c *Coordinator) getLogger() *slog.Logger {
	c.mu.Lock()
	l := c.logger
	c.mu.Unlock()
	if l == nil {
		return slog.New(slog.DiscardHandler)
	}
	return l
}

// backgroundTick runs a timer-driven Tick, surfacing failures on the EventBus. It is a no-op
// once the coordinator is closed; Close waits for any tick already admitted here.
func (c *Coordinator) backgroundTick() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.ticks.Add(1)
	c.mu.Unlock()
	defer c.ticks.Done()

	c.tick(context.Background(), func(path string, err error) {
		c.getLogger().Error("autosave background tick failed", "path", path, "err", err)
		c.bus.Emit(TopicSaveError, ErrorEvent{Path: path, Err: err.Error()})
	})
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
			c.backgroundTick()
		})
	}
	if buf.idleTimer != nil {
		buf.idleTimer.Stop()
	}
	buf.idleTimer = time.AfterFunc(c.idleDelay, c.backgroundTick)
	if buf.maxTimer == nil {
		buf.maxTimer = time.AfterFunc(c.maxInterval, c.backgroundTick)
	}
}

// Tick evaluates all open buffers against the injected Clock and runs any due WAL or disk flushes.
func (c *Coordinator) Tick(ctx context.Context) error {
	var errs []error
	c.tick(ctx, func(_ string, err error) { errs = append(errs, err) })
	return errors.Join(errs...)
}

func (c *Coordinator) tick(ctx context.Context, report func(path string, err error)) {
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

	for _, rel := range toWAL {
		if err := c.syncWALForPath(ctx, rel); err != nil {
			report(rel, err)
		}
	}
	for _, rel := range toFlush {
		if err := c.flushPath(ctx, rel); err != nil {
			report(rel, err)
		}
	}
}

func (c *Coordinator) syncWALForPath(ctx context.Context, cleanRel string) error {
	unlock := c.lockPath(cleanRel)
	defer unlock()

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
			buf.walTimer = time.AfterFunc(c.walDelay, c.backgroundTick)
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
	unlock := c.lockPath(cleanRel)
	defer unlock()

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
		buf.content = nil // do not pin clean file contents in RAM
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

	// Drain background ticks admitted before closed was set, so shutdown never races a write.
	c.ticks.Wait()

	return flushErr
}
