package plugins_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/plugins"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func wasmSection(id byte, payload ...byte) []byte {
	out := []byte{id, byte(len(payload))}
	return append(out, payload...)
}

// buildEchoWASM emits a valid WASM 1.0 module with:
// - 1 exported memory ("memory", 1 page)
// - exported func "alloc"(i32)->i32 returning offset 1024
// - exported func "run"(ptr i32, len i32)->i64 packing (ptr<<32 | len) to echo input
func buildEchoWASM() []byte {
	out := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	out = append(out, wasmSection(0x01,
		0x02,
		0x60, 0x01, 0x7f, 0x01, 0x7f,
		0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7e,
	)...)
	out = append(out, wasmSection(0x03, 0x02, 0x00, 0x01)...)
	out = append(out, wasmSection(0x05, 0x01, 0x00, 0x01)...)
	out = append(out, wasmSection(0x07,
		0x03,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x05, 'a', 'l', 'l', 'o', 'c', 0x00, 0x00,
		0x03, 'r', 'u', 'n', 0x00, 0x01,
	)...)
	out = append(out, wasmSection(0x0a,
		0x02,
		0x05, 0x00, 0x41, 0x80, 0x08, 0x0b,
		0x0c, 0x00, 0x20, 0x00, 0xad, 0x42, 0x20, 0x86, 0x20, 0x01, 0xad, 0x84, 0x0b,
	)...)
	return out
}

// buildInfiniteLoopWASM emits a valid WASM 1.0 module whose "run"(i32,i32)->i64 loops forever.
func buildInfiniteLoopWASM() []byte {
	return []byte{
		0x00, 0x61, 0x73, 0x6d,
		0x01, 0x00, 0x00, 0x00,
		// Type section: (i32)->i32, (i32,i32)->i64
		0x01, 0x0b, 0x02,
		0x60, 0x01, 0x7f, 0x01, 0x7f,
		0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7e,
		// Function section
		0x03, 0x03, 0x02, 0x00, 0x01,
		// Memory section
		0x05, 0x03, 0x01, 0x00, 0x01,
		// Export section
		0x07, 0x17, 0x03,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x05, 'a', 'l', 'l', 'o', 'c', 0x00, 0x00,
		0x03, 'r', 'u', 'n', 0x00, 0x01,
		// Code section:
		// func 0: i32.const 1024
		// func 1: loop (0x03 0x40) br 0 (0x0c 0x00) end (0x0b) i64.const 0 (0x42 0x00) end (0x0b)
		0x0a, 0x11, 0x02,
		0x05, 0x00, 0x41, 0x80, 0x08, 0x0b,
		0x09, 0x00, 0x03, 0x40, 0x0c, 0x00, 0x0b, 0x42, 0x00, 0x0b,
	}
}

