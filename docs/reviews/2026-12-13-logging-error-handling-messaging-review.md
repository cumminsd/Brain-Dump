# Logging, Error Handling & User Messaging Review

**Date:** 2026-12-13  
**Scope:** Full-system review of `main.go`, `cmd/`, `internal/`, and `frontend/src/`

---

## Executive Summary

1. **Logging Coverage Gap in Backend Pipelines:** `main.go` sets up a rotating file + stderr `slog` logger (`<AppDataDir>/logs/braindump.log`, 5 MiB × 3 backups), and `bootstrap`, `sync`, `session`, `index`, `assets`, `plugins`, and `durability` use it. However, **8 core domain/adapter packages have zero logging** (`recorder`, `transcriber`, `ai`, `updater`, `events`, `weblinks`, `semantic`, and `adapters`), and 5 packages default to `slog.DiscardHandler` when instantiated without a logger.
2. **Swallowed Errors in Critical Paths:** Several high-risk operations silently discard errors — including partial sync state persistence (`sync/engine.go`), `git reset` fallback (`sync/remote/git.go`), `pending-deletes.json` load/clear (`bootstrap/sync_service.go`), history ID-bucket cleanup (`durability/history/history.go`), updater rollback (`updater/adapters.go`), macOS silent speaker-loopback stub (`recorder/capture_darwin.go`), 256 MiB audio truncation, and Whisper model `active.txt` persistence (`bootstrap/media_ai_service.go`).
3. **Frontend Silent Rejections & Split Error Channels:** Several user-facing buttons (`Record/Stop`, `Transcribe`, `Delete` in `MarkdownLiveEditor.tsx`; todo toggles in `QueryBlock.tsx`) end in `.catch(() => {})` with no user feedback. `App.tsx`'s `handleToggleTodo` swallows errors instead of rethrowing, breaking `useOptimisticTodoToggle`'s rollback and inline error banner. Meanwhile, `App.tsx` and `WorkspaceLayout.tsx` render duplicate blocking `alertdialog` modals, and unrelated global errors hijack the status bar `saveState` to `"unsaved"`.

---

## 1. Critical Findings 🔴

### A. Backend Error Swallowing & Silent Data Loss

