# Indexing, Syncing & Startup Architecture Review

**Date:** 2026-12-10  
**Scope:** End-to-end review of SQLite/semantic indexing, cloud/Git syncing, startup critical path, UI display freshness, and Windows corporate-restricted environment performance (AV/EDR minifilters, AppLocker/read-only dirs, corporate proxies, NTFS file locks).

---

## Executive Summary

Brain Dump's core engines (`internal/index/`, `internal/sync/`, `internal/durability/wal/`) are well-structured, **but** the integration layer in `internal/bootstrap/`, `main.go`, and `frontend/src/App.tsx` currently creates three compounding bottlenecks—especially visible on restricted/slow-disk Windows machines:

1. **Repeated full-corpus walks & `IndexAll` storms:** `IndexAll` is called synchronously on *read* paths (`ReadNote`, `GetDailyNote`, `ListTodos`, `SearchNotes`, `HealthStatus`), while *write* paths (`SaveNote`, `CreateNote`, `CreateEvent`, `DeleteFile`, `ToggleTodo`) never call `IndexFile` / `RemoveFile`. Additionally, `listFilesForMind` and `findExactMatches` re-read every `.md` file from disk on every refresh/keystroke.
2. **Startup critical-path blocking & Windows environment friction:** Before the window shows or `GetWorkspaceState` returns, `main.go` and `WorkspaceService` run `ListMinds` three times, walk + read every `.md` file, load the 20–90 MB MiniLM `.safetensors` model synchronously, and leave `WebviewUserDataPath` unconfigured (risking failure in read-only install dirs). Corporate `HTTPS_PROXY` is also blocked on AI/STT/model downloads (`Proxy: nil`), and `os.Rename` has no `ERROR_SHARING_VIOLATION` retry for Windows Defender.
3. **Sync edge cases & UI staleness:** `pendingDeletes` is unwired (`nil`), `sync-state.json` isn't updated on partial transfer/non-conflict failures, offline errors in `App.tsx` clobber `autoSyncEnabled`, GCS lacks native `IfGenerationMatch` CAS, and background sync completions / remote deletes don't cleanly close or refresh stale UI tabs/backlinks.

---

## Current vs. Recommended Flow

```mermaid
flowchart LR
  subgraph Current["Current Bottlenecks (Per Save / Startup / Search)"]
    A["App Startup / Save"] --> B["3x ListMinds + WalkDir"]
    B --> C["Read every .md file in listFilesForMind"]
    A --> D["Concurrent ReadNote / ListTodos / GetDailyNote"]
    D --> E["Multiple unguarded IndexAll() + SQLite contention"]
    F["Search keystroke"] --> G["Full-Mind disk ReadFile + IndexAll"]
  end

  subgraph Target["Recommended Streamlined Pipeline"]
    W["Write (Save/Create/Delete/Toggle)"] -->|"Immediate incremental"| I["IndexFile / RemoveFile (SQLite)"]
    FS["FSNotify WatcherService"] -->|"External edits"| I
    I -->|"Emit index.delta"| UI["Targeted UI Refresh (Explorer/Todos/Backlinks)"]
    R["Read / Search / ListFiles"] -->|"Fast SQLite query"| S["SQLite FTS5 + files metadata"]
    Boot["Fast Startup"] -->|"Show Window immediately"| BG["Background: WAL recover, Model load, IndexAll, Update check"]
  end
```

---

## 1. Critical Findings (Fix First)