// buildHostWriteAndEmitWASM emits a WASM module importing braindump.host_mind_write(i32,i32,i32,i32)->i32
// and braindump.host_emit_event(i32,i32,i32,i32)->i32.
// Data segment at offset 0: "notes/from-plugin.md" (20 bytes)
// Data segment at offset 32: "hello from wasm" (15 bytes)
// Data segment at offset 64: "ping" (4 bytes)
// Data segment at offset 80: "events/forbidden.md" (19 bytes)
// run(0, 0) calls host_mind_write(0,20,32,15), host_mind_write(80,19,32,15), host_emit_event(64,4,32,15)
// and writes 3 ASCII status bytes ('0' or '1') at offset 256, returning (256<<32 | 3).
func buildHostWriteAndEmitWASM() []byte {
	out := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	out = append(out, wasmSection(0x01,
		0x03,
		0x60, 0x01, 0x7f, 0x01, 0x7f,
		0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7e,
		0x60, 0x04, 0x7f, 0x7f, 0x7f, 0x7f, 0x01, 0x7f,
	)...)
	out = append(out, wasmSection(0x02,
		0x02,
		0x09, 'b', 'r', 'a', 'i', 'n', 'd', 'u', 'm', 'p',
		0x0f, 'h', 'o', 's', 't', '_', 'm', 'i', 'n', 'd', '_', 'w', 'r', 'i', 't', 'e',
		0x00, 0x02,
		0x09, 'b', 'r', 'a', 'i', 'n', 'd', 'u', 'm', 'p',
		0x0f, 'h', 'o', 's', 't', '_', 'e', 'm', 'i', 't', '_', 'e', 'v', 'e', 'n', 't',
		0x00, 0x02,
	)...)
	out = append(out, wasmSection(0x03, 0x02, 0x00, 0x01)...)
	out = append(out, wasmSection(0x05, 0x01, 0x00, 0x01)...)
	out = append(out, wasmSection(0x07,
		0x03,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x05, 'a', 'l', 'l', 'o', 'c', 0x00, 0x02,
		0x03, 'r', 'u', 'n', 0x00, 0x03,
	)...)
	runBody := []byte{
		0x00, // 0 locals
		0x41, 0x80, 0x02,
		0x41, 0x00, 0x41, 0x14, 0x41, 0x20, 0x41, 0x0f, 0x10, 0x00,
		0x45, 0x41, 0x30, 0x6a, 0x3a, 0x00, 0x00,
		0x41, 0x81, 0x02,
		0x41, 0xd0, 0x00, 0x41, 0x13, 0x41, 0x20, 0x41, 0x0f, 0x10, 0x00,
		0x45, 0x41, 0x30, 0x6a, 0x3a, 0x00, 0x00,
		0x41, 0x82, 0x02,
		0x41, 0xc0, 0x00, 0x41, 0x04, 0x41, 0x20, 0x41, 0x0f, 0x10, 0x01,
		0x45, 0x41, 0x30, 0x6a, 0x3a, 0x00, 0x00,
		0x42, 0x80, 0x02, 0x42, 0x20, 0x86, 0x42, 0x03, 0x84,
		0x0b,
	}
	codePayload := []byte{0x02, 0x05, 0x00, 0x41, 0x80, 0x08, 0x0b, byte(len(runBody))}
	codePayload = append(codePayload, runBody...)
	out = append(out, wasmSection(0x0a, codePayload...)...)
	out = append(out, wasmSection(0x0b,
		0x04,
		0x00, 0x41, 0x00, 0x0b, 0x14,
		'n', 'o', 't', 'e', 's', '/', 'f', 'r', 'o', 'm', '-', 'p', 'l', 'u', 'g', 'i', 'n', '.', 'm', 'd',
		0x00, 0x41, 0x20, 0x0b, 0x0f,
		'h', 'e', 'l', 'l', 'o', ' ', 'f', 'r', 'o', 'm', ' ', 'w', 'a', 's', 'm',
		0x00, 0x41, 0xc0, 0x00, 0x0b, 0x04,
		'p', 'i', 'n', 'g',
		0x00, 0x41, 0xd0, 0x00, 0x0b, 0x13,
		'e', 'v', 'e', 'n', 't', 's', '/', 'f', 'o', 'r', 'b', 'i', 'd', 'd', 'e', 'n', '.', 'm', 'd',
	)...)
	return out
}

func installTestPlugin(t *testing.T, fs ports.MindFS, m plugins.Manifest, wasm []byte) {
	t.Helper()
	ctx := context.Background()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	base := ".braindump/plugins/" + m.ID
	if err := fs.WriteFileAtomic(ctx, base+"/plugin.json", raw, ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, base+"/"+m.Entrypoint, wasm, ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}
}

type fakeSearcher struct {
	hits []plugins.SearchHit
	err  error
}

func (f fakeSearcher) SearchFTS(_ context.Context, _ string, limit int) ([]plugins.SearchHit, error) {
	if f.err != nil {
		return nil, f.err
	}
	if limit > 0 && len(f.hits) > limit {
		return f.hits[:limit], nil
	}
	return f.hits, nil
}

