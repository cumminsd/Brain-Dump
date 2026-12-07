# 360° Codebase Review — Brain Dump (2026-12-07 Delta & Baseline Check)

**Date:** 2026-12-07  
**Baseline:** [2026-12-05 Full Codebase 360° Review](2026-12-05-full-codebase-360-review.md)  
**Scope:** Delta across 80 files changed since `c1beb1b^` (`c1beb1b..96bbf65`: 3-way Markdown auto-merge & conflict modal, semantic indexing parallelization & progress UI, Live Preview system font & virtualized event footer, OS keychain secret sealing & S3/cloud sync hardening, in-document Find & Replace, startup temp/update cleanup, `//wails:ignore` DI annotations, and two-pane Settings + inline Sync UI), plus status verification of all 2026-12-05 findings.

---

## Executive Summary

Since the 2026-12-05 review, **Brain Dump** landed major security, performance, and UX improvements—most notably **resolving the #1 Critical Security finding** by sealing `secrets.json` with an OS keychain-backed AES-256-GCM key (`internal/adapters/system/keyring.go`), parallelizing `BertEmbeddingModel` indexing, virtualizing `NoteEventsFooter`, adding `(mtime, size)` sync skip + an 8-worker transfer pool, and reducing `MarkdownLiveEditor.tsx` from 1,330 to 945 LOC.

However, **2 new Critical issues** and **17 new Important issues** cropped up in the recent commits:
1. **`ThreeWayMerge` OOM Risk:** `diffHunks` in `internal/sync/merge.go` allocates an $O(N \times M)$ `[][]int` DP table for files up to 4 MiB, which can allocate tens to hundreds of GiB on large line-count files during `syncInternal`.
2. **Shutdown Budget Starvation:** `WorkspaceService.Close` runs a synchronous 30s `syncActiveMindIfEnabled` pass *before* stopping `activeRecorder` or closing indexers/plugins, while `main.go` caps `OnShutdown` at 5s—causing mid-flight sync cancellation and expired-context teardown.
3. **Observability & Validation Gaps in New Sync/Indexing Paths:** `openAzureBucketWithSecrets` lacks Azure account/container validation, `triggerBackgroundEmbeddingSync` emits `"indexed"` even on failure, `RichStatusBar` ignores `semanticIndexProgress`, and `MarkdownLiveEditor` re-renders on every keystroke due to unconditional `setDocVersion`.

**Recommended Priorities:** (1) Guard/replace the $O(N \times M)$ DP matrix in `ThreeWayMerge` and reorder `WorkspaceService.Close` shutdown phases; (2) Validate Azure account/container/SAS tokens in `openAzureBucketWithSecrets` and fix `triggerBackgroundEmbeddingSync` error status + `MarkdownLiveEditor` `setDocVersion` gating; (3) Continue addressing remaining 2026-12-05 structural backlog (`WorkspaceService` split, `WindowCoordinator` registration, `ensureIndexer` `:memory:` fallback, `events`/`todos`/`assets` SQLite index routing).

---

## What Changed Since 2026-12-05 (Baseline Status Summary)

