# 360° Codebase Review — Brain Dump (Full Repository)

**Date:** 2026-12-05  
**Scope:** Whole-codebase review across Go 1.24+ backend (`main.go`, `cmd/`, `internal/`), React 19 + TypeScript frontend (`frontend/src/`), build/task configuration (`Taskfile.yml`, `.golangci.yml`, `frontend/eslint.config.js`), and test suites (`internal/**/*_test.go`, `cmd/**/*_test.go`, `tests/{integration,load,perf,regression}/`, `frontend/src/**/*.test.ts(x)`).

---

## Executive Summary

Brain Dump has a **strong, well-disciplined core domain layer**: `ports`, `config`, `crypto`, `ai`, `plugins`, `todos`, `weblinks`, `updater`, and `index/store` demonstrate consistent fail-fast validation, pure dependency injection, parameterized SQLite queries, strict path/SSRF/XSS/WASM sandboxing, and high unit-test coverage (85–96% across core packages, with all 32 Go packages passing `go test -cover ./internal/... ./cmd/...`).

However, the **application shell and cross-cutting wiring** exhibit three top systemic risks:
1. **Security & Durability Boundary Gaps:** `main.go:383` wires a plaintext `LocalVaultSecretStore` (leaving `cipher == nil`, persisting E2EE master keys and API/cloud secrets as plaintext JSON on disk), while `WorkspaceService.ensureIndexer` silently falls back to `:memory:` SQLite and `SelectSemanticModel` lacks `modelID` path-traversal validation.
2. **God-Object Concentration & Disconnected Multi-Window Shell:** `WorkspaceService` (~3,100 LOC across 4 files) and four frontend monoliths (`App.tsx` 2,587 LOC, `WorkspaceLayout.tsx` 2,379 LOC, `LeftToolPanel.tsx` 1,855 LOC, `MarkdownLiveEditor.tsx` 1,330 LOC) concentrate unrelated responsibilities, and `WindowCoordinator` is never registered as a Wails service (leaving frontend layout persisted to `localStorage` via stubbed gateways).
3. **Scale Bottlenecks & Operability Blind Spots:** Several services (`assets.Pruner`, `todos.Service`, `events.Service`, `sync.Engine`, `history`) bypass SQLite indexes or perform $O(N)$ full-Mind/full-JSON scans, `main.go` lacks `SIGINT`/`SIGTERM` signal handling and persistent file logging, and `task test:unit` omits `./cmd/...` while Phases 4–7 lack `tests/{integration,load,perf,regression}` suites.

**Recommended Priorities:** (1) Seal `LocalVaultSecretStore` with an OS keychain key and fix `SelectSemanticModel` + `:memory:` fallback; (2) Wire `SIGINT`/`SIGTERM` shutdown, backend `*slog.Logger` in background loops, and frontend `ErrorBoundary`; (3) Decompose `WorkspaceService` and frontend monoliths while routing `Pruner`/`Todos`/`Events`/`History` through SQLite indexes.

---

## 🔴 Critical — Address Immediately

