# 360° Code Review — Phase 7 (Sandboxed Plugin SDK: `wazero` + UI Extension Slots)

## Executive Summary

Phase 7 establishes a clean pure-Go `wazero` WASM sandbox (`internal/plugins`) with default-deny capabilities, 16 MiB guest memory caps, and `events/` lockbox protection, alongside a typed frontend `PluginRegistry` and `PluginsPanel`. However, the review uncovered critical security, reliability, and integration gaps: `host_mind_read` does not block `.braindump/` reads, `mod.Memory()` can nil-panic if a module omits `"memory"`, host-call denials/errors are silently swallowed, `wazero` recompiles on every call, `workspacePluginSearcher` scans the whole Mind via `WorkspaceService`, and `PluginsPanel` / `PluginRegistry` reactivity are not yet wired into `App.tsx` / `main.tsx`. Fix the Critical items below before committing Phase 7.

## 🔴 Critical — Block Merge

1. **[SECURITY] Protected `.braindump/` system directory read bypass in `host_mind_read`**
   - **Where:** `internal/plugins/runtime.go:114-132`
   - **What & Why:** `ports.NormalizeMindPath(rawPath, ports.WriteScopeUser, false)` only blocks `.braindump/` on mutations (`isMutating == true`). A `mind:read` plugin can read `.braindump/plugins/grants.json`, `.braindump/index.sqlite`, `.braindump/history/`, and `.braindump/trash/`.
   - **How to Fix:** Explicitly reject `clean == ".braindump" || strings.HasPrefix(clean, ".braindump/")` in `host_mind_read` before calling `sb.fs.ReadFile`.

2. **[QUALITY / PERF / ARCH] `pluginServiceForMind` race condition & misleading `mediaMu` reuse**
   - **Where:** `internal/bootstrap/plugin_service.go:34-59`
   - **What & Why:** `pluginServiceForMind` locks `s.mediaMu`, unlocks before `plugins.NewService(...)`, and inserts into `s.pluginServices` without re-checking, allowing concurrent cold starts to construct duplicate `*plugins.Service` instances with separate `sync.RWMutex` locks.
   - **How to Fix:** Add a dedicated `pluginMu sync.Mutex` on `WorkspaceService` and hold it across lookup, construction, and map insertion.

3. **[QUALITY] Unchecked `Memory()` nil dereference in `invokeWASM` and `host_mind_write`**
   - **Where:** `internal/plugins/runtime.go:87, 104, 142`
   - **What & Why:** Unlike `readGuestString` and `writeGuestBytes`, `invokeWASM` and `host_mind_write` dereference `mod.Memory()` without checking `nil`. A valid WASM module without an exported `"memory"` panics the host process.
   - **How to Fix:** Check `mod.Memory() == nil` in `invokeWASM` (returning `ErrWASMExecutionFailed`) and share a `readGuestBytes` helper that guards `m.Memory() == nil`.

4. **[OBS] Silent swallowing of all WASM host-call errors and capability denials**
   - **Where:** `internal/plugins/runtime.go:111-194`
   - **What & Why:** `host_mind_read`, `host_mind_write`, `host_search_notes`, and `host_emit_event` return `0` / `-1` on capability denials, `events/` lockbox rejections, OOB memory accesses, and I/O errors without logging, while `InvokePlugin` logs `INFO "invoked plugin"`.
   - **How to Fix:** Inject a structured `*slog.Logger` into `plugins.Deps` / `sandboxContext` and log denials (`Warn`), host I/O/search errors (`Error`), and OOB accesses (`Debug`) without logging raw note content.

5. **[PERF] Per-invocation `wazero` Runtime & WASM compilation**
   - **Where:** `internal/plugins/runtime.go:47-68`, `internal/plugins/service.go:167-185`
   - **What & Why:** `invokeWASM` recompiles `.wasm` bytes from scratch on every `InvokePlugin` call, adding CPU and GC overhead.
   - **How to Fix:** Create a shared `wazero.CompilationCache` on `plugins.Service` (closed on `Service.Close()` / `WorkspaceService.Close()`) and pass `.WithCompilationCache(s.cache)` to `wazero.NewRuntimeConfig()`.

