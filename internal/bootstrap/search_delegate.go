package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	stdsync "sync"
	"time"

	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/durability/wal"
	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/semantic"
)

type indexerInitCall struct {
	done chan struct{}
	idx  *index.Indexer
	err  error
}

// searchDelegate owns per-Mind SQLite/FTS5 indexers, semantic embedding providers,
// background embedding syncs, and hybrid note search.
type searchDelegate struct {
	clock  ports.Clock
	bus    ports.WindowEventBus
	logger *slog.Logger

	mu                stdsync.Mutex
	indexers          map[string]*index.Indexer
	watchers          map[string]*index.WatcherService
	watcherFactory    func() (index.FSWatcher, error)
	initCalls         map[string]*indexerInitCall
	epoch             uint64
	closeGen          map[string]uint64
	indexingPaused    map[string]bool
	closedMinds       map[string]bool
	embeddingProvider semantic.EmbeddingProvider
	modelsDir         string
	modelCatalog      []semantic.ModelSpec
	modelHTTPClient   *http.Client
	appSettings       *config.AppSettingsStore

	syncMu        stdsync.Mutex
	syncRunning   map[string]chan struct{}
	syncEmbedding map[string]bool
	syncCancel    map[string]context.CancelFunc
	syncResync    map[string]bool
	syncPaused    map[string]bool
	syncWg        stdsync.WaitGroup

	warmupWg      stdsync.WaitGroup
	warmupCancels map[string]context.CancelFunc
}

func newSearchDelegate(clock ports.Clock, bus ports.WindowEventBus, logger *slog.Logger) *searchDelegate {
	if logger == nil {
		logger = slog.Default()
	}
	return &searchDelegate{
		clock:     clock,
		bus:       bus,
		logger:    logger,
		indexers:  make(map[string]*index.Indexer),
		watchers:  make(map[string]*index.WatcherService),
		initCalls: make(map[string]*indexerInitCall),
		closeGen:  make(map[string]uint64),
	}
}

func (d *searchDelegate) getCachedIndexer(mindID string) *index.Indexer {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.indexers == nil {
		return nil
	}
	return d.indexers[mindID]
}

