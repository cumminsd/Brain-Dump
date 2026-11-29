# 360° Codebase Review — Brain Dump (Post-Phase 2)

**Date:** 2026-11-29  
**Scope:** Whole-codebase review across Go (`main.go`, `cmd/`, `internal/`, `tests/`) and TypeScript/React (`frontend/src/`) following Phase 2 (`ffcaaf2`).  
**Reviewers:** 6 parallel specialist agents (Security, Architecture, Code Quality, Performance, Testing, Observability).

---

## Executive Summary

Brain Dump has a strong architectural core: `internal/config`, `internal/ports`, `internal/bootstrap`, `internal/weblinks`, `internal/updater`, `internal/assets`, `internal/templates`, and `internal/durability` use narrow interfaces, explicit fail-fast validation, zero `if env == "test"` branches, strong SSRF/Ed25519/SQL-injection protections, and a clean 5-tier `Taskfile.yml` test pyramid (unit `-race`, integration, regression, perf, load, and 26 Vitest files / 113 tests).

However, **four systemic gaps** must be resolved before Phase 3:
1. **Desktop wiring & lifecycle**: `main.go` and `frontend/src/App.tsx` still contain Phase 0/1 wiring gaps (importing `internal/testkit` in production, bypassing `WindowCoordinator.Bootstrap`, lacking a `Container.Close(ctx)` graceful shutdown flush, and passing hardcoded stubs in `App.tsx` + `LeftToolPanel.tsx`).
2. **Test doubles & split-brain UI**: Test fakes (`internal/session/fakes.go`, `internal/mind/adapters.go`) are compiled into production packages, `WorkspaceLayout.tsx` runs a hidden `0x0` Dockview host alongside a custom pane DOM and mutates `globalThis.ResizeObserver`, and `internal/adapters/system` has `0%` test coverage.
3. **Reliability & performance hazards**: `myersDiff` (`internal/durability/history/diff.go`) has $O((N+M)^2)$ memory growth, `WindowCoordinator` holds `c.mu` across blocking driver/disk I/O, `Indexer`/`Trash` read entire binary assets into RAM to hash them, `PdfView` lacks `renderTask.cancel()`, and background `AfterFunc` timers swallow persistence errors silently.
4. **Security hardening**: `LocalVaultSecretStore` stores plaintext JSON, `sanitizeSvg` in `mermaidAdapter.ts` uses an incomplete blocklist, `SandboxedMindFS` / `OSExternalFileOpener` lack symlink resolution (`EvalSymlinks`), `frontend/index.html` lacks a CSP, and `xlsx@^0.18.5` has known CVEs.

---

## 🔴 Critical — Address Immediately

### 1. `[ARCH / QUALITY / TESTING]` Production Dependency on `internal/testkit` & Test Fakes in Production Packages
- **Where:** `main.go`, `internal/session/fakes.go`, `internal/mind/adapters.go`
- **What & Why:** `main.go` imports `internal/testkit` (`testkit.NewInMemoryEventBus`) into the production desktop binary. Additionally, `InMemoryGlobalSessionStore`, `FakeNativeWindowDriver` (`internal/session/fakes.go`), and `MemoryDirScaffolder`, `MemoryRegistryStore` (`internal/mind/adapters.go`) are compiled into non-`_test.go` production packages.
- **How to Fix:** Move the production in-process event bus to `internal/adapters/system`, move `cloneUISession` to `internal/session/types.go`, and relocate all in-memory/fake test doubles to `internal/testkit` or `*_test.go`.

### 2. `[ARCH / OBS]` Missing Graceful Shutdown Lifecycle & Bypassed Window Coordinator in `main.go`
- **Where:** `main.go`, `internal/bootstrap/container.go`
- **What & Why:** `main.go` registers no Wails `OnShutdown` hook or OS signal handler, and `bootstrap.Container` has no `Close(ctx)` method—so `WindowCoordinator.Close()`, `SessionManager.Flush()`, `autosave.Coordinator.Close()`, `index.WatcherService.Close()`, and SQLite `Store.Close()` are never called on exit. Additionally, `main.go` bypasses `WindowCoordinator.Bootstrap(ctx)` and `wailsWindowDriver` silently falls back to a hardcoded `1920x1080` display or returns `nil` when `d.app == nil`.
- **How to Fix:** Add `Container.Close(ctx)` wired to Wails shutdown, call `WindowCoordinator.Bootstrap(ctx)` on startup, and return explicit errors from `wailsWindowDriver` when `app == nil` or no displays are available.

