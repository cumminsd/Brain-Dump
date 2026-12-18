package bootstrap

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	stdsync "sync"
	"time"

	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
)

const (
	defaultAssetPruneInterval       = 5 * time.Minute
	maxLocalImportFileBytes   int64 = 100 << 20 // 100 MiB
)

// assetDelegate owns attachment routing, dirty-buffer tracking, and orphan asset pruning.
type assetDelegate struct {
	clock    ports.Clock
	bus      ports.WindowEventBus
	logger   *slog.Logger
	search   *searchDelegate
	recorder assets.ActiveRecordingProvider

	dirtyMu      stdsync.RWMutex
	dirtyBuffers map[string]map[string]string

	prunerMu     stdsync.Mutex
	pruner       *assets.Pruner
	prunerMindID string
	prunerCancel context.CancelFunc
	prunerWg     stdsync.WaitGroup
}

func newAssetDelegate(
	clock ports.Clock,
	bus ports.WindowEventBus,
	logger *slog.Logger,
	search *searchDelegate,
	recorder assets.ActiveRecordingProvider,
) *assetDelegate {
	if logger == nil {
		logger = slog.Default()
	}
	return &assetDelegate{
		clock:        clock,
		bus:          bus,
		logger:       logger,
		search:       search,
		recorder:     recorder,
		dirtyBuffers: make(map[string]map[string]string),
	}
}

func (d *assetDelegate) importAsset(ctx context.Context, active *mind.Mind, filename, base64Data string) (ImportedAssetDTO, error) {
	raw, err := base64.StdEncoding.DecodeString(base64Data)
	if err != nil {
		return ImportedAssetDTO{}, fmt.Errorf("invalid base64 asset data: %w", err)
	}
	router, err := assets.NewRouter(active.FS, d.clock)
	if err != nil {
		return ImportedAssetDTO{}, err
	}
	res, err := router.Route(ctx, filename, raw)
	if err != nil {
		d.logger.Error("import asset failed", "mindId", active.Manifest.MindID, "filename", filename, "error", err)
		return ImportedAssetDTO{}, err
	}
	return ImportedAssetDTO{
		RelPath:       res.RelPath,
		Category:      string(res.Category),
		Created:       res.Created,
		LinkMarkdown:  res.LinkMarkdown,
		EmbedMarkdown: res.EmbedMarkdown,
	}, nil
}

func (d *assetDelegate) importLocalFiles(ctx context.Context, active *mind.Mind, paths []string) ([]ImportedAssetDTO, error) {
	router, err := assets.NewRouter(active.FS, d.clock)
	if err != nil {
		return nil, err
	}
	results := make([]ImportedAssetDTO, 0, len(paths))
	for _, localPath := range paths {
		info, statErr := os.Lstat(localPath)
		if statErr != nil {
			d.logger.Error("import local file stat failed", "mindId", active.Manifest.MindID, "path", filepath.Base(localPath), "error", statErr)
			return nil, fmt.Errorf("stat dropped file %s: %w", filepath.Base(localPath), statErr)
		}
		if !info.Mode().IsRegular() {
			err := fmt.Errorf("dropped path %s is not a regular file", filepath.Base(localPath))
			d.logger.Error("import local file rejected non-regular file", "mindId", active.Manifest.MindID, "path", filepath.Base(localPath), "error", err)
			return nil, err
		}
		if info.Size() > maxLocalImportFileBytes {
			err := fmt.Errorf("dropped file %s exceeds max size of %d bytes", filepath.Base(localPath), maxLocalImportFileBytes)
			d.logger.Error("import local file rejected oversized file", "mindId", active.Manifest.MindID, "path", filepath.Base(localPath), "sizeBytes", info.Size(), "error", err)
			return nil, err
		}
		raw, err := os.ReadFile(localPath)
		if err != nil {
			d.logger.Error("import local file read failed", "mindId", active.Manifest.MindID, "path", filepath.Base(localPath), "error", err)
			return nil, fmt.Errorf("read dropped file %s: %w", filepath.Base(localPath), err)
		}
		res, err := router.Route(ctx, filepath.Base(localPath), raw)
		if err != nil {
			d.logger.Error("import local file route failed", "mindId", active.Manifest.MindID, "path", filepath.Base(localPath), "error", err)
			return nil, err
		}
		results = append(results, ImportedAssetDTO{
			RelPath:       res.RelPath,
			Category:      string(res.Category),
			Created:       res.Created,
			LinkMarkdown:  res.LinkMarkdown,
			EmbedMarkdown: res.EmbedMarkdown,
		})
	}
	return results, nil
}

func (d *assetDelegate) readAssetBase64(ctx context.Context, active *mind.Mind, relPath string) (string, error) {
	trimmed := strings.TrimSpace(strings.ReplaceAll(relPath, "\\", "/"))
	clean := path.Clean(strings.TrimPrefix(trimmed, "/"))
	if clean == "." || clean == "" || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", ports.ErrPathOutsideMind
	}
	if !strings.HasPrefix(clean, "assets/") {
		return "", errors.New("only assets/ files may be read via ReadAssetBase64")
	}
	raw, err := active.FS.ReadFile(ctx, clean)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