1. **Partial sync state persistence errors ignored (`internal/sync/engine.go:295, 304, 334, 339`)**
   - `syncInternal` calls `e.persistSyncStats(...)` on error/CAS-conflict paths while discarding the returned error (line `334` doesn't assign it; lines `295, 304, 339` ignore it).
   - **Impact:** Next sync runs with stale `KnownSHA256`, causing false conflicts or redundant transfers.

2. **`GitSyncAdapter` swallows `git reset` and `HEAD` reference errors (`internal/sync/remote/git.go:86, 113-120`)**
   - `syncRemoteBranch` ignores errors from `wt.Reset(&git.ResetOptions{... HardReset})` after a failed `wt.Checkout`, returning `remoteRef.Hash().String(), nil` even when the worktree doesn't match `remoteRef`.
   - `openOrCloneRepo` ignores errors setting symbolic `HEAD` on an empty repo.

3. **`pending-deletes.json` load/clear silently drops errors (`internal/bootstrap/sync_service.go:792-805, 863, 867`)**
   - `loadPendingDeletes` returns `nil` on any `ReadFile` or `json.Unmarshal` failure (not just `ErrFileNotFound`) without logging.
   - `clearPendingDeletes` uses `_ = active.FS.Remove(...)` and `_ = active.FS.WriteFileAtomic(...)` without logging, risking re-applying already-synced deletes.

4. **History expiration swallows ID-bucket load errors (`internal/durability/history/history.go:588-591`)**
   - `PurgeExpired` silently skips ID-bucket cleanup when `loadIDBucketLocked` errors, deleting blobs/shards while leaving dangling snapshot IDs in the bucket.

5. **Updater swallows `.old` rollback failure (`internal/updater/adapters.go:205, 209-213`)**
   - `ApplyStagedBinary` ignores `_ = a.renameFn(oldPath, a.targetExecutablePath)` when rolling back after a failed rename, potentially leaving the executable missing without reporting the rollback failure.

6. **Audio capture silent truncation, silent macOS loopback, and unsupported bit-depth (`internal/recorder/`)**
   - `capture_darwin.go:205-209, 267` (`silentLoopbackStream`): returns an empty/silent speaker stream on macOS with no log or UI warning.
   - `capture_darwin.go:183-185` and `capture_windows.go:170-172`: silently drop samples beyond the 256 MiB per-channel cap with no log or error on `Stop()`.
   - `pcm.go:9-28` (`pcmBytesToFloat32`): returns `nil` silently on unsupported WASAPI bit depths (e.g., 24-bit).
   - `service.go:247-259` (`nextAvailableAudioPath`): treats any `OpenReader` error as non-existence and overwrites `<stamp>-100.wav` after 100 collisions.

### B. Backend Unlogged Core Pipelines

7. **8 of 9 domain/adapter packages have zero `slog` logging**
   - `internal/recorder/`, `internal/transcriber/`, `internal/ai/`, `internal/updater/`, `internal/events/`, `internal/weblinks/`, `internal/semantic/`, and `internal/adapters/` have no `*slog.Logger` injection.
   - While `bootstrap` logs RPC-level entry/exit for some calls, internal retries (429/5xx in `cloud_stt.go:164-171` and `ai/provider.go:382-392`), fallback parses, AEC skips (`aec.go:26-40`), update checks/staging/verification (`updater.go`), and `events` link-footer rewrites (`events/service.go:121-125, 387-435`) leave no diagnostic trail in `braindump.log`.

### C. Frontend Silent Rejections & Broken Error Propagation

8. **Silent `.catch(() => {})` on Event recording actions (`frontend/src/editor/MarkdownLiveEditor.tsx:1286-1290, 1501-1508, 1526-1533`)**
   - `Start/Stop Recording`, `Transcribe`, and `Delete` buttons swallow rejections with `.catch(() => {})`, whereas `Summarize Transcript` (`line 1559`) catches and displays an inline `role="alert"`.

9. **Broken optimistic todo rollback & silent QueryBlock failures**
   - `App.tsx:1600-1602` (`handleToggleTodo`) catches errors, sets global `error`, and **does not rethrow** — causing `useOptimisticTodoToggle.ts:43-63` to treat failed toggles as successes and never populate its inline `toggleError` alert.
   - `QueryBlock.tsx:241-251` reverts failed todo toggles in-place inside `.catch(() => {})` with no user notification.

10. **Unhandled Promise rejections on `void`-ed user actions in `App.tsx`**
    - `handleOpenExternalUrl` (`App.tsx:1607-1610`), `handleDeleteFile` on tab close (`App.tsx:2814-2823`), `handleOpenWikiLink` (`App.tsx:2102, 3006`), and `selectDirectory` on welcome screen (`App.tsx:2711-2719`) lack `try/catch` or `.catch()`.

11. **Plugin status bar `onClick` swallows async rejections & skips user alerts (`frontend/src/workspace/RichStatusBar.tsx:379-385`)**
    - Logs sync errors to `console.error` only and does not catch returned Promises.

---

## 2. Important Findings 🟡

### Backend Observability & Resilience

1. **`slog.DiscardHandler` defaults in 5 core packages**
   - `durability/autosave/autosave.go`, `session/manager.go`, `session/coordinator.go`, `index/watcher.go`, and `assets/pruner.go` default to `slog.DiscardHandler` instead of `slog.Default()`. Notably, `autosave.Coordinator` is not wired with a logger in `bootstrap`, so autosave errors are discarded unless surfaced elsewhere.
2. **Swallowed Whisper model persistence errors (`internal/bootstrap/media_ai_service.go:540, 573, 587-588, 628-629`)**
   - Uses `_ = os.WriteFile(... "active.txt")`, `_ = os.MkdirAll(...)`, and `_ = s.SaveAISettings(...)` instead of logging/returning errors (unlike `search_delegate.go` for semantic models).
3. **Silent WAL & Indexer fallbacks (`internal/bootstrap/search_delegate.go:213, 276, 279, 751`)**
   - `wal.NewJournal` init error, `w.Close()` / `idx.Store().Close()` on Mind switch, and `ensureIndexer` fallback to disk search happen with no `Warn`/`Error` log.
4. **Swallowed WAL quarantine rename error (`internal/durability/wal/wal.go:463, 479`)**
   - Leaves unreferenced `.wal` files in `entries/` if rename to `corrupt/` fails.
5. **Unlogged native/process errors (`capture_darwin.go:133-136,159,194-195`, `capture_windows.go:236,372,396`, `adapters/system/adapters.go:47`, `plugins/service.go:257-259`, `plugins/runtime.go:283-301`)**
   - Discarded `dlopen` error, COM/AudioToolbox status codes, background launcher exit codes, and guest WASM memory write failures.
6. **`pathguard` masks non-`ErrNotExist` errors (`internal/adapters/pathguard/pathguard.go:61-73`)**
   - Permission/I/O errors from `Lstat` / `EvalSymlinks` are returned as `ErrPathOutsideMind`.
7. **Partial-state `events` updates without rollback or log (`internal/events/service.go:121-125, 387-435, 557`)**
   - Linked Note footer / reference rewrite failures after Event creation or reschedule leave partial state on disk unlogged.

### Frontend User Messaging & UX

8. **Duplicate blocking `role="alertdialog"` modals (`App.tsx:3024` & `WorkspaceLayout.tsx:1357`)**
   - Both render full-screen `zIndex: 1200` modals. Background debounced session saves (`WorkspaceLayout.tsx:626, 644, 662`) trigger `operationError` and pop up a blocking modal during normal typing/navigation.
9. **Global `error` state hijacks the editor `saveState` (`App.tsx:2938`)**
   - `saveState: error ? "unsaved" : ...` marks the active document as `"unsaved"` in the status bar whenever *any* unrelated error (search, trash, sync) occurs.
10. **Asymmetric recording error handling (`App.tsx:2147-2206` vs `RecorderPanel.tsx:62-90`)**
    - `handleStartRecording` both sets global `error` (modal) and rethrows (inline alert), while `handleStopRecording` and `handleTranscribeRecording` only set global `error`.
11. **Missing non-blocking toast/notification channel & raw error strings**
    - Background/transient failures (sync, session save, startup status fetches at `App.tsx:556-603, 1031, 1174, 1207`) either block the entire UI with a modal or only log to `console.error`.
    - Raw Go/Wails error strings are shown directly without user-friendly formatting, and inline alerts lack dismiss buttons.
    - Welcome screen error (`App.tsx:2738`) lacks `role="alert"` and a dismiss button.

---

## 3. Suggestions 🟢

1. **Normalize `parseSlogLevel` (`main.go:497-508`)** with `strings.ToLower(strings.TrimSpace(level))` so `"DEBUG"` doesn't silently fall back to `Info`.
2. **Clean up `indexerLoggers` (`internal/index/embeddings.go:16-33`)** on `Store.Close()` to avoid unbounded map retention across Mind switches.
3. **Wrap `recorder.Service.StopRecording` phase errors (`internal/recorder/service.go:168-204`)** so callers see which stage (`Stop`, `Encode`, `AEC`, `WriteFileAtomic`, `linkAudioInEvent`) failed.
4. **Standardize frontend `console.error`/`console.warn` prefixes** (`[App]`, `[useNoteBuffers]`, `[useAutoSync]`) with Mind/path context.
5. **Verified clean ✅:**
   - Rotating log setup in `main.go` (`5 MiB × 3`, `os.Stderr` fallback).
   - No API keys, passphrases, or note contents logged in `slog`; HTTP error bodies capped at 256 bytes (`cloud_stt.go`, `ai/provider.go`).
   - `updater.Service.failLocked` sanitizes `StatusEvent.Error` for UI while preserving full details in Go errors.
   - No `console.log` / `window.alert` noise in `frontend/src/`.

---

## 4. Recommended Implementation Plan

1. **Phase 1 — Stop Swallowing Errors (Backend + Frontend):**
   - Fix `sync/engine.go`, `sync/remote/git.go`, `bootstrap/sync_service.go`, `durability/history/history.go`, `updater/adapters.go`, `recorder/service.go`, `recorder/pcm.go`, and `bootstrap/media_ai_service.go` (`active.txt` + `SaveAISettings`).
   - Fix `MarkdownLiveEditor.tsx` recording/transcribe/delete inline errors, `QueryBlock.tsx` todo toggle error, `App.tsx` `handleToggleTodo` rethrow + unhandled `void` promises, and `RichStatusBar.tsx` async plugin clicks.
2. **Phase 2 — Wire Structured `slog` Across All Backend Services:**
   - Inject `Logger *slog.Logger` (defaulting to `slog.Default()` instead of `DiscardHandler`) into `recorder`, `transcriber`, `ai`, `updater`, `events`, `autosave`, `session`, `index/watcher`, and `assets/pruner`, and log key lifecycle events, retries, and fallbacks at appropriate levels (`Info` / `Warn` / `Error`).
3. **Phase 3 — Unify Frontend User Messaging:**
   - Decouple `saveState` from unrelated global `error`.
   - Remove the duplicate `WorkspaceLayout` blocking modal and introduce a **non-blocking dismissible toast/banner** for transient/background failures (sync, session save, search, recording/transcription), reserving `alertdialog` only for fatal/blocking errors, and map common backend errors to clear, actionable user messages.