| 2026-12-05 Baseline Item | Current Status | Notes |
| --- | --- | --- |
| **Critical #1 (Security):** Plaintext `LocalVaultSecretStore` in `main.go` | **RESOLVED ✅** | `main.go:400-409` now wires `system.NewKeychainSealedSecretStore` fail-fast (`os.Exit(1)`) via `go-keyring` + AES-256-GCM. |
| **Critical #3 (Quality/Arch):** Monolithic frontend components (`MarkdownLiveEditor.tsx`) | **PARTIAL 🟡** | `MarkdownLiveEditor.tsx` reduced 1,330 → **945 LOC** via `DocumentFindBar`, `useDocumentSearch`, `useEventFooterPrefetch`, `eventsFooterParser`. `App.tsx` (**2,661**), `WorkspaceLayout.tsx` (**2,379**), `LeftToolPanel.tsx` (**1,855**) remain un-split. |
| **Critical #5 (Arch/Obs):** Swallowed index errors | **PARTIAL 🟡** | `SearchNotes` and `triggerBackgroundEmbeddingSync` now log `IndexAll` warnings. Still open: `ensureIndexer` `:memory:` fallback, `ReadNote` / `active.txt` discarded errors, stubbed `DirtyBuffers`. |
| **Critical #8 (Obs):** Empty `.catch()` on manual sync | **PARTIAL 🟡** | Manual `triggerSync` now uses `runSyncPass`, but `main.tsx` still lacks `ErrorBoundary` / `unhandledrejection` handlers and new `catch` blocks were added in sync/prefetch UI. |
| **Critical #11 (Perf):** `sync.Engine` hashing & serial transfers | **PARTIAL 🟡** | Added `(mtime, size)` `FileStats` skip and 8-worker transfer pool. Still open: `Engine` mutex, `sync-base` pruning, `blob.go` `Exists`/`PutManifestCAS`. |
| **Critical #12 (Perf):** Keystroke full-doc scans in `MarkdownLiveEditor.tsx` | **PARTIAL 🟡** | `hiddenEventsFooterField` & `hiddenFrontmatterField` moved to `StateField`s. Still open: `changeFilter` & `updateListener` `doc.toString()`, `livePreviewExtension.ts`. |
| **Important #2 (Testing):** Untested sync URL/config branches | **PARTIAL 🟡** | Added tests for S3/Azure `DefaultRemoteStoreFactory`, `DetectS3BucketRegion`, `TestSyncConnection`, `SaveSyncSettings`, lifecycle sync. Still missing: GCS/Git branches, `ResolveSyncConflictsWithMerge`, `?`/`#` URL checks. |
| **All Other 2026-12-05 Critical/Important Items** | **STILL OPEN 🔴/🟡** | `WorkspaceService` God Object (3,408 LOC), `WindowCoordinator` not registered, `SelectSemanticModel` traversal, unpinned model downloads, AI/STT SSRF checks, updater redirect pinning, `SIGINT`/`SIGTERM` handling, background worker `*slog.Logger`s, `cmd/...` omitted from `task test:unit`, Phases 4–7 `tests/{integration,load,perf,regression}`. |

---

## 🔴 Critical — New Issues Since 2026-12-05

