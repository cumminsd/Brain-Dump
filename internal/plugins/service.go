package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"

	"github.com/darin/braindump/internal/ports"
)

const (
	pluginsDir        = ".braindump/plugins"
	grantsFile        = ".braindump/plugins/grants.json"
	maxWASMFileBytes  = 10 << 20 // 10 MiB
	maxConcurrentWASM = 8
)

var pluginIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Service discovers Mind-scoped WASM plugins, manages user capability grants,
// and executes plugin functions inside the wazero sandbox.
type Service struct {
	mu       sync.RWMutex
	fs       ports.MindFS
	clock    ports.Clock
	bus      ports.WindowEventBus
	searcher Searcher
	logger   *slog.Logger
	timeout  time.Duration
	cache    wazero.CompilationCache
	sem      chan struct{}
}

// NewService constructs a plugin Service, failing fast on nil dependencies.
func NewService(deps Deps) (*Service, error) {
	if deps.MindFS == nil {
		return nil, ErrNilMindFS
	}
	if deps.Clock == nil {
		return nil, ErrNilClock
	}
	if deps.EventBus == nil {
		return nil, ErrNilEventBus
	}
	if deps.Searcher == nil {
		return nil, ErrNilSearcher
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	timeout := deps.ExecutionTimeout
	if timeout <= 0 {
		timeout = defaultExecutionTimeout
	}
	cache := wazero.NewCompilationCache()
	logger.Info("initialized plugin sandbox",
		"executionTimeoutMs", timeout.Milliseconds(),
		"memoryLimitPages", defaultPluginMemoryPages,
		"searchLimit", defaultPluginSearchLimit,
	)
	return &Service{
		fs:       deps.MindFS,
		clock:    deps.Clock,
		bus:      deps.EventBus,
		searcher: deps.Searcher,
		logger:   logger,
		timeout:  timeout,
		cache:    cache,
		sem:      make(chan struct{}, maxConcurrentWASM),
	}, nil
}

// Close releases the shared wazero compilation cache.
func (s *Service) Close(ctx context.Context) error {
	if s == nil || s.cache == nil {
		return nil
	}
	return s.cache.Close(ctx)
}

// ListPlugins discovers all plugin.json manifests under .braindump/plugins/ and merges them with saved grants.
func (s *Service) ListPlugins(ctx context.Context) ([]PluginSummary, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	manifests, err := s.discoverManifests(ctx)
	if err != nil {
		return nil, err
	}
	grants, err := s.loadGrants(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]PluginSummary, 0, len(manifests))
	for _, m := range manifests {
		g := grants[m.ID]
		out = append(out, PluginSummary{
			ID:                    m.ID,
			Name:                  m.Name,
			Version:               m.Version,
			Description:           m.Description,
			Enabled:               g.Enabled,
			RequestedCapabilities: append([]Capability(nil), m.Capabilities...),
			GrantedCapabilities:   append([]Capability(nil), g.GrantedCapabilities...),
		})
	}
	return out, nil
}

