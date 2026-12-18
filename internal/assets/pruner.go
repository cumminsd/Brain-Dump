package assets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/ports"
)

const (
	// TopicAssetsPruned is emitted on WindowEventBus when assets are trashed or purged.
	TopicAssetsPruned = "assets.pruned"
	// TopicAssetsPrunerError is emitted on WindowEventBus when a scheduled prune tick fails.
	TopicAssetsPrunerError = "assets.pruner.error"

	// DefaultGraceWindow protects newly created assets from pruning for 30 minutes.
	DefaultGraceWindow = 30 * time.Minute

	// DefaultTrashRetention retains trashed assets for 7 days before permanent purge.
	DefaultTrashRetention = 7 * 24 * time.Hour

	prunerTrashAssetsPrefix = ".braindump/trash/assets/"
	prunerMetaPath          = ".braindump/trash/assets-pruner.json"
)

var (
	ErrNilBufferProvider    = errors.New("assets: ActiveBufferProvider dependency is required")
	ErrNilRecordingProvider = errors.New("assets: ActiveRecordingProvider dependency is required")
	ErrNilEventBus          = errors.New("assets: WindowEventBus dependency is required")
	ErrInvalidInterval      = errors.New("assets: scheduler interval must be positive")
)

var knownAssetCategories = map[Category]struct{}{
	CategoryImages:     {},
	CategoryPDFs:       {},
	CategoryWord:       {},
	CategoryExcel:      {},
	CategoryPowerPoint: {},
	CategoryAudio:      {},
	CategoryOther:      {},
}

// DirtyBuffer represents an open unsaved/dirty editor buffer.
type DirtyBuffer struct {
	RelPath string
	Content string
}

// ActiveBufferProvider returns all open unsaved/dirty editor buffers.
type ActiveBufferProvider interface {
	DirtyBuffers(ctx context.Context) ([]DirtyBuffer, error)
}

// ActiveRecordingProvider returns Mind-relative paths locked by active audio recordings.
type ActiveRecordingProvider interface {
	ActiveRecordingPaths(ctx context.Context) ([]string, error)
}

// AssetIndexQuerier queries the SQLite index for unreferenced assets.
type AssetIndexQuerier interface {
	FindUnreferencedAssets(ctx context.Context) ([]index.FileRecord, error)
}

// Ticker abstracts time.Ticker for deterministic scheduler testing.
type Ticker interface {
	C() <-chan time.Time
	Stop()
}

type realTicker struct {
	*time.Ticker
}

func (t realTicker) C() <-chan time.Time { return t.Ticker.C }

// TrashedAssetRecord stores retention metadata for a soft-deleted orphan asset.
type TrashedAssetRecord struct {
	TrashPath    string    `json:"trashPath"`
	OriginalPath string    `json:"originalPath"`
	Category     Category  `json:"category"`
	SizeBytes    int64     `json:"sizeBytes"`
	TrashedAt    time.Time `json:"trashedAt"`
	PurgeAfter   time.Time `json:"purgeAfter"`
}

// PruneResult summarizes a single PruneOnce execution.
type PruneResult struct {
	ScannedAssets int
	Trashed       []TrashedAssetRecord
	Purged        []string
	Skipped       int
}

// PrunedEvent is broadcast on WindowEventBus when PruneOnce trashes or purges assets.
type PrunedEvent struct {
	Trashed    []TrashedAssetRecord `json:"trashed"`
	Purged     []string             `json:"purged"`
	OccurredAt time.Time            `json:"occurredAt"`
}

// PrunerDeps configures an AssetPruner via explicit dependency injection.
type PrunerDeps struct {
	FS           ports.MindFS
	Clock        ports.Clock
	Buffers      ActiveBufferProvider
	Recorder     ActiveRecordingProvider
	EventBus     ports.WindowEventBus
	NewTicker    func(time.Duration) Ticker
	IndexQuerier AssetIndexQuerier
	Logger       *slog.Logger
}

type prunerMetadata struct {
	Version int                           `json:"version"`
	Items   map[string]TrashedAssetRecord `json:"items"`
}

// Pruner detects unreferenced assets, soft-trashes them for 7 days, and purges expired items.
type Pruner struct {
	fs             ports.MindFS
	clock          ports.Clock
	buffers        ActiveBufferProvider
	recorder       ActiveRecordingProvider
	bus            ports.WindowEventBus
	indexQuerier   AssetIndexQuerier
	logger         *slog.Logger
	newTicker      func(time.Duration) Ticker
	graceWindow    time.Duration
	trashRetention time.Duration
	mu             sync.Mutex
	paused         atomic.Bool
}