// buildHostReadAndSearchWASM imports braindump.host_mind_read(i32,i32)->i64
// and braindump.host_search_notes(i32,i32)->i64.
// Data:
// - offset 0: "notes/public.md" (15 bytes)
// - offset 32: ".braindump/mind.json" (20 bytes)
// - offset 64: "go" (2 bytes)
// run(0, 0) calls host_mind_read(0,15), host_mind_read(32,20), host_search_notes(64,2)
// and writes 3 ASCII status bytes ('1' if non-zero ptrLen, '0' if 0) at offset 256, returning (256<<32 | 3).
func buildHostReadAndSearchWASM() []byte {
	out := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	out = append(out, wasmSection(0x01,
		0x02,
		0x60, 0x01, 0x7f, 0x01, 0x7f,
		0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7e,
	)...)
	out = append(out, wasmSection(0x02,
		0x02,
		0x09, 'b', 'r', 'a', 'i', 'n', 'd', 'u', 'm', 'p',
		0x0e, 'h', 'o', 's', 't', '_', 'm', 'i', 'n', 'd', '_', 'r', 'e', 'a', 'd',
		0x00, 0x01,
		0x09, 'b', 'r', 'a', 'i', 'n', 'd', 'u', 'm', 'p',
		0x11, 'h', 'o', 's', 't', '_', 's', 'e', 'a', 'r', 'c', 'h', '_', 'n', 'o', 't', 'e', 's',
		0x00, 0x01,
	)...)
	out = append(out, wasmSection(0x03, 0x02, 0x00, 0x01)...)
	out = append(out, wasmSection(0x05, 0x01, 0x00, 0x01)...)
	out = append(out, wasmSection(0x07,
		0x03,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x05, 'a', 'l', 'l', 'o', 'c', 0x00, 0x02,
		0x03, 'r', 'u', 'n', 0x00, 0x03,
	)...)
	runBody := []byte{
		0x00,
		// mem[256] = 48 + (host_mind_read(0, 15) != 0)
		0x41, 0x80, 0x02,
		0x41, 0x00, 0x41, 0x0f, 0x10, 0x00, 0x50, 0x45,
		0x41, 0x30, 0x6a, 0x3a, 0x00, 0x00,
		// mem[257] = 48 + (host_mind_read(32, 20) != 0)
		0x41, 0x81, 0x02,
		0x41, 0x20, 0x41, 0x14, 0x10, 0x00, 0x50, 0x45,
		0x41, 0x30, 0x6a, 0x3a, 0x00, 0x00,
		// mem[258] = 48 + (host_search_notes(64, 2) != 0)
		0x41, 0x82, 0x02,
		0x41, 0xc0, 0x00, 0x41, 0x02, 0x10, 0x01, 0x50, 0x45,
		0x41, 0x30, 0x6a, 0x3a, 0x00, 0x00,
		// return (256 << 32) | 3
		0x42, 0x80, 0x02, 0x42, 0x20, 0x86, 0x42, 0x03, 0x84,
		0x0b,
	}
	codePayload := []byte{0x02, 0x05, 0x00, 0x41, 0x80, 0x08, 0x0b, byte(len(runBody))}
	codePayload = append(codePayload, runBody...)
	out = append(out, wasmSection(0x0a, codePayload...)...)
	out = append(out, wasmSection(0x0b,
		0x03,
		0x00, 0x41, 0x00, 0x0b, 0x0f,
		'n', 'o', 't', 'e', 's', '/', 'p', 'u', 'b', 'l', 'i', 'c', '.', 'm', 'd',
		0x00, 0x41, 0x20, 0x0b, 0x14,
		'.', 'b', 'r', 'a', 'i', 'n', 'd', 'u', 'm', 'p', '/', 'm', 'i', 'n', 'd', '.', 'j', 's', 'o', 'n',
		0x00, 0x41, 0xc0, 0x00, 0x0b, 0x02,
		'g', 'o',
	)...)
	return out
}

func TestNewService_FailFast(t *testing.T) {
	fs := testkit.NewInMemoryMindFS()
	clk := testkit.NewFixedClock(time.Now())
	bus := testkit.NewInMemoryEventBus()
	searcher := fakeSearcher{}

	if _, err := plugins.NewService(plugins.Deps{Clock: clk, EventBus: bus, Searcher: searcher}); !errors.Is(err, plugins.ErrNilMindFS) {
		t.Fatalf("expected ErrNilMindFS, got %v", err)
	}
	if _, err := plugins.NewService(plugins.Deps{MindFS: fs, EventBus: bus, Searcher: searcher}); !errors.Is(err, plugins.ErrNilClock) {
		t.Fatalf("expected ErrNilClock, got %v", err)
	}
	if _, err := plugins.NewService(plugins.Deps{MindFS: fs, Clock: clk, Searcher: searcher}); !errors.Is(err, plugins.ErrNilEventBus) {
		t.Fatalf("expected ErrNilEventBus, got %v", err)
	}
	if _, err := plugins.NewService(plugins.Deps{MindFS: fs, Clock: clk, EventBus: bus}); !errors.Is(err, plugins.ErrNilSearcher) {
		t.Fatalf("expected ErrNilSearcher, got %v", err)
	}
}

