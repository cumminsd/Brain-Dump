package index

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/darin/braindump/internal/ports"
)

type FSOp uint32

const (
	FSOpCreate FSOp = 1 << iota
	FSOpWrite
	FSOpRemove
	FSOpRename
	FSOpChmod
)

type WatchEvent struct {
	RelPath string
	Op      FSOp
}

// FSWatcher abstracts filesystem change notifications for deterministic DI testing.
type FSWatcher interface {
	WatchRoot(rootDir string) error
	Events() <-chan WatchEvent
	Errors() <-chan error
	Close() error
}

// watchDebounce coalesces bursts of raw fsnotify events for one path into a single WatchEvent.
const watchDebounce = 50 * time.Millisecond

type walkTask struct {
	absPath  string
	slashRel string
}

// FSNotifyWatcher adapts github.com/fsnotify/fsnotify to recursive Mind-scoped WatchEvents.
type FSNotifyWatcher struct {
	raw         *fsnotify.Watcher
	events      chan WatchEvent
	errs        chan error
	walkQueue   chan walkTask
	done        chan struct{}
	closeOnce   sync.Once
	producersWG sync.WaitGroup
	wg          sync.WaitGroup

	mu      sync.RWMutex
	rootDir string

	droppedErrs atomic.Int64
}

// reportErr surfaces err on Errors() without blocking. If the channel is full the error is
// counted and a summary is delivered as soon as there is room, so drops are never silent.
func (w *FSNotifyWatcher) reportErr(err error) {
	select {
	case w.errs <- err:
		if n := w.droppedErrs.Swap(0); n > 0 {
			summary := fmt.Errorf("watcher error channel overflowed: %d errors dropped", n)
			select {
			case w.errs <- summary:
			default:
				w.droppedErrs.Add(n)
			}
		}
	default:
		w.droppedErrs.Add(1)
	}
}

func NewFSNotifyWatcher() (FSWatcher, error) {
	raw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("create fsnotify watcher: %w", err)
	}
	return &FSNotifyWatcher{
		raw:       raw,
		events:    make(chan WatchEvent, 256),
		errs:      make(chan error, 32),
		walkQueue: make(chan walkTask, 256),
		done:      make(chan struct{}),
	}, nil
}

func shouldSkipWatchDir(slashRel string) bool {
	if slashRel == ".braindump" || strings.HasPrefix(slashRel, ".braindump/") {
		return true
	}
	if slashRel == "templates" || strings.HasPrefix(slashRel, "templates/") {
		return true
	}
	if slashRel == ".git" || strings.HasPrefix(slashRel, ".git/") {
		return true
	}
	return false
}