// Pause blocks subsequent PruneOnce runs (and waits for any in-flight run to finish).
func (p *Pruner) Pause() {
	p.paused.Store(true)
	p.mu.Lock()
	p.mu.Unlock()
}

// Resume re-enables PruneOnce runs after Pause.
func (p *Pruner) Resume() {
	p.paused.Store(false)
}

// IsPaused reports whether the Pruner is currently paused.
func (p *Pruner) IsPaused() bool {
	return p.paused.Load()
}

// SetIndexQuerier injects an optional SQLite index querier so PruneOnce avoids full-Mind markdown scans.
func (p *Pruner) SetIndexQuerier(q AssetIndexQuerier) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.indexQuerier = q
}

// SetLogger sets an optional structured logger on the Pruner.
func (p *Pruner) SetLogger(logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.logger = logger
}

func (p *Pruner) getLogger() *slog.Logger {
	p.mu.Lock()
	l := p.logger
	p.mu.Unlock()
	if l == nil {
		return slog.New(slog.DiscardHandler)
	}
	return l
}

// NewPruner constructs a Pruner after validating all required dependencies.
func NewPruner(deps PrunerDeps) (*Pruner, error) {
	if deps.FS == nil {
		return nil, ErrNilMindFS
	}
	if deps.Clock == nil {
		return nil, ErrNilClock
	}
	if deps.Buffers == nil {
		return nil, ErrNilBufferProvider
	}
	if deps.Recorder == nil {
		return nil, ErrNilRecordingProvider
	}
	if deps.EventBus == nil {
		return nil, ErrNilEventBus
	}
	tickerFactory := deps.NewTicker
	if tickerFactory == nil {
		tickerFactory = func(d time.Duration) Ticker {
			return realTicker{Ticker: time.NewTicker(d)}
		}
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Pruner{
		fs:             deps.FS,
		clock:          deps.Clock,
		buffers:        deps.Buffers,
		recorder:       deps.Recorder,
		bus:            deps.EventBus,
		indexQuerier:   deps.IndexQuerier,
		logger:         logger,
		newTicker:      tickerFactory,
		graceWindow:    DefaultGraceWindow,
		trashRetention: DefaultTrashRetention,
	}, nil
}

// PruneOnce executes Stage 1 (soft-trash orphans) and Stage 2 (purge expired trash) atomically.
func (p *Pruner) PruneOnce(ctx context.Context) (PruneResult, error) {
	if err := ctx.Err(); err != nil {
		return PruneResult{}, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.paused.Load() {
		return PruneResult{}, nil
	}

	var entries []ports.FileEntry
	var candidates []ports.FileEntry
	var referenced map[string]struct{}
	var err error

	if p.indexQuerier != nil {
		unreferenced, qErr := p.indexQuerier.FindUnreferencedAssets(ctx)
		if qErr != nil {
			return PruneResult{}, fmt.Errorf("assets pruner: query unreferenced assets: %w", qErr)
		}
		candidates = make([]ports.FileEntry, 0, len(unreferenced))
		for _, rec := range unreferenced {
			var modTime time.Time
			if rec.MtimeUnixNs > 0 {
				modTime = time.Unix(0, rec.MtimeUnixNs).UTC()
			}
			candidates = append(candidates, ports.FileEntry{
				RelPath:   rec.Path,
				SizeBytes: rec.SizeBytes,
				ModTime:   modTime,
			})
		}
		referenced, err = p.collectTransientReferencedAssets(ctx)
		if err != nil {
			return PruneResult{}, err
		}
	} else {
		entries, err = p.fs.ListFiles(ctx)
		if err != nil {
			return PruneResult{}, fmt.Errorf("assets pruner: list files: %w", err)
		}
		candidates = entries
		referenced, err = p.collectReferencedAssets(ctx, entries)
		if err != nil {
			return PruneResult{}, err
		}
	}

	meta, err := p.loadMetadata(ctx)
	if err != nil {
		return PruneResult{}, err
	}

	now := p.clock.Now().UTC()
	var res PruneResult
	metaChanged := false
	defer func() {
		if metaChanged {
			if saveErr := p.saveMetadata(ctx, meta); saveErr != nil {
				l := p.logger
				if l == nil {
					l = slog.New(slog.DiscardHandler)
				}
				l.Error("assets pruner failed to save metadata", "path", prunerMetaPath, "err", saveErr)
			}
		}
	}()

	// Stage 1: Move unreferenced assets past the 30-minute grace window to .braindump/trash/assets/.
	for _, entry := range candidates {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		cat, ok := parseAssetCandidate(entry.RelPath)
		if !ok {
			continue
		}
		res.ScannedAssets++

		if _, isRef := referenced[entry.RelPath]; isRef {
			res.Skipped++
			continue
		}
		if !entry.ModTime.IsZero() && now.Sub(entry.ModTime.UTC()) < p.graceWindow {
			res.Skipped++
			continue
		}

		trashPath := ".braindump/trash/" + entry.RelPath
		if err := p.fs.Rename(ctx, entry.RelPath, trashPath, ports.WriteScopeSystem); err != nil {
			return res, fmt.Errorf("assets pruner: trash %s: %w", entry.RelPath, err)
		}

		rec := TrashedAssetRecord{
			TrashPath:    trashPath,
			OriginalPath: entry.RelPath,
			Category:     cat,
			SizeBytes:    entry.SizeBytes,
			TrashedAt:    now,
			PurgeAfter:   now.Add(p.trashRetention),
		}
		meta.Items[trashPath] = rec
		metaChanged = true
		res.Trashed = append(res.Trashed, rec)
	}

	// Stage 2: Permanently purge trashed assets whose 7-day retention window has elapsed.
	purged, stage2Changed, err := p.purgeExpired(ctx, entries, meta, now)
	if err != nil {
		return res, err
	}
	res.Purged = purged
	if stage2Changed {
		metaChanged = true
	}

	if metaChanged {
		if err := p.saveMetadata(ctx, meta); err != nil {
			return res, err
		}
		metaChanged = false
	}

	if len(res.Trashed) > 0 || len(res.Purged) > 0 {
		p.bus.Emit(TopicAssetsPruned, PrunedEvent{
			Trashed:    append([]TrashedAssetRecord(nil), res.Trashed...),
			Purged:     append([]string(nil), res.Purged...),
			OccurredAt: now,
		})
	}

	return res, nil
}

// StartScheduler runs PruneOnce on every tick of interval until ctx is cancelled.
func (p *Pruner) StartScheduler(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		return ErrInvalidInterval
	}
	ticker := p.newTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C():
			if _, err := p.PruneOnce(ctx); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				p.getLogger().Error("assets pruner scheduled run failed", "err", err)
				p.bus.Emit(TopicAssetsPrunerError, map[string]string{"error": err.Error()})
			}
		}
	}
}

