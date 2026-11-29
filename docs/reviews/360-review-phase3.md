# 360° Code Review — Phase 3 (Events, Todos, Asset Pruner & Feature Views)

**Date:** 2026-11-29  
**Scope:** Uncommitted Phase 3 changes (`internal/events/`, `internal/todos/`, `internal/assets/pruner.go`, `internal/bootstrap/container.go`, `frontend/src/features/`, `frontend/src/App.tsx`, and `tests/*/p3_*`).  
**Reviewers:** 6 parallel specialist agents (Security, Architecture, Code Quality, Performance, Testing, Observability).

---

## Executive Summary

Phase 3 delivers clean DI-friendly domain services (`events`, `todos`, `assets.Pruner`) and pure React feature views (`TodoBoardView`, `DailyNoteView`, `EventHeaderBar`, `NoteEventsFooter`, `QuickCaptureModal`) with strong unit, integration, regression, perf, and load coverage. However, the 360° review identified **critical security, concurrency, and UI state issues** that must be fixed before committing Phase 3.

---

## 🔴 Critical — Block Commit

1. **[SEC] YAML Frontmatter Injection (`internal/events/markdown.go`):** `quoteYAMLIfNeeded` and `renderEventMarkdown` do not reject/escape `\r`/`\n` or `"`/`\` in `Title`, `Tags`, `Links`, and `AudioAssetPath`, allowing multi-line titles to inject arbitrary YAML keys or close frontmatter.
2. **[SEC] Arbitrary Mind File Deletion via Untrusted Trash Metadata (`internal/assets/pruner.go`):** `purgeExpired` passes `trashPath` keys from `assets-pruner.json` directly to `p.fs.Remove(..., WriteScopeSystem)` without verifying `NormalizeMindPath` + `.braindump/trash/assets/` prefix.
3. **[SEC] Missing Protected-Dir & `.md` Guard in `todos.Service.mutateLine` (`internal/todos/service.go`):** `ToggleTodo`/`UpdateTodoProperties` do not enforce `isQueryEligibleMarkdown`, allowing mutations on `.braindump/`, `templates/`, or `assets/` paths.
4. **[QUALITY] UTF-8 Byte-Slicing in `deriveQuickCaptureTitle` (`internal/events/service.go`):** `t[:80]` splits multi-byte UTF-8 characters mid-sequence.
5. **[PERF / QUALITY] `useOptimisticTodoToggle` Override Wipe & Rapid-Toggle Race (`frontend/src/features/useOptimisticTodoToggle.ts`):** `useEffect(..., [onToggleTodo])` wipes overrides on parent re-render, and rapid double-toggles clobber newer optimistic state.
6. **[QUALITY] `QuickCaptureModal` Stale `initialMode` (`frontend/src/features/QuickCaptureModal.tsx`):** `useState(initialMode)` ignores `initialMode` changes when the modal reopens while mounted.
7. **[PERF] Cross-Service File Mutation Race (`internal/events`, `internal/todos`):** Concurrent writes to the same Note from `todos.Service` and `events.Service` use separate locks and can overwrite each other.
8. **[PERF / OBS] `Pruner` Metadata Desync, Untracked Purge Bug & Silent Scheduler Errors (`internal/assets/pruner.go`):** `PruneOnce` exits without saving `meta` on partial failure; untracked trash items use `entry.ModTime` instead of discovery time; `StartScheduler` silently drops `PruneOnce` errors.
9. **[ARCH / OBS] Composition Root Gaps (`internal/bootstrap/container.go`, `internal/events/types.go`, `frontend/src/App.tsx`):** `events.NewService` constructs `templates.Service` internally instead of receiving it; `todos.Service` binds a single `MindFS`; `App.tsx` routes `daily://` and `todos://` to empty stubs.

---

## 🟡 Important — Address Before/With Commit

- **[SEC]** Sanitize `\r`/`\n`/`]]` in `formatFooterLine` (`events/markdown.go`); reject `templates/`, `assets/`, `.braindump/` in `normalizeNoteTarget` & `VerifyOnOpen`; reject `\r`/`\n` in `UpdateTodoProperties` keys (`todos/service.go`).
- **[OBS]** Distinguish `ErrFileNotFound` vs real I/O errors in `CreateEvent` (`events/service.go`); require non-nil `EventBus` in `assets.NewPruner` and surface `addParsedLinks` / `NormalizeMindPath` errors.
- **[TESTING]** Replace `time.Sleep` polling in `pruner_test.go` with channel/EventBus sync; add `UpdateTodoProperties` error-path tests; add `daily://` and `todos://` routing tests in `App.test.tsx`; assert `32` deliveries in `p3_w1_events_load_test.go`; guard `bus.Subscribe` test slices with `sync.Mutex`.

---

## Reviewer Summary

| Domain        | Critical 🔴 | Important 🟡 | Suggestions 🟢 |
| ------------- | ----------- | ------------ | -------------- |
| Security      | 3           | 4            | 5              |
| Architecture  | 3           | 4            | 4              |
| Code Quality  | 3           | 7            | 6              |
| Performance   | 3           | 4            | 6              |
| Testing       | 0           | 5            | 4              |
| Observability | 2           | 5              | 5              |
