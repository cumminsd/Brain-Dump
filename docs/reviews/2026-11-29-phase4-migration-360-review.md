# 360° Code Review Follow-Up — Phase 4 Obsidian Vault Migration

**Date:** 2026-11-29  
**Scope:** `internal/ports/ports.go`, `internal/migrate/*`, `cmd/migrate/*`, `internal/bootstrap/*`, and `frontend/src/*` (`MigrationWizardModal`, `App`, `LeftToolPanel`, `WorkspaceLayout`, `main.tsx`).

---

## 1. Critical & Important Issues (Fixed & Verified)

1. **Symlink Escape & Special-File Guard (`internal/migrate/scanner.go`, `service.go`)**  
   Canonicalized `sourceDir` via `filepath.EvalSymlinks` and skipped symlinks (`fs.ModeSymlink`) and non-regular files during `WalkDir` (emitting warnings) and before reading assets in `Execute`.
2. **`.braindump/` Protection in `ports.NormalizeMindPath` & Target Note Resolution (`internal/ports/ports.go`, `internal/migrate/service.go`)**  
   Enforced `ErrProtectedSystemDir` for `WriteScopeUser` mutations targeting `.braindump/` in `ports.NormalizeMindPath`, and resolved shortest-path `[[WikiLinks]]` (e.g., `[[Alice]]` → `People/Alice.md`) against `PlannedNotes` before materializing new root notes.
3. **CLI Mind Initialization, Traversal Guard & Signal Context (`cmd/migrate/main.go`, `main_test.go`)**  
   Wired `mind.Service` (`mind.NewFileRegistryStore`, `mind.NewOSDirScaffolder`, `system.NewLocalVaultSecretStore`) so CLI migrations create valid `.braindump/mind.json` manifests and register the Mind, validated `-mind` against path traversal, validated `-scratch-action` up front (exit `2`), used `0o750` directory permissions, wired `signal.NotifyContext`, avoided double-scanning, cleaned up `targetRoot` on execution failure, checked `json.NewEncoder.Encode` errors, and printed warnings/failure reasons.
4. **Memory-Bounded Asset Scanning & Streaming Verification (`internal/migrate/scanner.go`, `service.go`, `verifier.go`)**  
   Eliminated full-vault binary buffering in `scanVault` (storing only `assetMeta{sizeBytes}` + $O(1)$ `assetsByBase` lookup), skipped 0-byte referenced assets with warnings, read/routed referenced assets one at a time in `Execute`, and streamed SHA-256 verification via `dstFS.OpenReader` + `io.Copy`.
5. **Atomic Mind Rollback & Structured Logging (`internal/bootstrap/container.go`, `workspace_service.go`)**  
   Injected `ObsidianMigrator` (`*migrate.Service`) via `BuildContainer` into `NewWorkspaceService`, added structured `slog.Info`/`Error`/`Warn` logging, validated `scratchDecisions` fail-fast via `migrate.ParseScratchAction`, removed redundant pre-`Execute` `Scan`, and rolled back the newly created Mind + restored previous active Mind if `Execute` fails.
6. **Exact Event Path Collision Tracking, Pre-Heading Daily Content & UTF-8 Safety (`internal/migrate/scanner.go`, `service.go`)**  
   Tracked exact allocated event paths (`map[string]bool`) and per-date `scratchMinuteOffsets`, captured pre-heading daily note lines/todos as a `ScratchItem`, disambiguated `Imported/Daily/<date>.md` collisions, and truncated previews by rune count.
7. **Verifier Diagnostics & Error Propagation (`internal/migrate/verifier.go`, `verifier_test.go`)**  
   Propagated `dstFS.ListFiles` and `ctx.Err()` errors, added `ExpectedTodos` and `FailureReasons` to `VerificationReport`, and added unit tests covering all 4 verification failure modes.
8. **Frontend Modal Busy Guard, `onOpenMind` Error Handling & Tab Reset (`MigrationWizardModal.tsx`, `App.tsx`)**  
   Disabled `Escape` and `X` close while `isBusy` is true, awaited `onOpenMind` inside `try/catch` with `role="alert"`, rendered `expectedTodos` / `failureReasons` in Step 3, and keyed `WorkspaceLayout` by `activeMind.mindId` so switching Minds clears stale tabs.
9. **Integration & Edge-Case Test Coverage (`migrate_test.go`, `verifier_test.go`, `cmd/migrate/main_test.go`, `workspace_service_test.go`, `MigrationWizardModal.test.tsx`, `LeftToolPanel.test.tsx`, `App.test.tsx`)**  
   Added tests for symlinks, `.braindump/` rejection, shortest-path resolution, pre-heading todos, `ScratchKeepAsNote`, event collision suffixing, verifier failures, CLI flags/rollback, `WorkspaceService` rollback, Settings trigger, and full `App` wizard flow.

---

## 2. Suggestions (Deferred)

- **Decompose `parseDailyNote` & `extractHistoricalMeetings` (`internal/migrate/scanner.go`)**: Split section splitting from meeting/scratch classification and split lines once per `.md` file.
- **Move Migration DTO Types to `frontend/src/features/types.ts`**: Consolidate `MigrationPreviewReport`, `MigrationExecutionResult`, etc. alongside other feature types.
- **Scrollable Step 3 Failure Lists (`MigrationWizardModal.tsx`)**: Render large `brokenLinks` / `checksumMismatches` lists inside a bounded-height scrollable container.
- **Update `GEMINI.md` §2 Event Filename Note**: Align `GEMINI.md` §2 with the user-requested minute-level `events/YYYY-MM-DDTHH-mm.md` convention.
