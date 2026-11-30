# 360° Code Review Follow-Up — Wails IPC, Editor, Events & Window Geometry

**Date:** 2026-11-29  
**Scope:** `main.go`, `internal/bootstrap`, `internal/events`, `internal/index`, `internal/session`, and `frontend/src/*` (Wails IPC integration, CodeMirror live preview, event footers, and GTK4/X11 window geometry persistence).

---

## 1. Critical Issues (Fixed & Verified)

1. **Bounded Markerless `## Events` Footer (`internal/events/markdown.go`)**  
   `findFooterSpanOutsideFences` previously extended to `len(lines)-1` when no end marker was present, risking truncation of subsequent Markdown sections. It now stops before any subsequent Markdown heading (`isMarkdownHeading`), covered by unit tests in `internal/events/events_test.go`.
2. **Timezone Parity in Event Filename Parsing (`internal/index/parser.go`)**  
   `ParseEventFilename` previously parsed filenames in UTC (`time.Parse`) while `events/markdown.go` used `time.Local`. Aligned `ParseEventFilename` to `time.ParseInLocation(..., time.Local)` and added `TestParseEventFilename` covering 16-char (`YYYY-MM-DDTHH-mm`), 19-char (`YYYY-MM-DDTHH-mm-ss`), collision suffixes, and invalid paths.
3. **Path Traversal & Fail-Fast Guards (`internal/bootstrap/workspace_service.go`, `container.go`)**  
   Added `*slog.Logger` injection and fail-fast validation in `NewWorkspaceService` returning `(*WorkspaceService, error)`, hardened `CreateMind` against `.`, `..`, empty `defaultMindsDir`, and `filepath.Rel` escapes, and hardened `normalizeMarkdownRelPath` across all note/event/todo/link operations to reject `.`, `..`, `.braindump/`, and non-`.md` paths. Added `TestWorkspaceService_SecurityGuardsAndValidation`.
4. **Window Geometry Snapshot & Shutdown Debouncing (`main.go`)**  
   Added `persistTimers` (300ms debounce) on move/resize while keeping `lastGeom` current in memory and flushing immediately on `WindowClosing` / `snapshotAll()`. Guarded the 150ms `AfterFunc` with `d.windows[winID] == existing` and cleaned up per-window state on `CloseWindow`.
5. **CodeMirror Fenced Code Block Scan (`frontend/src/editor/livePreviewExtension.ts`)**  
   Removed $O(L^2)$ nested line scanning in `decorateFencedCodeBlocks` by extracting `extractFenceCode` lazily on Copy click and guarding the 1500ms icon reset with `.catch` and `isConnected`.
6. **Frontend State Side Effects, Save Flushing & Retry (`frontend/src/App.tsx`, `WorkspaceLayout.tsx`)**  
   Moved `ensureNoteLoaded` / `ensureDailyLoaded` out of `renderTabContent` into a `useEffect` driven by `WorkspaceLayout`'s `onOpenTabsChange`, added `loadingNotesRef` / `loadingDailyRef` and retryable error handling, flushed `pendingSavesRef` on unmount/`beforeunload`, and wrapped `handleCreateNote`, `handleToggleTodo`, and `onSearch` in `try/catch`.

---

## 2. Important & Suggestion Follow-Ups (Deferred)

### Architecture & Design
- **Decompose `App.tsx`**: Extract `useNoteBuffers`, `useWorkspaceController`, and `embedWidget.ts` out of `App.tsx` so state, persistence, and rendering concerns stay single-responsibility.
- **Generated Wails Bindings**: Migrate `frontend/src/gateway.ts` / `App.tsx` calls to generated Wails v3 bindings under `frontend/bindings/...` instead of hand-maintained IPC shims.
- **Tab State Control**: Replace `seq`-based `requestOpenUri` / `requestRenameTab` props in `WorkspaceLayout.tsx` with a lifted tab reducer or imperative handle.
- **Package Boundary for `WorkspaceService`**: Move `WorkspaceService` out of `internal/bootstrap` into its own `internal/workspace` package; keep `internal/bootstrap` strictly as the composition root.
- **Split `MarkdownLiveEditor`**: Separate theme definitions and frontmatter/properties panel from `MarkdownLiveEditor.tsx`.
- **Docs Alignment**: Update `GEMINI.md` §2 to reflect user-requested minute-level event filenames (`events/YYYY-MM-DDTHH-mm.md`) and markerless `---\n\n## Events` footers.

### Performance & Reliability
- **SQLite FTS5 Query Routing**: Route `listFilesForMind` aliases, `SearchNotes`, `ResolveWikiLink`, and `ListTodos` through `internal/index` SQLite FTS5 rather than full-Mind $O(N)$ filesystem walks/reads on every auto-save.
- **Pure Lucide DOM Icons**: Replace `react-dom/server` `renderToStaticMarkup` in `frontend/src/editor/icons.tsx` with direct Lucide SVG DOM element creation to reduce bundle size and widget overhead.
- **Memoization & Mind Switch Cleanup**: Memoize `buildVisibleExplorerTree` in `WorkspaceLayout.tsx`, stabilize `renderTabContent` dependencies, clear `noteBuffers` / `loadedNotes` / `dailyNotesByDate` on `SwitchMind`, and reuse a single `todos.Service` instance.

### Observability & Operability
- **Startup & RPC Logging**: Log non-secret startup configuration in `main.go`, add structured `slog` latency/error logs to `WorkspaceService` RPC handlers (including `ResolveWikiLink` read errors), and support optional JSON log formatting.
- **UI Health & Error Boundaries**: Separate general RPC error banners from `formatStatus`, wire real `walActive` / `syncStatus` / `assetTrashSummary` telemetry into the status bar, and wrap the React tree in an `ErrorBoundary` in `frontend/src/main.tsx`.

### Testing & Testability
- **Split Monolithic Backend Test**: Break `TestWorkspaceService_LifecycleNotesEventsTodosSearch` into focused parallel subtests.
- **Additional Edge-Case Coverage**: Add unit tests for `extractFrontmatterAliases` edge cases, `LeftToolPanel` search/settings/new-note validation, and pure window geometry helpers extracted from `main.go`.
