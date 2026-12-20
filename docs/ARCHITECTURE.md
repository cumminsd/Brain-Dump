# Brain Dump — Storage, Indexing & Search Architecture

> **Current Version:** `0.4.16` (see [`VERSION`](../VERSION))  
> **Authoritative Spec:** [`plans/PROJECT_PLAN.md`](../plans/PROJECT_PLAN.md)

## 1. Core Invariant: Markdown Files Are the Source of Truth

Brain Dump is a local-first Markdown workspace. Every user-authored Note, Event, Todo, WikiLink, and tag lives in plain `.md` files inside a Mind directory (`<MindRoot>/`).

The per-Mind SQLite database (`.braindump/index.sqlite`) is **strictly a disposable, rebuildable read cache**:

- **Never synced:** [`internal/sync/remote/git.go`](../internal/sync/remote/git.go) explicitly excludes `.braindump/index.sqlite*` from remote sync.
- **Zero source-of-truth state:** `index.sqlite` contains **only** tables derived deterministically from Markdown files and assets on disk. Operational metadata for Trash, 30-day Version History, and Cloud Sync lives in `.braindump/trash/index.json`, `.braindump/history/index.json`, and `.braindump/sync-state.json`.
- **Automatic rebuild:** If `.braindump/index.sqlite` is deleted, missing, or stale after external edits on disk, [`index.Indexer.IndexAll`](../internal/index/indexer.go) incrementally re-scans files by `mtime_unix_ns` and `size_bytes` (or full-rebuilds via `IndexAllForce`) without data loss.

```mermaid
flowchart LR
    MD["Markdown Files (.md)<br/>Notes + events/ + assets/"] -->|"Source of Truth"| FS["active.FS (SandboxedMindFS)"]
    FS -->|"IndexAll / IndexFile<br/>(SHA-256 + mtime)"| IDX["internal/index.Indexer"]
    IDX -->|"Derived Cache Only"| DB[(".braindump/index.sqlite<br/>files, events, links, todos,<br/>file_tags, file_embeddings, files_fts")]
    DB -->|"SearchFTS"| SEARCH["SearchNotes"]
    DB -->|"ListEventsForNote<br/>(full path + stem match)"| VERIFY["VerifyOnOpen<br/>(## Events footer repair)"]
    VERIFY -->|"Reconcile stale/deleted<br/>event links"| FS
```

---

## 2. Disposable `index.sqlite` Schema

Defined in [`internal/index/store.go`](../internal/index/store.go) (`migrationV1SQL`, `schemaVersion = 2`):

| Table | Purpose | Rebuilt From |
| --- | --- | --- |
| `files` | Path, kind (`note` \| `event` \| `asset`), title, `sha256`, `mtime_unix_ns`, `size_bytes` | Filesystem walk + content hash |
| `events` | Event ID, `occurred_at_iso`, `event_date`, `audio_asset_path` | `events/` filenames + YAML frontmatter |
| `links` | Internal `[[WikiLink]]` and `![[embed]]` edges (`source_path`, `target_path`, `is_embed`, `line_number`) | Markdown body + frontmatter links |
| `external_links` | External `https://` URLs and bookmark cards | Markdown body |
| `todos` | `- [ ]` / `- [x]` items, fingerprint, `[category:: ...]`, `[due:: ...]` | Markdown task lines |
| `file_tags` | `#tags` and frontmatter `tags` | Markdown body + frontmatter |
| `file_embeddings` | Chunk embeddings (`path`, `chunk_index`, `sha256`, `model_id`, `snippet`, `vector`) | Markdown chunks via `internal/semantic` |
| `files_fts` | FTS5 virtual table (`path`, `title`, `body`, `tokenize='porter unicode61'`) | Markdown filename, title, and body |

---

## 3. Event Footer & WikiLink Integrity

