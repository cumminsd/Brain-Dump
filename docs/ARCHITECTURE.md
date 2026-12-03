# Brain Dump — Storage, Indexing & Search Architecture

> **Current Version:** `0.1.3` (see [`VERSION`](../VERSION))  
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
    IDX -->|"Derived Cache Only"| DB[(".braindump/index.sqlite<br/>files, events, links, todos,<br/>file_tags, files_fts")]
    DB -->|"SearchFTS"| SEARCH["SearchNotes"]
    DB -->|"ListEventsForNote<br/>(full path + stem match)"| VERIFY["VerifyOnOpen<br/>(## Events footer repair)"]
    VERIFY -->|"Reconcile stale/deleted<br/>event links"| FS
```

---

## 2. Disposable `index.sqlite` Schema

Defined in [`internal/index/store.go`](../internal/index/store.go) (`migrationV1SQL`):

| Table | Purpose | Rebuilt From |
| --- | --- | --- |
| `files` | Path, kind (`note` \| `event` \| `asset`), title, `sha256`, `mtime_unix_ns`, `size_bytes` | Filesystem walk + content hash |
| `events` | Event ID, `occurred_at_iso`, `event_date`, `audio_asset_path` | `events/` filenames + YAML frontmatter |
| `links` | Internal `[[WikiLink]]` and `![[embed]]` edges (`source_path`, `target_path`, `is_embed`, `line_number`) | Markdown body + frontmatter links |
| `external_links` | External `https://` URLs and bookmark cards | Markdown body |
| `todos` | `- [ ]` / `- [x]` items, fingerprint, `[category:: ...]`, `[due:: ...]` | Markdown task lines |
| `file_tags` | `#tags` and frontmatter `tags` | Markdown body + frontmatter |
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

## 4. Full-Text Search Today & Semantic Search Architecture (Planned)

### Current: FTS5 + Substring Fallback
[`WorkspaceService.SearchNotes`](../internal/bootstrap/workspace_service.go) syncs the Mind's `index.Indexer` via `IndexAll`, queries `files_fts` (`SearchFTS`, Porter stemmer + Unicode61), and falls back to an in-memory substring scan for punctuation/short queries that FTS5 tokenizers skip.

### Planned: Hybrid Lexical + Semantic Search
When adding semantic (vector/embedding) search for large Minds (e.g., imported Obsidian vaults), embeddings **must follow the exact same disposable-cache rule** as `files_fts`:

```mermaid
flowchart TD
    Q["User Search Query"] --> LEX["FTS5 Lexical Search<br/>(files_fts)"]
    Q --> EMB_Q["Query Embedding<br/>(local or configured AI provider)"]
    EMB_Q --> VEC["Derived Vector Index<br/>(keyed by path + chunk + sha256)"]
    LEX --> FUSE["Hybrid Rank Fusion (RRF)<br/>Lexical + Semantic + Recency"]
    VEC --> FUSE
    FUSE --> RES["Ranked SearchHits<br/>(note/event path + snippet)"]
```

#### Key Design Principles for Semantic Search
1. **Content-Addressed Caching (`sha256`):** Store chunk embeddings in a derived table (e.g. `file_embeddings(path, chunk_index, sha256, model_id, vector_blob)`) inside `index.sqlite` (or a sibling `.braindump/vectors.sqlite` excluded from sync). Only re-embed a file when `files.sha256` changes or `model_id` changes.
2. **100% Rebuildable:** Deleting the embedding cache must never lose user data; `IndexAll` / background worker regenerates embeddings from `.md` files on disk.
3. **Chunking Aligned with Markdown Structure:** Split Notes and Events by headings (`##`) and paragraphs (skipping fenced code blocks and `<!-- braindump:events:start -->` footers so repeated event summaries don't skew note similarity).
4. **Hybrid Ranking (FTS5 + Cosine Similarity):** Combine exact keyword/FTS5 matches with semantic similarity via Reciprocal Rank Fusion (RRF) so exact names/identifiers still rank at the top while conceptual queries ("what did we decide about caching?") surface relevant notes even without exact keyword overlap.
5. **Explicit Provider Injection:** Inject an `EmbeddingProvider` interface from the composition root (`cmd/` / `main.go`)—never branch on environment inside domain logic, and fail fast if semantic search is enabled without a valid model/provider configured.