// GrantCapabilities updates the user-approved capability subset for pluginID and pins the .wasm SHA-256 digest.
func (s *Service) GrantCapabilities(ctx context.Context, pluginID string, caps []Capability) error {
	cleanID, err := validatePluginID(pluginID)
	if err != nil {
		return err
	}
	for _, c := range caps {
		if !AllCapabilities[c] {
			return fmt.Errorf("%w: %q", ErrInvalidCapability, c)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	manifest, err := s.loadManifest(ctx, cleanID)
	if err != nil {
		return err
	}
	allowed := make(map[Capability]bool, len(manifest.Capabilities))
	for _, c := range manifest.Capabilities {
		allowed[c] = true
	}
	seen := make(map[Capability]bool, len(caps))
	deduped := make([]Capability, 0, len(caps))
	for _, c := range caps {
		if !allowed[c] {
			return fmt.Errorf("%w: capability %q not declared in plugin manifest", ErrInvalidCapability, c)
		}
		if !seen[c] {
			seen[c] = true
			deduped = append(deduped, c)
		}
	}
	_, digest, err := s.readWASMAndDigest(ctx, cleanID, manifest.Entrypoint)
	if err != nil {
		return err
	}
	grants, err := s.loadGrants(ctx)
	if err != nil {
		return err
	}
	entry := grants[cleanID]
	entry.GrantedCapabilities = deduped
	entry.EntrypointSHA256 = digest
	grants[cleanID] = entry
	return s.saveGrants(ctx, grants)
}

// SetPluginEnabled enables or disables pluginID and pins the .wasm SHA-256 digest when enabling.
func (s *Service) SetPluginEnabled(ctx context.Context, pluginID string, enabled bool) error {
	cleanID, err := validatePluginID(pluginID)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	manifest, err := s.loadManifest(ctx, cleanID)
	if err != nil {
		return err
	}
	grants, err := s.loadGrants(ctx)
	if err != nil {
		return err
	}
	entry := grants[cleanID]
	entry.Enabled = enabled
	if enabled {
		_, digest, err := s.readWASMAndDigest(ctx, cleanID, manifest.Entrypoint)
		if err != nil {
			return err
		}
		entry.EntrypointSHA256 = digest
	}
	grants[cleanID] = entry
	return s.saveGrants(ctx, grants)
}

// InvokePlugin executes fnName in the sandboxed WASM module for pluginID.
func (s *Service) InvokePlugin(ctx context.Context, pluginID, fnName, payload string) (InvokeResult, error) {
	cleanID, err := validatePluginID(pluginID)
	if err != nil {
		return InvokeResult{}, err
	}
	fn := strings.TrimSpace(fnName)
	if fn == "" {
		return InvokeResult{}, fmt.Errorf("%w: function name is required", ErrWASMExecutionFailed)
	}

	manifest, grant, err := s.loadManifestAndGrant(ctx, cleanID)
	if err != nil {
		return InvokeResult{}, err
	}
	if !grant.Enabled {
		return InvokeResult{}, fmt.Errorf("%w: %s", ErrPluginDisabled, cleanID)
	}

	wasmBytes, digest, err := s.readWASMAndDigest(ctx, cleanID, manifest.Entrypoint)
	if err != nil {
		return InvokeResult{}, err
	}
	if grant.EntrypointSHA256 != "" && grant.EntrypointSHA256 != digest {
		s.logger.Warn("plugin wasm digest mismatch", "pluginId", cleanID, "expected", grant.EntrypointSHA256, "actual", digest)
		return InvokeResult{}, fmt.Errorf("%w: %s", ErrDigestMismatch, cleanID)
	}

	grantedSet := make(map[Capability]bool, len(grant.GrantedCapabilities))
	for _, c := range grant.GrantedCapabilities {
		grantedSet[c] = true
	}

	if s.sem != nil {
		select {
		case s.sem <- struct{}{}:
			defer func() { <-s.sem }()
		case <-ctx.Done():
			return InvokeResult{}, ctx.Err()
		}
	}

	started := s.clock.Now()
	out, err := invokeWASM(ctx, s.cache, wasmBytes, fn, payload, s.timeout, &sandboxContext{
		pluginID: cleanID,
		granted:  grantedSet,
		fs:       s.fs,
		bus:      s.bus,
		searcher: s.searcher,
		clock:    s.clock,
		logger:   s.logger,
	})
	if err != nil {
		return InvokeResult{}, err
	}

	return InvokeResult{
		PluginID:   cleanID,
		Function:   fn,
		Output:     out,
		DurationMs: s.clock.Now().Sub(started).Milliseconds(),
	}, nil
}

func (s *Service) loadManifestAndGrant(ctx context.Context, cleanID string) (Manifest, PluginGrantState, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	manifest, err := s.loadManifest(ctx, cleanID)
	if err != nil {
		return Manifest{}, PluginGrantState{}, err
	}
	grants, err := s.loadGrants(ctx)
	if err != nil {
		return Manifest{}, PluginGrantState{}, err
	}
	return manifest, grants[cleanID], nil
}

func (s *Service) readWASMAndDigest(ctx context.Context, pluginID, entrypoint string) ([]byte, string, error) {
	wasmPath := path.Join(pluginsDir, pluginID, entrypoint)
	rc, err := s.fs.OpenReader(ctx, wasmPath)
	if err != nil {
		return nil, "", fmt.Errorf("%w: open entrypoint %s: %v", ErrWASMExecutionFailed, wasmPath, err)
	}
	defer rc.Close()

	wasmBytes, err := io.ReadAll(io.LimitReader(rc, maxWASMFileBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("%w: read entrypoint %s: %v", ErrWASMExecutionFailed, wasmPath, err)
	}
	if len(wasmBytes) > maxWASMFileBytes {
		return nil, "", fmt.Errorf("%w: entrypoint %s exceeds %d bytes", ErrWASMExecutionFailed, wasmPath, maxWASMFileBytes)
	}
	sum := sha256.Sum256(wasmBytes)
	return wasmBytes, hex.EncodeToString(sum[:]), nil
}

func (s *Service) discoverManifests(ctx context.Context) ([]Manifest, error) {
	entries, err := s.fs.ListFiles(ctx)
	if err != nil {
		return nil, err
	}
	var manifests []Manifest
	for _, e := range entries {
		if !strings.HasPrefix(e.RelPath, pluginsDir+"/") || path.Base(e.RelPath) != "plugin.json" {
			continue
		}
		pluginID := path.Base(path.Dir(e.RelPath))
		m, err := s.loadManifest(ctx, pluginID)
		if err != nil {
			return nil, err
		}
		manifests = append(manifests, m)
	}
	sort.Slice(manifests, func(i, j int) bool {
		return manifests[i].ID < manifests[j].ID
	})
	return manifests, nil
}

func (s *Service) loadManifest(ctx context.Context, pluginID string) (Manifest, error) {
	manifestPath := path.Join(pluginsDir, pluginID, "plugin.json")
	raw, err := s.fs.ReadFile(ctx, manifestPath)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			return Manifest{}, fmt.Errorf("%w: %s", ErrPluginNotFound, pluginID)
		}
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("%w: %s: %v", ErrInvalidManifest, manifestPath, err)
	}
	if err := validateManifest(m, pluginID); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func validateManifest(m Manifest, expectedID string) error {
	if _, err := validatePluginID(m.ID); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	if expectedID != "" && m.ID != expectedID {
		return fmt.Errorf("%w: manifest id %q does not match directory %q", ErrInvalidManifest, m.ID, expectedID)
	}
	if strings.TrimSpace(m.Name) == "" || strings.TrimSpace(m.Version) == "" {
		return fmt.Errorf("%w: name and version are required", ErrInvalidManifest)
	}
	entry := path.Clean(strings.TrimSpace(m.Entrypoint))
	if entry == "." || entry == "" || strings.Contains(m.Entrypoint, `\`) || strings.Contains(entry, "..") || strings.HasPrefix(entry, "/") || !strings.HasSuffix(strings.ToLower(entry), ".wasm") {
		return fmt.Errorf("%w: invalid .wasm entrypoint %q", ErrInvalidManifest, m.Entrypoint)
	}
	for _, c := range m.Capabilities {
		if !AllCapabilities[c] {
			return fmt.Errorf("%w: %q", ErrInvalidCapability, c)
		}
	}
	return nil
}

func validatePluginID(id string) (string, error) {
	clean := strings.TrimSpace(id)
	if !pluginIDPattern.MatchString(clean) {
		return "", fmt.Errorf("%w: invalid plugin id %q", ErrInvalidManifest, id)
	}
	return clean, nil
}

func (s *Service) loadGrants(ctx context.Context) (map[string]PluginGrantState, error) {
	raw, err := s.fs.ReadFile(ctx, grantsFile)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			return make(map[string]PluginGrantState), nil
		}
		return nil, err
	}
	var grants map[string]PluginGrantState
	if err := json.Unmarshal(raw, &grants); err != nil {
		return nil, fmt.Errorf("decode %s: %w", grantsFile, err)
	}
	if grants == nil {
		grants = make(map[string]PluginGrantState)
	}
	return grants, nil
}

func (s *Service) saveGrants(ctx context.Context, grants map[string]PluginGrantState) error {
	raw, err := json.MarshalIndent(grants, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return s.fs.WriteFileAtomic(ctx, grantsFile, raw, ports.WriteScopeSystem)
}