### 1. **[SECURITY]** Plaintext `LocalVaultSecretStore` Wired in Production Composition Root
- **Location:** [`main.go`](file:///home/darin/Code/Darin/note-taker/main.go#L383), [`internal/adapters/system/adapters.go`](file:///home/darin/Code/Darin/note-taker/internal/adapters/system/adapters.go#L198-L283)
- **What:** `main.go:383` initializes `ports.SecretStore` with `system.NewLocalVaultSecretStore(cfg.AppDataDir)`, leaving `cipher` as `nil`. `LocalVaultSecretStore.writeAllLocked` therefore writes all secrets—including 256-bit E2EE master keys (`braindump/mind/<id>/master_key`), wrapped keys, cloud sync tokens, and AI/STT API keys—as **plaintext JSON** in `<AppDataDir>/secrets.json`.
- **Why:** Even with `0600` file permissions, storing raw E2EE master keys in plaintext on disk defeats Argon2id passphrase wrapping and exposes all synced Minds' keys and credentials to any local process, backup, or malware running under the user account.
- **How to Fix:** Store a 32-byte sealing key in the OS keychain (`go-keyring`) and initialize `system.NewLocalVaultSecretStoreWithCipher(cfg.AppDataDir, cipher)` fail-fast at startup:
  ```go
  sealingKey, err := keyringSecretStore.GetOrCreateSealingKey("braindump-vault-key")
  if err != nil {
      logger.Error("keychain initialization failed", "error", err)
      os.Exit(1)
  }
  cipher, err := system.NewAESGCMCipher(sealingKey)
  if err != nil {
      logger.Error("secret cipher initialization failed", "error", err)
      os.Exit(1)
  }
  secretStore, err := system.NewLocalVaultSecretStoreWithCipher(cfg.AppDataDir, cipher)
  ```

### 2. **[ARCH / QUALITY]** `WorkspaceService` God Object Violating SRP, Layer Boundaries, and Pure DI
- **Location:** [`internal/bootstrap/workspace_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/workspace_service.go) (1,785 LOC), [`internal/bootstrap/media_ai_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/media_ai_service.go) (598 LOC), [`internal/bootstrap/sync_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/sync_service.go) (546 LOC), [`internal/bootstrap/plugin_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/plugin_service.go) (169 LOC)
- **What:** `WorkspaceService` spans ~3,100 lines across 4 files, holds 25+ fields and 6 mutexes (plus package-level `mindSyncLocks`), and exposes ~50+ Wails-bound methods across 10+ unrelated domains (Mind CRUD, Note/Folder CRUD, frontmatter parsing, Events/DailyNotes, Todos, SQLite/semantic search, Asset routing/pruning, Cloud Sync, Audio/STT, AI, WASM Plugins, Migration). It also performs direct `os.*` I/O (`workspace_service.go:375, 536, 819, 833-834, 846, 902, 1723`), instantiates concrete adapters inline (`recorder.NewOSCaptureDriver()`, `transcriber.ExecCommandRunner{}`, `&http.Client{}` at `workspace_service.go:197-205` and `media_ai_service.go:147-148, 290-301`), and constructs domain services on the fly.
- **Why:** Violates Single Responsibility and Dependency Inversion; lock interactions across 6 mutexes + global `mindSyncLocks` are hard to reason about, and inline OS/adapter creation bypasses `MindFS` and complicates testing.
- **How to Fix:** Split into cohesive Wails-bound application services (`MindAppService`, `NoteAppService`, `SearchAppService`, `MediaAIAppService`, `SyncAppService`, `PluginAppService`) registered in `main.go`, move frontmatter/link parsing into domain packages, and wire all OS/HTTP/SQLite factories exclusively in `main.go` → `bootstrap.BuildContainer`.

### 3. **[QUALITY / ARCH]** Monolithic Frontend Components and Dual Layout Engine
- **Location:** [`frontend/src/App.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/App.tsx) (2,587 LOC), [`frontend/src/workspace/WorkspaceLayout.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/workspace/WorkspaceLayout.tsx) (2,379 LOC), [`frontend/src/workspace/LeftToolPanel.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/workspace/LeftToolPanel.tsx) (1,855 LOC), [`frontend/src/editor/MarkdownLiveEditor.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/editor/MarkdownLiveEditor.tsx) (1,330 LOC)
- **What:** `App.tsx` mixes 30+ `useState` hooks, auto-save timers, `beforeunload` flushes, Mind/Todo/Sync/AI/Recorder/Migration orchestration, and inline modal JSX, prop-drilling 30+ callbacks into `WorkspaceLayout` and `LeftToolPanel`. `WorkspaceLayout` also mounts a shadow hidden `createDockview` instance (`WorkspaceLayout.tsx:464-514`) solely to call `toJSON()` alongside its custom `SplitNode` tree.
- **Why:** State updates in `App` trigger broad re-renders across the shell, dual layout engines risk state drift, and deeply coupled JSX + business logic is hard to test in isolation.
- **How to Fix:** Extract custom hooks (`useNoteBuffers`, `useMindWorkspace`, `useSyncController`, `useRecorderController`, `useSemanticSearch`), move modals/panels into dedicated components (`MindManagerModal.tsx`, `ExplorerPanel.tsx`, `CalendarPanel.tsx`, `SearchPanel.tsx`), and unify layout on a single engine.

### 4. **[ARCH]** Disconnected Multi-Window Session Architecture (`WindowCoordinator` vs `App.tsx`)
- **Location:** [`main.go`](file:///home/darin/Code/Darin/note-taker/main.go#L461-L464), [`frontend/src/main.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/main.tsx), [`frontend/src/App.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/App.tsx#L1547-L1557), [`frontend/src/workspace/WorkspaceLayout.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/workspace/WorkspaceLayout.tsx#L528-L551)
- **What:** `WindowCoordinator` is wired in `container.go:302-310` and `main.go:526`, but is **never registered** as a Wails service in `main.go:461-464`. `App.tsx` passes a stubbed `workspaceLayoutGateway` (`undockPaneToNewWindow: async () => ({ windowId: "main" })`, `redockWindowToMain: async () => {}`, no `saveWorkspaceSession`), while `WorkspaceLayout.tsx` persists tabs/tool-panel state to `localStorage` rather than `.braindump/workspace.json`.
- **Why:** Backend `WindowCoordinator` and frontend `WorkspaceLayout` maintain disconnected persistence, breaking multi-window undock/redock and cross-restart layout restoration.
- **How to Fix:** Register `WindowCoordinator` (or a thin `SessionAppService`) in `main.go` `Services`, bind `undockPaneToNewWindow`, `redockWindowToMain`, and `saveWorkspaceSession` in `frontend/src/main.tsx`, wire them in `App.tsx`, and remove `localStorage` layout persistence.

### 5. **[ARCH / OBS]** Silent `:memory:` SQLite Fallback, Swallowed Index Errors, and Stubbed `DirtyBuffers`
- **Location:** [`internal/bootstrap/workspace_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/workspace_service.go#L478-L540) (`ReadNote`, `ensureIndexer`), [`workspace_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/workspace_service.go#L819-L846) (`InstallSemanticModel`, `SelectSemanticModel`), [`workspace_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/workspace_service.go#L922-L924) (`DirtyBuffers`), [`workspace_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/workspace_service.go#L1371-L1438) (`SearchNotes`)
- **What:**
  1. `ensureIndexer` defaults `dbPath := ":memory:"` if `os.Stat(active.RootDir)` fails instead of returning an error.
  2. `ReadNote` and `SearchNotes` discard `IndexAll`/`IndexFile`/`ensureIndexer` errors (`_, _ = idx.IndexAll(ctx)`).
  3. `InstallSemanticModel` and `SelectSemanticModel` discard `_ = os.MkdirAll(...)` and `_ = os.WriteFile(... "active.txt")`.
  4. `WorkspaceService.DirtyBuffers` is a stub returning `nil, nil` wired into `assets.Pruner`.
- **Why:** Violates Fail-Fast (Zero Fallbacks): a transient mount/permission error silently degrades to an ephemeral `:memory:` DB, model selection silently reverts on restart, and `AssetPruner` cannot protect attachments referenced only in unsaved editor buffers.
- **How to Fix:** Reserve `":memory:"` strictly for in-memory test Minds (`RootDir == ""`), propagate `ensureIndexer`/`IndexAll`/`active.txt` errors with structured logging, and wire actual dirty buffer tracking into `ActiveBufferProvider`.

### 6. **[OBS]** No OS Signal Handling (`SIGINT`/`SIGTERM`) for Graceful Shutdown
- **Location:** [`main.go`](file:///home/darin/Code/Darin/note-taker/main.go#L370-L546)
- **What:** `main.go` uses `context.Background()` and relies solely on Wails `OnShutdown` (`main.go:471-478`) to run `winDriver.snapshotAll()` and `container.Close(shutdownCtx)`. There is no `signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)` to trigger `app.Quit()`, and the startup update check goroutine (`main.go:532-538`) is not tracked or cancelled on shutdown.
- **Why:** `SIGINT`/`SIGTERM` (terminal interrupt, OS logout/restart, process stop) can terminate the process without flushing `SessionManager`, stopping `activeRecorder`, or closing SQLite WAL connections cleanly.
- **How to Fix:** Wrap the root context in `signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)`, call `app.Quit()` when `ctx.Done()` fires, and pass a cancellable app-lifetime context to background startup tasks.

### 7. **[OBS]** Missing `*slog.Logger` and Silent Error Swallowing in Core Background Loops
- **Location:** [`internal/durability/autosave/autosave.go`](file:///home/darin/Code/Darin/note-taker/internal/durability/autosave/autosave.go#L106-L124), [`internal/assets/pruner.go`](file:///home/darin/Code/Darin/note-taker/internal/assets/pruner.go#L120-L198), [`internal/index/watcher.go`](file:///home/darin/Code/Darin/note-taker/internal/index/watcher.go#L315-L402), [`internal/session/manager.go`](file:///home/darin/Code/Darin/note-taker/internal/session/manager.go#L33-L47), [`internal/session/coordinator.go`](file:///home/darin/Code/Darin/note-taker/internal/session/coordinator.go#L78-L90)
- **What:** None of these five background workers accept `*slog.Logger`; errors are only emitted to `WindowEventBus` (never logged on the backend). Additionally, `assets.Pruner.PruneOnce` (`pruner.go:194-198`) discards metadata persistence errors via `defer func() { if metaChanged { _ = p.saveMetadata(ctx, meta) } }()`.
- **Why:** If the frontend isn't subscribed or fails during shutdown, WAL flushes, orphan deletions, watcher errors, and session saves fail with zero backend log trace.
- **How to Fix:** Inject `*slog.Logger` into all five workers (logging `Warn`/`Error` with `mindId`/`path` alongside `EventBus` emission) and log `saveMetadata` errors in `PruneOnce`.

### 8. **[OBS]** No React `ErrorBoundary`, Global Rejection Handler, and Empty `.catch()` Blocks
- **Location:** [`frontend/src/main.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/main.tsx#L217-L226), [`frontend/src/App.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/App.tsx#L434) (`lines 434, 452, 633, 763, 2158`)
- **What:** `main.tsx` renders `<App />` without an `ErrorBoundary` or `window.addEventListener("error" / "unhandledrejection")`. `App.tsx` has five empty `.catch(() => {})` blocks on `getSemanticSearchStatus`, `getRecordingStatus`, and `saveNote`.
- **Why:** Uncaught render errors crash the WebView to a blank screen with no recovery or diagnostics, and empty `.catch()` blocks hide persistent IPC/save failures.
- **How to Fix:** Wrap `<App />` in an `ErrorBoundary` with a recovery UI, register global `error`/`unhandledrejection` handlers, and log operation context in all `.catch()` handlers.

### 9. **[PERF]** Unbounded $O(N)$-per-Snapshot Flat JSON Index in Version History
- **Location:** [`internal/durability/history/history.go`](file:///home/darin/Code/Darin/note-taker/internal/durability/history/history.go#L57-L278)
- **What:** `historyIndex.Snapshots` stores every snapshot across the Mind in a single flat JSON array (`.braindump/history/index.json`). `CaptureSnapshot` appends and marshals/`fsync`s the entire `index.json` on every snapshot, while `latestForPathLocked`, `ListSnapshots`, and `ReadSnapshot` perform $O(N)$ linear scans.
- **Why:** Over a 30-day window with 1,000 active files (e.g., 20,000 snapshots), `index.json` grows to multi-MB and causes $O(N^2)$ cumulative I/O.
- **How to Fix:** Move snapshot metadata into SQLite (or per-path sharded index files) with indexes on `(path, created_at_ns DESC, seq DESC)` and `purge_after_ns`.

### 10. **[PERF]** Full-Mind Sequential Disk Scans & Re-Parsing Bypassing SQLite Index
- **Location:** [`internal/assets/pruner.go`](file:///home/darin/Code/Darin/note-taker/internal/assets/pruner.go#L289-L309), [`internal/todos/service.go`](file:///home/darin/Code/Darin/note-taker/internal/todos/service.go#L220-L256), [`internal/events/service.go`](file:///home/darin/Code/Darin/note-taker/internal/events/service.go#L389-L613)
- **What:** `Pruner.collectReferencedAssets`, `todos.QueryTodos`, `events.CompileDailyNote`, `events.RescheduleEvent`, and `events.DeleteEvent` call `ListFiles` and sequentially read + parse every `.md` file on disk, bypassing `index.Indexer` (`FindUnreferencedAssets`, `QueryTodos`, `ListEventsByDate`, `GetIncomingLinks`).
- **Why:** In a Mind with 5,000–10,000 Notes/Events, a single Todo refresh, Daily Note open, or prune tick triggers 5,000–10,000 serial file reads and Markdown parses.
- **How to Fix:** Inject a narrow index-query port backed by `index.Indexer` into `assets.Pruner`, `todos.Service`, and `events.Service` so queries hit SQLite indexes and mutations only touch files returned by `GetIncomingLinks`.

### 11. **[PERF]** Unserialized `SyncOnce`, Sequential Full-Mind Hashing, Non-Atomic Cloud CAS, and Unbounded `sync-base`
- **Location:** [`internal/sync/engine.go`](file:///home/darin/Code/Darin/note-taker/internal/sync/engine.go#L74-L239), [`internal/sync/remote/blob.go`](file:///home/darin/Code/Darin/note-taker/internal/sync/remote/blob.go#L66-L198)
- **What:**
  - `Engine.SyncOnce` / `ResolveConflictsWithContent` has no `sync.Mutex` guard, allowing overlapping syncs to race on `sync-state.json`.
  - `syncInternal` sequentially SHA-256 hashes every file in the Mind on every sync pass, ignoring `(mtime, size)` unchanged checks.
  - `uploadLocalFile` + `BlobSyncAdapter.PutObject` perform duplicate `Exists` round-trips per upload.
  - `PutManifestCAS` checks `Attributes` ETag then calls `WriteAll(..., nil)` without a server-side conditional write (`IfMatch` / `BeforeWrite`), leaving a multi-device TOCTOU race.
  - `saveBaseSnapshot` (`engine.go:791-800`) writes `.braindump/sync-base/<sha>` and never prunes obsolete SHAs.
- **Why:** Re-hashes gigabytes of attachments per sync, risks `sync-state.json` corruption and `manifest.json` clobbering across devices, and leaks disk space in `sync-base/`.
- **How to Fix:** Add `syncMu` on `Engine`, skip hashing when `(mtime_ns, size)` matches `sync-state.json`, parallelize hashing/transfers with a bounded pool, remove duplicate `Exists`, use conditional `BeforeWrite` in `PutManifestCAS`, and prune unreferenced `sync-base/` files.

### 12. **[PERF]** $O(\text{lines})$ Scans & Full-Document Serialization on Every Keystroke/Cursor Move
- **Location:** [`frontend/src/editor/MarkdownLiveEditor.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/editor/MarkdownLiveEditor.tsx#L187-L799), [`frontend/src/editor/livePreviewExtension.ts`](file:///home/darin/Code/Darin/note-taker/frontend/src/editor/livePreviewExtension.ts#L285-L809)
- **What:** `EditorState.changeFilter` calls `findProtectedEventsFooterSpan` (scanning line 1 to `doc.lines`) and `EditorView.updateListener` calls `update.state.doc.toString()` on every keystroke; `decorateFencedCodeBlocks` and `EditorState.transactionFilter` (`findCollapsedFenceRanges`) scan from line 1 on every keystroke and cursor movement.
- **Why:** On large Notes (5,000+ lines), every keystroke and arrow-key press performs multiple $O(\text{lines})$ scans and a full-document string allocation on the UI thread.
- **How to Fix:** Cache footer and fenced-block ranges in CodeMirror `StateField`s updated only when `tr.docChanged` is true, and defer/debounce `doc.toString()` serialization outside the synchronous `updateListener`.

### 13. **[TESTING]** `cmd/...` Unit Tests Excluded from `task test` / `task test:unit`
- **Location:** [`Taskfile.yml`](file:///home/darin/Code/Darin/note-taker/Taskfile.yml#L40-L42)
- **What:** `test:unit` runs `go test -race ./internal/...`, omitting `./cmd/...` (`cmd/migrate/main_test.go` and `cmd/release-manifest/main_test.go`).
- **Why:** Regressions in the Obsidian migration CLI or signed release manifest generator silently pass `task test`.
- **How to Fix:** Update `Taskfile.yml:42` to `go test -race ./internal/... ./cmd/...`.

### 14. **[TESTING]** Unverified Security/FS Primitives in `localfs` and `ports`
- **Location:** [`internal/adapters/localfs/sandboxed_fs.go`](file:///home/darin/Code/Darin/note-taker/internal/adapters/localfs/sandboxed_fs.go#L217-L239), [`internal/ports/ports.go`](file:///home/darin/Code/Darin/note-taker/internal/ports/ports.go#L111-L132)
- **What:** `SandboxedMindFS.CreateDir`, `RemoveDir`, and `ListDirs` (61.2% pkg coverage) and `ports.ValidatePublicExternalURL` (52.1% pkg coverage) have zero direct unit tests.
- **Why:** These enforce `events/` and `.braindump/` directory lockboxes and SSRF IP/hostname blocking.
- **How to Fix:** Add table-driven tests in `sandboxed_fs_test.go` (scope rejections, symlink escapes) and `ports_test.go` (loopback, RFC1918, `169.254.169.254`, `.local`/`.internal`, trailing-dot hosts).

### 15. **[TESTING]** No `tests/{integration,regression,load,perf}` Suites for Phases 4–7
- **Location:** `tests/integration/`, `tests/regression/`, `tests/load/`, `tests/perf/`
- **What:** All four `tests/` suites only cover Phases 1–3 (`p1_w1`–`p3_w3`). Phases 4–7 (`migrate`, `sync`, `recorder`, `transcriber`, `ai`, `semantic`, `plugins`) have no cross-package integration, regression, load, or benchmark suites.
- **Why:** Cross-subsystem interactions (E2EE sync + SQLite + `SandboxedMindFS`, WASM plugin load/timeouts, Obsidian migration on real `SandboxedMindFS`) are never exercised end-to-end under `-race`.
- **How to Fix:** Add `p4_*`–`p7_*` test suites across `tests/{integration,regression,load,perf}/`.

---

## 🟡 Important — Address Soon

### Security
1. **Path traversal via unvalidated `modelID` in `SelectSemanticModel` (`internal/bootstrap/workspace_service.go:825-849`):** `SelectSemanticModel` passes user-supplied `modelID` directly to `IsModelInstalled` and `filepath.Join(modelsDir, trimmedID)` without validating against `BuiltInModelCatalog()` or rejecting `..`/separators. Validate `trimmedID` against known catalog specs first.
2. **Unverified model downloads without pinned SHA-256 (`internal/semantic/catalog.go:75-146`):** `DownloadModelFiles` downloads `config.json`, `vocab.txt`, and `model.safetensors` over HTTPS without verifying pinned SHA-256 digests. Add per-file SHA-256 hashes to `ModelSpec` and verify before rename.
3. **Cloud AI / STT endpoints lack public-host SSRF validation (`internal/bootstrap/container.go:341`, `internal/ai/provider.go:61-74`, `internal/transcriber/cloud_stt.go:93-105`):** Non-`ollama` endpoints only check `https://` without `ports.ValidatePublicExternalURL` or a dial-time private-IP guard, risking authenticated `POST` SSRF from a synced `.braindump/ai-settings.json`.
4. **Missing regular-file and size checks in `ImportLocalFiles` (`internal/bootstrap/workspace_service.go:888-919`):** Calls `os.ReadFile(localPath)` without `os.Lstat` (`Mode().IsRegular()`) or max-size bounds.
5. **Updater HTTP client allows `https://` -> `http://` redirects (`main.go:598`, `internal/updater/adapters.go:180-204`):** Add a `CheckRedirect` hook enforcing `requireHTTPS(req.URL.String())` and capping hops.

### Architecture
1. **Two-phase post-construction mutation (`internal/bootstrap/container.go:372-376`, `main.go:452-454`):** `SystemService` has 4 unexported fields mutated after `NewSystemService`, and `WorkspaceService` exposes 6 post-construction `Set*`/`Configure*` setters. Pass `SystemServiceDeps` and `SemanticDeps` into `BuildContainer`.
2. **Package-level `mindSyncLocks` & infrastructure leakage (`internal/bootstrap/sync_service.go:80, 153`):** Move `var mindSyncLocks stdsync.Map` onto the sync service instance (cleaned up on Mind delete/close), and move `DefaultRemoteStoreFactory` (`gocloud.dev/blob/*`, `go-git`) into `internal/adapters/remote`.
3. **Missing lock in `events.Service.DeleteEvent` & TOCTOU in `mind.Service.ListMinds` (`internal/events/service.go:449-521`, `internal/mind/service.go:568-609`):** Acquire `s.mu.Lock()` in `DeleteEvent` and keep `ListMinds` registry read-modify-write atomic under `s.mu.Lock()`.

### Code Quality
1. **DRY: Duplicated YAML frontmatter, event timestamp, and asset category parsing:** Re-implemented across `workspace_service.go:1553-1606`, `events/markdown.go:26-131`, `index/parser.go:18-96`, and `refactor/markdown_scanner.go:135`. Extract shared helpers.
2. **DRY: Duplicated linear Markdown search (`workspace_service.go:1439-1478` vs `plugin_service.go:19-56`):** `mindPluginSearcher.SearchFTS` duplicates the disk scan and bypasses SQLite FTS5.
3. **Overly long multi-responsibility functions:** `WorkspaceService.SearchNotes` (121 lines), `migrate.Service.Execute`, and `sync.Engine.syncInternal` mix orchestration with low-level details; split into cohesive helpers.
4. **DRY: Repeated path normalization across Go & TS:** `path.Clean(strings.ReplaceAll(...))` is repeated in 9+ places in `workspace_service.go` and `refactor`/`index`; `normalizeDisplayPath` (`dateHelpers.ts:30`) is duplicated in `LeftToolPanel.tsx` and `tabModel.ts`.

### Performance
1. **Global WAL mutex held across atomic disk I/O (`internal/durability/wal/wal.go:250-352`):** `RecordBuffer` and `AckSaved` hold global `j.mu` across per-path `.wal` `WriteFileAtomic`/`Remove`. Perform per-path `.wal` I/O outside `j.mu`.
2. **Un-debounced synchronous disk writes on geometry updates (`internal/session/coordinator.go:595-606`):** `UpdateWindowGeometry` calls `c.persist(ctx)` synchronously at 30–60Hz during window drag/resize instead of delegating to `SessionManager.ScheduleSave` (300ms debounce).
3. **Full-table linear vector scan with per-row slice allocations (`internal/index/embeddings.go:278-309`, `internal/semantic/search.go:39-48`):** `SearchSemantic` allocates a `[]float32` per chunk row on every query (~75 MB at 50k chunks). Compute cosine similarity directly over raw `[]byte` BLOBs or cache decoded vectors.
4. **~1.5 GiB peak RAM spike in `StopRecording` (`internal/recorder/capture_linux.go:240-250`, `internal/recorder/wav.go:30`):** Reads both raw streams and encodes the full WAV in RAM. Stream-interleave in 64 KiB chunks directly to a temp WAV file.
5. **Unbounded `fileLocks` map in `todos.Service` (`internal/todos/service.go:43-52`):** Mutexes inserted per file are never evicted; adopt ref-counted eviction from `autosave.Coordinator.lockPath`.
6. **Blocking directory walk inside `FSNotifyWatcher.pump` (`internal/index/watcher.go:128, 210-217`):** `addTreeAndCatchUp` sends synchronously on `w.events` (cap 256) inside `pump`, risking `fsnotify` kernel buffer overflow on large directory additions.

### Testing
1. **Low coverage in `cmd/release-manifest/main.go` (38.3%):** `parsePrivateKeyBase64` (0%) and `generateAndSignManifest` error/validation branches are untested.
2. **Untested sync URL/merge branches (`internal/bootstrap/sync_service.go:104-203, 421-440`):** `validateBlobBucketURL`, `normalizeGitRemoteURL`, `DefaultRemoteStoreFactory`, and `ResolveSyncConflictsWithMerge` lack unit tests.
3. **Real `time.Sleep` polling in unit tests:** Found in `manager_flush_test.go:107`, `workspace_service_test.go:757, 1511`, `coordinator_concurrency_test.go:280`, `blob_test.go:97`, and `mind/service_test.go:329`. Replace with channel/barrier synchronization and `FixedClock`.
4. **Hardcoded `time.Now()` where `ports.Clock` should be used:** `media_ai_service.go:207, 522, 546, 571`, `plugins/runtime.go:71, 113`, `index/indexer.go:367`, and `sync/remote/git.go:336`.
5. **Untested frontend utility/presentational modules:** `urlSafety.ts`, `miniMarkdown.tsx`, `jsonParser.ts`, `sourceTokenizer.ts`, `useCopy.ts`, `HighlightToolbar.tsx`, `markdownScan.ts`, `EventCard.tsx`, `useOptimisticTodoToggle.ts`, `SlideView.tsx`, `DocxView.tsx`, `ImageView.tsx`, `pdfEngine.ts`.

### Observability
1. **No startup configuration banner logged (`main.go:373-455`):** Log non-secret effective config (`AppVersion`, `LogLevel`, `AppDataDir`, `DefaultMindsDir`, `E2EEEnabled`, `Updater` state, `GOOS`/`GOARCH`) at startup.
2. **Stderr-only logging with no persistent log file (`main.go:380-381`):** GUI desktop launches discard `os.Stderr`; tee `slog` to a rotated file under `<AppDataDir>/logs/braindump.log`.
3. **Untracked Asset Pruner goroutine on shutdown (`internal/bootstrap/workspace_service.go:968-985`):** Track `StartScheduler` with a `sync.WaitGroup` and wait in `stopAssetPruner`.
4. **Shallow `HealthStatus` & unlogged workspace mutations (`container.go:189-207`, `workspace_service.go`):** Extend `HealthStatus` to check active Mind SQLite/pruner/sync health and log backend errors on document/asset mutations.

---

## 🟢 Suggestions — When Time Allows

### Security
1. **Validate decrypted remote paths early in `sync.Engine.syncInternal` (`internal/sync/engine.go:189-207`)** using `ports.NormalizeMindPath` immediately upon manifest decoding.
2. **Document & regression-test SVG asset security invariant (`internal/assets/opener.go:28-32`)** ensuring `.svg` stays excluded from `safeOpenExts`.

### Architecture
1. **Define shared `ports.RefactorMovedEvent`** to remove the `json.Marshal`/`Unmarshal` fallback in `WindowCoordinator.extractMovePaths` (`internal/session/coordinator.go:717-747`).
2. **Segregate `WorkspaceGateway` (`frontend/src/App.tsx:141-251`)** into focused interfaces (`NoteGateway`, `SyncGateway`, `MediaGateway`, `PluginGateway`) to eliminate 40+ optional methods.

### Code Quality
1. **Named constants for magic numbers** in `main.go` (`300ms`, `150ms`, X11 tolerance `[-16..16, -64..64]`, `attempt < 20`), `workspace_service.go` (`100ms`), and `App.tsx` (`500ms`).
2. **Tighten linter rules** in `.golangci.yml` (add `gocritic`/`revive`) and `frontend/eslint.config.js` (complexity/line-count warnings).

### Performance
1. **UTF-8 rune-safe truncation** in `internal/index/embeddings.go:160` and `internal/semantic/chunker.go:51` (`utf8.RuneStart`).
2. **Parallelize `RemoveIncomingLinks` (`internal/refactor/service.go:150-163`)** with `runBoundedGather` + `bytes.Contains` pre-filter.
3. **Cache `bundledLanguages`** in `frontend/src/blocks/highlighter.ts:78` alongside `ensureHighlighter()`.

### Testing
1. **Test `internal/testkit/fakes.go` contract parity (27.7% coverage)** for `CreateDir`/`RemoveDir`/`ListDirs`/`Rename`, `FakeSecretStore`, `InMemoryEventBus`, and `FakeBrowserOpener`.
2. **Split oversized test files** (`App.test.tsx` 2,181 LOC, `workspace_service_test.go` 1,603 LOC) by domain.
3. **Extract & unit-test `main.go` window geometry filter** (`snapshotWindow` GTK4 `(0,0,0,0)` guard).

### Observability
1. **Add `BRAINDUMP_LOG_FORMAT=json` & correlation IDs** (`opId` / `syncRunId`) in `context.Context`.
2. **Expose lightweight atomic counters** (autosave flushes/errors, pruner trashed/purged, sync duration/bytes) in `SystemService.HealthStatus`.
3. **Log rollback cleanup failures in `cmd/migrate/main.go:171`** instead of `_ = os.RemoveAll(targetRoot)`.

---

## ✅ Strengths

- **Strict Sandboxing & Input Validation:** Parameterized SQLite queries everywhere; `SandboxedMindFS` & `pathguard` enforce Mind-root confinement, symlink rejection, and `events/` + `.braindump/` lockboxes; `weblinks.NewSafeHTTPClient` blocks private IPs at dial time; `MermaidBlock` + `docxEngine` enforce strict DOMPurify/HTML sanitization; `wazero` plugins enforce 16 MiB memory limits, 5s timeouts, and SHA-256 pinning; `updater` enforces Ed25519 signature + anti-downgrade verification.
- **Clean Core Domain Packages:** `config`, `events`, `todos`, `ai`, `plugins`, `recorder`, `semantic`, `sync/engine`, `autosave`, and `session/coordinator` validate dependencies fail-fast, avoid environment branching, and use narrow `ports` interfaces.
- **Strong Automated Test Hygiene:** Zero `nolint` / `eslint-disable` / `@ts-ignore` suppressions, zero `vi.mock()` calls in frontend tests, consistent `t.Parallel()` + `t.TempDir()` + `testkit` fakes in Go, and 85–96% statement coverage across core domain packages.
- **Thoughtful Performance Engineering in Hot Modules:** `store.go` WAL + targeted indexes, `indexer.go` `(mtime, size)` skip + prepared batch transactions, `autosave.go` clean-buffer memory release + ref-counted locks, `minilm.go` scratch-buffer reuse, and `PdfView`/`SheetView` cancellation and pagination.

---

## Coverage

- **Security:** `main.go`, `go.mod`, `internal/adapters/{localfs,pathguard,system}`, `internal/crypto`, `internal/sync`, `internal/bootstrap/*`, `internal/config`, `internal/ports`, `internal/weblinks`, `internal/updater`, `internal/plugins`, `internal/ai`, `internal/transcriber`, `internal/index`, `internal/assets`, `internal/migrate`, `internal/semantic`, `frontend/src/{blocks,viewers}`.
- **Architecture:** `main.go`, `internal/bootstrap/*`, `internal/ports`, `internal/config`, `internal/mind`, `internal/events`, `internal/refactor`, `internal/todos`, `internal/session`, `internal/sync`, `internal/plugins`, `internal/ai`, `frontend/src/{main.tsx,App.tsx,workspace/WorkspaceLayout.tsx,plugins/PluginRegistry.ts,viewers/defaultDeps.ts}`.
- **Code Quality:** `.golangci.yml`, `frontend/eslint.config.js`, `Taskfile.yml`, `main.go`, `cmd/{migrate,release-manifest}`, `internal/{config,bootstrap,events,refactor,todos,index,durability,session,sync,ai,plugins,recorder,semantic,migrate,assets}`, `frontend/src/{App.tsx,workspace,editor,features,blocks,viewers}`.
- **Performance:** `internal/{index,semantic,durability,session,refactor,assets,events,todos,sync,recorder,weblinks,adapters/system}`, `frontend/src/{editor,blocks,viewers}`.
- **Testing:** `Taskfile.yml`, `internal/testkit`, `internal/**/*_test.go`, `cmd/**/*_test.go`, `tests/{integration,load,perf,regression}`, `frontend/src/**/*.test.ts(x)` (including `go test -cover ./internal/... ./cmd/...`).
- **Observability:** `main.go`, `internal/{config,bootstrap,durability/autosave,index,assets,session,sync,recorder,plugins,updater,ai,transcriber,adapters/system}`, `cmd/{migrate,release-manifest}`, `frontend/src/{main.tsx,App.tsx}`.

---

## Reviewer Summary

| Domain | Critical 🔴 | Important 🟡 | Suggestions 🟢 |
| --- | ---: | ---: | ---: |
| Security | 1 | 5 | 3 |
| Architecture | 3 | 4 | 4 |
| Code Quality | 2 | 5 | 3 |
| Performance | 4 | 6 | 3 |
| Testing | 3 | 5 | 3 |
| Observability | 3 | 5 | 3 |
| **Raw Total** | **16** | **30** | **19** |

*(Note: Overlapping findings across reviewers—such as `WorkspaceService` decomposition, frontend monoliths, silent `:memory:` fallback, `mindSyncLocks`, and `PutManifestCAS`—are consolidated into unified entries above.)*
