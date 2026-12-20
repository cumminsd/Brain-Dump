# Pre-Existing Issues Noted During 360° Review

Issues below were already present prior to the Go-migration changes and are documented here for future cleanup:

1. **Monolithic `WorkspaceService` & `App.tsx`:**
   - `internal/bootstrap/workspace_service.go` (~2,400 lines) and `frontend/src/App.tsx` (~4,050 lines) act as central hubs for unrelated domain and UI concerns.
   - `searchDelegate.openAndIndexMind` (`internal/bootstrap/search_delegate.go`) instantiates its own `wal.NewJournal` instead of sharing a unified per-Mind durability context with `WorkspaceService`.
2. **Double Save in `onChangeEventCategory` (`frontend/src/App.tsx`):**
   - Calls both `handleNoteChange` (scheduling a 500ms auto-save) and `workspaceGateway.saveNote` immediately, causing duplicate writes, WAL acks, and history snapshots.
3. **Defense-in-depth on `wal.Journal` (`internal/durability/wal/wal.go`):**
   - `targetWriteScope` grants `WriteScopeEventEngine` to any `events/` path without validating canonical `events/YYYY-MM-DDTHH-mm-ss.md` filename format.
4. **Sibling Folder Prefix Matching in `QueryBlock` (`internal/bootstrap/query_block.go`):**
   - `folder: work` matches `work-archive/a.md` (ported from the previous TS `startsWith` behavior).
5. **Remaining Synchronous `parseFrontmatter` in `App.tsx` & `FrontmatterModal.tsx`:**
   - `FrontmatterModal.tsx` and synchronous render paths in `App.tsx` still use local `parseFrontmatter` until converted to async modal/loader flows.
6. **Pre-existing Untested Paths in `useNoteBuffers.test.ts` & `CalendarPanel.test.tsx`:**
   - `useNoteBuffers.test.ts`: `ensureNoteLoaded` failure paths, `beforeunload` flush, `"already exists"` conflict reload, and actual event-save reload verification.
   - `CalendarPanel.test.tsx`: month/year navigation, grid day clicks, dot count tiers, and `onOpenItemContextMenu`.
