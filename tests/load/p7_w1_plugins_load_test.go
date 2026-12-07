//go:build load

package load_test

import (
	"context"
	"encoding/json"
	"fmt"
	stdsync "sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/plugins"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type loadPluginSearcher struct{}

func (loadPluginSearcher) SearchFTS(_ context.Context, _ string, _ int) ([]plugins.SearchHit, error) {
	return nil, nil
}

func loadWasmSec(id byte, payload ...byte) []byte {
	return append([]byte{id, byte(len(payload))}, payload...)
}

func buildLoadEchoWASM() []byte {
	out := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	out = append(out, loadWasmSec(0x01, 0x02, 0x60, 0x01, 0x7f, 0x01, 0x7f, 0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7e)...)
	out = append(out, loadWasmSec(0x03, 0x02, 0x00, 0x01)...)
	out = append(out, loadWasmSec(0x05, 0x01, 0x00, 0x01)...)
	out = append(out, loadWasmSec(0x07,
		0x03,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x05, 'a', 'l', 'l', 'o', 'c', 0x00, 0x00,
		0x03, 'r', 'u', 'n', 0x00, 0x01,
	)...)
	out = append(out, loadWasmSec(0x0a,
		0x02,
		0x05, 0x00, 0x41, 0x80, 0x08, 0x0b,
		0x0c, 0x00, 0x20, 0x00, 0xad, 0x42, 0x20, 0x86, 0x20, 0x01, 0xad, 0x84, 0x0b,
	)...)
	return out
}

func TestPhase7_Load_ConcurrentWASMPluginInvocations(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	fs := testkit.NewInMemoryMindFS()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	manifest, _ := json.Marshal(plugins.Manifest{
		ID:         "echo-load",
		Name:       "Echo Load",
		Version:    "1.0.0",
		Entrypoint: "plugin.wasm",
	})
	if err := fs.WriteFileAtomic(ctx, ".braindump/plugins/echo-load/plugin.json", manifest, ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, ".braindump/plugins/echo-load/plugin.wasm", buildLoadEchoWASM(), ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}

	svc, err := plugins.NewService(plugins.Deps{
		MindFS:   fs,
		Clock:    clock,
		EventBus: bus,
		Searcher: loadPluginSearcher{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(ctx)

	if err := svc.GrantCapabilities(ctx, "echo-load", nil); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetPluginEnabled(ctx, "echo-load", true); err != nil {
		t.Fatal(err)
	}

	const workers = 16
	var wg stdsync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload := fmt.Sprintf("msg-%02d", idx)
			res, err := svc.InvokePlugin(ctx, "echo-load", "run", payload)
			if err != nil {
				errs <- err
				return
			}
			if res.Output != payload {
				errs <- fmt.Errorf("got %q, want %q", res.Output, payload)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent plugin invocation failed: %v", err)
	}
}
