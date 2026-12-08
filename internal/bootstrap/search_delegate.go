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

	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/semantic"
)

// searchDelegate owns per-Mind SQLite/FTS5 indexers, semantic embedding providers,
// background embedding syncs, and hybrid note search.
type searchDelegate struct {
	clock  ports.Clock
	bus    ports.WindowEventBus
	logger *slog.Logger

	mu                stdsync.Mutex
	indexers          map[string]*index.Indexer
	embeddingProvider semantic.EmbeddingProvider
	modelsDir         string
	modelCatalog      []semantic.ModelSpec
	modelHTTPClient   *http.Client

	syncMu      stdsync.Mutex
	syncRunning map[string]chan struct{}
	syncCancel  map[string]context.CancelFunc
	syncResync  map[string]bool
	syncWg      stdsync.WaitGroup
}

func newSearchDelegate(clock ports.Clock, bus ports.WindowEventBus, logger *slog.Logger) *searchDelegate {
	if logger == nil {
		logger = slog.Default()
	}
	return &searchDelegate{
		clock:    clock,
		bus:      bus,
		logger:   logger,
		indexers: make(map[string]*index.Indexer),
	}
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
	if existing, ok := d.indexers[mindID]; ok {
		d.mu.Unlock()
		return existing, nil
	}
	d.mu.Unlock()

	dbPath := ":memory:"
	if active.RootDir != "" {
		st, statErr := os.Stat(active.RootDir)
		if statErr != nil {
			return nil, fmt.Errorf("stat mind root directory %q: %w", active.RootDir, statErr)
		}
		if !st.IsDir() {
			return nil, fmt.Errorf("mind root path %q is not a directory", active.RootDir)
		}
		dbPath = filepath.Join(active.RootDir, ".braindump", "index.sqlite")
	}
	store, err := index.OpenStore(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	idx, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   active.FS,
		Clock:    d.clock,
		EventBus: d.bus,
	})
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	if _, err := idx.IndexAll(ctx); err != nil {
		_ = store.Close()
		return nil, err
	}

	d.mu.Lock()
	if existing, ok := d.indexers[mindID]; ok {
		d.mu.Unlock()
		_ = store.Close()
		return existing, nil
	}
	d.indexers[mindID] = idx
	d.mu.Unlock()
	return idx, nil
}

func (d *searchDelegate) closeIndexer(mindID string) {
	d.stopBackgroundEmbeddingSync(mindID)
	d.mu.Lock()
	idx, ok := d.indexers[mindID]
	if ok {
		delete(d.indexers, mindID)
	}
	d.mu.Unlock()
	if ok && idx != nil && idx.Store() != nil {
		_ = idx.Store().Close()
	}
}