func (d *assetDelegate) setDirtyBuffer(mindID, cleanRelPath, content string, dirty bool) {
	d.dirtyMu.Lock()
	defer d.dirtyMu.Unlock()
	if d.dirtyBuffers == nil {
		d.dirtyBuffers = make(map[string]map[string]string)
	}
	if !dirty {
		if perMind, ok := d.dirtyBuffers[mindID]; ok {
			delete(perMind, cleanRelPath)
			if len(perMind) == 0 {
				delete(d.dirtyBuffers, mindID)
			}
		}
		return
	}
	perMind, ok := d.dirtyBuffers[mindID]
	if !ok {
		perMind = make(map[string]string)
		d.dirtyBuffers[mindID] = perMind
	}
	perMind[cleanRelPath] = content
}

func (d *assetDelegate) dirtyBuffersForMind(mindID string) []assets.DirtyBuffer {
	d.dirtyMu.RLock()
	perMind := d.dirtyBuffers[mindID]
	if len(perMind) == 0 {
		d.dirtyMu.RUnlock()
		return nil
	}
	paths := make([]string, 0, len(perMind))
	for p := range perMind {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := make([]assets.DirtyBuffer, 0, len(paths))
	for _, p := range paths {
		out = append(out, assets.DirtyBuffer{
			RelPath: p,
			Content: perMind[p],
		})
	}
	d.dirtyMu.RUnlock()
	return out
}

func (d *assetDelegate) syncPruner(active *mind.Mind, buffers assets.ActiveBufferProvider) {
	if active == nil {
		d.stopPruner()
		return
	}
	d.prunerMu.Lock()
	if d.prunerMindID == active.Manifest.MindID && d.prunerCancel != nil {
		d.prunerMu.Unlock()
		return
	}
	d.prunerMu.Unlock()

	idx, idxErr := d.search.ensureIndexer(context.Background(), active)
	if idxErr != nil {
		d.logger.Warn("asset pruner indexer unavailable; falling back to markdown scan", "mindId", active.Manifest.MindID, "error", idxErr)
	}
	var assetQuerier assets.AssetIndexQuerier
	if idx != nil {
		assetQuerier = idx
	}

	d.prunerMu.Lock()
	if d.prunerMindID == active.Manifest.MindID && d.prunerCancel != nil {
		d.prunerMu.Unlock()
		return
	}
	prevCancel := d.prunerCancel
	d.prunerCancel = nil
	d.pruner = nil
	d.prunerMindID = ""

	pruner, err := assets.NewPruner(assets.PrunerDeps{
		FS:           active.FS,
		Clock:        d.clock,
		Buffers:      buffers,
		Recorder:     d.recorder,
		EventBus:     d.bus,
		IndexQuerier: assetQuerier,
		Logger:       d.logger,
	})
	if err != nil {
		d.prunerMu.Unlock()
		if prevCancel != nil {
			prevCancel()
		}
		d.logger.Warn("failed to initialize asset pruner", "mindId", active.Manifest.MindID, "error", err)
		return
	}
	prunerCtx, cancel := context.WithCancel(context.Background())
	d.pruner = pruner
	d.prunerMindID = active.Manifest.MindID
	d.prunerCancel = cancel
	d.prunerMu.Unlock()

	if prevCancel != nil {
		prevCancel()
		d.prunerWg.Wait()
	}

	d.prunerWg.Add(1)
	go func() {
		defer d.prunerWg.Done()
		if runErr := pruner.StartScheduler(prunerCtx, defaultAssetPruneInterval); runErr != nil {
			d.logger.Warn("asset pruner scheduler exited with error", "error", runErr)
		}
	}()
}

func (d *assetDelegate) pausePruner() {
	d.prunerMu.Lock()
	p := d.pruner
	d.prunerMu.Unlock()
	if p != nil {
		p.Pause()
	}
}

func (d *assetDelegate) resumePruner() {
	d.prunerMu.Lock()
	p := d.pruner
	d.prunerMu.Unlock()
	if p != nil {
		p.Resume()
	}
}

func (d *assetDelegate) stopPruner() {
	d.prunerMu.Lock()
	cancel := d.prunerCancel
	d.prunerCancel = nil
	d.pruner = nil
	d.prunerMindID = ""
	d.prunerMu.Unlock()
	if cancel != nil {
		cancel()
	}
	d.prunerWg.Wait()
}

func (d *assetDelegate) pruneNow(ctx context.Context, active *mind.Mind, buffers assets.ActiveBufferProvider) (assets.PruneResult, error) {
	d.syncPruner(active, buffers)
	d.prunerMu.Lock()
	pruner := d.pruner
	d.prunerMu.Unlock()
	if pruner == nil {
		return assets.PruneResult{}, errors.New("asset pruner is not initialized")
	}
	return pruner.PruneOnce(ctx)
}