func (d *searchDelegate) warmupIndexer(active *mind.Mind) {
	if active == nil {
		return
	}
	mindID := active.Manifest.MindID
	d.mu.Lock()
	if d.closedMinds != nil {
		delete(d.closedMinds, mindID)
	}
	_, cached := d.indexers[mindID]
	_, inFlight := d.initCalls[mindID]
	if cached || inFlight {
		d.mu.Unlock()
		return
	}
	if d.warmupCancels == nil {
		d.warmupCancels = make(map[string]context.CancelFunc)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	if prev := d.warmupCancels[mindID]; prev != nil {
		prev()
	}
	d.warmupCancels[mindID] = cancel
	d.mu.Unlock()
	d.warmupWg.Add(1)
	go func() {
		defer d.warmupWg.Done()
		defer func() {
			cancel()
			d.mu.Lock()
			delete(d.warmupCancels, mindID)
			d.mu.Unlock()
		}()
		if _, err := d.ensureIndexer(ctx, active); err != nil {
			d.logger.Warn("background indexer warmup failed", "mindId", mindID, "error", err)
			return
		}
		if d.bus != nil {
			d.bus.Emit(TopicFilesChanged, map[string]any{"mindId": mindID})
		}
	}()
}

func (d *searchDelegate) ensureIndexer(ctx context.Context, active *mind.Mind) (*index.Indexer, error) {
	if active == nil {
		return nil, errors.New("active mind is required")
	}
	mindID := active.Manifest.MindID

	d.mu.Lock()
	if d.indexers == nil {
		d.indexers = make(map[string]*index.Indexer)
	}
	if d.initCalls == nil {
		d.initCalls = make(map[string]*indexerInitCall)
	}
	if d.closeGen == nil {
		d.closeGen = make(map[string]uint64)
	}
	if d.closedMinds != nil {
		delete(d.closedMinds, mindID)
	}
	if existing, ok := d.indexers[mindID]; ok {
		d.mu.Unlock()
		return existing, nil
	}
	if inFlight, ok := d.initCalls[mindID]; ok {
		d.mu.Unlock()
		select {
		case <-inFlight.done:
			return inFlight.idx, inFlight.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &indexerInitCall{done: make(chan struct{})}
	d.initCalls[mindID] = call
	startEpoch := d.epoch
	startMindGen := d.closeGen[mindID]
	d.mu.Unlock()

	idx, store, err := d.openAndIndexMind(ctx, active)

	d.mu.Lock()
	delete(d.initCalls, mindID)
	if err != nil {
		call.err = err
		close(call.done)
		d.mu.Unlock()
		return nil, err
	}
	if d.epoch != startEpoch || d.closeGen[mindID] != startMindGen {
		call.err = errors.New("indexer closed during initialization")
		close(call.done)
		d.mu.Unlock()
		if store != nil {
			_ = store.Close()
		}
		return nil, call.err
	}
	d.indexers[mindID] = idx
	if d.watchers == nil {
		d.watchers = make(map[string]*index.WatcherService)
	}
	if active.RootDir != "" && d.watcherFactory != nil && d.watchers[mindID] == nil {
		if w, wErr := d.startMindWatcher(active.RootDir, idx); wErr != nil {
			d.logger.Warn("filesystem watcher unavailable for mind", "mindId", mindID, "error", wErr)
		} else {
			if d.indexingPaused[mindID] {
				w.Pause()
			}
			d.watchers[mindID] = w
		}
	}
	call.idx = idx
	close(call.done)
	d.mu.Unlock()
	return idx, nil
}

func (d *searchDelegate) startMindWatcher(rootDir string, idx *index.Indexer) (*index.WatcherService, error) {
	if d.watcherFactory == nil {
		return nil, nil
	}
	fsWatcher, err := d.watcherFactory()
	if err != nil {
		return nil, err
	}
	bus := d.bus
	if bus == nil {
		return nil, errors.New("event bus is required for watcher")
	}
	ws, err := index.NewWatcherService(index.WatcherDeps{
		MindRootDir: rootDir,
		Indexer:     idx,
		Watcher:     fsWatcher,
		EventBus:    bus,
		Logger:      d.logger,
	})
	if err != nil {
		_ = fsWatcher.Close()
		return nil, err
	}
	if err := ws.Start(context.Background()); err != nil {
		_ = ws.Close()
		return nil, err
	}
	return ws, nil
}

func (d *searchDelegate) openAndIndexMind(ctx context.Context, active *mind.Mind) (*index.Indexer, *index.Store, error) {
	if active.FS != nil && d.clock != nil {
		if journal, walErr := wal.NewJournal(active.FS, d.clock); walErr != nil {
			d.logger.Warn("WAL init failed on mind open", "mindId", active.Manifest.MindID, "error", walErr)
		} else {
			report, recErr := journal.RecoverUncommitted(ctx)
			if recErr != nil {
				d.logger.Warn("WAL recovery failed on mind open", "mindId", active.Manifest.MindID, "error", recErr)
			} else {
				if len(report.Recovered) > 0 {
					d.logger.Info("recovered uncommitted WAL entries", "mindId", active.Manifest.MindID, "count", len(report.Recovered))
				}
				if len(report.Corrupted) > 0 {
					d.logger.Warn("corrupt WAL entries detected during recovery", "mindId", active.Manifest.MindID, "count", len(report.Corrupted))
				}
			}
		}
	}
	dbPath := ":memory:"
	if active.RootDir != "" {
		st, statErr := os.Stat(active.RootDir)
		if statErr != nil {
			return nil, nil, fmt.Errorf("stat mind root directory %q: %w", active.RootDir, statErr)
		}
		if !st.IsDir() {
			return nil, nil, fmt.Errorf("mind root path %q is not a directory", active.RootDir)
		}
		dbPath = filepath.Join(active.RootDir, ".braindump", "index.sqlite")
	}
	store, err := index.OpenStore(ctx, dbPath)
	if err != nil {
		return nil, nil, err
	}
	idx, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   active.FS,
		Clock:    d.clock,
		EventBus: d.bus,
	})
	if err != nil {
		_ = store.Close()
		return nil, nil, err
	}
	if _, err := idx.IndexAll(ctx); err != nil {
		_ = store.Close()
		return nil, nil, err
	}
	return idx, store, nil
}

func (d *searchDelegate) pauseIndexing(mindID string) {
	if mindID == "" {
		return
	}
	d.syncMu.Lock()
	if d.syncRunning[mindID] != nil {
		if d.syncPaused == nil {
			d.syncPaused = make(map[string]bool)
		}
		d.syncPaused[mindID] = true
	}
	d.syncMu.Unlock()
	d.stopBackgroundEmbeddingSync(mindID)
	d.mu.Lock()
	if d.indexingPaused == nil {
		d.indexingPaused = make(map[string]bool)
	}
	d.indexingPaused[mindID] = true
	if cancel := d.warmupCancels[mindID]; cancel != nil {
		cancel()
	}
	inFlight := d.initCalls[mindID]
	w := d.watchers[mindID]
	d.mu.Unlock()
	if w != nil {
		w.Pause()
	}
	if inFlight != nil {
		<-inFlight.done
		d.mu.Lock()
		w2 := d.watchers[mindID]
		d.mu.Unlock()
		if w2 != nil {
			w2.Pause()
		}
	}
}

func (d *searchDelegate) resumeIndexing(ctx context.Context, active *mind.Mind, changed bool) {
	if active == nil {
		return
	}
	mindID := active.Manifest.MindID
	d.mu.Lock()
	delete(d.indexingPaused, mindID)
	isClosed := d.closedMinds[mindID]
	w := d.watchers[mindID]
	hasCachedIdx := d.indexers[mindID] != nil
	d.mu.Unlock()
	if isClosed {
		d.syncMu.Lock()
		delete(d.syncPaused, mindID)
		d.syncMu.Unlock()
		return
	}
	if w != nil {
		w.Resume()
	}
	d.syncMu.Lock()
	wasPaused := d.syncPaused[mindID]
	delete(d.syncPaused, mindID)
	d.syncMu.Unlock()
	if !changed && !wasPaused {
		return
	}
	if !changed && wasPaused {
		d.triggerBackgroundEmbeddingSyncWithOptions(active, false)
		return
	}
	if hasCachedIdx {
		if idx, err := d.ensureIndexer(ctx, active); err == nil {
			if _, idxErr := idx.IndexAll(ctx); idxErr != nil && !errors.Is(idxErr, context.Canceled) && d.logger != nil {
				d.logger.Warn("post-sync batched IndexAll failed", "mindId", mindID, "error", idxErr)
			}
		}
		// IndexAll already ran synchronously above; only embed new/changed notes without re-running IndexAll.
		d.triggerBackgroundEmbeddingSyncWithOptions(active, false)
		return
	}
	d.triggerBackgroundEmbeddingSync(active)
}

func (d *searchDelegate) pauseWatcherForSync(mindID string) {
	if mindID == "" {
		return
	}
	d.mu.Lock()
	if d.indexingPaused == nil {
		d.indexingPaused = make(map[string]bool)
	}
	d.indexingPaused[mindID] = true
	w := d.watchers[mindID]
	d.mu.Unlock()
	if w != nil {
		w.Pause()
	}
}

func (d *searchDelegate) resumeWatcherForSync(ctx context.Context, active *mind.Mind, changed bool) {
	if active == nil {
		return
	}
	mindID := active.Manifest.MindID
	d.mu.Lock()
	delete(d.indexingPaused, mindID)
	isClosed := d.closedMinds[mindID]
	w := d.watchers[mindID]
	hasCachedIdx := d.indexers[mindID] != nil
	d.mu.Unlock()
	if isClosed {
		return
	}
	if w != nil {
		w.Resume()
	}
	if !changed {
		return
	}
	if hasCachedIdx {
		if idx, err := d.ensureIndexer(ctx, active); err == nil {
			if _, idxErr := idx.IndexAll(ctx); idxErr != nil && !errors.Is(idxErr, context.Canceled) && d.logger != nil {
				d.logger.Warn("post-sync batched IndexAll failed", "mindId", mindID, "error", idxErr)
			}
		}
		d.triggerBackgroundEmbeddingSyncWithOptions(active, false)
		return
	}
	d.triggerBackgroundEmbeddingSync(active)
}

func (d *searchDelegate) closeIndexer(mindID string) {
	d.syncMu.Lock()
	delete(d.syncPaused, mindID)
	d.syncMu.Unlock()
	d.stopBackgroundEmbeddingSync(mindID)
	d.mu.Lock()
	if d.closeGen == nil {
		d.closeGen = make(map[string]uint64)
	}
	if d.closedMinds == nil {
		d.closedMinds = make(map[string]bool)
	}
	d.closedMinds[mindID] = true
	delete(d.indexingPaused, mindID)
	if cancel := d.warmupCancels[mindID]; cancel != nil {
		cancel()
	}
	d.closeGen[mindID]++
	idx, ok := d.indexers[mindID]
	if ok {
		delete(d.indexers, mindID)
	}
	w, wOK := d.watchers[mindID]
	if wOK {
		delete(d.watchers, mindID)
	}
	d.mu.Unlock()
	if wOK && w != nil {
		if err := w.Close(); err != nil && d.logger != nil {
			d.logger.Warn("failed closing watcher on mind close", "mindId", mindID, "error", err)
		}
	}
	if ok && idx != nil && idx.Store() != nil {
		if err := idx.Store().Close(); err != nil && d.logger != nil {
			d.logger.Warn("failed closing index store on mind close", "mindId", mindID, "error", err)
		}
	}
}

func (d *searchDelegate) closeAll() error {
	return d.closeAllContext(context.Background())
}

func (d *searchDelegate) closeAllContext(ctx context.Context) error {
	d.stopAllBackgroundEmbeddingSyncsContext(ctx)
	var errs []error
	d.mu.Lock()
	d.epoch++
	warmupCancels := make([]context.CancelFunc, 0, len(d.warmupCancels))
	for _, cancel := range d.warmupCancels {
		if cancel != nil {
			warmupCancels = append(warmupCancels, cancel)
		}
	}
	clear(d.warmupCancels)
	toClose := make(map[string]*index.Indexer, len(d.indexers))
	for mindID, idx := range d.indexers {
		toClose[mindID] = idx
	}
	clear(d.indexers)
	watchersToClose := make([]*index.WatcherService, 0, len(d.watchers))
	for _, w := range d.watchers {
		if w != nil {
			watchersToClose = append(watchersToClose, w)
		}
	}
	clear(d.watchers)
	d.mu.Unlock()
	for _, cancel := range warmupCancels {
		cancel()
	}
	waitGroupContext(ctx, &d.warmupWg)

	var closeWG stdsync.WaitGroup
	var errMu stdsync.Mutex
	appendErr := func(e error) {
		errMu.Lock()
		errs = append(errs, e)
		errMu.Unlock()
	}
	for _, w := range watchersToClose {
		w := w
		closeWG.Add(1)
		go func() {
			defer closeWG.Done()
			if err := w.Close(); err != nil {
				appendErr(fmt.Errorf("close watcher: %w", err))
			}
		}()
	}
	for mindID, idx := range toClose {
		if idx != nil && idx.Store() != nil {
			mindID, store := mindID, idx.Store()
			closeWG.Add(1)
			go func() {
				defer closeWG.Done()
				if err := store.Close(); err != nil {
					appendErr(fmt.Errorf("close index store %s: %w", mindID, err))
				}
			}()
		}
	}
	if !waitGroupContext(ctx, &closeWG) && d.logger != nil {
		d.logger.Warn("timed out waiting for index/watcher close on shutdown")
	}
	errMu.Lock()
	defer errMu.Unlock()
	return errors.Join(errs...)
}

func (d *searchDelegate) indexFiles(ctx context.Context, active *mind.Mind, relPaths ...string) {
	if active == nil || len(relPaths) == 0 {
		return
	}
	idx, err := d.ensureIndexer(ctx, active)
	if err != nil {
		d.logger.Warn("incremental index unavailable", "mindId", active.Manifest.MindID, "error", err)
		return
	}
	seen := make(map[string]bool, len(relPaths))
	for _, p := range relPaths {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		if _, idxErr := idx.IndexFile(ctx, p); idxErr != nil {
			d.logger.Warn("incremental IndexFile failed", "mindId", active.Manifest.MindID, "path", p, "error", idxErr)
		}
	}
	if len(seen) > 0 {
		d.triggerBackgroundEmbeddingSyncWithOptions(active, false)
	}
}

func (d *searchDelegate) removeFiles(ctx context.Context, active *mind.Mind, relPaths ...string) {
	if active == nil || len(relPaths) == 0 {
		return
	}
	idx, err := d.ensureIndexer(ctx, active)
	if err != nil {
		d.logger.Warn("incremental remove unavailable", "mindId", active.Manifest.MindID, "error", err)
		return
	}
	seen := make(map[string]bool, len(relPaths))
	for _, p := range relPaths {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		if _, rmErr := idx.RemoveFile(ctx, p); rmErr != nil {
			d.logger.Warn("incremental RemoveFile failed", "mindId", active.Manifest.MindID, "path", p, "error", rmErr)
		}
	}
}

func (d *searchDelegate) setEmbeddingProvider(provider semantic.EmbeddingProvider, active *mind.Mind) {
	d.stopAllBackgroundEmbeddingSyncs()
	d.mu.Lock()
	d.embeddingProvider = provider
	d.mu.Unlock()
	if provider != nil {
		if active != nil {
			d.triggerBackgroundEmbeddingSync(active)
		} else {
			d.emitSemanticIndexState("indexed", provider.ModelID())
		}
	} else {
		d.emitSemanticIndexState("disabled", "")
	}
}

func (d *searchDelegate) emitSemanticIndexState(state, modelID string, progress ...int) {
	if d.bus == nil {
		return
	}
	payload := map[string]any{
		"state":   state,
		"modelId": modelID,
	}
	if len(progress) >= 2 {
		payload["completed"] = progress[0]
		payload["total"] = progress[1]
	}
	d.bus.Emit("semantic:index", payload)
}

func (d *searchDelegate) emitSemanticIndexError(modelID, errMsg string) {
	if d.bus == nil {
		return
	}
	payload := map[string]any{
		"state":   "error",
		"modelId": modelID,
	}
	if errMsg != "" {
		payload["error"] = errMsg
	}
	d.bus.Emit("semantic:index", payload)
}

func (d *searchDelegate) triggerBackgroundEmbeddingSync(active *mind.Mind) <-chan struct{} {
	return d.triggerBackgroundEmbeddingSyncWithOptions(active, true)
}

func (d *searchDelegate) triggerBackgroundEmbeddingSyncWithOptions(active *mind.Mind, refreshIfCached bool) <-chan struct{} {
	if active == nil {
		return nil
	}
	d.mu.Lock()
	emb := d.embeddingProvider
	d.mu.Unlock()
	if emb == nil {
		return nil
	}
	mindID := active.Manifest.MindID

	d.syncMu.Lock()
	if d.syncPaused[mindID] {
		d.syncMu.Unlock()
		return nil
	}
	if d.syncRunning == nil {
		d.syncRunning = make(map[string]chan struct{})
		d.syncEmbedding = make(map[string]bool)
		d.syncCancel = make(map[string]context.CancelFunc)
		d.syncResync = make(map[string]bool)
	}
	if d.syncEmbedding == nil {
		d.syncEmbedding = make(map[string]bool)
	}
	if ch, ok := d.syncRunning[mindID]; ok {
		if d.syncResync == nil {
			d.syncResync = make(map[string]bool)
		}
		d.syncResync[mindID] = true
		d.syncMu.Unlock()
		return ch
	}
	syncCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	d.syncRunning[mindID] = done
	d.syncCancel[mindID] = cancel
	delete(d.syncResync, mindID)
	d.syncWg.Add(1)
	d.syncMu.Unlock()

	modelID := emb.ModelID()

	go func() {
		syncFailed := false
		var syncErrMsg string
		defer func() {
			cancel()
			d.syncMu.Lock()
			isPaused := d.syncPaused[mindID]
			if d.syncRunning != nil && d.syncRunning[mindID] == done {
				delete(d.syncRunning, mindID)
				delete(d.syncEmbedding, mindID)
				delete(d.syncCancel, mindID)
				delete(d.syncResync, mindID)
			}
			d.syncMu.Unlock()
			d.mu.Lock()
			currentEmb := d.embeddingProvider
			d.mu.Unlock()
			if currentEmb != nil {
				if syncFailed {
					d.emitSemanticIndexError(currentEmb.ModelID(), syncErrMsg)
				} else if !isPaused {
					d.emitSemanticIndexState("indexed", currentEmb.ModelID())
				}
			} else {
				d.emitSemanticIndexState("disabled", "")
			}
			close(done)
			d.syncWg.Done()
		}()
		for {
			wasCached := d.getCachedIndexer(mindID) != nil
			idx, err := d.ensureIndexer(syncCtx, active)
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				d.logger.Warn("background semantic indexer init failed", "mindId", mindID, "modelId", modelID, "error", err)
				syncFailed = true
				syncErrMsg = err.Error()
				return
			}
			iterFailed := false
			iterErrMsg := ""
			if wasCached && refreshIfCached {
				if _, idxErr := idx.IndexAll(syncCtx); idxErr != nil && !errors.Is(idxErr, context.Canceled) {
					d.logger.Warn("background index refresh failed", "mindId", mindID, "modelId", modelID, "error", idxErr)
					iterFailed = true
					iterErrMsg = idxErr.Error()
				}
			}
			if _, err := idx.SyncEmbeddingsWithProgress(syncCtx, emb, func(completed, total int) {
				d.syncMu.Lock()
				if d.syncEmbedding == nil {
					d.syncEmbedding = make(map[string]bool)
				}
				d.syncEmbedding[mindID] = true
				d.syncMu.Unlock()
				d.emitSemanticIndexState("indexing", modelID, completed, total)
			}); err != nil && !errors.Is(err, context.Canceled) {
				d.logger.Warn("background semantic embedding sync failed", "mindId", mindID, "modelId", modelID, "error", err)
				iterFailed = true
				if iterErrMsg == "" {
					iterErrMsg = err.Error()
				}
			}
			syncFailed = iterFailed
			syncErrMsg = iterErrMsg
			d.syncMu.Lock()
			again := d.syncResync[mindID] && syncCtx.Err() == nil
			delete(d.syncResync, mindID)
			d.syncMu.Unlock()
			if !again {
				break
			}
		}
	}()
	return done
}

