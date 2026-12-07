package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"

	"github.com/darin/braindump/internal/ports"
)

const (
	defaultExecutionTimeout  = 5 * time.Second
	defaultPluginMemoryPages = 256 // 16 MiB max linear memory per sandboxed invocation
	defaultPluginSearchLimit = 10
	maxGuestReadBytes        = 16 << 20 // 16 MiB
	maxWriteBytesPerInvoke   = 8 << 20  // 8 MiB
	maxWritesPerInvoke       = 64
	maxEventsPerInvoke       = 32
	maxEventPayloadBytes     = 64 << 10 // 64 KiB
)

type sandboxContext struct {
	pluginID   string
	granted    map[Capability]bool
	fs         ports.MindFS
	bus        ports.WindowEventBus
	searcher   Searcher
	clock      ports.Clock
	logger     *slog.Logger
	writeCalls atomic.Int32
	writeBytes atomic.Int64
	eventCalls atomic.Int32
}

func invokeWASM(
	ctx context.Context,
	cache wazero.CompilationCache,
	wasmBytes []byte,
	fnName string,
	payload string,
	timeout time.Duration,
	sb *sandboxContext,
) (string, error) {
	if timeout <= 0 {
		timeout = defaultExecutionTimeout
	}
	var cancel context.CancelFunc
	ctx, cancel = context.WithTimeout(ctx, timeout)
	defer cancel()

	cfg := wazero.NewRuntimeConfig().
		WithCloseOnContextDone(true).
		WithMemoryLimitPages(defaultPluginMemoryPages)
	if cache != nil {
		cfg = cfg.WithCompilationCache(cache)
	}
	rt := wazero.NewRuntimeWithConfig(ctx, cfg)
	defer rt.Close(context.Background())

	if _, err := buildHostModule(ctx, rt, sb); err != nil {
		return "", fmt.Errorf("%w: build host module: %v", ErrWASMExecutionFailed, err)
	}

	compileStart := sb.clock.Now()
	compiled, err := rt.CompileModule(ctx, wasmBytes)
	if err != nil {
		return "", fmt.Errorf("%w: compile wasm: %v", ErrWASMExecutionFailed, err)
	}
	defer compiled.Close(context.Background())
	compileMs := sb.clock.Now().Sub(compileStart).Milliseconds()

	modCfg := wazero.NewModuleConfig().WithName(sb.pluginID)
	mod, err := rt.InstantiateModule(ctx, compiled, modCfg)
	if err != nil {
		return "", fmt.Errorf("%w: instantiate wasm: %v", ErrWASMExecutionFailed, err)
	}
	defer mod.Close(context.Background())

	mem := mod.Memory()
	if mem == nil {
		return "", fmt.Errorf("%w: wasm module must export memory", ErrWASMExecutionFailed)
	}

	fn := mod.ExportedFunction(fnName)
	if fn == nil {
		return "", fmt.Errorf("%w: exported function %q not found", ErrWASMExecutionFailed, fnName)
	}

	var inPtr, inLen uint64
	if len(payload) > 0 {
		allocFn := mod.ExportedFunction("alloc")
		if allocFn == nil {
			return "", fmt.Errorf("%w: exported function \"alloc\" required for non-empty payload", ErrWASMExecutionFailed)
		}
		allocRes, err := allocFn.Call(ctx, uint64(len(payload)))
		if err != nil || len(allocRes) == 0 {
			return "", fmt.Errorf("%w: alloc failed: %v", ErrWASMExecutionFailed, err)
		}
		inPtr = allocRes[0]
		inLen = uint64(len(payload))
		if !mem.Write(uint32(inPtr), []byte(payload)) {
			return "", fmt.Errorf("%w: failed writing payload to guest memory", ErrWASMExecutionFailed)
		}
	}

	execStart := sb.clock.Now()
	results, err := fn.Call(ctx, inPtr, inLen)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrWASMExecutionFailed, err)
	}
	sb.logger.Debug("wasm execution timings",
		"pluginId", sb.pluginID,
		"function", fnName,
		"compileMs", compileMs,
		"execMs", sb.clock.Now().Sub(execStart).Milliseconds(),
	)
	if len(results) == 0 {
		return "", nil
	}

	outPtr, outLen := unpackPtrLen(results[0])
	if outLen == 0 {
		return "", nil
	}
	outBytes, ok := mem.Read(outPtr, outLen)
	if !ok {
		return "", fmt.Errorf("%w: guest returned out-of-bounds memory range (%d, %d)", ErrWASMExecutionFailed, outPtr, outLen)
	}
	return string(outBytes), nil
}