func TestService_EchoPluginExecutionAndGrants(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 29, 21, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	installTestPlugin(t, fs, plugins.Manifest{
		ID:           "echo-plugin",
		Name:         "Echo Plugin",
		Version:      "1.0.0",
		Entrypoint:   "plugin.wasm",
		Capabilities: []plugins.Capability{plugins.CapMindRead},
	}, buildEchoWASM())

	svc, err := plugins.NewService(plugins.Deps{MindFS: fs, Clock: clk, EventBus: bus, Searcher: fakeSearcher{}})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(ctx)

	list, err := svc.ListPlugins(ctx)
	if err != nil || len(list) != 1 || list[0].ID != "echo-plugin" || list[0].Enabled {
		t.Fatalf("unexpected ListPlugins: %+v err=%v", list, err)
	}

	// Disabled plugin cannot be invoked.
	if _, err := svc.InvokePlugin(ctx, "echo-plugin", "run", "hello"); !errors.Is(err, plugins.ErrPluginDisabled) {
		t.Fatalf("expected ErrPluginDisabled, got %v", err)
	}

	// Enable plugin and grant mind:read.
	if err := svc.SetPluginEnabled(ctx, "echo-plugin", true); err != nil {
		t.Fatal(err)
	}
	if err := svc.GrantCapabilities(ctx, "echo-plugin", []plugins.Capability{plugins.CapMindRead}); err != nil {
		t.Fatal(err)
	}

	res, err := svc.InvokePlugin(ctx, "echo-plugin", "run", "hello wazero")
	if err != nil {
		t.Fatalf("InvokePlugin() error = %v", err)
	}
	if res.Output != "hello wazero" {
		t.Fatalf("Output = %q, want %q", res.Output, "hello wazero")
	}
}

func TestService_CapabilityEnforcementAndEventsLockbox(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 29, 21, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	installTestPlugin(t, fs, plugins.Manifest{
		ID:           "writer-plugin",
		Name:         "Writer Plugin",
		Version:      "1.0.0",
		Entrypoint:   "plugin.wasm",
		Capabilities: []plugins.Capability{plugins.CapMindWrite, plugins.CapEventsEmit},
	}, buildHostWriteAndEmitWASM())

	var emittedPayload any
	unsub := bus.Subscribe("plugin:writer-plugin:ping", func(payload any) {
		emittedPayload = payload
	})
	defer unsub()

	svc, err := plugins.NewService(plugins.Deps{MindFS: fs, Clock: clk, EventBus: bus, Searcher: fakeSearcher{}})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(ctx)
	if err := svc.SetPluginEnabled(ctx, "writer-plugin", true); err != nil {
		t.Fatal(err)
	}

	// 1. With ZERO capabilities granted: all 3 host calls must be denied ("000").
	res, err := svc.InvokePlugin(ctx, "writer-plugin", "run", "")
	if err != nil {
		t.Fatalf("InvokePlugin(no caps) error = %v", err)
	}
	if res.Output != "000" {
		t.Fatalf("expected 000 with no capabilities granted, got %q", res.Output)
	}

	// 2. Grant mind:write and events:emit:
	// - notes/from-plugin.md succeeds ("1")
	// - events/forbidden.md MUST STILL FAIL due to guarded events/ lockbox ("0")
	// - plugin:writer-plugin:ping succeeds ("1")
	if err := svc.GrantCapabilities(ctx, "writer-plugin", []plugins.Capability{plugins.CapMindWrite, plugins.CapEventsEmit}); err != nil {
		t.Fatal(err)
	}
	res, err = svc.InvokePlugin(ctx, "writer-plugin", "run", "")
	if err != nil {
		t.Fatalf("InvokePlugin(granted) error = %v", err)
	}
	if res.Output != "101" {
		t.Fatalf("expected 101 (note ok, events/ blocked, emit ok), got %q", res.Output)
	}

	noteBytes, err := fs.ReadFile(ctx, "notes/from-plugin.md")
	if err != nil || string(noteBytes) != "hello from wasm" {
		t.Fatalf("unexpected note content: %q err=%v", string(noteBytes), err)
	}
	if emittedPayload != "hello from wasm" {
		t.Fatalf("expected emitted event payload %q, got %#v", "hello from wasm", emittedPayload)
	}
}