### 3. `[OBS / ARCH]` Background Timer & Event-Handler Errors Silently Swallowed
- **Where:** `internal/durability/autosave/autosave.go`, `internal/session/manager.go`, `internal/session/coordinator.go`, `frontend/src/workspace/WorkspaceLayout.tsx`
- **What & Why:** `autosave.Coordinator` (`_ = c.Tick(...)`), `SessionManager.ScheduleSave` (`_ = m.Flush(...)`), `WindowCoordinator` (`_, _ = c.ApplyFileMove(...)`), and `WorkspaceLayout.tsx` (`void saveFn(...)`, `void handleUndockPane(...)`) discard disk-full, permission, or IPC errors silently without logging or emitting error events to the Status Bar.
- **How to Fix:** Log and emit explicit error events (e.g., `durability.error`, `session.error`) over `WindowEventBus` and handle async rejections in `WorkspaceLayout.tsx`.

### 4. `[ARCH / OBS / QUALITY]` Hardcoded Stubs & Split-Brain Dockview UI in Frontend
- **Where:** `frontend/src/App.tsx`, `frontend/src/workspace/WorkspaceLayout.tsx`, `frontend/src/workspace/LeftToolPanel.tsx`, `frontend/src/workspace/RichStatusBar.tsx`, `internal/bootstrap/container.go` (`SystemService.HealthStatus`)
- **What & Why:**
  - `App.tsx` passes hardcoded `"Work Mind"`, `() => new ArrayBuffer(0)` to `createViewerDeps`, omits `gateway` on `WorkspaceLayout`, and never subscribes to backend diagnostics (`index.diagnostic`, `durability.*`, `updater.status`).
  - `LeftToolPanel.tsx` hardcodes `"daily://2026-11-28"` on "Open Today's Virtual Daily Note".
  - `WorkspaceLayout.tsx` mounts Dockview into a hidden `0x0` div while rendering a separate custom pane flex tree, and mutates `globalThis.ResizeObserver` in production `useEffect`.
  - `SystemService.HealthStatus()` unconditionally returns `Ready: true`.
- **How to Fix:** Move the `ResizeObserver` polyfill to `frontend/src/test/setup.ts`, inject today's date (or clock) into `LeftToolPanel`, unify pane rendering with Dockview (or remove the unused hidden instance), wire real Wails bindings/event listeners in `App.tsx`, and surface `"error"`/`"offline"` alert states in `RichStatusBar`.

### 5. `[PERF]` $O((N+M)^2)$ Memory Explosion in Myers Diff
- **Where:** `internal/durability/history/diff.go` (`myersDiff`)
- **What & Why:** Copies the entire `2*(N+M)+1` `v` slice into `trace` at every edit step `d`, allocating ~800 MB–1.6 GB for 5,000-line modified files.
- **How to Fix:** Store only the active `[-d..d]` window per step or switch to linear-space Myers diff.

### 6. `[PERF / QUALITY]` Deadlock Risk Holding `c.mu` Across Blocking Driver & Disk I/O
- **Where:** `internal/session/coordinator.go` (`Bootstrap`, `UndockGroupToNewWindow`, `RedockWindowToMain`, `SwitchMind`, `ApplyFileMove`)
- **What & Why:** Holding `c.mu.Lock()` across `c.driver.{SpawnWindow,CloseWindow,FocusWindow}` and `c.persistLocked` can deadlock if the native window driver synchronously triggers callbacks back into `WindowCoordinator`.
- **How to Fix:** Snapshot state under `c.mu`, release the lock during driver/disk I/O, then reconcile under `c.mu`.

### 7. `[PERF]` Full-File Memory Reads Just to Hash Binary Assets
- **Where:** `internal/index/indexer.go` (`prepareEntry`), `internal/durability/trash/trash.go` (`SoftDelete`, `Restore`)
- **What & Why:** Reads entire binary attachments (e.g., 100–500 MB PDFs/audio) into `[]byte` via `ReadFile` only to compute `sha256` before indexing or `Rename`.
- **How to Fix:** Add streaming `OpenReader` / `HashFile` support to `MindFS` (or `io.Copy` into `sha256.New()`) so binary assets are hashed in bounded 32 KB chunks.