func buildHostModule(ctx context.Context, rt wazero.Runtime, sb *sandboxContext) (api.Module, error) {
	return rt.NewHostModuleBuilder("braindump").
		NewFunctionBuilder().WithFunc(sb.hostMindRead).Export("host_mind_read").
		NewFunctionBuilder().WithFunc(sb.hostMindWrite).Export("host_mind_write").
		NewFunctionBuilder().WithFunc(sb.hostSearchNotes).Export("host_search_notes").
		NewFunctionBuilder().WithFunc(sb.hostEmitEvent).Export("host_emit_event").
		Instantiate(ctx)
}

// hostMindRead reads a Mind file if mind:read is granted, returning packed (ptr<<32|len) or 0 on error/denial.
func (sb *sandboxContext) hostMindRead(ctx context.Context, m api.Module, pathPtr, pathLen uint32) uint64 {
	if !sb.granted[CapMindRead] {
		sb.logger.Warn("plugin host call denied", "pluginId", sb.pluginID, "hostFn", "host_mind_read", "capability", CapMindRead)
		return 0
	}
	rawPath, ok := readGuestString(m, pathPtr, pathLen)
	if !ok {
		sb.logger.Debug("plugin guest memory out of bounds", "pluginId", sb.pluginID, "hostFn", "host_mind_read")
		return 0
	}
	clean, err := ports.NormalizeMindPath(rawPath, ports.WriteScopeUser, false)
	if err != nil || clean == ".braindump" || strings.HasPrefix(clean, ".braindump/") {
		sb.logger.Warn("plugin read path rejected", "pluginId", sb.pluginID, "hostFn", "host_mind_read", "path", rawPath, "error", err)
		return 0
	}
	rc, err := sb.fs.OpenReader(ctx, clean)
	if err != nil {
		sb.logger.Error("plugin host read failed", "pluginId", sb.pluginID, "hostFn", "host_mind_read", "path", clean, "error", err)
		return 0
	}
	defer rc.Close()

	data, err := io.ReadAll(io.LimitReader(rc, maxGuestReadBytes+1))
	if err != nil {
		sb.logger.Error("plugin host read stream failed", "pluginId", sb.pluginID, "hostFn", "host_mind_read", "path", clean, "error", err)
		return 0
	}
	if len(data) > maxGuestReadBytes {
		sb.logger.Warn("plugin read exceeded guest memory limit", "pluginId", sb.pluginID, "hostFn", "host_mind_read", "path", clean)
		return 0
	}
	return writeGuestBytes(ctx, m, data)
}

// hostMindWrite writes a user-scoped Mind file if mind:write is granted, returning 0 on success or -1 on error/denial.
func (sb *sandboxContext) hostMindWrite(ctx context.Context, m api.Module, pathPtr, pathLen, dataPtr, dataLen uint32) int32 {
	if !sb.granted[CapMindWrite] {
		sb.logger.Warn("plugin host call denied", "pluginId", sb.pluginID, "hostFn", "host_mind_write", "capability", CapMindWrite)
		return -1
	}
	if sb.writeCalls.Add(1) > maxWritesPerInvoke || sb.writeBytes.Add(int64(dataLen)) > maxWriteBytesPerInvoke {
		sb.logger.Warn("plugin write quota exceeded", "pluginId", sb.pluginID, "hostFn", "host_mind_write")
		return -1
	}
	rawPath, ok := readGuestString(m, pathPtr, pathLen)
	if !ok {
		sb.logger.Debug("plugin guest memory out of bounds", "pluginId", sb.pluginID, "hostFn", "host_mind_write")
		return -1
	}
	data, ok := readGuestBytes(m, dataPtr, dataLen)
	if !ok {
		sb.logger.Debug("plugin guest memory out of bounds", "pluginId", sb.pluginID, "hostFn", "host_mind_write")
		return -1
	}
	clean, err := ports.NormalizeMindPath(rawPath, ports.WriteScopeUser, true)
	if err != nil {
		sb.logger.Warn("plugin write path rejected", "pluginId", sb.pluginID, "hostFn", "host_mind_write", "path", rawPath, "error", err)
		return -1
	}
	if err := sb.fs.WriteFileAtomic(ctx, clean, data, ports.WriteScopeUser); err != nil {
		sb.logger.Error("plugin write failed", "pluginId", sb.pluginID, "hostFn", "host_mind_write", "path", clean, "error", err)
		return -1
	}
	return 0
}