- **WikiLink Resolution ([`WorkspaceService.ResolveWikiLink`](../internal/bootstrap/workspace_service.go)):** Resolves `[[target]]` by exact path (case-insensitive), filename stem (e.g. `[[alpha]]` → `projects/alpha.md`), or YAML frontmatter `alias`/`aliases`.
- **In-App Refactors ([`refactor.Service`](../internal/refactor/)):** `RenameNote`, `DeleteNote`, and `RescheduleEvent` atomically rewrite incoming `[[WikiLinks]]` across the Mind.
- **External Edits & Stale Event Footers:** When a Note is opened via [`WorkspaceService.ReadNote`](../internal/bootstrap/workspace_service.go), the backend:
  1. Runs `idx.IndexAll(ctx)` to pick up any files added, modified, or deleted outside Brain Dump.
  2. Queries `idx.ListEventsForNote(ctx, notePath)` (matching both full-path links and stem-only links).
  3. Runs `events.Service.VerifyOnOpen` to repair/re-sort the Note's `## Events` footer on disk if any linked Event was deleted or renamed externally.

---

## 4. Full-Text & Hybrid Semantic Search Architecture (Implemented)

### Lexical Search: FTS5 + Substring Fallback
[`WorkspaceService.SearchNotes`](../internal/bootstrap/search_delegate.go) syncs the Mind's `index.Indexer` via `IndexAll`, queries `files_fts` (`SearchFTS`, Porter stemmer + Unicode61), and falls back to an in-memory substring scan for punctuation/short queries that FTS5 tokenizers skip.

### Hybrid Lexical + Semantic Search (`internal/semantic`)
Semantic (vector/embedding) search follows the **exact same disposable-cache rule** as `files_fts` and is implemented in [`internal/semantic/`](../internal/semantic/):

```mermaid
flowchart TD
    Q["User Search Query"] --> LEX["FTS5 Lexical Search<br/>(files_fts)"]
    Q --> EMB_Q["Query Embedding<br/>(local MiniLM or configured provider)"]
    EMB_Q --> VEC["Derived Vector Index<br/>(file_embeddings keyed by path + chunk + sha256)"]
    LEX --> FUSE["Hybrid Rank Fusion (RRF)<br/>Lexical + Semantic + Recency"]
    VEC --> FUSE
    FUSE --> RES["Ranked SearchHits<br/>(note/event path + snippet)"]
```

#### Key Design Principles Implemented
1. **Zero Extra Executables or Native Libraries (Locked-Down Friendly):** Embedding inference runs **100% in-process in pure Go** compiled directly into the Brain Dump binary—no sidecar `.exe`, `.dll`, or `.so` files are extracted or executed at runtime.
2. **External Data-Only Model Directory:** Model weights and tokenizer files (`vocab.txt` / `tokenizer.json`) live as pure data files in a common configured directory (default `<AppDataDir>/models/<model-id>/`, SHA-256 verified), allowing models to be swapped or updated independently of the Brain Dump executable.
3. **Content-Addressed Caching (`sha256`):** Chunk embeddings are stored in `file_embeddings(path, chunk_index, sha256, model_id, snippet, vector)` inside `index.sqlite` (excluded from sync). A file is only re-embedded when `files.sha256` or `model_id` changes, and background indexing pauses/resumes cleanly across auto-sync cycles.
4. **100% Rebuildable:** Deleting the embedding cache never loses user data; `IndexAll` / the background worker regenerates embeddings from `.md` files on disk.
5. **Chunking Aligned with Markdown Structure:** [`semantic.ChunkMarkdown`](../internal/semantic/chunker.go) splits Notes and Events by headings (`##`) and paragraphs while skipping YAML frontmatter, fenced code blocks, and `## Events` / legacy `<!-- braindump:events:start -->` footers so repeated event summaries don't skew note similarity.
6. **Hybrid Ranking (FTS5 + Cosine Similarity):** Combines exact keyword/FTS5 matches with semantic similarity in pure Go via Reciprocal Rank Fusion (RRF) so exact names/identifiers rank at the top while conceptual queries surface relevant notes without exact keyword overlap.
7. **Explicit Provider Injection:** Injects the embedding provider from the composition root (`main.go` + `internal/bootstrap/container.go`)—never branching on environment inside domain logic, and keeping FTS5 lexical search working cleanly if no local model is present.

