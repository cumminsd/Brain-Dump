package plugins

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/darin/braindump/internal/ports"
)

// Capability identifies a fine-grained host permission a WASM plugin may request.
type Capability string

const (
	CapMindRead   Capability = "mind:read"
	CapMindWrite  Capability = "mind:write"
	CapSearchFTS  Capability = "search:fts"
	CapEventsEmit Capability = "events:emit"
)

// AllCapabilities enumerates the supported plugin capability strings.
var AllCapabilities = map[Capability]bool{
	CapMindRead:   true,
	CapMindWrite:  true,
	CapSearchFTS:  true,
	CapEventsEmit: true,
}

var (
	ErrNilMindFS           = errors.New("plugins: MindFS dependency is required")
	ErrNilClock            = errors.New("plugins: Clock dependency is required")
	ErrNilEventBus         = errors.New("plugins: WindowEventBus dependency is required")
	ErrNilSearcher         = errors.New("plugins: Searcher dependency is required")
	ErrInvalidManifest     = errors.New("plugins: invalid plugin.json manifest")
	ErrInvalidCapability   = errors.New("plugins: unsupported capability")
	ErrCapabilityDenied    = errors.New("plugins: capability not granted")
	ErrPluginNotFound      = errors.New("plugins: plugin not found")
	ErrPluginDisabled      = errors.New("plugins: plugin is disabled")
	ErrDigestMismatch      = errors.New("plugins: wasm binary digest changed since capability grant")
	ErrWASMExecutionFailed = errors.New("plugins: wasm execution failed")
)

// Manifest describes a Mind-scoped WASM plugin loaded from .braindump/plugins/<id>/plugin.json.
type Manifest struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Version      string       `json:"version"`
	Description  string       `json:"description,omitempty"`
	Entrypoint   string       `json:"entrypoint"`
	Capabilities []Capability `json:"capabilities,omitempty"`
}

// PluginGrantState persists user-approved capabilities and enabled state in .braindump/plugins/grants.json.
type PluginGrantState struct {
	Enabled             bool         `json:"enabled"`
	GrantedCapabilities []Capability `json:"grantedCapabilities"`
	EntrypointSHA256    string       `json:"entrypointSha256,omitempty"`
}

// PluginSummary is the UI-facing representation of an installed Mind plugin.
type PluginSummary struct {
	ID                    string       `json:"id"`
	Name                  string       `json:"name"`
	Version               string       `json:"version"`
	Description           string       `json:"description,omitempty"`
	Enabled               bool         `json:"enabled"`
	RequestedCapabilities []Capability `json:"requestedCapabilities"`
	GrantedCapabilities   []Capability `json:"grantedCapabilities"`
}

// InvokeResult holds the output and timing of a sandboxed WASM plugin invocation.
type InvokeResult struct {
	PluginID   string `json:"pluginId"`
	Function   string `json:"function"`
	Output     string `json:"output"`
	DurationMs int64  `json:"durationMs"`
}

// SearchHit is the JSON-serializable search result exposed to search:fts-capable plugins.
type SearchHit struct {
	Path    string `json:"path"`
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
}

// Searcher abstracts Mind FTS5 search for plugins.
type Searcher interface {
	SearchFTS(ctx context.Context, query string, limit int) ([]SearchHit, error)
}

// Deps holds explicit dependencies injected into plugins.Service.
type Deps struct {
	MindFS           ports.MindFS
	Clock            ports.Clock
	EventBus         ports.WindowEventBus
	Searcher         Searcher
	Logger           *slog.Logger
	ExecutionTimeout time.Duration
}