func (d *searchDelegate) stopBackgroundEmbeddingSync(mindID string) {
	d.syncMu.Lock()
	cancel := d.syncCancel[mindID]
	done := d.syncRunning[mindID]
	delete(d.syncCancel, mindID)
	delete(d.syncRunning, mindID)
	d.syncMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (d *searchDelegate) stopAllBackgroundEmbeddingSyncs() {
	d.stopAllBackgroundEmbeddingSyncsContext(context.Background())
}

func (d *searchDelegate) stopAllBackgroundEmbeddingSyncsContext(ctx context.Context) {
	d.syncMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(d.syncCancel))
	for _, cancel := range d.syncCancel {
		if cancel != nil {
			cancels = append(cancels, cancel)
		}
	}
	d.syncCancel = nil
	d.syncRunning = nil
	d.syncMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	if !waitGroupContext(ctx, &d.syncWg) && d.logger != nil {
		d.logger.Warn("timed out waiting for background embedding sync to stop on shutdown")
	}
}

func waitGroupContext(ctx context.Context, wg *stdsync.WaitGroup) bool {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

func (d *searchDelegate) configureSemanticModels(modelsDir string, client *http.Client, catalog []semantic.ModelSpec) {
	d.mu.Lock()
	d.modelsDir = strings.TrimSpace(modelsDir)
	d.modelHTTPClient = client
	if len(catalog) > 0 {
		d.modelCatalog = append([]semantic.ModelSpec(nil), catalog...)
	}
	d.mu.Unlock()
}

func (d *searchDelegate) currentModelCatalogLocked() []semantic.ModelSpec {
	if len(d.modelCatalog) > 0 {
		return d.modelCatalog
	}
	return semantic.BuiltInModelCatalog()
}

func (d *searchDelegate) getSemanticSearchStatus() SemanticSearchStatus {
	d.mu.Lock()
	modelsDir := d.modelsDir
	var activeID string
	if d.embeddingProvider != nil {
		activeID = d.embeddingProvider.ModelID()
	}
	catalog := append([]semantic.ModelSpec(nil), d.currentModelCatalogLocked()...)
	d.mu.Unlock()

	models := make([]SemanticModelDTO, 0, len(catalog))
	for _, spec := range catalog {
		installed := semantic.IsModelInstalled(modelsDir, spec.ID)
		models = append(models, SemanticModelDTO{
			ID:          spec.ID,
			Name:        spec.Name,
			Description: spec.Description,
			Dimensions:  spec.Dimensions,
			SizeMB:      spec.SizeMB,
			Installed:   installed,
			Active:      activeID != "" && activeID == spec.ID,
		})
	}
	d.syncMu.Lock()
	indexing := len(d.syncEmbedding) > 0 || len(d.syncPaused) > 0
	d.syncMu.Unlock()

	return SemanticSearchStatus{
		ActiveModelID: activeID,
		ModelsDir:     modelsDir,
		Indexing:      indexing,
		Models:        models,
	}
}

func (d *searchDelegate) installSemanticModel(ctx context.Context, modelID string, active *mind.Mind) (SemanticSearchStatus, error) {
	d.mu.Lock()
	modelsDir := d.modelsDir
	client := d.modelHTTPClient
	store := d.appSettings
	catalog := append([]semantic.ModelSpec(nil), d.currentModelCatalogLocked()...)
	d.mu.Unlock()

	if modelsDir == "" {
		return SemanticSearchStatus{}, errors.New("models directory is not configured")
	}
	trimmedID := strings.TrimSpace(modelID)
	var found semantic.ModelSpec
	var ok bool
	for _, spec := range catalog {
		if spec.ID == trimmedID {
			found = spec
			ok = true
			break
		}
	}
	if !ok {
		return SemanticSearchStatus{}, fmt.Errorf("unknown semantic model %q", modelID)
	}

	destDir, err := semantic.DownloadModelFiles(ctx, client, modelsDir, found)
	if err != nil {
		return SemanticSearchStatus{}, err
	}
	model, err := semantic.LoadSafetensorsModel(destDir, found.ID)
	if err != nil {
		return SemanticSearchStatus{}, err
	}
	if err := d.persistSemanticModelID(store, modelsDir, found.ID); err != nil {
		d.logger.Warn("failed persisting active semantic model", "modelId", found.ID, "error", err)
		return SemanticSearchStatus{}, fmt.Errorf("persist active semantic model: %w", err)
	}
	d.setEmbeddingProvider(model, active)
	return d.getSemanticSearchStatus(), nil
}

func (d *searchDelegate) setAppSettingsStore(store *config.AppSettingsStore) {
	d.mu.Lock()
	d.appSettings = store
	d.mu.Unlock()
}

func (d *searchDelegate) persistSemanticModelID(store *config.AppSettingsStore, modelsDir, modelID string) error {
	if store == nil && strings.TrimSpace(modelsDir) != "" {
		store = config.NewAppSettingsStore(filepath.Dir(modelsDir))
	}
	if store == nil {
		return nil
	}
	_, err := store.Update(func(cfg *config.AppSettings) {
		cfg.SemanticModelID = modelID
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(modelsDir) != "" {
		_ = os.Remove(filepath.Join(modelsDir, "active.txt"))
	}
	return nil
}

func (d *searchDelegate) removeSemanticModel(ctx context.Context, modelID string, active *mind.Mind) (SemanticSearchStatus, error) {
	d.mu.Lock()
	modelsDir := d.modelsDir
	store := d.appSettings
	var activeID string
	if d.embeddingProvider != nil {
		activeID = d.embeddingProvider.ModelID()
	}
	catalog := append([]semantic.ModelSpec(nil), d.currentModelCatalogLocked()...)
	d.mu.Unlock()

	if modelsDir == "" {
		return SemanticSearchStatus{}, errors.New("models directory is not configured")
	}
	trimmedID := strings.TrimSpace(modelID)
	if trimmedID == "" || strings.Contains(trimmedID, "..") || strings.ContainsAny(trimmedID, `/\`) {
		return SemanticSearchStatus{}, fmt.Errorf("invalid semantic model id %q", modelID)
	}
	known := isKnownBuiltInModel(trimmedID)
	if !known {
		for _, spec := range catalog {
			if spec.ID == trimmedID {
				known = true
				break
			}
		}
	}
	if !known {
		return SemanticSearchStatus{}, fmt.Errorf("unknown semantic model %q", modelID)
	}

	if active != nil {
		d.stopBackgroundEmbeddingSync(active.Manifest.MindID)
	}
	if activeID == trimmedID {
		if writeErr := d.persistSemanticModelID(store, modelsDir, ""); writeErr != nil {
			return SemanticSearchStatus{}, fmt.Errorf("clear active semantic model: %w", writeErr)
		}
		d.setEmbeddingProvider(nil, active)
	}
	if err := os.RemoveAll(filepath.Join(modelsDir, trimmedID)); err != nil {
		return SemanticSearchStatus{}, fmt.Errorf("remove semantic model files: %w", err)
	}
	if active != nil {
		if idx, idxErr := d.ensureIndexer(ctx, active); idxErr == nil {
			if clearErr := idx.ClearEmbeddings(ctx, trimmedID); clearErr != nil {
				d.logger.Warn("failed clearing model embeddings after removal", "modelId", trimmedID, "error", clearErr)
			}
		}
	}
	return d.getSemanticSearchStatus(), nil
}

func (d *searchDelegate) rebuildSemanticIndex(ctx context.Context, active *mind.Mind) (SemanticSearchStatus, error) {
	if active == nil {
		return d.getSemanticSearchStatus(), nil
	}
	d.stopBackgroundEmbeddingSync(active.Manifest.MindID)
	idx, err := d.ensureIndexer(ctx, active)
	if err != nil {
		return SemanticSearchStatus{}, err
	}
	if err := idx.ClearEmbeddings(ctx, ""); err != nil {
		return SemanticSearchStatus{}, err
	}
	d.mu.Lock()
	hasEmb := d.embeddingProvider != nil
	d.mu.Unlock()
	if hasEmb {
		d.triggerBackgroundEmbeddingSync(active)
	}
	return d.getSemanticSearchStatus(), nil
}

func (d *searchDelegate) selectSemanticModel(modelID string, active *mind.Mind) (SemanticSearchStatus, error) {
	d.mu.Lock()
	modelsDir := d.modelsDir
	store := d.appSettings
	d.mu.Unlock()

	trimmedID := strings.TrimSpace(modelID)
	if trimmedID == "" {
		if err := d.persistSemanticModelID(store, modelsDir, ""); err != nil {
			d.logger.Warn("failed clearing active semantic model", "modelsDir", modelsDir, "error", err)
			return SemanticSearchStatus{}, fmt.Errorf("clear active semantic model: %w", err)
		}
		d.setEmbeddingProvider(nil, active)
		return d.getSemanticSearchStatus(), nil
	}
	if strings.Contains(trimmedID, "..") || strings.ContainsAny(trimmedID, `/\`) {
		return SemanticSearchStatus{}, fmt.Errorf("invalid semantic model id %q", trimmedID)
	}
	if !isKnownBuiltInModel(trimmedID) {
		return SemanticSearchStatus{}, fmt.Errorf("unknown semantic model %q", trimmedID)
	}
	if modelsDir == "" || !semantic.IsModelInstalled(modelsDir, trimmedID) {
		return SemanticSearchStatus{}, fmt.Errorf("semantic model %q is not installed", trimmedID)
	}
	model, err := semantic.LoadSafetensorsModel(filepath.Join(modelsDir, trimmedID), trimmedID)
	if err != nil {
		return SemanticSearchStatus{}, err
	}
	if writeErr := d.persistSemanticModelID(store, modelsDir, trimmedID); writeErr != nil {
		d.logger.Warn("failed persisting active semantic model", "modelId", trimmedID, "error", writeErr)
		return SemanticSearchStatus{}, fmt.Errorf("persist active semantic model: %w", writeErr)
	}
	d.setEmbeddingProvider(model, active)
	return d.getSemanticSearchStatus(), nil
}

func isKnownBuiltInModel(modelID string) bool {
	for _, info := range semantic.BuiltInModelCatalog() {
		if info.ID == modelID {
			return true
		}
	}
	return false
}

func (d *searchDelegate) searchNotes(ctx context.Context, active *mind.Mind, query string) ([]SearchHit, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil, nil
	}

	var idx *index.Indexer
	if ensured, idxErr := d.ensureIndexer(ctx, active); idxErr == nil {
		idx = ensured
	} else if d.logger != nil {
		d.logger.Warn("indexer unavailable during search; falling back to disk scan", "mindId", active.Manifest.MindID, "error", idxErr)
	}

	exactHits, err := d.findExactMatches(ctx, active, idx, q)
	if err != nil {
		return nil, err
	}

	var rankedHits []SearchHit
	if idx != nil {
		ftsHits, ftsErr := idx.SearchFTS(ctx, query, 50)

		d.mu.Lock()
		emb := d.embeddingProvider
		d.mu.Unlock()

		if emb != nil {
			if done := d.triggerBackgroundEmbeddingSyncWithOptions(active, false); done != nil {
				timer := time.NewTimer(100 * time.Millisecond)
				select {
				case <-done:
				case <-timer.C:
				case <-ctx.Done():
				}
				timer.Stop()
			}
			semHits, semErr := idx.SearchSemantic(ctx, emb, query, 25)
			if semErr != nil {
				d.logger.Warn("semantic search failed", "error", semErr)
			}
			var lexHits []semantic.LexicalHit
			if ftsErr == nil {
				lexHits = make([]semantic.LexicalHit, 0, len(ftsHits))
				for _, h := range ftsHits {
					lexHits = append(lexHits, semantic.LexicalHit{
						Path:    h.Path,
						Title:   h.Title,
						Snippet: h.Snippet,
					})
				}
			}
			if len(lexHits) > 0 || len(semHits) > 0 {
				fused := semantic.ReciprocalRankFusion(lexHits, semHits, 50)
				for _, r := range fused {
					title := r.Title
					if title == "" {
						title = strings.TrimSuffix(path.Base(r.Path), ".md")
					}
					rankedHits = append(rankedHits, SearchHit{
						Path:       r.Path,
						Title:      title,
						LineNumber: 1,
						Snippet:    strings.ReplaceAll(strings.ReplaceAll(r.Snippet, "<mark>", ""), "</mark>", ""),
						MatchType:  r.MatchType,
						Similarity: r.Similarity,
					})
				}
			}
		} else if ftsErr == nil && len(ftsHits) > 0 {
			for _, h := range ftsHits {
				rankedHits = append(rankedHits, SearchHit{
					Path:       h.Path,
					Title:      h.Title,
					LineNumber: 1,
					Snippet:    strings.ReplaceAll(strings.ReplaceAll(h.Snippet, "<mark>", ""), "</mark>", ""),
					MatchType:  "lexical",
				})
			}
		}
	}

	merged := mergeSearchTiers(exactHits, rankedHits)
	if idx != nil {
		if virtualTargets, vErr := idx.SearchUnresolvedLinkTargets(ctx, query, 50); vErr == nil && len(virtualTargets) > 0 {
			seen := make(map[string]bool, len(merged))
			for _, h := range merged {
				seen[h.Path] = true
			}
			for _, target := range virtualTargets {
				if seen[target] {
					continue
				}
				seen[target] = true
				merged = append(merged, SearchHit{
					Path:       target,
					Title:      strings.TrimSuffix(path.Base(target), ".md"),
					LineNumber: 1,
					Snippet:    "Virtual note (not yet created)",
					MatchType:  "virtual",
				})
			}
		}
	}
	return merged, nil
}

func mergeSearchTiers(exactHits []SearchHit, rankedHits []SearchHit) []SearchHit {
	similarityByPath := make(map[string]float64, len(rankedHits))
	for _, h := range rankedHits {
		if h.Similarity > 0 {
			similarityByPath[h.Path] = h.Similarity
		}
	}

	out := make([]SearchHit, 0, len(exactHits)+len(rankedHits))
	seen := make(map[string]bool, len(exactHits)+len(rankedHits))

	// Tier 1: Exact Match
	for _, h := range exactHits {
		if seen[h.Path] {
			continue
		}
		if sim, ok := similarityByPath[h.Path]; ok && h.Similarity == 0 {
			h.Similarity = sim
		}
		h.MatchType = "exact"
		seen[h.Path] = true
		out = append(out, h)
	}

	// Tier 2: Key Word (lexical / hybrid)
	for _, h := range rankedHits {
		if seen[h.Path] || h.MatchType == "semantic" {
			continue
		}
		seen[h.Path] = true
		out = append(out, h)
	}

	// Tier 3: Semantic-only
	for _, h := range rankedHits {
		if seen[h.Path] {
			continue
		}
		seen[h.Path] = true
		out = append(out, h)
	}

	return out
}

func (d *searchDelegate) findExactMatches(ctx context.Context, active *mind.Mind, idx *index.Indexer, q string) ([]SearchHit, error) {
	var candidatePaths []string
	needDiskScan := idx == nil
	if idx != nil {
		paths, err := idx.FindSearchCandidatePaths(ctx, q, 200)
		if err == nil {
			candidatePaths = paths
		} else {
			d.logger.Warn("sqlite candidate search failed; falling back to disk scan", "error", err)
			needDiskScan = true
		}
	}
	if needDiskScan {
		entries, err := active.FS.ListFiles(ctx)
		if err != nil {
			return nil, err
		}
		candidatePaths = make([]string, 0, len(entries))
		for _, entry := range entries {
			clean := path.Clean(strings.ReplaceAll(entry.RelPath, "\\", "/"))
			if strings.HasPrefix(clean, ".braindump") || !strings.HasSuffix(strings.ToLower(clean), ".md") {
				continue
			}
			candidatePaths = append(candidatePaths, clean)
		}
	}

	var hits []SearchHit
	for _, clean := range candidatePaths {
		raw, readErr := active.FS.ReadFile(ctx, clean)
		if readErr != nil {
			d.logger.Warn("failed reading note during search", "relPath", clean, "error", readErr)
			continue
		}
		lines := strings.Split(string(raw), "\n")
		matchedLine := 0
		snippet := ""
		for idx, line := range lines {
			if strings.Contains(strings.ToLower(line), q) {
				matchedLine = idx + 1
				snippet = strings.TrimSpace(line)
				break
			}
		}
		if matchedLine > 0 || strings.Contains(strings.ToLower(clean), q) {
			if matchedLine == 0 {
				matchedLine = 1
				if len(lines) > 0 {
					snippet = strings.TrimSpace(lines[0])
				}
			}
			hits = append(hits, SearchHit{
				Path:       clean,
				Title:      strings.TrimSuffix(path.Base(clean), ".md"),
				LineNumber: matchedLine,
				Snippet:    snippet,
				MatchType:  "exact",
			})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		iPathMatch := strings.Contains(strings.ToLower(hits[i].Path), q)
		jPathMatch := strings.Contains(strings.ToLower(hits[j].Path), q)
		if iPathMatch != jPathMatch {
			return iPathMatch
		}
		return hits[i].Path < hits[j].Path
	})
	return hits, nil
}