func TestService_ExecutionTimeoutStopsInfiniteLoop(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := testkit.NewFixedClock(time.Now())
	bus := testkit.NewInMemoryEventBus()

	installTestPlugin(t, fs, plugins.Manifest{
		ID:         "loop-plugin",
		Name:       "Loop Plugin",
		Version:    "1.0.0",
		Entrypoint: "plugin.wasm",
	}, buildInfiniteLoopWASM())

	svc, err := plugins.NewService(plugins.Deps{
		MindFS:           fs,
		Clock:            clk,
		EventBus:         bus,
		Searcher:         fakeSearcher{},
		ExecutionTimeout: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(ctx)
	if err := svc.SetPluginEnabled(ctx, "loop-plugin", true); err != nil {
		t.Fatal(err)
	}

	_, err = svc.InvokePlugin(ctx, "loop-plugin", "run", "")
	if !errors.Is(err, plugins.ErrWASMExecutionFailed) {
		t.Fatalf("expected ErrWASMExecutionFailed on timeout, got %v", err)
	}
}

func TestService_InvalidManifestAndUnknownPlugin(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := testkit.NewFixedClock(time.Now())
	bus := testkit.NewInMemoryEventBus()

	// Invalid capability in manifest
	_ = fs.WriteFileAtomic(ctx, ".braindump/plugins/bad/plugin.json", []byte(`{
		"id": "bad",
		"name": "Bad",
		"version": "1.0.0",
		"entrypoint": "plugin.wasm",
		"capabilities": ["os:exec"]
	}`), ports.WriteScopeSystem)

	svc, err := plugins.NewService(plugins.Deps{MindFS: fs, Clock: clk, EventBus: bus, Searcher: fakeSearcher{}})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(ctx)
	if _, err := svc.ListPlugins(ctx); !errors.Is(err, plugins.ErrInvalidCapability) {
		t.Fatalf("expected ErrInvalidCapability, got %v", err)
	}
	if _, err := svc.InvokePlugin(ctx, "missing", "run", ""); !errors.Is(err, plugins.ErrPluginNotFound) && !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected ErrPluginNotFound, got %v", err)
	}
}

func TestService_HostReadAndSearchAndDigestPinning(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 29, 21, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	if err := fs.WriteFileAtomic(ctx, "notes/public.md", []byte("# Public"), ports.WriteScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileAtomic(ctx, ".braindump/mind.json", []byte(`{"mindId":"secret"}`), ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}

	installTestPlugin(t, fs, plugins.Manifest{
		ID:           "reader-plugin",
		Name:         "Reader Plugin",
		Version:      "1.0.0",
		Entrypoint:   "plugin.wasm",
		Capabilities: []plugins.Capability{plugins.CapMindRead, plugins.CapSearchFTS},
	}, buildHostReadAndSearchWASM())

	svc, err := plugins.NewService(plugins.Deps{
		MindFS:   fs,
		Clock:    clk,
		EventBus: bus,
		Searcher: fakeSearcher{hits: []plugins.SearchHit{{Path: "notes/public.md", Title: "Public", Snippet: "Public"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(ctx)

	if err := svc.SetPluginEnabled(ctx, "reader-plugin", true); err != nil {
		t.Fatal(err)
	}
	if err := svc.GrantCapabilities(ctx, "reader-plugin", []plugins.Capability{plugins.CapMindRead, plugins.CapSearchFTS}); err != nil {
		t.Fatal(err)
	}

	// notes/public.md -> "1", .braindump/mind.json -> "0" (blocked!), host_search_notes -> "1"
	res, err := svc.InvokePlugin(ctx, "reader-plugin", "run", "")
	if err != nil {
		t.Fatalf("InvokePlugin() error = %v", err)
	}
	if res.Output != "101" {
		t.Fatalf("expected 101 (public ok, .braindump/ blocked, search ok), got %q", res.Output)
	}

	// Revoke capabilities -> both host_mind_read and host_search_notes denied ("000").
	if err := svc.GrantCapabilities(ctx, "reader-plugin", nil); err != nil {
		t.Fatal(err)
	}
	res, err = svc.InvokePlugin(ctx, "reader-plugin", "run", "")
	if err != nil {
		t.Fatalf("InvokePlugin(revoked) error = %v", err)
	}
	if res.Output != "000" {
		t.Fatalf("expected 000 after capability revocation, got %q", res.Output)
	}

	// Mutating plugin.wasm after grant triggers ErrDigestMismatch.
	if err := fs.WriteFileAtomic(ctx, ".braindump/plugins/reader-plugin/plugin.wasm", buildEchoWASM(), ports.WriteScopeSystem); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InvokePlugin(ctx, "reader-plugin", "run", ""); !errors.Is(err, plugins.ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch when wasm changed on disk, got %v", err)
	}
}

func TestService_RuntimeErrorBranchesAndStrictIDs(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := testkit.NewFixedClock(time.Now())
	bus := testkit.NewInMemoryEventBus()

	installTestPlugin(t, fs, plugins.Manifest{
		ID:         "corrupt-plugin",
		Name:       "Corrupt",
		Version:    "1.0.0",
		Entrypoint: "plugin.wasm",
	}, []byte("not-valid-wasm"))

	installTestPlugin(t, fs, plugins.Manifest{
		ID:         "echo-err",
		Name:       "Echo",
		Version:    "1.0.0",
		Entrypoint: "plugin.wasm",
	}, buildEchoWASM())

	svc, err := plugins.NewService(plugins.Deps{MindFS: fs, Clock: clk, EventBus: bus, Searcher: fakeSearcher{}})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(ctx)

	if err := svc.SetPluginEnabled(ctx, "corrupt-plugin", true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InvokePlugin(ctx, "corrupt-plugin", "run", ""); !errors.Is(err, plugins.ErrWASMExecutionFailed) {
		t.Fatalf("expected ErrWASMExecutionFailed for corrupt wasm, got %v", err)
	}

	if err := svc.SetPluginEnabled(ctx, "echo-err", true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InvokePlugin(ctx, "echo-err", "missing_fn", ""); !errors.Is(err, plugins.ErrWASMExecutionFailed) {
		t.Fatalf("expected ErrWASMExecutionFailed for missing export, got %v", err)
	}
	if _, err := svc.InvokePlugin(ctx, "echo-err", "   ", ""); !errors.Is(err, plugins.ErrWASMExecutionFailed) {
		t.Fatalf("expected ErrWASMExecutionFailed for empty fn, got %v", err)
	}
	for _, badID := range []string{"", "foo:bar", "Constructor", "../evil", "a/b"} {
		if err := svc.SetPluginEnabled(ctx, badID, true); !errors.Is(err, plugins.ErrInvalidManifest) {
			t.Fatalf("expected ErrInvalidManifest for bad pluginID %q, got %v", badID, err)
		}
	}
}

func TestService_ConcurrentInvocationsAndSubsetGrants(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 29, 21, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	installTestPlugin(t, fs, plugins.Manifest{
		ID:           "conc-echo",
		Name:         "Concurrent Echo",
		Version:      "1.0.0",
		Entrypoint:   "plugin.wasm",
		Capabilities: []plugins.Capability{plugins.CapMindRead},
	}, buildEchoWASM())

	svc, err := plugins.NewService(plugins.Deps{MindFS: fs, Clock: clk, EventBus: bus, Searcher: fakeSearcher{}})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(ctx)

	// Granting an undeclared capability must fail.
	if err := svc.GrantCapabilities(ctx, "conc-echo", []plugins.Capability{plugins.CapMindWrite}); !errors.Is(err, plugins.ErrInvalidCapability) {
		t.Fatalf("expected ErrInvalidCapability for undeclared capability, got %v", err)
	}
	// Duplicate granted capabilities are deduplicated.
	if err := svc.GrantCapabilities(ctx, "conc-echo", []plugins.Capability{plugins.CapMindRead, plugins.CapMindRead}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetPluginEnabled(ctx, "conc-echo", true); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = svc.ListPlugins(ctx)
			res, invErr := svc.InvokePlugin(ctx, "conc-echo", "run", "ok")
			if invErr != nil || res.Output != "ok" {
				t.Errorf("concurrent InvokePlugin = %+v err=%v", res, invErr)
			}
		}()
	}
	wg.Wait()
}
