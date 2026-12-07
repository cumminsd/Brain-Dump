package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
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

	mu       stdsync.Mutex
	services map[string]*plugins.Service
}

func newPluginDelegate(clock ports.Clock, bus ports.WindowEventBus, logger *slog.Logger) *pluginDelegate {
	if logger == nil {
		logger = slog.Default()
	}
	return &pluginDelegate{
		clock:    clock,
		bus:      bus,
		logger:   logger,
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
		Searcher: mindPluginSearcher{fs: active.FS},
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

// mindPluginSearcher searches notes directly on a specific Mind's MindFS and
// stops scanning once limit matches are collected.
type mindPluginSearcher struct {
	fs ports.MindFS
}

func (m mindPluginSearcher) SearchFTS(ctx context.Context, query string, limit int) ([]plugins.SearchHit, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil, nil
	}
	entries, err := m.fs.ListFiles(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 10
	}
	var hits []plugins.SearchHit
	for _, entry := range entries {
		if strings.HasPrefix(entry.RelPath, ".braindump/") || !strings.HasSuffix(strings.ToLower(entry.RelPath), ".md") {
			continue
		}
		raw, readErr := m.fs.ReadFile(ctx, entry.RelPath)
		if readErr != nil {
			continue
		}
		text := string(raw)
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(strings.ToLower(line), q) {
				hits = append(hits, plugins.SearchHit{
					Path:    entry.RelPath,
					Title:   strings.TrimSuffix(filepath.Base(entry.RelPath), filepath.Ext(entry.RelPath)),
					Snippet: strings.TrimSpace(line),
				})
				break
			}
		}
		if len(hits) >= limit {
			break
		}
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