### C1. `searchDelegate.ensureIndexer` vs. `closeAll()` Nil-Map Panic & Concurrent `IndexAll` Stampede
- **Locations:** [search_delegate.go](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/search_delegate.go#L56-L139)
- **Root Cause:** `ensureIndexer` releases `d.mu` before `index.OpenStore` and `idx.IndexAll`, then re-acquires `d.mu` to write `d.indexers[mindID] = idx`. Concurrent callers on startup (`HealthStatus`, `GetWorkspaceState`, `ListTodos`, `ReadNote`) all miss the cache and open parallel SQLite pools + `IndexAll` transactions. Meanwhile, `closeAll()` sets `d.indexers = nil`, causing a **nil-map assignment panic** if an in-flight `ensureIndexer` completes during shutdown or `SetMindsDir`.
- **Fix:** Guard per-`mindID` initialization with `singleflight` or a per-ID init mutex, track a `closed bool` flag under `d.mu` instead of setting `d.indexers = nil`, and close any newly opened store if `closed` became `true` mid-init.

### C2. Synchronous `IndexAll` on Read Paths + Unwired `IndexFile` on Write Paths
- **Locations:**
  - Read paths calling `IndexAll`: [workspace_service.go](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/workspace_service.go#L569) (`ReadNote`), [workspace_service.go](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/workspace_service.go#L1100) (`GetDailyNote`), [workspace_service.go](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/workspace_service.go#L1157) (`ListTodos`), [search_delegate.go](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/search_delegate.go#L525) (`searchNotes`), [container.go](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/container.go#L235) (`HealthStatus`).
  - Write paths missing `IndexFile` / `RemoveFile`: `CreateNote`, `SaveNote`, `RenameNote`, `MoveFile`, `DeleteFolder`, `DeleteNote`, `DeleteFile`, `QuickCapture`, `CreateEvent`, `ToggleTodo`, `RestoreFromTrash`.
  - Unconditional write tx: [indexer.go](file:///home/darin/Code/Darin/note-taker/internal/index/indexer.go#L453-L478) opens `withWriteTx` and prepares 9 SQL statements even when 0 files changed.
- **Fix:** Wire `IndexFile`/`RemoveFile` directly into all write paths; remove `IndexAll` from `ReadNote`, `GetDailyNote`, `ListTodos`, `SearchNotes`, and `HealthStatus`; skip `withWriteTx` in `IndexAll` when nothing changed.

### C3. Startup Critical-Path Disk Storm (Triple `ListMinds`, Full-Corpus Reads, Synchronous MiniLM Load)
- **Locations:** [workspace_service.go](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/workspace_service.go#L305-L551), [service.go](file:///home/darin/Code/Darin/note-taker/internal/mind/service.go#L552-L665), [sandboxed_fs.go](file:///home/darin/Code/Darin/note-taker/internal/adapters/localfs/sandboxed_fs.go#L27-L46), [main.go](file:///home/darin/Code/Darin/note-taker/main.go#L627-L629)
- **Root Cause:**
  1. `GetWorkspaceState` calls `ListMinds` up to 3 times; `NewSandboxedMindFS` eagerly runs `os.MkdirAll(<dir>/.braindump/tmp)` even on non-Mind directories inside `DefaultMindsDir`.
  2. `listFilesForMind` walks the Mind twice (`ListFiles` + `ListDirs`) and reads every `.md` file from disk through `pathguard.Resolve` (`EvalSymlinks` + per-segment `Lstat`) just to extract `Title`, `Category`, and `Aliases`.
  3. `loadLocalEmbeddingModel` reads and parses the entire `model.safetensors` file synchronously on `main()` before Wails creates the window.
- **Fix:** Deduplicate `ListMinds` and check for `.braindump/mind.json` before `NewSandboxedMindFS`; store `category` and `aliases` in SQLite `files` so `ListFiles` queries SQLite instead of reading every `.md` file; move `loadLocalEmbeddingModel` to a post-`ApplicationStarted` background goroutine.

### C4. Windows WebView2 User Data Path Not Set Inside `AppDataDir`
- **Locations:** [main.go](file:///home/darin/Code/Darin/note-taker/main.go#L631-L660)
- **Root Cause:** `application.Options` sets `MacOptions` but omits `Windows: application.WindowsOptions{WebviewUserDataPath: ...}`, causing WebView2 to default to `<exe>.WebView2` beside the executable—which fails under AppLocker or read-only `Program Files` installs.
- **Fix:** Set `Windows: application.WindowsOptions{WebviewUserDataPath: filepath.Join(cfg.AppDataDir, "webview2")}`.

### C5. `wal.Journal.RecoverUncommitted` Not Wired Into Startup
- **Locations:** [wal.go](file:///home/darin/Code/Darin/note-taker/internal/durability/wal/wal.go#L408-L515)
- **Root Cause:** Crash-recovery WAL replay is implemented and tested but never invoked when opening a Mind.
- **Fix:** Call `wal.Journal.RecoverUncommitted(ctx)` once on Mind open before indexing or serving reads.

---

## 2. High Findings

### H1. `SearchNotes` Reads Every `.md` File on Every 300ms Keystroke
- **Locations:** [search_delegate.go](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/search_delegate.go#L512-L688), [SearchPanel.tsx](file:///home/darin/Code/Darin/note-taker/frontend/src/workspace/panels/SearchPanel.tsx#L63-L88)
- **Fix:** Use SQLite `files_fts` / `files` to find candidate paths and only read matching files from disk for exact line numbers.

### H2. `WatcherService` (`index.delta`) Not Wired; Backlinks & `SearchPanel` Go Stale
- **Locations:** [watcher.go](file:///home/darin/Code/Darin/note-taker/internal/index/watcher.go), [indexer.go](file:///home/darin/Code/Darin/note-taker/internal/index/indexer.go#L737-L756), [App.tsx](file:///home/darin/Code/Darin/note-taker/frontend/src/App.tsx#L873-L888), [SearchPanel.tsx](file:///home/darin/Code/Darin/note-taker/frontend/src/workspace/panels/SearchPanel.tsx#L22-L97)
- **Fix:** Start `WatcherService` per active Mind (closing on `SwitchMind` / `SetMindsDir` / `Close`); bridge `index.delta` to refresh open Backlinks, Search, Explorer, Todos, and Daily Notes; align `GetIncomingLinks` stem-matching with `ListEventsForNote`; re-run active `SearchPanel` queries when `semantic:index` finishes.

### H3. Windows Corporate Proxy Blocked (`Proxy: nil`) & No `ERROR_SHARING_VIOLATION` Rename Retry
- **Locations:** [fetcher.go](file:///home/darin/Code/Darin/note-taker/internal/weblinks/fetcher.go#L100-L107), [container.go](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/container.go#L392-L462), [sandboxed_fs.go](file:///home/darin/Code/Darin/note-taker/internal/adapters/localfs/sandboxed_fs.go#L131-L168), [adapters.go](file:///home/darin/Code/Darin/note-taker/internal/mind/adapters.go#L123), [store.go](file:///home/darin/Code/Darin/note-taker/internal/session/store.go#L108)
- **Fix:** Keep `Proxy: nil` solely for untrusted `WebPageFetcher` (SSRF guard) and use `http.ProxyFromEnvironment` for trusted AI/STT/model/update clients. Add a short bounded retry (e.g., 10–100ms backoff) on `os.Rename` / `os.Remove` for Windows AV/indexer sharing violations.

### H4. Window Hidden During `Bootstrap` + Redundant Session `fsync` + Blocking Startup Update Download
- **Locations:** [main.go](file:///home/darin/Code/Darin/note-taker/main.go#L421-L460), [coordinator.go](file:///home/darin/Code/Darin/note-taker/internal/session/coordinator.go#L152-L213), [updater.go](file:///home/darin/Code/Darin/note-taker/internal/updater/updater.go#L294-L303)
- **Fix:** Skip `c.persist(ctx)` in `Bootstrap` if session bounds didn't change; check exe-dir writability and stream update downloads to temp files instead of `io.ReadAll` (up to 256 MiB in RAM).

### H5. Offline Sync Errors Clobber `autoSyncEnabled` in `App.tsx`; `syncMindAsync` Overwrites Status
- **Locations:** [App.tsx](file:///home/darin/Code/Darin/note-taker/frontend/src/App.tsx#L726-L777), [sync_service.go](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/sync_service.go#L702-L770)
- **Fix:** Return `SyncRunResultDTO` with `nil` Go error for expected `StateOffline` / `StateConflict` outcomes (or preserve `"offline"` state in `runSyncPass` without disabling `autoSyncEnabled` or showing a modal error); avoid overwriting terminal `StateAuthError`/`StateConflict` in `syncMindAsync`.

### H6. Sync Safety & State Gaps: Unwired `pendingDeletes`, Partial Transfer State, GCS CAS, Git Blob GC, & Stale UI Tabs
- **Locations:** [sync_service.go](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/sync_service.go#L700), [engine.go](file:///home/darin/Code/Darin/note-taker/internal/sync/engine.go#L296-L336), [blob.go](file:///home/darin/Code/Darin/note-taker/internal/sync/remote/blob.go#L178-L206), [git.go](file:///home/darin/Code/Darin/note-taker/internal/sync/remote/git.go#L324-L367), [App.tsx](file:///home/darin/Code/Darin/note-taker/frontend/src/App.tsx#L735-L758)
- **Fix:**
  - Wire a durable `pendingDeletes` ledger from `DeleteNote` / `AssetPruner` into `SyncOnce` so trashed assets aren't resurrected if modified remotely.
  - Persist `KnownSHA256`/`FileStats` for completed downloads even if a later transfer or `PutManifestCAS` fails.
  - Add native `IfGenerationMatch` in `BlobSyncAdapter` for GCS, and reference-count `objects/<sha256>` in `GitSyncAdapter` before deleting blobs.
  - Flush dirty editor buffers before `TriggerSync`, close/mark open tabs deleted on `delete_local`, invalidate `dailyNotesByDate` + refresh backlinks/history after sync, and refresh UI when background sync (`sync:status`) completes.

---

## 3. Medium & Low Findings

| Severity | Area | Finding | Location |
|---|---|---|---|
| **Medium** | Indexing | `IndexFile` stores `clock.Now()` instead of file `ModTime`, causing `IndexAll` to re-parse and `ON DELETE CASCADE` `file_embeddings` | [indexer.go](file:///home/darin/Code/Darin/note-taker/internal/index/indexer.go#L542) |
| **Medium** | Indexing | `SwitchMind` never closes the previous Mind's `Indexer` or stops its background embedding goroutine (holds Windows file locks) | [workspace_service.go](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/workspace_service.go#L416-L425) |
| **Medium** | Indexing | `SyncEmbeddingsWithProgress` spawns `GOMAXPROCS` CPU workers and `GetWorkspaceState` re-triggers it on every call | [embeddings.go](file:///home/darin/Code/Darin/note-taker/internal/index/embeddings.go#L144-L153) |
| **Medium** | Assets | `AssetPruner.PruneOnce` queries SQLite before ensuring recent saves are indexed | [pruner.go](file:///home/darin/Code/Darin/note-taker/internal/assets/pruner.go#L224-L244) |
| **Medium** | Sync | `scanLocalFiles` walks `.braindump/` (history, trash, git), `persistSyncStats` walks twice, `saveBaseSnapshot` reads full file instead of `Stat` | [engine.go](file:///home/darin/Code/Darin/note-taker/internal/sync/engine.go#L413-L434) |
| **Medium** | Sync | Concurrent large-asset transfers buffer up to `8 × 2 × fileSize` in RAM | [engine.go](file:///home/darin/Code/Darin/note-taker/internal/sync/engine.go#L836-L882) |
| **Medium** | Sync | `SyncSettingsModal` hides S3 Region input, blocking setup if `DetectS3BucketRegion` fails in corporate/VPC networks | [SyncSettingsModal.tsx](file:///home/darin/Code/Darin/note-taker/frontend/src/features/SyncSettingsModal.tsx#L397-L439) |
| **Medium** | Sync | `ensureE2EEKeys`/`TestSyncConnection` skip `WrappedKey` validation on remote change; `WrapMasterKey`/`UnwrapMasterKey` don't `clear(kek)` | [sync_service.go](file:///home/darin/Code/Darin/note-taker/internal/bootstrap/sync_service.go#L411-L543) |
| **Medium** | Sync | `ResolutionUseMerged` omitted for remotely-deleted files; `keep_both` / `delete_local_keep_copy` skip `saveBaseSnapshot` | [engine.go](file:///home/darin/Code/Darin/note-taker/internal/sync/engine.go#L540-L810) |
| **Medium** | Startup | `osKeyringBackend` runs at `main()` before UI exists and `os.Exit(1)`s on Credential Manager errors even if E2EE/Sync is unused | [main.go](file:///home/darin/Code/Darin/note-taker/main.go#L551-L560) |
| **Low** | Sync | `LocalVaultSecretStore.GetSecret` reads & AES-GCM decrypts `secrets.json` 3–4 times per sync pass | [adapters.go](file:///home/darin/Code/Darin/note-taker/internal/adapters/system/adapters.go#L285-L297) |
| **Low** | Startup | `RotatingFileWriter` issues unbuffered synchronous `WriteFile` per `slog.Info`; `CleanupStaleTempFiles` skips `.braindump/tmp/` | [log_writer.go](file:///home/darin/Code/Darin/note-taker/internal/adapters/system/log_writer.go#L61-L78) |

---

## 4. Recommended Implementation Phases

1. **Phase A — Thread-Safe Incremental Indexing & Fast File Listing (Biggest Speed + Safety Win):**
   - Fix `searchDelegate.ensureIndexer` / `closeAll()` concurrency + nil-map panic (`C1`).
   - Wire `IndexFile` / `RemoveFile` into all write paths, fix `IndexFile` `ModTime`, remove `IndexAll` from read/search/health paths, and serve `ListFiles` + `SearchNotes` candidates from SQLite (`C2`, `H1`, `M1`, `M2`).
2. **Phase B — Fast Non-Blocking Startup & Windows Corporate Compatibility:**
   - Set `WindowsOptions.WebviewUserDataPath` inside `AppDataDir` (`C4`), wire `wal.Journal.RecoverUncommitted` (`C5`), move `loadLocalEmbeddingModel` + cleanup post-window-show (`C3`), deduplicate `ListMinds`, separate `http.ProxyFromEnvironment` client for AI/STT/models (`H3`), and add Windows `os.Rename` sharing-violation retry (`H3`).
3. **Phase C — Sync Hardening & Live UI Consistency:**
   - Fix `Offline` vs `Error` in `App.tsx` + `syncMindAsync` (`H5`), wire `pendingDeletes` (`H6`), persist partial download `sync-state.json` (`H6`), flush dirty buffers before sync, close deleted tabs & refresh daily notes/backlinks/active search on sync & `WatcherService` `index.delta` (`H2`, `H6`).