---

## 5. Go-Backed Metadata, Query Blocks & WAL Buffer Durability

Core Markdown metadata, query execution, Event card compilation, and buffer crash-journaling live in Go domain packages and are exposed to the React frontend over Wails IPC via [`WorkspaceService`](../internal/bootstrap/workspace_service.go):

```mermaid
flowchart LR
    UI["Frontend<br/>(QueryBlock, CalendarPanel,<br/>useNoteBuffers, Event/FM UI)"] -->|"Wails v3 IPC"| WS["WorkspaceService<br/>(internal/bootstrap)"]
    WS -->|"ParseQueryBlockSpec<br/>ExecuteQueryBlock"| QB["query_block.go<br/>+ index.Indexer"]
    WS -->|"GetEventCard<br/>ApplyFrontmatter<br/>Transcript/Summary"| META["internal/mdmeta<br/>+ internal/events"]
    WS -->|"SetDirtyBuffer<br/>SaveNote"| WAL["internal/durability/wal<br/>(.braindump/wal/)"]
```

- **Canonical Event Metadata & Frontmatter ([`internal/mdmeta/`](../internal/mdmeta/)):**
  - [`categories.go`](../internal/mdmeta/categories.go) defines the canonical `EventCategories` list and `NormalizeEventCategory` (defaulting unknown/empty values to `"other"`).
  - [`frontmatter_entries.go`](../internal/mdmeta/frontmatter_entries.go) implements `ParseFrontmatterEntries`, `ApplyFrontmatterEntries`, and `ApplyRawFrontmatterYAML`, exposed via `WorkspaceService.ApplyFrontmatter` in [`markdown_transforms.go`](../internal/bootstrap/markdown_transforms.go).
- **Event Recordings, Transcripts & Cards ([`internal/events/recordings.go`](../internal/events/recordings.go), [`markdown_transforms.go`](../internal/bootstrap/markdown_transforms.go)):**
  - `ParseEventAudioPaths`, `ExtractTranscriptSpeakers`, `RenameTranscriptSpeaker`, `ExtractEventTranscript`, and `UpsertEventSummary` handle Event audio/transcript parsing and mutations in Go.
  - `WorkspaceService.GetEventCard` compiles `EventCardDTO` from live editor Markdown or disk, and `listFilesForMind` populates `ExplorerFile.EventDate`, `ExplorerFile.EventTime`, and normalized `Category` for calendar and explorer views.
- **Query & Tasks Blocks ([`internal/bootstrap/query_block.go`](../internal/bootstrap/query_block.go)):**
  - `WorkspaceService.ExecuteQueryBlock` parses `query` / `tasks` fenced code blocks (`ParseQueryBlockSpec`) and executes todo or note/event queries in Go (using `ListTodos`, `searchNotes`, and `index.Indexer.GetOutgoingLinkTargets` / `ListIndexedFiles`).
- **WAL Buffer Journaling (`SetDirtyBuffer` & `SaveNote`):**
  - `WorkspaceService.SetDirtyBuffer` validates buffer size (`maxDirtyBufferBytes = 16 MiB`) and path guards (rejecting `assets/` and non-existent `events/`), updates dirty-buffer tracking for asset pruning, and records unsaved edits to `.braindump/wal/` via `wal.Journal.RecordBuffer`.
  - `WorkspaceService.SaveNote` records a pre-save WAL buffer, performs `WriteFileAtomic`, and clears the journal entry via `wal.Journal.AckSaved`.
- **Follow-Up Items:** Pre-existing refactoring and edge-case items noted during the 360° review are tracked in [`docs/reviews/360-go-migration-followup.md`](reviews/360-go-migration-followup.md).

---

## 6. Consolidated Storage Layout & Host Portability

Brain Dump separates **portable workspace state** (Minds, settings, and the Mind registry) from **machine-local / regenerable state** so backing up `<DefaultMindsDir>/` captures everything needed to restore your workspace on another machine or drive.