func (w *FSNotifyWatcher) addTreeAndCatchUp(absRoot, startDir string, emitExistingFiles bool) error {
	return filepath.WalkDir(startDir, func(absPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if absPath != absRoot {
			rel, err := filepath.Rel(absRoot, absPath)
			if err != nil {
				return nil
			}
			slashRel := filepath.ToSlash(rel)
			if shouldSkipWatchDir(slashRel) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.IsDir() {
				if emitExistingFiles && !shouldSkipIndexPath(slashRel) {
					select {
					case w.events <- WatchEvent{RelPath: slashRel, Op: FSOpCreate}:
					case <-w.done:
					}
				}
				return nil
			}
		}
		if d.IsDir() {
			if err := w.raw.Add(absPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return nil
	})
}

func (w *FSNotifyWatcher) WatchRoot(rootDir string) error {
	if strings.TrimSpace(rootDir) == "" {
		return errors.New("rootDir must not be empty")
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return err
	}

	w.mu.Lock()
	w.rootDir = absRoot
	w.mu.Unlock()

	if err := w.addTreeAndCatchUp(absRoot, absRoot, false); err != nil {
		return err
	}

	w.producersWG.Add(2)
	go w.pump(absRoot)
	go w.walkWorker(absRoot)

	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		w.producersWG.Wait()
		close(w.events)
	}()
	return nil
}

func (w *FSNotifyWatcher) walkWorker(absRoot string) {
	defer w.producersWG.Done()
	for {
		select {
		case <-w.done:
			return
		case task, ok := <-w.walkQueue:
			if !ok {
				return
			}
			if err := w.addTreeAndCatchUp(absRoot, task.absPath, true); err != nil {
				w.reportErr(fmt.Errorf("watch new directory %s: %w", task.slashRel, err))
			}
		}
	}
}

func (w *FSNotifyWatcher) pump(absRoot string) {
	defer w.producersWG.Done()
	defer close(w.walkQueue)

	type pending struct {
		op    FSOp
		timer *time.Timer
	}
	pendings := make(map[string]*pending)
	fire := make(chan string, 256)
	defer func() {
		for _, p := range pendings {
			p.timer.Stop()
		}
	}()

	for {
		select {
		case <-w.done:
			return
		case rel := <-fire:
			p, ok := pendings[rel]
			if !ok {
				continue
			}
			delete(pendings, rel)
			select {
			case w.events <- WatchEvent{RelPath: rel, Op: p.op}:
			case <-w.done:
				return
			}
		case ev, ok := <-w.raw.Events:
			if !ok {
				return
			}
			rel, err := filepath.Rel(absRoot, ev.Name)
			if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
				continue
			}
			slashRel := filepath.ToSlash(rel)
			if shouldSkipWatchDir(slashRel) {
				continue
			}

			if ev.Has(fsnotify.Create) {
				if info, statErr := os.Stat(ev.Name); statErr == nil && info.IsDir() {
					select {
					case w.walkQueue <- walkTask{absPath: ev.Name, slashRel: slashRel}:
					case <-w.done:
						return
					}
					continue
				}
			}

			if shouldSkipIndexPath(slashRel) {
				continue
			}

			var op FSOp
			if ev.Has(fsnotify.Create) {
				op |= FSOpCreate
			}
			if ev.Has(fsnotify.Write) {
				op |= FSOpWrite
			}
			if ev.Has(fsnotify.Remove) {
				op |= FSOpRemove
			}
			if ev.Has(fsnotify.Rename) {
				op |= FSOpRename
			}
			if ev.Has(fsnotify.Chmod) {
				op |= FSOpChmod
			}
			if op == 0 || op == FSOpChmod {
				continue
			}

			if p, ok := pendings[slashRel]; ok {
				p.op |= op
				p.timer.Reset(watchDebounce)
				continue
			}
			key := slashRel
			pendings[key] = &pending{op: op, timer: time.AfterFunc(watchDebounce, func() {
				select {
				case fire <- key:
				case <-w.done:
				}
			})}
		case err, ok := <-w.raw.Errors:
			if !ok {
				return
			}
			w.reportErr(err)
		}
	}
}

func (w *FSNotifyWatcher) Events() <-chan WatchEvent { return w.events }
func (w *FSNotifyWatcher) Errors() <-chan error      { return w.errs }

func (w *FSNotifyWatcher) Close() error {
	var closeErr error
	w.closeOnce.Do(func() {
		close(w.done)
		closeErr = w.raw.Close()
		w.wg.Wait()
	})
	return closeErr
}

// ChannelWatcher is an in-memory FSWatcher fake for deterministic unit tests.
type ChannelWatcher struct {
	events    chan WatchEvent
	errs      chan error
	closeOnce sync.Once
}

func NewChannelWatcher(buf int) *ChannelWatcher {
	if buf <= 0 {
		buf = 16
	}
	return &ChannelWatcher{
		events: make(chan WatchEvent, buf),
		errs:   make(chan error, buf),
	}
}

func (w *ChannelWatcher) WatchRoot(_ string) error  { return nil }
func (w *ChannelWatcher) Events() <-chan WatchEvent { return w.events }
func (w *ChannelWatcher) Errors() <-chan error      { return w.errs }
func (w *ChannelWatcher) Send(ev WatchEvent)        { w.events <- ev }
func (w *ChannelWatcher) SendError(err error)       { w.errs <- err }

func (w *ChannelWatcher) Close() error {
	w.closeOnce.Do(func() {
		close(w.events)
	})
	return nil
}