func (p *Pruner) collectReferencedAssets(ctx context.Context, entries []ports.FileEntry) (map[string]struct{}, error) {
	referenced, err := p.collectTransientReferencedAssets(ctx)
	if err != nil {
		return nil, err
	}

	for _, entry := range entries {
		if strings.HasPrefix(entry.RelPath, ".braindump/") {
			continue
		}
		if !strings.EqualFold(path.Ext(entry.RelPath), ".md") {
			continue
		}
		data, err := p.fs.ReadFile(ctx, entry.RelPath)
		if err != nil {
			if errors.Is(err, ports.ErrFileNotFound) {
				continue
			}
			return nil, fmt.Errorf("assets pruner: read %s: %w", entry.RelPath, err)
		}
		if err := addParsedLinks(referenced, entry.RelPath, data); err != nil {
			return nil, err
		}
	}

	return referenced, nil
}

func (p *Pruner) collectTransientReferencedAssets(ctx context.Context) (map[string]struct{}, error) {
	referenced := make(map[string]struct{})

	dirty, err := p.buffers.DirtyBuffers(ctx)
	if err != nil {
		return nil, fmt.Errorf("assets pruner: dirty buffers: %w", err)
	}
	for _, buf := range dirty {
		if err := addParsedLinks(referenced, buf.RelPath, []byte(buf.Content)); err != nil {
			return nil, err
		}
	}

	recordings, err := p.recorder.ActiveRecordingPaths(ctx)
	if err != nil {
		return nil, fmt.Errorf("assets pruner: active recordings: %w", err)
	}
	for _, recPath := range recordings {
		clean, err := ports.NormalizeMindPath(recPath, ports.WriteScopeSystem, false)
		if err != nil {
			return nil, fmt.Errorf("assets pruner: invalid active recording path %q: %w", recPath, err)
		}
		referenced[clean] = struct{}{}
	}

	return referenced, nil
}

