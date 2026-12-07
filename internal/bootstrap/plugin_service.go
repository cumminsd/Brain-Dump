package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	stdsync "sync"

	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/plugins"
	"github.com/darin/braindump/internal/ports"
)

// pluginDelegate owns per-Mind WASM plugin runtimes and lifecycle.
type pluginDelegate struct {
	clock  ports.Clock
	bus    ports.WindowEventBus
	logger *slog.Logger
	search *searchDelegate

	mu       stdsync.Mutex
	services map[string]*plugins.Service
}

func newPluginDelegate(clock ports.Clock, bus ports.WindowEventBus, logger *slog.Logger, search *searchDelegate) *pluginDelegate {
	if logger == nil {
		logger = slog.Default()
	}
	return &pluginDelegate{
		clock:    clock,
		bus:      bus,
		logger:   logger,
		search:   search,
		services: make(map[string]*plugins.Service),
	}
}

func (d *pluginDelegate) serviceForMind(active *mind.Mind) (*plugins.Service, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.services == nil {
		d.services = make(map[string]*plugins.Service)
	}
	if cached := d.services[active.Manifest.MindID]; cached != nil {
		return cached, nil
	}

	svc, err := plugins.NewService(plugins.Deps{
		MindFS:   active.FS,
		Clock:    d.clock,
		EventBus: d.bus,
		Searcher: mindPluginSearcher{mind: active, search: d.search},
		Logger:   d.logger,
	})
	if err != nil {
		return nil, err
	}
	d.services[active.Manifest.MindID] = svc
	return svc, nil
}

func (d *pluginDelegate) closeAll(ctx context.Context) []error {
	d.mu.Lock()
	services := d.services
	d.services = nil
	d.mu.Unlock()

	var errs []error
	for mindID, pSvc := range services {
		if err := pSvc.Close(ctx); err != nil {
			errs = append(errs, fmt.Errorf("close plugin service %s: %w", mindID, err))
		}
	}
	return errs
}

// mindPluginSearcher routes plugin search queries through the Mind's SQLite FTS5 index.
type mindPluginSearcher struct {
	mind   *mind.Mind
	search *searchDelegate
}

func (m mindPluginSearcher) SearchFTS(ctx context.Context, query string, limit int) ([]plugins.SearchHit, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	if m.mind == nil || m.search == nil {
		return nil, fmt.Errorf("plugin search index unavailable")
	}
	if limit <= 0 {
		limit = 10
	}
	idx, err := m.search.ensureIndexer(ctx, m.mind)
	if err != nil {
		return nil, err
	}
	if _, indexErr := idx.IndexAll(ctx); indexErr != nil {
		m.search.logger.Warn("plugin search index refresh failed", "error", indexErr)
	}
	ftsHits, err := idx.SearchFTS(ctx, q, limit)
	if err != nil {
		return nil, err
	}
	hits := make([]plugins.SearchHit, 0, len(ftsHits))
	for _, h := range ftsHits {
		hits = append(hits, plugins.SearchHit{
			Path:    h.Path,
			Title:   h.Title,
			Snippet: h.Snippet,
		})
	}
	return hits, nil
}

func (s *WorkspaceService) activePluginService(ctx context.Context) (*mind.Mind, *plugins.Service, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return nil, nil, err
	}
	svc, err := s.plugins.serviceForMind(active)
	if err != nil {
		return active, nil, err
	}
	return active, svc, nil
}

// ListPlugins returns all installed Mind plugins and their capability grants.
func (s *WorkspaceService) ListPlugins(ctx context.Context) ([]plugins.PluginSummary, error) {
	active, svc, err := s.activePluginService(ctx)
	if err != nil {
		s.logger.Error("list plugins failed", "error", err)
		return nil, err
	}
	list, err := svc.ListPlugins(ctx)
	if err != nil {
		s.logger.Error("list plugins failed", "mindId", active.Manifest.MindID, "error", err)
		return nil, err
	}
	return list, nil
}

// SetPluginEnabled enables or disables a Mind plugin.
func (s *WorkspaceService) SetPluginEnabled(ctx context.Context, pluginID string, enabled bool) error {
	active, svc, err := s.activePluginService(ctx)
	if err != nil {
		s.logger.Error("set plugin enabled failed", "pluginId", pluginID, "enabled", enabled, "error", err)
		return err
	}
	if err := svc.SetPluginEnabled(ctx, pluginID, enabled); err != nil {
		s.logger.Error("set plugin enabled failed", "mindId", active.Manifest.MindID, "pluginId", pluginID, "enabled", enabled, "error", err)
		return err
	}
	s.logger.Info("updated plugin enabled state", "mindId", active.Manifest.MindID, "pluginId", pluginID, "enabled", enabled)
	return nil
}

// GrantPluginCapabilities saves user-approved capabilities for a Mind plugin.
func (s *WorkspaceService) GrantPluginCapabilities(ctx context.Context, pluginID string, capabilities []plugins.Capability) error {
	active, svc, err := s.activePluginService(ctx)
	if err != nil {
		s.logger.Error("grant plugin capabilities failed", "pluginId", pluginID, "error", err)
		return err
	}
	if err := svc.GrantCapabilities(ctx, pluginID, capabilities); err != nil {
		s.logger.Error("grant plugin capabilities failed", "mindId", active.Manifest.MindID, "pluginId", pluginID, "error", err)
		return err
	}
	s.logger.Info("updated plugin capabilities", "mindId", active.Manifest.MindID, "pluginId", pluginID, "capabilities", capabilities)
	return nil
}

// InvokePlugin executes an exported function on an enabled WASM plugin.
func (s *WorkspaceService) InvokePlugin(ctx context.Context, pluginID, fnName, payload string) (plugins.InvokeResult, error) {
	started := s.clock.Now()
	active, svc, err := s.activePluginService(ctx)
	if err != nil {
		s.logger.Error("invoke plugin failed", "pluginId", pluginID, "function", fnName, "payloadBytes", len(payload), "error", err)
		return plugins.InvokeResult{}, err
	}
	res, err := svc.InvokePlugin(ctx, pluginID, fnName, payload)
	if err != nil {
		s.logger.Error("invoke plugin failed",
			"mindId", active.Manifest.MindID,
			"pluginId", pluginID,
			"function", fnName,
			"payloadBytes", len(payload),
			"durationMs", s.clock.Now().Sub(started).Milliseconds(),
			"error", err,
		)
		return plugins.InvokeResult{}, err
	}
	s.logger.Info("invoked plugin",
		"mindId", active.Manifest.MindID,
		"pluginId", pluginID,
		"function", fnName,
		"payloadBytes", len(payload),
		"outputBytes", len(res.Output),
		"durationMs", res.DurationMs,
	)
	return res, nil
}