### 8. `[PERF]` Concurrent `pdf.js` `page.render()` Race on Shared `<canvas>`
- **Where:** `frontend/src/viewers/engines/pdfEngine.ts`, `frontend/src/viewers/views/PdfView.tsx`
- **What & Why:** Rapidly changing pages or zoom starts overlapping `page.render()` tasks on the same `<canvas>` because `renderTask.cancel()` is never exposed or called on cleanup.
- **How to Fix:** Cancel the active `RenderTask` in `PdfView`'s `useEffect` cleanup and await cancellation before starting the next render.

### 9. `[TESTING]` 0% Coverage on `internal/adapters/system` & Missing Global RTL `cleanup()`
- **Where:** `internal/adapters/system/adapters.go`, `frontend/src/test/setup.ts`
- **What & Why:** `LocalVaultSecretStore`, `OSBrowserOpener`, and `OSExternalFileOpener` have `0%` test coverage (and invoke `exec.CommandContext` directly without an injectable runner). In `frontend/vite.config.ts`, `globals: false` disables automatic RTL `cleanup()`, causing multi-test workspace suites to leak DOM nodes.
- **How to Fix:** Register `afterEach(cleanup)` in `frontend/src/test/setup.ts`, inject a command-runner interface into OS openers, and add unit/integration tests for `internal/adapters/system`.

---

## 🟡 Important — Address Soon

### Security & Compliance
1. **Plaintext secret storage (`internal/adapters/system/adapters.go`):** `LocalVaultSecretStore` writes unencrypted JSON to `secrets.json` using a predictable `.tmp` name without `O_EXCL` or `fsync`. Integrate OS Keychain (`go-keyring`) or encrypt at rest, and harden temp-file writes immediately.
2. **Incomplete SVG sanitizer (`frontend/src/blocks/mermaidAdapter.ts`):** `sanitizeSvg` uses a custom 4-tag blocklist missing `<foreignObject>`, `<style>`, `<use>`, `<animate>`, `<set>`, `<a>`, and `data:`/`vbscript:` URI checks. Replace with `DOMPurify` SVG profile.
3. **Symlink escape from Mind confinement (`internal/adapters/localfs/sandboxed_fs.go`, `internal/adapters/system/adapters.go`):** `resolveTarget` and `OpenFile` check paths lexically without `filepath.EvalSymlinks` / `os.Lstat`, allowing symlinks inside a Mind to escape `rootDir` or bypass the `events/` lockbox.
4. **Missing Content-Security-Policy (`frontend/index.html`):** Add a strict `<meta http-equiv="Content-Security-Policy">` restricting `script-src 'self'`, `object-src 'none'`, `base-uri 'none'`.
5. **Vulnerable `xlsx@^0.18.5` & unbounded `.pptx` decompression (`frontend/package.json`, `frontend/src/viewers/parsers/pptx.ts`):** Replace `xlsx@0.18.5` (known CVEs) and enforce slide-count + uncompressed byte limits in `parsePptx`.

### Architecture & Code Quality
6. **Duplicated Markdown scanners & core helpers:** Consolidate common-mark fence/blockquote/inline-code/WikiLink scanning (`internal/refactor` vs `internal/index` vs `internal/templates`, and `frontend/src/editor` vs `frontend/src/blocks`), `sha256Hex`, `.braindump/` reserved-path checks, and atomic file write helpers.
7. **OS adapters inside domain packages & monolithic `indexer.go`:** Move `OSDirScaffolder`/`FileRegistryStore` (`internal/mind`), `FileGlobalSessionStore` (`internal/session`), and `os.*` staging calls (`internal/updater`) behind ports/adapters; split `internal/index/indexer.go` (1,001 lines) along write/query boundaries.
8. **Mind registry race (`internal/mind/service.go`):** `CreateMind`/`OpenMind`/`SwitchMind`/`UpdateManifest` read/write `RegistryStore` outside `s.mu`.

