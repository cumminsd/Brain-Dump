//go:build perf

package perf_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/darin/braindump/internal/plugins"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type benchPluginSearcher struct{}

func (benchPluginSearcher) SearchFTS(_ context.Context, _ string, _ int) ([]plugins.SearchHit, error) {
	return nil, nil
}

func benchWasmSec(id byte, payload ...byte) []byte {
	return append([]byte{id, byte(len(payload))}, payload...)
}

func buildBenchEchoWASM() []byte {
	out := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	out = append(out, benchWasmSec(0x01, 0x02, 0x60, 0x01, 0x7f, 0x01, 0x7f, 0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7e)...)
	out = append(out, benchWasmSec(0x03, 0x02, 0x00, 0x01)...)
	out = append(out, benchWasmSec(0x05, 0x01, 0x00, 0x01)...)
	out = append(out, benchWasmSec(0x07,
		0x03,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x05, 'a', 'l', 'l', 'o', 'c', 0x00, 0x00,
		0x03, 'r', 'u', 'n', 0x00, 0x01,
	)...)
	out = append(out, benchWasmSec(0x0a,
		0x02,
		0x05, 0x00, 0x41, 0x80, 0x08, 0x0b,
		0x0c, 0x00, 0x20, 0x00, 0xad, 0x42, 0x20, 0x86, 0x20, 0x01, 0xad, 0x84, 0x0b,
	)...)
	return out
}

func BenchmarkPhase7_InvokeWASMPlugin(b *testing.B) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	manifest, _ := json.Marshal(plugins.Manifest{
		ID:         "echo-bench",
		Name:       "Echo Bench",
		Version:    "1.0.0",
		Entrypoint: "plugin.wasm",
	})
	if err := fs.WriteFileAtomic(ctx, ".braindump/plugins/echo-bench/plugin.json", manifest, ports.WriteScopeSystem); err != nil {
		b.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, ".braindump/plugins/echo-bench/plugin.wasm", buildBenchEchoWASM(), ports.WriteScopeSystem); err != nil {
		b.Fatal(err)
	}

	svc, err := plugins.NewService(plugins.Deps{
		MindFS: fs, Clock: clock, EventBus: bus, Searcher: benchPluginSearcher{},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer svc.Close(ctx)

	if err := svc.GrantCapabilities(ctx, "echo-bench", nil); err != nil {
		b.Fatal(err)
	}
	if err := svc.SetPluginEnabled(ctx, "echo-bench", true); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.InvokePlugin(ctx, "echo-bench", "run", "bench"); err != nil {
			b.Fatal(err)
		}
	}
}