### 1. **[PERF]** $O(N \times M)$ DP Matrix Allocation in `ThreeWayMerge` Can OOM
- **Location:** [`internal/sync/merge.go`](file:///home/darin/Code/Darin/note-taker/internal/sync/merge.go#L163-L206)
- **What:** `diffHunks(a, b []string)` allocates a full `(n+1) x (m+1)` 2D `[][]int` LCS table (`dp := make([][]int, n+1)`), while `isMergeableText` allows files up to `maxMergeableTextBytes = 4 * 1024 * 1024` (4 MiB).
- **Why:** A 4 MiB Markdown/JSON/CSV file with 50,000–200,000 lines allocates ~20 GB to ~320 GB inside `syncInternal` conflict detection (`internal/sync/engine.go:422-440`), causing an immediate OOM crash.
- **How to Fix:** Trim common prefix/suffix lines first and replace the $O(N \times M)$ DP table with Myers' $O(ND)$ diff, or enforce a line-count cap (e.g., `maxMergeableLines = 5000`) in `isMergeableText` / `ThreeWayMerge` so oversized files fall back cleanly to conflict resolution.

### 2. **[OBS / ARCH]** Shutdown Timeout Budget Starvation & Mid-Flight Sync Cancellation
- **Location:** [`main.go`](file:///home/darin/Code/Darin/note-taker/main.go#L493-L500), [`internal/bootstrap/media_ai_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/media_ai_service.go#L82-L99), [`internal/bootstrap/sync_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/sync_service.go#L824-L839)
- **What:** `main.go:495` gives `container.Close(shutdownCtx)` a 5-second timeout. `WorkspaceService.Close` (`media_ai_service.go:86`) runs `syncActiveMindIfEnabled(ctx)` (which sets `lifecycleSyncTimeout = 30s`, immediately capped to 5s by `shutdownCtx`) **before** stopping `activeRecorder` (`line 91`) or closing indexers/plugins.
- **Why:** On a slow network or large Mind, lifecycle sync consumes the entire 5s shutdown budget, gets cancelled mid-flight, and leaves `activeRecorder.StopRecording(ctx)` and downstream `container.Close` steps with an expired `context.DeadlineExceeded`—risking truncated audio recordings or unclosed SQLite WALs.
- **How to Fix:** Stop `activeRecorder` and flush local durability/indexers **before** running best-effort `syncActiveMindIfEnabled`, give `OnShutdown` an adequate budget with separate per-phase timeouts, and log phase durations.

---

## 🟡 Important — New Issues Since 2026-12-05

### Security
1. **Unvalidated Azure Storage Account Name & SAS Token Injection** ([`internal/bootstrap/sync_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/sync_service.go#L287-L305)): `openAzureBucketWithSecrets` interpolates `parsed.RegionOrBranch` directly into `https://%s.blob.core.windows.net/%s` without `^[a-z0-9]{3,24}$` validation and appends SAS `token` without rejecting `#` or whitespace. Validate `account` against `^[a-z0-9]{3,24}$`, `u.Host` against Azure container naming rules, and reject `#`/whitespace in `token`.

### Architecture & Design
2. **Inline `&http.Client{}` & Post-Construction Setter `SetS3RegionEndpoint`** ([`internal/bootstrap/sync_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/sync_service.go#L378-L423), [`internal/bootstrap/workspace_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/workspace_service.go#L123-L124)): Continues two-phase post-construction mutation and creates `&http.Client{Timeout: 5 * time.Second}` inline without `CheckRedirect` restrictions. Inject an SSRF/redirect-safe HTTP client via `bootstrap.Dependencies` in `BuildContainer`.
3. **Blocking 30s Synchronous `TriggerSync` in `SwitchMind`** ([`internal/bootstrap/workspace_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/workspace_service.go#L341-L345), [`internal/bootstrap/sync_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/sync_service.go#L824-L839)): Blocks Mind switching on network I/O for up to 30s and discards `SyncRunResultDTO` (including `StateConflict`). Run pre-switch sync asynchronously or non-blockingly and surface conflicts via `WindowEventBus`.
4. **Duplicate Footer Parsing Across Editor Modules** ([`MarkdownLiveEditor.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/editor/MarkdownLiveEditor.tsx#L179-L190), [`useEventFooterPrefetch.ts`](file:///home/darin/Code/Darin/note-taker/frontend/src/editor/useEventFooterPrefetch.ts#L35-L51), [`useDocumentSearch.ts`](file:///home/darin/Code/Darin/note-taker/frontend/src/editor/useDocumentSearch.ts#L66-L75)): Redundant `findProtectedEventsFooterSpan` scans and `Text.of` allocations across three modules. Share a single CodeMirror `StateField` for the footer span.

### Performance & Reliability
5. **Unconditional `setDocVersion` Re-renders `MarkdownLiveEditor` on Every Keystroke** ([`MarkdownLiveEditor.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/editor/MarkdownLiveEditor.tsx#L494-L502)): Calls `setDocVersion((v) => v + 1)` on every `update.docChanged` even when `search.findOpen` is `false`, forcing a full React re-render on every keystroke. Gate on `findOpenRef.current` and bump inside `openFindBar`.
6. **Serial Remote Conflict Downloads in `sync.Engine.syncInternal`** ([`internal/sync/engine.go`](file:///home/darin/Code/Darin/note-taker/internal/sync/engine.go#L395-L404)): Phase 1 conflict detection downloads remote files sequentially instead of using the `maxSyncWorkers = 8` pool.

### Code Quality
7. **DRY Violations in Frontend & Parser Modules**:
   - [`NoteEventsFooter.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/features/NoteEventsFooter.tsx#L105-L110) re-implements `sortLinkedEventsNewestFirst` from [`eventsFooterParser.ts`](file:///home/darin/Code/Darin/note-taker/frontend/src/editor/eventsFooterParser.ts#L110-L115).
   - [`SyncSettingsModal.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/features/SyncSettingsModal.tsx#L258-L367) duplicates S3 region detection (`resolveS3RegionIfNeeded` vs `handleBucketBlur`), validation-before-submit (`handleTestConnection` vs `handleSubmit`), and the 4-branch setup guide title ternary (`551-557` vs `584-590`).
   - [`eventsFooterParser.ts`](file:///home/darin/Code/Darin/note-taker/frontend/src/editor/eventsFooterParser.ts#L15-L30) duplicates the CommonMark fenced-code-block state machine in two loops.
   - [`PreferencesModal.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/features/PreferencesModal.tsx#L784-L867) repeats the semantic model Install/Activate/Disable busy/error wrapper 3 times.
8. **`sync.Engine.syncInternal` (625 LOC) & `SaveSyncSettings` (158 LOC) Complexity** ([`internal/sync/engine.go`](file:///home/darin/Code/Darin/note-taker/internal/sync/engine.go#L137-L761), [`internal/bootstrap/sync_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/sync_service.go#L477-L634)): Split `syncInternal` into cohesive phase methods (`decodeRemoteManifest`, `scanLocalFiles`, `planSyncActions`, `executeConcurrentTransfers`) and extract `ensureE2EEKeys`.

### Observability & Operability
9. **False `"indexed"` Status Emitted on Background Embedding Sync Failure** ([`internal/bootstrap/workspace_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/workspace_service.go#L653-L686)): `defer` unconditionally emits `semantic:index` with `state: "indexed"` even if `ensureIndexer`, `IndexAll`, or `SyncEmbeddingsWithProgress` returned an error, and `ensureIndexer` errors are not logged.
10. **Silent File-Read & Corrupt-Vector Skips in Embedding Indexer** ([`internal/index/embeddings.go`](file:///home/darin/Code/Darin/note-taker/internal/index/embeddings.go#L142-L145), [`L296-L299`](file:///home/darin/Code/Darin/note-taker/internal/index/embeddings.go#L296-L299)): `ReadFile` and `DecodeVector` errors silently `continue` without logging or surfacing progress gaps.
11. **Unlogged `TestSyncConnection` / `closer()` Failures & Masked `GetSyncSettings` Secret Errors** ([`internal/bootstrap/sync_service.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/sync_service.go#L447-L452), [`L669-L683`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/sync_service.go#L669-L683), [`L768-L770`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/sync_service.go#L768-L770)): `GetSecret` errors other than `ErrSecretNotFound` (e.g., keyring lock/decryption failure) are silently ignored; connection test errors and `_ = closer()` failures are not logged.
12. **Unused `semanticIndexProgress` Prop in `RichStatusBar`** ([`RichStatusBar.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/workspace/RichStatusBar.tsx#L34-L57), [`App.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/App.tsx#L2164)): Declared in `RichStatusBarProps` and passed by `App.tsx`, but never destructured or rendered.
13. **Silent `catch` Blocks in Frontend Sync, Region Detection & Prefetch** ([`SyncSettingsModal.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/features/SyncSettingsModal.tsx#L276-L277), [`useAutoSync.ts`](file:///home/darin/Code/Darin/note-taker/frontend/src/features/useAutoSync.ts#L41-L43), [`App.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/App.tsx#L617-L619), [`useEventFooterPrefetch.ts`](file:///home/darin/Code/Darin/note-taker/frontend/src/editor/useEventFooterPrefetch.ts#L68-L135)): Errors are swallowed without logging; additionally, `prefetchedCardsRef` in `useEventFooterPrefetch.ts` is not cleared when `loadEventCard` changes across Mind switches.

### Testing
14. **Untested Error/Cancellation Paths in `SyncEmbeddingsWithProgress` & `SearchSemantic` Cutoff** ([`embeddings_parallel_test.go`](file:///home/darin/Code/Darin/note-taker/internal/index/embeddings_parallel_test.go)): Missing tests for worker error propagation, `ctx` cancellation, `flushBatch` failure draining, and the `0.36` / `0.75` relevance cutoff.
15. **Untested `isMergeableText` Binary/Size Guards & `ThreeWayMerge` Edge Cases** ([`merge_test.go`](file:///home/darin/Code/Darin/note-taker/internal/sync/merge_test.go)): Missing tests for binary extensions, NUL bytes, invalid UTF-8, `>4 MiB`, empty base, and CRLF normalization.
16. **Missing Error/Rejection Recovery Tests in `useAutoSync` & `SyncEngine`** ([`useAutoSync.test.ts`](file:///home/darin/Code/Darin/note-taker/frontend/src/features/useAutoSync.test.ts), [`engine_test.go`](file:///home/darin/Code/Darin/note-taker/internal/sync/engine_test.go)): Missing `onSync` rejection test (`inFlightRef` reset) and `ResolveConflictsWithContent` negative cases.
17. **New Real-Time `time.Sleep` / `setTimeout` Waits in Tests** ([`workspace_service_test.go`](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/workspace_service_test.go#L1849), [`MarkdownLiveEditor.test.tsx`](file:///home/darin/Code/Darin/note-taker/frontend/src/editor/MarkdownLiveEditor.test.tsx#L827)): Replace real-clock sleeps with deterministic hooks / `vi.useFakeTimers()`.

---

## 🟢 Suggestions — New Opportunities Since 2026-12-05

- **Security:** Restrict HTTP redirects (`CheckRedirect`) on `DetectS3BucketRegion` fallback client (`sync_service.go:401-412`); reduce `maskSecretPreview` exposed prefix to last-4 only (`sync_service.go:465-474`).
- **Architecture & Quality:** Extract pure IAM/prefix helpers from `SyncSettingsModal.tsx` (835 LOC) and split `PreferencesModal.tsx` (931 LOC) sections; factor CodeMirror compartment builders in `MarkdownLiveEditor.tsx:346-393, 579-624`; use `emitProgressSafe()` consistently in `engine.go`; compute `progressPct` once in `LeftToolPanel.tsx:533-563`.
- **Performance:** Reset/LRU-cap `heightCacheRef` & `prefetchedCardsRef` on Note switches; add `pendingSyncRef` in `useAutoSync.ts` if Mind switches while sync is in flight; prune unused `.braindump/sync-base/` snapshots.
- **Testing:** Add dedicated unit tests for `eventsFooterParser.ts`, `useDocumentSearch.ts`, `useEventFooterPrefetch.ts`, `DocumentFindBar.tsx`, and `highlightText.tsx`; test empty-path error branches in `CleanupStaleTempFiles` / `CleanupStagedUpdates`.
- **Observability:** Audit-log 3-way auto-merges (`engine.go:422-432`) and `ListFiles` cache-refresh errors (`722-734`); log `active.txt` missing-model fallback (`main.go:572-586`); surface paused auto-sync state after errors (`App.tsx:634-641`).

---

## ✅ Strengths Observed in Recent Commits

- **Fail-Fast Keychain Sealing & Key Zeroing:** `NewKeychainSealedSecretStore` (`internal/adapters/system/keyring.go`) + `clear(sealingKey)` / `clear(masterKey)` (`engine.go`, `sync_service.go`).
- **Focused, Pure Domain Helpers:** `ThreeWayMerge` (`internal/sync/merge.go`), `CleanupStaleTempFiles` (`internal/adapters/system/cleanup.go`), `CleanupStagedUpdates` (`internal/updater/cleanup.go`), and `//wails:ignore` on Go-only DI setters.
- **Editor & Sync Performance Engineering:** `BertEmbeddingModel.EmbedSequential` parallel indexing, `FileStats` `(mtime, size)` skip + 8-worker pool, `NoteEventsFooter` virtualization + scroll-idle batched prefetching, `todosBySourcePath` `Map` index in `App.tsx`, and extraction of `useDocumentSearch`, `useEventFooterPrefetch`, `eventsFooterParser`, `DocumentFindBar`, and `useAutoSync`.
- **Clean DI Testing:** Pure `fakeKeyringBackend`, `httptest.NewServer` via `SetS3RegionEndpoint`, `memblob`, `vi.useFakeTimers()`, and zero `vi.mock()` / zero linter suppressions.

---

## Reviewer Summary (New Findings Since 2026-12-05)

| Domain | Critical 🔴 | Important 🟡 | Suggestions 🟢 |
| --- | --- | --- | --- |
| Security | 0 | 1 | 2 |
| Architecture | 0 (1 shared w/ Obs) | 3 | 3 |
| Code Quality | 0 | 4 (2 shared) | 4 |
| Performance | 1 | 3 (1 shared) | 2 |
| Testing | 0 | 4 | 2 |
| Observability | 1 (shared w/ Arch) | 5 | 3 |
| **Total (Deduplicated)** | **2** | **17** | **16** |