// hostSearchNotes searches Mind notes if search:fts is granted, returning packed JSON hits or 0 on error/denial.
func (sb *sandboxContext) hostSearchNotes(ctx context.Context, m api.Module, queryPtr, queryLen uint32) uint64 {
	if !sb.granted[CapSearchFTS] {
		sb.logger.Warn("plugin host call denied", "pluginId", sb.pluginID, "hostFn", "host_search_notes", "capability", CapSearchFTS)
		return 0
	}
	query, ok := readGuestString(m, queryPtr, queryLen)
	if !ok {
		sb.logger.Debug("plugin guest memory out of bounds", "pluginId", sb.pluginID, "hostFn", "host_search_notes")
		return 0
	}
	hits, err := sb.searcher.SearchFTS(ctx, query, defaultPluginSearchLimit)
	if err != nil {
		sb.logger.Error("plugin search failed", "pluginId", sb.pluginID, "hostFn", "host_search_notes", "error", err)
		return 0
	}
	raw, err := json.Marshal(hits)
	if err != nil {
		sb.logger.Error("plugin search marshal failed", "pluginId", sb.pluginID, "hostFn", "host_search_notes", "error", err)
		return 0
	}
	return writeGuestBytes(ctx, m, raw)
}

// hostEmitEvent emits a plugin-namespaced event if events:emit is granted, returning 0 on success or -1 on error/denial.
func (sb *sandboxContext) hostEmitEvent(_ context.Context, m api.Module, topicPtr, topicLen, payloadPtr, payloadLen uint32) int32 {
	if !sb.granted[CapEventsEmit] {
		sb.logger.Warn("plugin host call denied", "pluginId", sb.pluginID, "hostFn", "host_emit_event", "capability", CapEventsEmit)
		return -1
	}
	if payloadLen > maxEventPayloadBytes || sb.eventCalls.Add(1) > maxEventsPerInvoke {
		sb.logger.Warn("plugin event quota exceeded", "pluginId", sb.pluginID, "hostFn", "host_emit_event")
		return -1
	}
	topic, ok := readGuestString(m, topicPtr, topicLen)
	if !ok || strings.TrimSpace(topic) == "" {
		sb.logger.Warn("plugin emit event invalid topic", "pluginId", sb.pluginID, "hostFn", "host_emit_event")
		return -1
	}
	payload, ok := readGuestString(m, payloadPtr, payloadLen)
	if !ok {
		sb.logger.Debug("plugin guest memory out of bounds", "pluginId", sb.pluginID, "hostFn", "host_emit_event")
		return -1
	}
	sb.bus.Emit("plugin:"+sb.pluginID+":"+strings.TrimSpace(topic), payload)
	return 0
}

func readGuestBytes(m api.Module, ptr, length uint32) ([]byte, bool) {
	mem := m.Memory()
	if mem == nil {
		return nil, false
	}
	if length == 0 {
		return []byte{}, true
	}
	return mem.Read(ptr, length)
}

func readGuestString(m api.Module, ptr, length uint32) (string, bool) {
	b, ok := readGuestBytes(m, ptr, length)
	if !ok {
		return "", false
	}
	return string(b), true
}

func writeGuestBytes(ctx context.Context, m api.Module, data []byte) uint64 {
	if len(data) == 0 {
		return 0
	}
	allocFn := m.ExportedFunction("alloc")
	mem := m.Memory()
	if allocFn == nil || mem == nil {
		return 0
	}
	res, err := allocFn.Call(ctx, uint64(len(data)))
	if err != nil || len(res) == 0 {
		return 0
	}
	ptr := uint32(res[0])
	if !mem.Write(ptr, data) {
		return 0
	}
	return packPtrLen(ptr, uint32(len(data)))
}

func packPtrLen(ptr, length uint32) uint64 {
	return (uint64(ptr) << 32) | uint64(length)
}

func unpackPtrLen(packed uint64) (uint32, uint32) {
	return uint32(packed >> 32), uint32(packed & 0xffffffff)
}