func addParsedLinks(dst map[string]struct{}, relPath string, data []byte) error {
	doc, err := index.ParseMarkdown(relPath, data)
	if err != nil {
		return fmt.Errorf("assets pruner: parse %s: %w", relPath, err)
	}
	if doc == nil {
		return nil
	}
	for _, l := range doc.Links {
		if l.TargetPath != "" {
			dst[l.TargetPath] = struct{}{}
		}
	}
	return nil
}

func (p *Pruner) purgeExpired(ctx context.Context, entries []ports.FileEntry, meta prunerMetadata, now time.Time) ([]string, bool, error) {
	var purged []string
	changed := false

	// Sort keys for deterministic purge order.
	keys := make([]string, 0, len(meta.Items))
	for k := range meta.Items {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	handled := make(map[string]struct{}, len(keys))
	for _, trashPath := range keys {
		cleanTrash, err := ports.NormalizeMindPath(trashPath, ports.WriteScopeSystem, true)
		if err != nil || !strings.HasPrefix(cleanTrash, prunerTrashAssetsPrefix) {
			return purged, changed, fmt.Errorf("assets pruner: untrusted trash metadata path %q", trashPath)
		}
		handled[cleanTrash] = struct{}{}
		rec := meta.Items[trashPath]
		if rec.PurgeAfter.After(now) {
			continue
		}
		err = p.fs.Remove(ctx, cleanTrash, ports.WriteScopeSystem)
		switch {
		case err == nil:
			delete(meta.Items, trashPath)
			purged = append(purged, trashPath)
			changed = true
		case errors.Is(err, ports.ErrFileNotFound):
			delete(meta.Items, trashPath)
			changed = true
		default:
			return purged, changed, fmt.Errorf("assets pruner: purge %s: %w", trashPath, err)
		}
	}

	// Fallback for trashed asset files visible in ListFiles that lack metadata.
	for _, entry := range entries {
		if !strings.HasPrefix(entry.RelPath, prunerTrashAssetsPrefix) {
			continue
		}
		if _, seen := handled[entry.RelPath]; seen {
			continue
		}
		if entry.ModTime.UTC().Add(p.trashRetention).After(now) {
			continue
		}
		if err := p.fs.Remove(ctx, entry.RelPath, ports.WriteScopeSystem); err != nil && !errors.Is(err, ports.ErrFileNotFound) {
			return purged, changed, fmt.Errorf("assets pruner: purge untracked %s: %w", entry.RelPath, err)
		}
		purged = append(purged, entry.RelPath)
	}

	sort.Strings(purged)
	return purged, changed, nil
}

func (p *Pruner) loadMetadata(ctx context.Context) (prunerMetadata, error) {
	data, err := p.fs.ReadFile(ctx, prunerMetaPath)
	if errors.Is(err, ports.ErrFileNotFound) {
		return prunerMetadata{Version: 1, Items: make(map[string]TrashedAssetRecord)}, nil
	}
	if err != nil {
		return prunerMetadata{}, fmt.Errorf("assets pruner: read metadata: %w", err)
	}
	var meta prunerMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return prunerMetadata{}, fmt.Errorf("assets pruner: parse metadata: %w", err)
	}
	if meta.Items == nil {
		meta.Items = make(map[string]TrashedAssetRecord)
	}
	return meta, nil
}

func (p *Pruner) saveMetadata(ctx context.Context, meta prunerMetadata) error {
	if meta.Version == 0 {
		meta.Version = 1
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("assets pruner: marshal metadata: %w", err)
	}
	if err := p.fs.WriteFileAtomic(ctx, prunerMetaPath, raw, ports.WriteScopeSystem); err != nil {
		return fmt.Errorf("assets pruner: write metadata: %w", err)
	}
	return nil
}

func parseAssetCandidate(relPath string) (Category, bool) {
	if !strings.HasPrefix(relPath, "assets/") {
		return "", false
	}
	rest := strings.TrimPrefix(relPath, "assets/")
	catStr, filePart, ok := strings.Cut(rest, "/")
	if !ok || filePart == "" {
		return "", false
	}
	cat := Category(catStr)
	if _, valid := knownAssetCategories[cat]; !valid {
		return "", false
	}
	return cat, true
}