6. **[PERF / ARCH] Full-Mind disk scan & `WorkspaceService` cycle in `workspacePluginSearcher.SearchFTS`**
   - **Where:** `internal/bootstrap/plugin_service.go:11-32, 49`
   - **What & Why:** `workspacePluginSearcher` calls `WorkspaceService.SearchNotes(ctx, query)` (which reads every `.md` file in the Mind and routes via `requireActiveMind`), creating a `WorkspaceService -> plugins.Service -> WorkspaceService` cycle and `O(N_notes)` disk I/O per plugin search.
   - **How to Fix:** Implement a bounded `SearchFTS` scoped directly to `active.FS` that stops once `limit` matches are collected (or uses the Mind's SQLite index).

7. **[ARCH / TESTING] Disconnected frontend plugin UI & non-reactive `PluginRegistry` consumption**
   - **Where:** `frontend/src/App.tsx`, `frontend/src/main.tsx`, `frontend/src/plugins/PluginsPanel.tsx`, `frontend/src/workspace/RichStatusBar.tsx`
   - **What & Why:** `PluginsPanel` is never mounted in `App.tsx`; `main.tsx` does not pass a `pluginRegistry` to `<App />`; `App.tsx` reads `pluginRegistry?.getStatusBarItems()` without subscribing via `useSyncExternalStore`; and `RichStatusBar` `pluginItems` has no tests.
   - **How to Fix:** Instantiate `PluginRegistry` in `main.tsx` (or `App.tsx`), subscribe in `App.tsx` via `useSyncExternalStore` (with cached snapshots in `PluginRegistry`), mount `PluginsPanel` in Settings / LeftToolPanel wired to `workspaceGateway` plugin methods, and add `RichStatusBar.test.tsx` + `App.test.tsx` coverage.

8. **[TESTING] Untested `host_mind_read`, `host_search_notes`, and Mind-switching isolation**
   - **Where:** `internal/plugins/plugins_test.go`, `internal/bootstrap/workspace_service_test.go`
   - **What & Why:** `host_mind_read`, `host_search_notes`, `Deps.Searcher`, `requireActiveMind` failures, and Mind-switch plugin isolation have 0% test coverage.
   - **How to Fix:** Add a WASM test fixture exercising `host_mind_read` (including `.braindump/` block) and `host_search_notes` in `plugins_test.go`, plus Mind-switch and no-active-Mind tests in `workspace_service_test.go`.

---

## 🟡 Important — Address Soon

### Security
1. **Weak `pluginID` validation** (`internal/plugins/service.go:262-268`, `frontend/src/plugins/PluginsPanel.tsx:149,164`): Enforce a strict slug regex (`^[a-z0-9][a-z0-9_-]{0,63}$`) to prevent `:` namespace collisions and JS `Object.prototype` key collisions (`Object.hasOwn` in `PluginsPanel.tsx`).
2. **`.wasm` SHA-256 digest pinning on grants** (`internal/plugins/types.go:53-57`, `internal/plugins/service.go:88-185`): Store `EntrypointSHA256` in `PluginGrantState` on grant/enable and verify it in `InvokePlugin` so a swapped `.wasm` binary cannot silently inherit old permissions.
3. **Host resource quotas & max `.wasm` size** (`internal/plugins/runtime.go:134-192`, `internal/plugins/service.go:168`): Cap `.wasm` file reads (e.g. 10 MiB) and enforce per-invocation quotas on `host_mind_write` bytes/calls and `host_emit_event` count/payload size.

### Architecture & Code Quality
4. **Remove dead `CapTodosRead` (`"todos:read"`)** (`internal/plugins/types.go:18,27`, `frontend/src/plugins/PluginRegistry.ts:39`): YAGNI — no `host_todos_read` host function exists.
5. **Fail-fast `Deps.Searcher` in `plugins.NewService`** (`internal/plugins/service.go:34-55`): Require `Searcher != nil` (`ErrNilSearcher`) instead of silently turning `host_search_notes` into a no-op.
6. **Use injected `s.clock.Now()` in `WorkspaceService.InvokePlugin`** (`internal/bootstrap/plugin_service.go:112,127`) instead of `time.Now()` / `time.Since()`.
7. **Decompose `buildHostModule` & `plugin_service.go` / `PluginRegistry.ts` boilerplate**: Extract named methods on `sandboxContext`, `activePluginService(ctx)` in `plugin_service.go`, and `registerById` in `PluginRegistry.ts`.

### Performance & Observability
8. **Unconditional execution timeout & bounded `host_mind_read`** (`internal/plugins/runtime.go:41-45, 126-130`): Always wrap `ctx` with `context.WithTimeout(ctx, timeout)` (so long caller deadlines can't bypass the 5s cap), and read via `OpenReader` + `io.LimitReader(rc, maxGuestReadBytes+1)`.
9. **Prefix-scoped manifest discovery & isolation** (`internal/plugins/service.go:198-219`): Avoid failing all of `ListPlugins` on a single malformed `plugin.json` (log warning and skip/surface error), and log `ListPlugins` errors in `plugin_service.go`.
10. **Consistent `"error"` log key, `payloadBytes`/`outputBytes`, and startup sandbox limits** (`internal/bootstrap/plugin_service.go`, `internal/plugins/service.go`): Standardize log key `"error"`, log `payloadBytes`/`outputBytes`, and log effective `executionTimeout`/`memoryLimitPages`.
11. **Frontend error isolation & per-ID busy state** (`PluginRegistry.ts`, `RichStatusBar.tsx`, `PluginsPanel.tsx`): Wrap `PluginRegistry.notify()` listeners and `RichStatusBar` `item.onClick` in `try/catch`; use `busyIds: Record<string, boolean>` in `PluginsPanel.tsx` instead of a single `busyId`.

### Testing
12. **Expand unit tests**: Table-driven `invokeWASM` error tests (corrupt WASM, missing export, missing `alloc`, OOB return, `outLen == 0`), `validateManifest`/`validatePluginID`/capability revocation/`grants.json` corruption tests, `PluginRegistry` stale-disposer/unsubscribe/`codeBlocks`-missing tests, and `PluginsPanel` empty/disabled/busy/revocation/error-alert tests.

---

## 🟢 Suggestions — When Time Allows

- **Architecture / Quality:** Separate `0` error sentinel from empty-slice output in host ABI; add `defer s.mu.RUnlock()` helper in `InvokePlugin`; share `buildEchoWASM()` helper across Go tests.
- **Security:** Enforce granted capabilities are a subset of `manifest.Capabilities` and deduplicate; reject `\` in `Entrypoint` and use `path.Clean`.
- **Observability / Performance:** Emit per-plugin invocation/timeout/host-call counters; separate `compileMs` vs `execMs`; bound concurrent `InvokePlugin` executions with a semaphore; truncate multi-megabyte plugin outputs in `PluginsPanel.tsx`; scope `PluginsPanel` errors per plugin ID (`errorById`).
- **Testing:** Check all setup errors in `plugins_test.go`/`workspace_service_test.go`; assert `DurationMs` with `FixedClock`; add `-race` concurrency test for `plugins.Service`; test `host_emit_event` empty topic.

---

## ✅ What's Done Well

- **Pure-Go `wazero` Isolation:** Zero WASI/OS/FS/network host imports, `WithCloseOnContextDone(true)`, `WithMemoryLimitPages(256)` (16 MiB), and deferred cleanup of runtime/compiled/module.
- **Default-Deny & `events/` Lockbox:** Plugins default to disabled with zero grants; `host_mind_write` enforces `WriteScopeUser`; `host_emit_event` prefixes topics with `plugin:<id>:`.
- **Self-Contained Real WASM Tests:** `plugins_test.go` builds minimal WASM 1.0 binaries in-memory with zero external toolchain dependencies.
- **Identity-Checked Disposers & Fail-Fast DI:** `PluginRegistry` guards disposers with `map.get(id) === item`, and `plugins.NewService` fails fast on nil `MindFS`/`Clock`/`EventBus`.

---

## Reviewer Summary

| Domain        | Critical 🔴 | Important 🟡 | Suggestions 🟢 |
| ------------- | ----------- | ------------ | -------------- |
| Security      | 1           | 4            | 4              |
| Architecture  | 1           | 4            | 3              |
| Code Quality  | 2           | 6            | 5              |
| Performance   | 2           | 5            | 4              |
| Testing       | 3           | 5            | 4              |
| Observability | 1           | 5            | 4              |
| **Raw Total** | **10**      | **29**       | **24**         |

*(Deduplicated into 8 Critical and 12 Important items above.)*

---

## Remediation Status & Documented Suggestions

### Fixed (Critical & Important)
- **Security:** Blocked `.braindump` and `.braindump/...` reads in `host_mind_read`; enforced strict slug `pluginIDPattern` (`^[a-z0-9][a-z0-9_-]{0,63}$`) + `Object.hasOwn` in `PluginsPanel.tsx`; added `EntrypointSHA256` digest pinning on grant/enable with `ErrDigestMismatch` verification on invoke; enforced `maxWASMFileBytes` (10 MiB) and per-invocation `host_mind_write` / `host_emit_event` quotas.
- **Architecture & Quality:** Added dedicated `pluginMu` on `WorkspaceService` with atomic `pluginServiceForMind` creation/caching; guarded `mod.Memory() == nil` in `invokeWASM` and shared `readGuestBytes`; removed dead `CapTodosRead` (`todos:read`); required `Deps.Searcher != nil` (`ErrNilSearcher`); replaced `time.Now()` with `s.clock.Now()` in `WorkspaceService.InvokePlugin`; extracted `sandboxContext` host methods, `activePluginService`, and `PluginRegistry.registerById`.
- **Performance & Observability:** Added shared `wazero.CompilationCache` on `plugins.Service` closed via `WorkspaceService.Close(ctx)`; replaced `SearchNotes` full-Mind scan with bounded Mind-scoped `mindPluginSearcher`; enforced unconditional `context.WithTimeout` in `invokeWASM` and bounded `OpenReader` + `io.LimitReader` in `hostMindRead`; added structured `slog` logging across host-call denials/errors, `ListPlugins`, startup sandbox limits, and `payloadBytes`/`outputBytes` with consistent `"error"` keys.
- **Frontend & Testing:** Instantiated `PluginRegistry` in `main.tsx`, subscribed via `useSyncExternalStore` in `App.tsx` (with cached snapshots in `PluginRegistry`), mounted `PluginsPanel` in Settings, isolated listener/`onClick` errors, switched `PluginsPanel` to per-ID `busyIds`, and added tests for `host_mind_read` (`.braindump/` block), `host_search_notes`, `ErrDigestMismatch`, `invokeWASM` error branches, Mind-switching isolation, `RichStatusBar` `pluginItems`, `PluginRegistry` stale disposers, and `App.tsx` integration.

### Documented Suggestions (Deferred for Future Polish)
1. **Architecture & Quality:** Distinguish `0` error sentinel from empty-slice output in host ABI; share `buildEchoWASM()` helper across Go tests; enforce granted capabilities are a subset of `manifest.Capabilities` and deduplicate.
2. **Observability & Performance:** Emit per-plugin invocation/timeout/host-call counters; record `compileMs` vs `execMs`; bound concurrent `InvokePlugin` executions with a semaphore; truncate multi-megabyte plugin outputs in `PluginsPanel.tsx`; scope `PluginsPanel` error alerts per plugin ID (`errorById`).
3. **Testing:** Assert `InvokeResult.DurationMs` with `FixedClock`; add `-race` concurrency test for `plugins.Service`; test `host_emit_event` empty-topic rejection.

