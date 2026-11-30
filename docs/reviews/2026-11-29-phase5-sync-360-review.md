# 360° Code Review Follow-Up — Phase 5 Per-Mind Cloud Sync & Optional E2EE

**Date:** 2026-11-29  
**Scope:** `internal/crypto/*`, `internal/sync/*`, `internal/sync/remote/*`, `internal/mind/service.go`, `internal/bootstrap/sync_service.go`, `frontend/src/features/SyncSettingsModal*`, `frontend/src/features/ConflictResolutionModal*`, `frontend/src/App.tsx`, `frontend/src/main.tsx`, `frontend/src/workspace/*`.

---

## 1. Critical & Important Issues (Fixed & Verified)

1. **Go CDK Cloud Drivers, URL Validation & Credentials (`internal/bootstrap/sync_service.go`)**  
   Blank-imported `s3blob`, `gcsblob`, and `azureblob`, enforced strict scheme/query allowlisting for blob URLs (`s3://`, `gs://`, `azblob://`) and `https://` enforcement for Git remotes (with `owner/repo` normalization), wired `SecretStore` error differentiation, cleared tokens on Local Only disable, enforced >= 8-char E2EE passphrases, and added `TestSyncConnection` + `HasSavedPassphrase`.
2. **Git Object Staging, Concurrency & Context Timeouts (`internal/sync/remote/types.go`, `blob.go`, `git.go`)**  
   Fixed `GitSyncAdapter.PutManifestCAS` to stage `entry.ObjectKey` (`objects/<sha256>`) and remove deleted objects, guarded all Git working-tree ops with `a.mu`, added `PlainCloneContext`/`FetchContext`/`PushContext` + `withSyncTimeout`, fixed double `objects/objects/` prefixing in `BlobSyncAdapter`, and rejected traversal/`.git/` keys in `validateRemoteKey`.
3. **E2EE Manifest Privacy & Downgrade Protection (`internal/sync/engine.go`, `types.go`)**  
   Zeroed plaintext `SHA256` and `SizeBytes` in `RemoteFileEntry` when E2EE is enabled (storing them encrypted inside `EncryptedMeta`), recorded `MindID` and `E2EEEnabled` on `RemoteManifest`, and failed fast on E2EE downgrade mismatches.
4. **Memory-Bounded Hashing, Auto-Delete Propagation & Conflict-First Ordering (`internal/sync/engine.go`)**  
   Streamed local file SHA-256 hashes via `MindFS.OpenReader` instead of eager full-Mind `ReadFile`, auto-detected local deletions from `KnownSHA256`, raised delete-vs-edit conflicts, planned all diffs/conflicts before mutating local files, verified downloaded SHA-256 checksums, used `writeScopeForPath` on `Remove`, and disambiguated `conflictCopyPath` collisions.
5. **Observability, `k/N` Progress & Error States (`internal/sync/engine.go`, `internal/bootstrap/sync_service.go`, `RichStatusBar.tsx`)**  
   Added structured `slog` logging across `SyncEngine` and `WorkspaceService`, ensured every mid-sync error emits a terminal `StatusEvent` (`StateOffline` / `StateAuthError`), emitted `k/N` `Progress`/`Total` events, and surfaced `errorMessage` in `RichStatusBar`.
6. **Mind Manifest Concurrency & Per-Mind Sync Lock (`internal/mind/service.go`, `internal/bootstrap/sync_service.go`)**  
   Held `s.mu` across `UpdateSyncConfig` and added `s.verifySecrets`; added per-Mind sync serialization via `lockMindSync`.
7. **Frontend Sync Lifecycle & Integration Tests (`App.tsx`, `main.tsx`, `SyncSettingsModal.tsx`, `LeftToolPanel.test.tsx`, `App.test.tsx`)**  
   Subscribed to `"sync:status"` events, loaded `getSyncSettings` on Mind load/switch, wired `onTestConnection`, `hasSavedPassphrase`, and `onTriggerSync` -> `ConflictResolutionModal`, and added tests in `internal/sync/engine_test.go`, `workspace_service_test.go`, `LeftToolPanel.test.tsx`, and `App.test.tsx`.

---

## 2. Suggestions (Deferred)

- **SQLite `sync_ledger` Unification & Tombstone GC**: Migrate `.braindump/sync-state.json` into SQLite `sync_ledger` (`internal/index/store.go`) and add TTL pruning for old `Deleted: true` tombstones.
- **Cross-Device Blob CAS `BeforeWrite` Precondition**: Pass provider-specific `IfMatch` headers via `blob.WriterOptions.BeforeWrite` in `BlobSyncAdapter.PutManifestCAS` when drivers expose raw ETag preconditions.
- **Extract Dedicated `SyncService` & DRY `SyncEngine` Helpers**: Move sync RPCs out of `WorkspaceService` into a standalone `SyncService`, and extract `applyRemoteDownload` / `applyLocalUpload` helpers in `internal/sync/engine.go`.
- **AEAD Associated Data & Argon2id Bounds (`internal/crypto/crypto.go`)**: Bind `mindID` + purpose as GCM AAD and enforce Argon2id parameter upper bounds in `UnwrapMasterKey`.