func (d *searchDelegate) closeAll() error {
	d.stopAllBackgroundEmbeddingSyncs()
	var errs []error
	d.mu.Lock()
	for mindID, idx := range d.indexers {
		if idx != nil && idx.Store() != nil {
			if err := idx.Store().Close(); err != nil {
				errs = append(errs, fmt.Errorf("close index store %s: %w", mindID, err))
			}
		}
	}
	d.indexers = nil
	d.mu.Unlock()
	return errors.Join(errs...)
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

func (d *searchDelegate) triggerBackgroundEmbeddingSync(active *mind.Mind) <-chan struct{} {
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
	if d.syncRunning == nil {
		d.syncRunning = make(map[string]chan struct{})
		d.syncCancel = make(map[string]context.CancelFunc)
		d.syncResync = make(map[string]bool)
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
		defer func() {
			cancel()
			d.syncMu.Lock()
			if d.syncRunning != nil && d.syncRunning[mindID] == done {
				delete(d.syncRunning, mindID)
				delete(d.syncCancel, mindID)
				delete(d.syncResync, mindID)
			}
			d.syncMu.Unlock()
			d.mu.Lock()
			currentEmb := d.embeddingProvider
			d.mu.Unlock()
			if currentEmb != nil {
				if syncFailed {
					d.emitSemanticIndexState("error", currentEmb.ModelID())
				} else {
					d.emitSemanticIndexState("indexed", currentEmb.ModelID())
				}
			} else {
				d.emitSemanticIndexState("disabled", "")
			}
			close(done)
			d.syncWg.Done()
		}()
		for {
			idx, err := d.ensureIndexer(syncCtx, active)
			if err != nil {
				d.logger.Warn("background semantic indexer init failed", "mindId", mindID, "modelId", modelID, "error", err)
				syncFailed = true
				return
			}
			iterFailed := false
			if _, idxErr := idx.IndexAll(syncCtx); idxErr != nil && !errors.Is(idxErr, context.Canceled) {
				d.logger.Warn("background index refresh failed", "mindId", mindID, "modelId", modelID, "error", idxErr)
				iterFailed = true
			}
			if _, err := idx.SyncEmbeddingsWithProgress(syncCtx, emb, func(completed, total int) {
				d.emitSemanticIndexState("indexing", modelID, completed, total)
			}); err != nil && !errors.Is(err, context.Canceled) {
				d.logger.Warn("background semantic embedding sync failed", "mindId", mindID, "modelId", modelID, "error", err)
				iterFailed = true
			}
			syncFailed = iterFailed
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
	d.syncWg.Wait()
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
	indexing := len(d.syncRunning) > 0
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
	if writeErr := os.WriteFile(filepath.Join(modelsDir, "active.txt"), []byte(found.ID+"\n"), 0o644); writeErr != nil {
		d.logger.Warn("failed persisting active semantic model", "modelId", found.ID, "error", writeErr)
		return SemanticSearchStatus{}, fmt.Errorf("persist active semantic model: %w", writeErr)
	}
	d.setEmbeddingProvider(model, active)
	return d.getSemanticSearchStatus(), nil
}

func (d *searchDelegate) removeSemanticModel(ctx context.Context, modelID string, active *mind.Mind) (SemanticSearchStatus, error) {
	d.mu.Lock()
	modelsDir := d.modelsDir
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
		if writeErr := os.WriteFile(filepath.Join(modelsDir, "active.txt"), []byte(""), 0o644); writeErr != nil && !os.IsNotExist(writeErr) {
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
	d.mu.Unlock()

	trimmedID := strings.TrimSpace(modelID)
	if trimmedID == "" {
		if modelsDir != "" {
			if mkErr := os.MkdirAll(modelsDir, 0o750); mkErr != nil {
				d.logger.Warn("failed creating models directory", "modelsDir", modelsDir, "error", mkErr)
				return SemanticSearchStatus{}, fmt.Errorf("create models directory: %w", mkErr)
			}
			if writeErr := os.WriteFile(filepath.Join(modelsDir, "active.txt"), []byte(""), 0o644); writeErr != nil {
				d.logger.Warn("failed clearing active semantic model", "modelsDir", modelsDir, "error", writeErr)
				return SemanticSearchStatus{}, fmt.Errorf("clear active semantic model: %w", writeErr)
			}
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
	if writeErr := os.WriteFile(filepath.Join(modelsDir, "active.txt"), []byte(trimmedID+"\n"), 0o644); writeErr != nil {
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

	exactHits, err := d.findExactMatches(ctx, active, q)
	if err != nil {
		return nil, err
	}

	var rankedHits []SearchHit
	if idx, idxErr := d.ensureIndexer(ctx, active); idxErr == nil {
		if _, indexErr := idx.IndexAll(ctx); indexErr != nil {
			d.logger.Warn("search index refresh failed", "error", indexErr)
		}
		ftsHits, ftsErr := idx.SearchFTS(ctx, query, 50)

		d.mu.Lock()
		emb := d.embeddingProvider
		d.mu.Unlock()

		if emb != nil {
			if done := d.triggerBackgroundEmbeddingSync(active); done != nil {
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

	return mergeSearchTiers(exactHits, rankedHits), nil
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

func (d *searchDelegate) findExactMatches(ctx context.Context, active *mind.Mind, q string) ([]SearchHit, error) {
	entries, err := active.FS.ListFiles(ctx)
	if err != nil {
		return nil, err
	}
	var hits []SearchHit
	for _, entry := range entries {
		clean := path.Clean(strings.ReplaceAll(entry.RelPath, "\\", "/"))
		if strings.HasPrefix(clean, ".braindump") || !strings.HasSuffix(strings.ToLower(clean), ".md") {
			continue
		}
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
