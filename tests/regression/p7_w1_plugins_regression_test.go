//go:build regression

package regression_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/darin/braindump/internal/plugins"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type regPluginSearcher struct{}

func (regPluginSearcher) SearchFTS(_ context.Context, _ string, _ int) ([]plugins.SearchHit, error) {
	return nil, nil
}

func buildRegInfiniteLoopWASM() []byte {
	return []byte{
		0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00,
		0x01, 0x0b, 0x02,
		0x60, 0x01, 0x7f, 0x01, 0x7f,
		0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7e,
		0x03, 0x03, 0x02, 0x00, 0x01,
		0x05, 0x03, 0x01, 0x00, 0x01,
		0x07, 0x17, 0x03,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x05, 'a', 'l', 'l', 'o', 'c', 0x00, 0x00,
		0x03, 'r', 'u', 'n', 0x00, 0x01,
		0x0a, 0x11, 0x02,
		0x05, 0x00, 0x41, 0x80, 0x08, 0x0b,
		0x09, 0x00, 0x03, 0x40, 0x0c, 0x00, 0x0b, 0x42, 0x00, 0x0b,
	}
}

func TestPhase7_Regression_DigestTamperTimeoutAndInvalidCapability(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	manifest, _ := json.Marshal(plugins.Manifest{
		ID:         "looper",
		Name:       "Looper",
		Version:    "1.0.0",
		Entrypoint: "plugin.wasm",
	})
	if err := fs.WriteFileAtomic(ctx, ".braindump/plugins/looper/plugin.json", manifest, ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}
	wasm := buildRegInfiniteLoopWASM()
	if err := fs.WriteFileAtomic(ctx, ".braindump/plugins/looper/plugin.wasm", wasm, ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}

	svc, err := plugins.NewService(plugins.Deps{
		MindFS:           fs,
		Clock:            clock,
		EventBus:         bus,
		Searcher:         regPluginSearcher{},
		ExecutionTimeout: 40 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(ctx)

	if err := svc.GrantCapabilities(ctx, "looper", []plugins.Capability{"system:root"}); !errors.Is(err, plugins.ErrInvalidCapability) {
		t.Fatalf("expected ErrInvalidCapability, got %v", err)
	}
	if err := svc.GrantCapabilities(ctx, "looper", nil); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetPluginEnabled(ctx, "looper", true); err != nil {
		t.Fatal(err)
	}

	// Infinite loop must be interrupted by timeout.
	if _, err := svc.InvokePlugin(ctx, "looper", "run", "test"); !errors.Is(err, plugins.ErrWASMExecutionFailed) {
		t.Fatalf("expected ErrWASMExecutionFailed on timeout, got %v", err)
	}

	// Mutating WASM binary after grant must fail with ErrDigestMismatch.
	wasm[len(wasm)-1] ^= 0x01
	if err := fs.WriteFileAtomic(ctx, ".braindump/plugins/looper/plugin.wasm", wasm, ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InvokePlugin(ctx, "looper", "run", "test"); !errors.Is(err, plugins.ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch after wasm tamper, got %v", err)
	}
}