```mermaid
flowchart TD
    subgraph MINDS["&lt;DefaultMindsDir&gt;/ (Back Up This Folder)"]
        M1["&lt;MindName&gt;/ (.md, events/, assets/, .braindump/)"]
        SYS[".braindump/"]
        SET["settings.json<br/>(AppSettingsStore)"]
        REG["minds-registry.json<br/>(relative paths inside DefaultMindsDir)"]
        SYS --> SET
        SYS --> REG
    end

    subgraph APPDATA["&lt;AppDataDir&gt;/ (Machine-Local &amp; Regenerable)"]
        SEC["secrets.json (OS keychain-sealed)"]
        UIS["ui-session.json (window layouts)"]
        MOD["models/ (embedding &amp; Whisper weights)"]
        LOG["logs/ (braindump.log)"]
        UPD["updates/ (staged release artifacts)"]
    end

    APPDATA -.->|"One-time startup migration<br/>if missing at target"| SYS
```

- **Consolidated Configuration (`<DefaultMindsDir>/.braindump/`):**
  - [`config.AppSettingsStore`](../internal/config/settings.go) persists `settings.json` and [`mind.NewConsolidatedFileRegistryStore`](../internal/mind/adapters.go) persists `minds-registry.json` inside `<DefaultMindsDir>/.braindump/`.
  - [`mind.Service.ListMinds`](../internal/mind/service.go) skips dot-prefixed subdirectories (including `.braindump`), so `<DefaultMindsDir>/.braindump` is never treated as a Mind.
- **Portable Relative Registry Paths ([`internal/mind/adapters.go`](../internal/mind/adapters.go)):**
  - When initialized with `baseMindsDir` (`cfg.DefaultMindsDir`), `FileRegistryStore.Save` normalizes `ActiveRootDir` and each `RegistryEntry.RootDir` inside `<DefaultMindsDir>` to relative paths (`relativizeToBaseDir`), and `FileRegistryStore.Load` resolves them back to absolute paths (`resolveFromBaseDir`). Minds located outside `<DefaultMindsDir>` retain absolute paths.
- **Host-Specific Path Sanitization ([`internal/config/settings.go`](../internal/config/settings.go)):**
  - [`config.SanitizeAppSettingsHostPaths`](../internal/config/settings.go) (invoked by [`WorkspaceService.GetAppSettings`](../internal/bootstrap/workspace_service.go)) clears `LastPDFExportDir` if the directory does not exist on the current host and filters `Preferences.ExternalAppOverrides` to entries whose executable path exists on disk or resolves via `exec.LookPath`.
- **Machine-Local & Regenerable Files (`<AppDataDir>/`):**
  - `secrets.json` (keychain-sealed secrets), `ui-session.json` (window geometries/session state), `models/` (downloaded model weights), `logs/`, and `updates/` remain in `<AppDataDir>/`.
- **One-Time Startup Migration:**
  - On startup, [`mind.MigrateRegistryIfMissing`](../internal/mind/adapters.go) (called in [`main.go`](../main.go)) and [`config.MigrateSettingsIfMissing`](../internal/config/settings.go) (called in [`internal/bootstrap/container.go`](../internal/bootstrap/container.go) and `loadLocalEmbeddingModel` in [`main.go`](../main.go)) copy `minds-registry.json` and `settings.json` from `<AppDataDir>/` to `<DefaultMindsDir>/.braindump/` when the target file does not yet exist.
- **Do Not Use Third-Party Live-Sync Folders:**
  - Users are warned in [`SyncSettingsModal.tsx`](../frontend/src/features/SyncSettingsModal.tsx) (`data-testid="sync-live-sync-warning"`) and documentation **not** to place `<DefaultMindsDir>/` inside third-party live-sync folders (OneDrive, Dropbox, iCloud, Google Drive). Live-sync tools can corrupt SQLite caches and cause conflicting `settings.json` / `minds-registry.json` writes; use Brain Dump's built-in per-Mind sync instead.