### Performance & Reliability
9. **Unbounded `autosave` retention & missing `history` `Close()`:** Clear `buf.content` on clean flush, evict clean `ioLocks`, drain `AfterFunc` ticks in `autosave.Coordinator.Close()`, and add `Close()` to `history.Service` to release `zstd` worker pools.
10. **O(N) linear scans in `history`, `trash`, `NoteBacklinks`, and `IndexAll`:** Replace full-file `index.json` rewrites in `history`/`trash` and full-Mind disk scans in `refactor.NoteBacklinks` with SQLite queries; add an index on `events(audio_asset_path)`; skip unchanged `(mtime, size)` files in `IndexAll`; debounce `FSNotifyWatcher` and synchronize `s.cancel`.
11. **Frontend hot-path & lifecycle issues:** Avoid calling `doc.toString()` twice per keystroke and allocating state on cursor moves when `hasSelection` stays `false` in `MarkdownLiveEditor.tsx`; guard against destroyed `EditorView` in `clipboardHandler.ts`; paginate/virtualize `SheetView` and `JsonNode`; clean up `window` mouse listeners on unmount in `LeftToolPanel.tsx`.
12. **Session flush race & non-deterministic window order:** Serialize `SessionManager.Flush` and sort `incomingWS.Windows` deterministically in `SwitchMind`.

### Observability & Testing
13. **Unused `LogLevel` & swallowed SQLite/watcher/driver errors:** Wire `log/slog` at the configured `LogLevel`; surface or log ignored DB/watcher errors in `indexer.go` and `watcher.go`, driver errors in `coordinator.go`, and sanitize raw internal error strings in `updater.go` and `weblinks/service.go`.
14. **Missing tests:** Add tests for `SessionManager.ScheduleSave`, `LoadDesktopConfig()`, all 10 nil-dependency checks in `container_test.go`, `App.tsx` error/detached/routing branches, and `pdfEngine.ts` / `mermaidAdapter.ts` / `highlighter.ts`.

---

## 🟢 Suggestions — When Time Allows

- **[ARCH]** Replace untyped `WindowEventBus` `payload any` with typed event contracts; introduce a Mind-scoped sub-container in `bootstrap` for Mind switching.
- **[SEC]** Add `zstd.WithDecoderMaxMemory` + `SizeBytes` cap in `history.ReadSnapshot`; require `https://` in `updater`; restrict `WebBookmarkCard` `data:image/` favicons to raster MIME types; canonicalize `url.Parse().String()` in `OSBrowserOpener` and block IETF reserved ranges in `IsBlockedIP`.
- **[PERF]** Use `URL.createObjectURL` instead of base64 data URLs in `parsePptx`; clear poisoned singleton promises on dynamic-import failure in `highlighter.ts` / `mermaidAdapter.ts`; hoist `RegExp` in `clipboardHandler.ts`; shard WAL writes per path.
- **[QUALITY / OBS]** Extract repeated inline hex colors in `WorkspaceLayout.tsx` / `LeftToolPanel.tsx` into CSS variables; inject `AppVersion` via `-ldflags`; add Go docstrings to exported `Indexer` and `mind.Service` methods.
- **[TESTING]** Inject `ports.Clock` into `InMemoryMindFS` and `IndexAll`; add package-local unit tests for `localfs.SandboxedMindFS`; avoid brittle wall-clock thresholds in `tests/perf` if CI runners vary.

---

## ✅ Strengths

- Fail-fast configuration & dependency validation (`internal/config`, `internal/bootstrap`, `internal/mind`, `internal/updater`) with zero `if env == "test"` branches.
- Parameterized SQLite & FTS5 queries (`internal/index/store.go`), dial-time SSRF protection (`internal/weblinks/fetcher.go`), Ed25519 + constant-time SHA-256 verification (`internal/updater/updater.go`), and `WriteScopeEventEngine` lockbox enforcement (`internal/ports/ports.go`).
- Clean 5-tier `Taskfile.yml` test pyramid with deterministic `FixedClock`, zero `time.Sleep`, and `-race` verification across Go suites.

---

## Reviewer Summary

| Domain        | Critical 🔴 | Important 🟡 | Suggestions 🟢 |
| ------------- | ----------- | ------------ | -------------- |
| Security      | 0           | 5            | 4              |
| Architecture  | 3           | 5            | 3              |
| Code Quality  | 4           | 4            | 3              |
| Performance   | 4           | 11           | 5              |
| Testing       | 2           | 5            | 4              |
| Observability | 4           | 4            | 4              |
| **Raw Total** | **17**      | **34**       | **23**         |

*(Deduplicated across domains: **9 Critical**, **14 Important** themes.)*