type WatcherDeps struct {
	MindRootDir string
	Indexer     *Indexer
	Watcher     FSWatcher
	EventBus    ports.WindowEventBus
	Logger      *slog.Logger
}

// WatcherService consumes FSWatcher events, updates the SQLite index incrementally, and broadcasts IndexDelta events.
type WatcherService struct {
	deps      WatcherDeps
	logger    *slog.Logger
	mu        sync.Mutex // guards cancel, closed, and logger between Start and Close
	cancel    context.CancelFunc
	closed    bool
	paused    atomic.Bool
	wg        sync.WaitGroup
	closeOnce sync.Once
}

// Pause suspends incremental per-file indexing (draining fsnotify events) during bulk operations such as sync.
func (s *WatcherService) Pause() { s.paused.Store(true) }

// Resume re-enables incremental per-file indexing.
func (s *WatcherService) Resume() { s.paused.Store(false) }

// IsPaused reports whether incremental indexing is currently paused.
func (s *WatcherService) IsPaused() bool { return s.paused.Load() }

func NewWatcherService(deps WatcherDeps) (*WatcherService, error) {
	if strings.TrimSpace(deps.MindRootDir) == "" {
		return nil, errors.New("MindRootDir must not be empty")
	}
	if deps.Indexer == nil {
		return nil, errors.New("Indexer dependency is required")
	}
	if deps.Watcher == nil {
		return nil, errors.New("Watcher dependency is required")
	}
	if deps.EventBus == nil {
		return nil, errors.New("EventBus dependency is required")
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &WatcherService{deps: deps, logger: logger}, nil
}

// SetLogger sets an optional structured logger on the WatcherService.
func (s *WatcherService) SetLogger(logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logger = logger
}

func (s *WatcherService) getLogger() *slog.Logger {
	s.mu.Lock()
	l := s.logger
	s.mu.Unlock()
	if l == nil {
		return slog.New(slog.DiscardHandler)
	}
	return l
}

// ErrWatcherClosed indicates Start was called after Close.
var ErrWatcherClosed = errors.New("index: watcher service is closed")

func (s *WatcherService) Start(parentCtx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrWatcherClosed
	}
	if s.cancel != nil {
		return errors.New("index: watcher service already started")
	}
	if err := s.deps.Watcher.WatchRoot(s.deps.MindRootDir); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parentCtx)
	s.cancel = cancel

	s.wg.Add(1)
	go s.loop(ctx)
	return nil
}

func (s *WatcherService) loop(ctx context.Context) {
	defer s.wg.Done()

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-s.deps.Watcher.Events():
			if !ok {
				return
			}
			if s.paused.Load() {
				continue
			}
			var (
				delta *IndexDelta
				err   error
			)
			if ev.Op&(FSOpCreate|FSOpWrite) != 0 {
				delta, err = s.deps.Indexer.IndexFile(ctx, ev.RelPath)
			} else if ev.Op&(FSOpRemove|FSOpRename) != 0 {
				// On rename/remove, re-index if replaced in place or purge if gone.
				delta, err = s.deps.Indexer.IndexFile(ctx, ev.RelPath)
			}
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					s.getLogger().Error("watcher failed to index file", "mindId", s.deps.MindRootDir, "path", ev.RelPath, "err", err)
					s.deps.EventBus.Emit(TopicWatcherError, err.Error())
				}
				continue
			}
			if delta != nil {
				s.deps.EventBus.Emit(TopicIndexDelta, *delta)
			}
		case err, ok := <-s.deps.Watcher.Errors():
			if !ok {
				return
			}
			if err != nil {
				s.getLogger().Warn("filesystem watcher error", "mindId", s.deps.MindRootDir, "err", err)
				s.deps.EventBus.Emit(TopicWatcherError, err.Error())
			}
		}
	}
}

func (s *WatcherService) Close() error {
	var closeErr error
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		cancel := s.cancel
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		closeErr = s.deps.Watcher.Close()
		s.wg.Wait()
	})
	return closeErr
}
