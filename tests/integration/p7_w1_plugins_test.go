//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/plugins"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type integPluginSearcher struct{}

func (integPluginSearcher) SearchFTS(_ context.Context, _ string, _ int) ([]plugins.SearchHit, error) {
	return []plugins.SearchHit{{Path: "Notes/Alpha.md", Title: "Alpha", Snippet: "match"}}, nil
}

func wasmSec(id byte, payload ...byte) []byte {
	return append([]byte{id, byte(len(payload))}, payload...)
}

func buildIntegEchoWASM() []byte {
	out := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	out = append(out, wasmSec(0x01, 0x02, 0x60, 0x01, 0x7f, 0x01, 0x7f, 0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7e)...)
	out = append(out, wasmSec(0x03, 0x02, 0x00, 0x01)...)
	out = append(out, wasmSec(0x05, 0x01, 0x00, 0x01)...)
	out = append(out, wasmSec(0x07,
		0x03,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x05, 'a', 'l', 'l', 'o', 'c', 0x00, 0x00,
		0x03, 'r', 'u', 'n', 0x00, 0x01,
	)...)
	out = append(out, wasmSec(0x0a,
		0x02,
		0x05, 0x00, 0x41, 0x80, 0x08, 0x0b,
		0x0c, 0x00, 0x20, 0x00, 0xad, 0x42, 0x20, 0x86, 0x20, 0x01, 0xad, 0x84, 0x0b,
	)...)
	return out
}

func TestPhase7_WASMPluginSandboxLifecycleOnSandboxedMindFS(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	mindFS, err := localfs.NewSandboxedMindFS(filepath.Join(t.TempDir(), "PluginMind"))
	if err != nil {
		t.Fatalf("NewSandboxedMindFS: %v", err)
	}
	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	manifest, _ := json.Marshal(plugins.Manifest{
		ID:           "echo-plugin",
		Name:         "Echo Plugin",
		Version:      "1.0.0",
		Entrypoint:   "plugin.wasm",
		Capabilities: []plugins.Capability{plugins.CapMindRead},
	})
	if err := mindFS.WriteFileAtomic(ctx, ".braindump/plugins/echo-plugin/plugin.json", manifest, ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}
	if err := mindFS.WriteFileAtomic(ctx, ".braindump/plugins/echo-plugin/plugin.wasm", buildIntegEchoWASM(), ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}

	svc, err := plugins.NewService(plugins.Deps{
		MindFS:   mindFS,
		Clock:    clock,
		EventBus: bus,
		Searcher: integPluginSearcher{},
	})
	if err != nil {
		t.Fatalf("plugins.NewService: %v", err)
	}
	defer svc.Close(ctx)

	// Disabled before grant/enable.
	if _, err := svc.InvokePlugin(ctx, "echo-plugin", "run", "hi"); !errors.Is(err, plugins.ErrPluginDisabled) {
		t.Fatalf("expected ErrPluginDisabled before grant, got %v", err)
	}

	if err := svc.GrantCapabilities(ctx, "echo-plugin", []plugins.Capability{plugins.CapMindRead}); err != nil {
		t.Fatalf("GrantCapabilities: %v", err)
	}
	if err := svc.SetPluginEnabled(ctx, "echo-plugin", true); err != nil {
		t.Fatalf("SetPluginEnabled: %v", err)
	}

	res, err := svc.InvokePlugin(ctx, "echo-plugin", "run", "hello-wazero")
	if err != nil {
		t.Fatalf("InvokePlugin: %v", err)
	}
	if res.Output != "hello-wazero" {
		t.Fatalf("expected echoed output 'hello-wazero', got %q", res.Output)
	}
}
