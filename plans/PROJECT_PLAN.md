# Brain Dump — Master Project Plan

> **Brain Dump** is a local-first, Markdown-centric knowledge, event, and task workspace inspired by Obsidian, VS Code, and Orca-IDE — designed to automate meeting/event organization, inline todo tracking, and attachment hygiene across isolated **Minds** while keeping plain Markdown files portable on disk.

---

## Table of Contents

1. [Product Vision & Domain Terminology](#1-product-vision--domain-terminology)
2. [Core Engineering Principles & Invariants](#2-core-engineering-principles--invariants)
3. [System Architecture & Tech Stack](#3-system-architecture--tech-stack)
4. [File Model, Event Workflow, Inline Todos & Asset Lifecycle](#4-file-model-event-workflow-inline-todos--asset-lifecycle)
5. [Editor, Rich Markdown, Web Links & Document Rendering](#5-editor-rich-markdown-web-links--document-rendering)
6. [UI/UX Design, Multi-Pane Docking & Embedded HTML Mockups](#6-uiux-design-multi-pane-docking--embedded-html-mockups)
7. [SQLite Index & Schema Design](#7-sqlite-index--schema-design)
8. [Per-Mind Cloud Sync, Encryption & Conflict Resolution](#8-per-mind-cloud-sync-encryption--conflict-resolution)
9. [Audio Recorder & AI Capabilities](#9-audio-recorder--ai-capabilities)
10. [Obsidian Vault Migration Pipeline](#10-obsidian-vault-migration-pipeline)
11. [Extensibility & Plugin Architecture](#11-extensibility--plugin-architecture)
12. [Testing Strategy (TDD) & Taskfile Tooling](#12-testing-strategy-tdd--taskfile-tooling)
13. [Phased Implementation Roadmap](#13-phased-implementation-roadmap)

---

## 1. Product Vision & Domain Terminology

Traditional Markdown tools force manual gardening: users capture meetings and action items inside daily notes and later run scripts or copy-paste blocks into topic notes and task managers. **Brain Dump** inverts this workflow:

| Term | Definition |
| :--- | :--- |
| **Brain Dump** | The application itself — a fast, automated workspace for capturing thoughts, notes, chronological events, and actionable todos. |
| **Mind** | An isolated workspace folder on disk (analogous to an Obsidian "Vault"), with its own `.braindump/` metadata directory, SQLite index, custom todo property schema, and independent cloud sync configuration (e.g., *Work Mind*, *Personal Mind*). |
| **Note** | A user-authored Markdown file anywhere in a Mind (outside `events/`). Editable directly like standard Markdown, with an automatically verified `## Events` footer linking associated events (newest at the top). Unresolved `[[WikiLinks]]` also appear as **Virtual Notes** in search/Quick Switcher/autocomplete and materialize on disk only when clicked or given content. |
| **Event** | A time-stamped capture (meeting, phone call, recorded session, quick log) stored exclusively as `events/<YYYY-MM-DDTHH-mm-ss>.md`. Linked to one or more Notes via `[[Note]]` wiki-links or tags. |
| **Daily Note** | A **virtual, read-only chronological view** dynamically compiled from all Events occurring on a given calendar date, ordered oldest-at-top to most-recent-at-bottom. Never manually edited or duplicated on disk. |
| **Todo** | An inline Markdown task (`- [ ]` / `- [x]`) authored inside any Event or Note, enriched with user-defined `[key:: value]` inline properties (e.g., `[category:: Legal]`, `[due:: 2026-12-05]`) and synchronized bi-directionally with the global Todo View. |
| **Asset** | Any embedded or attached binary/document stored inside deterministic file-type subfolders under `assets/` (`images/`, `pdfs/`, `word/`, `excel/`, `powerpoint/`, `audio/`, `html/`, `other/`) and automatically garbage-collected when unreferenced. |

---

## 2. Core Engineering Principles & Invariants

All code across the Go backend and TypeScript frontend adheres strictly to these architectural rules:

1. **Test-Driven Development (TDD)**: Every module, port, parser, UI state reducer, asset pruner, and sync routine has failing tests written before implementation — spanning unit, integration, performance, load, and regression suites.
2. **KISS & YAGNI**: Implement the simplest design required for the active phase. Recorder and AI are built as decoupled internal modules first rather than over-engineering an external plugin host prematurely.
3. **SOLID & Dependency Injection (Composition Root)**:
   - Core business logic depends strictly on narrow interfaces/ports (`Clock`, `MindFS`, `IndexRepo`, `SyncRemote`, `Cipher`, `SecretStore`, `AudioCapturer`, `Transcriber`, `AIClient`, `BrowserOpener`, `URLMetadataFetcher`, `WindowEventBus`).
   - Zero `if env == "test"` or `if env == "dev"` branches inside core flows. A single bootstrap layer (`main.go` + `internal/bootstrap/container.go`) wires production adapters; tests wire explicit fakes and in-memory implementations.
4. **Fail Fast on Startup & Mind Load**:
   - Required configuration (e.g., application data path, active Mind path, configured sync provider credentials, encryption key availability when E2EE is enabled) is validated immediately before starting a subsystem.
   - No silent fallbacks, no default credentials, no automatic "degrade to unencrypted" or "warn and continue" paths.
5. **Security Invariants**:
   - Credential lookup, Mind path confinement (preventing path traversal outside a Mind or illegal writes into `events/`), safe external URL opening (`https://` / `http://` allowlist), and optional E2EE behave identically in all environments.

```mermaid
flowchart TD
    subgraph Bootstrap["Composition Root (main.go + internal/bootstrap/container.go)"]
        Config["Startup Config Validator (Fail-Fast)"]
        Wire["Dependency Container Wiring"]
        Config --> Wire
    end

    subgraph Core["Environment-Agnostic Core Domain"]
        MindSvc["Mind Service & Templates"]
        AutoSaveSvc["Auto-Save, WAL & 30d History"]
        NoteSvc["Note, Backlinks & Format Guard"]
        EventSvc["Event, Quick-Capture & Transclusion"]
        RefactorSvc["Link-Aware Move, Trash & Rescheduler"]
        TodoSvc["Bi-Directional Todo Service"]
        AssetSvc["Typed Asset Router & Orphan Pruner"]
        SyncSvc["Sync & Conflict Engine"]
        RecordSvc["Recorder & Transcription Service"]
        AISvc["AI Assistant Service"]
        UpdateSvc["Signed Release Auto-Updater"]
        MigrateSvc["Obsidian Migration Engine"]
    end

    subgraph Ports["Explicit Interfaces (Ports)"]
        FS["MindFS Port"]
        Idx["IndexRepo Port"]
        Remote["RemoteStore Port"]
        Keyring["SecretStore Port"]
        Audio["AudioCapturer & Transcriber Ports"]
        LLM["AIProvider Port"]
        Web["BrowserOpener, URLMetadata & ReleaseFeed Ports"]
        Bus["WindowEventBus & GlobalHotkey Ports"]
    end

    subgraph Adapters["Concrete Adapters"]
        OSFS["Local Sandboxed FS"]
        SQLite["SQLite FTS5 Adapter"]
        CDK["Go CDK Blob (S3 / GCS / Azure) + Git"]
        OSKey["OS Keychain / SecretService"]
        NativeAudio["PipeWire / WASAPI / ScreenCaptureKit + whisper.cpp / Cloud STT"]
        OpenAI["OpenAI / Anthropic / Gemini / Ollama HTTP"]
        OSWeb["OS Browser + Safe HTTP Unfurler + Signed GitHub Releases"]
        WailsBus["Wails v3 Multi-Window & Quick-Capture Shell"]
    end

    Wire --> Core
    Core --> Ports
    Ports --> OSFS
    Ports --> SQLite
    Ports --> CDK
    Ports --> OSKey
    Ports --> NativeAudio
    Ports --> OpenAI
    Ports --> OSWeb
    Ports --> WailsBus
```

---

## 3. System Architecture & Tech Stack

### Selected Stack & Rationale

| Layer | Technology | Rationale |
| :--- | :--- | :--- |
| **App Shell & IPC** | **Go 1.26+ & Wails v3** | Native desktop multi-window management (`WebviewWindow`) on Linux, Windows, and macOS (note: macOS CI release builds are currently temporarily disabled); unified typed Go-to-Frontend bindings and cross-window event bus; experimental single-window Android/iOS target for Phase 8. |
| **Database / Index** | **SQLite (`modernc.org/sqlite`)** | Pure-Go CGo-free SQLite with **FTS5** full-text search, hybrid **MiniLM** semantic embeddings (`internal/semantic`), wiki-link & external-URL graph tables, indexed todos & properties, event timelines, trashed asset tracking, and sync state manifests. |
| **Frontend Framework** | **TypeScript + React 19 + Vite** | Rich ecosystem integration for custom multi-pane workspace, CodeMirror 6, `shiki`, `mermaid`, `katex`, `mathjs`, `vega-embed`, `dompurify`, `pdfjs-dist`, `docx-preview`, and `jszip`. |
| **Pane & Window Layout** | **Custom Workspace + Wails Window Bridge** | VS Code-inspired multi-pane grid (`frontend/src/workspace/`), per-file tabs, tab pinning, drag-and-drop split sizing, and native OS window tear-out/re-docking bridged through Wails v3 windows. |
| **Markdown Engine** | **CodeMirror 6** | Plain-text buffer architecture (matching Obsidian Live Preview): 100% lossless Markdown on disk, contextual syntax hiding on inactive lines, custom decorations for single/multi-line colored highlights, inline todo property chips, right-click context menu & multi-select formatting, bookmark cards, Mermaid/D2/Graphviz/Vega/LaTeX/Math/CSV/Timeline/Callout/Query/JSON/code blocks, and live event footers. |
| **Office, PDF & HTML Viewers** | **`pdfjs-dist` + `docx-preview` + `jszip` + Sandboxed HTML** | High-fidelity client-side, read-only rendering for PDF (`pdfjs-dist`), Word (`.docx` via `docx-preview`), Excel/CSV (`.xlsx`/`.csv` via custom `jszip`/CSV parser), PowerPoint (`.pptx` via custom `jszip` slide parser), and HTML (`.html`/`.htm` via `/__mind_html__` sandboxed iframe) both inline inside Markdown embeds and in dedicated tabs. |
| **Cloud Object Sync** | **Go CDK (`gocloud.dev/blob`) + `go-git`** | Single vendor-agnostic `blob.Bucket` abstraction covering AWS S3 (`s3blob`), GCP Cloud Storage (`gcsblob`), Azure Blob (`azureblob`), and in-memory test buckets (`memblob`), paired with a Git adapter for GitHub repositories. |
| **Client-Side Encryption** | **`filippo.io/age` / AES-256-GCM** | Optional zero-knowledge client-side encryption for cloud bucket sync before bytes leave the device, with keys stored in OS native keychains (`zalando/go-keyring`). |
| **Desktop Audio Capture** | **`malgo` (Mic) + OS Loopback Adapters** | Captures microphone + speaker loopback simultaneously via PipeWire/PulseAudio monitor (Linux), WASAPI loopback via `go-wca` (Windows), and ScreenCaptureKit/CoreAudio Tap (macOS). |
| **Plugin Runtime (Phase 7)** | **`tetratelabs/wazero` (WASM) + UI Slots** | Pure-Go zero-CGo WebAssembly sandbox allowing cross-platform "compile once, run anywhere" backend plugins alongside typed frontend UI extension slots. |

### Platform Phasing Strategy

1. **Primary Target (Phases 1–7) — Desktop (Linux, macOS, Windows)**:
   - Full multi-window tear-out/re-docking, system + mic loopback audio recording, full background cloud sync, local/cloud AI, and embedded Office/PDF rendering.
2. **Secondary Target (Phase 8) — Mobile (Android & iOS)**:
   - Built on Wails v3 mobile once desktop core stabilizes.
   - Uses a single-window responsive workspace shell (tabs/drawers instead of floating OS windows) and **microphone-only** audio capture (respecting iOS/Android OS sandbox restrictions that prohibit capturing system/call audio from other apps).

---

## 4. File Model, Event Workflow, Inline Todos & Asset Lifecycle

### Mind Directory Layout

```text
<MindRoot>/
├── .braindump/
│   ├── mind.json          # Mind ID, custom Todo property schema/categories, sync config
│   ├── workspace.json     # Device-local UI state: windows, multi-pane layout, tabs, scroll & cursors
│   ├── index.sqlite       # Derived local SQLite cache & sync/trash/history state
│   ├── wal/               # Sub-second keystroke crash-recovery journal (zero data loss)
│   ├── history/           # 30-day zstd-compressed local file version snapshots (diff & restore)
│   ├── tmp/               # Staging directory for atomic fsync + rename file writes
│   ├── cache/
│   │   └── bookmarks/     # Cached favicons & OpenGraph metadata JSON for web bookmark cards
│   └── trash/             # Unified 7-day soft-delete staging for Notes, Events & pruned Assets
│       ├── notes/
│       ├── events/
│       └── assets/
├── templates/             # Optional user Markdown templates ({{date}}, {{time}}, {{title}})
├── assets/                # Typed attachment subfolders (Obsidian-style managed attachments)
│   ├── images/            # .png, .jpg, .jpeg, .gif, .webp, .svg
│   ├── pdfs/              # .pdf
│   ├── word/              # .docx, .doc
│   ├── excel/             # .xlsx, .xls, .csv
│   ├── powerpoint/        # .pptx, .ppt
│   ├── audio/             # .opus, .wav, .mp3, .m4a (including meeting recordings)
│   ├── html/              # .html, .htm (sandboxed interactive reports via /__mind_html__)
│   └── other/             # Fallback for any other attached binary/file
├── events/                # PROTECTED LOCKBOX: Only Brain Dump manages files here
│   ├── 2026-11-28T09-00-00.md
│   └── 2026-11-28T14-30-12.md
└── Projects/              # User-organized Markdown notes & folders
    └── Project-Alpha.md
```

### Guarded `events/` Folder Rules
- **Canonical Naming**: Every event file is named `events/YYYY-MM-DDTHH-mm-ss.md` (with optional `-<short-id>` suffix only if two events share the exact same second).
- **Lockbox Enforcement (with Managed Timestamp Editing)**:
  - Within the app UI, `events/` is hidden from raw drag-and-drop file moves; events cannot be moved out to general folders, and non-event files cannot be dropped in.
  - **First-Class Timestamp Rescheduling**: Users can change an Event's date/time stamp at any time via the Event header's interactive Date/Time Picker (or command palette), which invokes `RefactorService.RescheduleEvent` to rename the `events/<timestamp>.md` file, update frontmatter, rewrite every incoming link across the Mind, and re-sort affected Note `## Events` footers and Daily Notes atomically.
  - On the Go `MindFS` port, write/rename/create operations into `events/` outside `EventService` / `RefactorService` return `ErrProtectedEventsDir`.
  - Startup and `fsnotify` watcher scans detect stray or malformed files in `events/` and surface an explicit diagnostic alert in the Status Bar rather than silently ignoring them.

### Canonical Markdown Schemas

#### 1. Event File (`events/2026-11-28T14-30-00.md`)
```markdown
---
type: event
id: evt_01jdsh82k9
created_at: 2026-11-28T14:30:00-07:00
title: Q4 Architecture Sync
links:
  - "[[Projects/Project-Alpha]]"
  - "[[People/Sarah-Chen]]"
tags:
  - architecture
  - q4-planning
audio: "[[assets/audio/2026-11-28T14-30-00.opus]]"
---

# Q4 Architecture Sync

Discussed storage abstraction ([Go CDK Docs](https://gocloud.dev/howto/blob/)) for [[Projects/Project-Alpha]] with [[People/Sarah-Chen]].
- Agreed on =={green}Go CDK blob storage== for multi-cloud sync.
- [ ] Finalize AES-256-GCM key derivation spec [category:: Security] [priority:: High] [due:: 2026-12-05]
- [x] Share S3 IAM policy template with Sarah [category:: Engineering] [completed:: 2026-11-28]
```
*(Note: Any `[[Note]]` typed anywhere in the Event body OR added to frontmatter `links` automatically associates the Event with that Note.)*

#### 2. Note File with Hybrid `## Events` Footer (`Projects/Project-Alpha.md`)
```markdown
# Project Alpha

Core architecture notes and roadmap tracking for Project Alpha.

![[assets/pdfs/alpha-overview.pdf]]

![Go Cloud Development Kit](https://gocloud.dev)

- [ ] Schedule penetration test window [category:: Security] [due:: 2026-12-15]

---

## Events

- [[events/2026-11-28T14-30-00|2026-11-28 14:30 — Q4 Architecture Sync]]
- [[events/2026-11-25T10-00-00|2026-11-25 10:00 — Kickoff Call]]
```

### Format Verification & Live Real-Time Transclusion Flow

1. **Format Check on Open**: Whenever a Note or Event is opened (or changed externally on disk), `FormatGuard` validates frontmatter/delimiters and reconciles the `---\n\n## Events` footer (while preserving backward compatibility with legacy `<!-- braindump:events:start --> ... <!-- braindump:events:end -->` markers) against the SQLite link index, ordering linked events **most recent at the top**.
2. **Live Keystroke Streaming Across Panes & Windows**:
   - Suppose `Projects/Project-Alpha.md` is open in Pane 1 (or an undocked window on Monitor 2) and the user creates or edits `events/2026-11-28T14-30-00.md` in Pane 2.
   - As soon as the Event references `[[Projects/Project-Alpha]]`, the editor dispatches an in-memory buffer delta over Wails' `WindowEventBus`.
   - `Project-Alpha.md` immediately displays the new Event entry at the top of its `## Events` transclusion widget **live as each character is typed**, while debounced disk persistence updates both `events/2026-11-28T14-30-00.md` and the `## Events` link list in `Project-Alpha.md`.
3. **Virtual Read-Only Daily Notes**:
   - Opening a Daily Note (e.g., `2026-11-28` from the Calendar tool panel) opens a dedicated read-only tab (`daily://2026-11-28`).
   - It queries SQLite for all Events on `2026-11-28` sorted **oldest at top → most recent at bottom** and renders their full live Markdown bodies sequentially (with interactive checkboxes that toggle the underlying Event's todos!), plus a button on each card to open that Event in its own editable tab.

### Inline Todos, User-Defined Properties & Bi-Directional Sync

1. **Plain-Markdown Inline Syntax**:
   - Todos use standard GFM checkboxes (`- [ ]` / `- [x]`) in **both Events and Notes**, enriched with lossless bracketed properties:
     `- [ ] Task description [category:: Legal] [owner:: Sarah] [priority:: High] [due:: 2026-12-05]`
   - User-defined property keys, types (`select`, `multi-select`, `date`, `text`), and allowed category colors/values are configured per Mind in `.braindump/mind.json`. Users can also create new categories on the fly while typing (`[` triggers an inline autocomplete popover inside any `- [ ]` line).
   - Every Todo automatically inherits context from its parent file: Event timestamp/date, parent Note title, and any `[[WikiLinks]]` on the Todo line or parent Event.
2. **Bi-Directional Live Check-Off, Inline Editing & Standalone Creation**:
   - Checking off, editing properties (`priority`, `category`, `due`) inline, or creating a standalone todo (`CreateStandaloneTodo`, persisted to `todos.md` at the Mind root) inside the **Todo View** invokes `TodoService` (`MutateTodo`, `UpdateTodoProperties`, `CreateStandaloneTodo`), with Todo View filter/group/sort selections persisted across sessions.
   - `TodoService` verifies the target file (`source_path`), locates the line via `line_number` + `line_fingerprint` (re-scanning the AST if lines shifted in an open buffer), rewrites `- [ ]` ↔ `- [x]` (appending/removing `[completed:: YYYY-MM-DD]`), saves atomically, updates SQLite, and emits `TodoUpdated` on `WindowEventBus`.
   - Any open Event tab, Note tab, transcluded `## Events` footer, or virtual Daily Note displaying that Todo updates its checkbox state **instantly in real time** without cursor jump. Conversely, toggling `- [ ]` directly inside the Markdown editor immediately updates the Todo View.

```mermaid
sequenceDiagram
    participant User as User in Todo View
    participant TodoUI as Todo Panel / Tab
    participant TodoSvc as Go TodoService + SQLite
    participant EvtUI as Open Event / Note Editor
    participant Disk as Event / Note .md File

    User->>TodoUI: Checks off "[ ] Finalize key derivation [category:: Security]"
    TodoUI->>TodoSvc: ToggleTodo(todoID, completed=true)
    TodoSvc->>Disk: Verify line fingerprint & rewrite "- [x] ... [completed:: 2026-11-28]"
    TodoSvc->>TodoSvc: Update TODOS row in SQLite
    TodoSvc-->>EvtUI: Emit FileBufferPatch & TodoStateChanged
    TodoSvc-->>TodoUI: Confirm updated Todo state
    EvtUI->>EvtUI: Live-check checkbox in Event editor & Note footer
```

### Typed Asset Routing & Scheduled Orphan Pruning

1. **Automatic Typed Subfolder Placement (`AssetRouter`)**:
   - Whenever a file is pasted from the clipboard, dragged-and-dropped into an editor, imported, or recorded by the Audio Recorder, `AssetRouter` inspects its MIME/extension and places it deterministically into:
     - `assets/images/` (`.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.svg`)
     - `assets/pdfs/` (`.pdf`)
     - `assets/word/` (`.docx`, `.doc`)
     - `assets/excel/` (`.xlsx`, `.xls`, `.csv`)
     - `assets/powerpoint/` (`.pptx`, `.ppt`)
     - `assets/audio/` (`.opus`, `.wav`, `.mp3`, `.m4a`)
     - `assets/html/` (`.html`, `.htm`)
     - `assets/other/` (all other extensions)
   - Collisions are resolved deterministically (`<sanitized-name>-<short-hash>.<ext>`).
2. **Scheduled Orphan Asset Pruner (`AssetPruner`)**:
   - Runs on a scheduled background cadence (e.g., 15 minutes after Mind open and every 6 hours while idle, driven via an injectable ticker/`Clock`) and via a manual "Prune Unused Assets Now" command.
   - **Strict Safety Guardrails**:
     1. Queries SQLite `LINKS` across **all** Note and Event `.md` files (covering wiki-embeds `![[assets/...]]`, wiki-links `[[assets/...]]`, standard Markdown links `[](assets/...)`, and YAML frontmatter `audio:` references).
     2. Queries `OpenBufferRegistry` for any unsaved/dirty editor tabs (protecting newly pasted assets before save or during Undo/Redo) and `RecorderService` for active recording file locks, plus skips files created within a 30-minute safety window.
     3. **Stage 1 — Soft Trash (7 Days)**: Any asset in `assets/<type>/` with zero references moves to `.braindump/trash/<type>/<filename>`, recorded in SQLite `TRASHED_ASSETS` (`trashed_at_unix`, `original_path`), and marked `pending_delete` in `SYNC_LEDGER` so cloud sync removes it cleanly from remote buckets/repos rather than resurrecting it. If a user later restores a note referencing that path within 7 days, `FormatGuard` can auto-restore it from `.braindump/trash/`.
     4. **Stage 2 — Permanent Purge**: Assets remaining in `.braindump/trash/` past the 7-day retention window are permanently deleted from disk.

### Continuous Auto-Save, Atomic Writes, Crash Recovery & 30-Day Version History

Brain Dump eliminates both "unsaved changes" loss and "accidental auto-saved deletion" risk:

1. **Sub-Second Write-Ahead Journal (`.braindump/wal/`)**:
   - Every buffer mutation streams to Go immediately and appends to a local write-ahead recovery log within **150ms** of typing.
2. **Frequent Debounced + Bounded Auto-Save to Markdown**:
   - Dirty buffers flush automatically to their target `.md` file after **500ms of typing idle**, **at least once every 2.5 seconds** during continuous uninterrupted typing, and **synchronously** on tab switch, pane blur, window close, Mind switch, or application shutdown.
3. **Atomic Write-Sync-Rename Protocol**:
   - Disk writes never truncate an existing file in place. `MindFS.WriteFileAtomic` writes full contents to `.braindump/tmp/<uuid>.tmp`, calls `fsync()` on the file descriptor, atomically renames over the destination path (with `internal/fsutil` retry helpers `OpenWithRetry`, `ReadFileWithRetry`, and `RemoveWithRetry` to handle transient Windows AV/indexer file locks), and clears the `.braindump/wal/` entry.
   - If the OS crashes or loses power mid-session, startup replays any uncommitted `.braindump/wal/` entries before opening windows so zero work is lost.
4. **30-Day Local File Version History (`.braindump/history/`)**:
   - Because auto-save persists changes every 0.5–2.5s, `HistoryService` captures deduplicated, `zstd`-compressed point-in-time snapshots (e.g., on file open, every 5 minutes of active editing, and prior to bulk refactors/sync overwrites) stored in `.braindump/history/` for **30 days**.
   - Users can open **File Version History** on any Note or Event to inspect a side-by-side diff timeline and restore any historical snapshot in one click — even on local-only Minds with no cloud/Git sync configured.

### Unified Soft-Delete Trash, Unresolved `[[WikiLinks]]`, Backlinks & Templates

1. **Unified 7-Day Soft-Delete Trash (`.braindump/trash/`)**:
   - Deleting a **Note** or **Event** never immediately destroys user data; `TrashService` moves it into `.braindump/trash/{notes,events}/` for **7 days** (matching the 7-day orphan asset retention) and records `pending_delete` in `SYNC_LEDGER`.
   - **Deleting an Event**: Automatically strips its link from every associated Note's `## Events` footer and hides its Todos from active views; restoring the Event from Trash within 7 days re-inserts and re-sorts those `## Events` links cleanly.
   - **Deleting a Note**: Displays an incoming-reference warning if linked by Events or other Notes (`"Referenced by 12 Events and 3 Notes"`), then moves the Note to Trash while leaving incoming `[[Note]]` links intact in referencing files as unresolved links.
2. **Create-on-Click Unresolved `[[WikiLinks]]`, Virtual Notes & Mind Health**:
   - Typing `[[Coworkers/New-Person]]` inside an Event or Note indexes the unresolved link immediately as a **Virtual Note** (appearing in search, Quick Switcher, and wiki-link autocomplete without creating a file on disk mid-keystroke).
   - Only when the user **clicks** an unresolved link (or uses **Open Link** in the Activity Rail / Quick Switcher and adds content) does Brain Dump materialize `Coworkers/New-Person.md` (applying a matching template if configured) and open it in a new tab.
   - **Note Merging & Mind Health (`internal/health`)**: An extensible `Checker`/`Runner` framework (`DuplicateNoteNamesChecker`, `UnresolvedMatchingLinksChecker`) powers the **Mind Health** modal with one-click fixes (`MergeNotes` to combine duplicate notes and rewrite incoming links, or `RewriteLinkTarget` to normalize unresolved short links).
3. **Note-to-Note Backlinks UI Panel (Zero Disk Clutter)**:
   - While Events write to a Note's on-disk `## Events` footer, **Note-to-Note backlinks** (e.g., `Projects/Project-Alpha.md` mentioning `[[Coworkers/Sarah-Chen]]`) are queried dynamically from SQLite `LINKS` and displayed in a collapsible **Backlinks Inspector** panel (with surrounding line context) — keeping Note Markdown files clean of backlink boilerplate.
4. **Markdown Templates (`templates/`) & Global OS Quick Capture**:
   - Users can store standard Markdown templates in `templates/` (supporting `{{date}}`, `{{time}}`, `{{datetime}}`, `{{title}}`, and default Todo property stubs) selectable when creating Notes or Events.
   - A configurable **Global OS Hotkey** (e.g., `Ctrl/Cmd+Alt+Space`) opens a frameless Wails **Quick Brain Dump** floating input over any active desktop app to capture an instant Event (with `[[Note]]` links) or categorized `- [ ]` Todo without breaking focus.

### Link-Aware File/Folder Move & Event Timestamp Rescheduling (`RefactorService`)

Moving notes/folders or adjusting an event's date/time automatically keeps every link in the Mind consistent:

1. **Moving or Renaming Notes & Folders (`MoveOrRename`)**:
   - Triggered via Explorer drag-and-drop, inline rename (`F2`), or Command Palette (`Move/Rename File`), e.g., moving `People/Sara.md` → `Coworkers/Sara.md` (or moving an entire directory `People/` → `Coworkers/`).
   - Queries SQLite `LINKS` for all incoming references across **every Note and every Event** (including Event YAML frontmatter `links:`, inline wiki-links `[[People/Sara]]`, aliased links `[[People/Sara|Sara]]`, heading/block links `[[People/Sara#Bio]]`, embeds `![[...]]`, and relative standard Markdown links).
   - Uses AST token spans so text inside fenced code blocks (` ``` `) is never touched, rewrites all affected files via `WriteFileAtomic`, updates open tab paths/titles (preserving pinned state and cursor position across all windows), and records the rename cleanly in SQLite (`FILES`, `LINKS`, `TODOS`, `SYNC_LEDGER`).
2. **Changing an Event's Date/Time Stamp (`RescheduleEvent`)**:
   - Clicking the Date/Time chip in an Event's header (or running `Change Event Date & Time`) lets the user pick a new date and time (e.g., changing `2026-11-28 14:30` → `2026-11-27 09:00`).
   - `RefactorService.RescheduleEvent` executes atomically:
     1. Updates `created_at` in the Event's YAML frontmatter and renames `events/2026-11-28T14-30-00.md` → `events/2026-11-27T09-00-00.md` (and if the Event owns a matching `assets/audio/<old-ts>.opus` recording, renames the audio file and updates the `audio:` frontmatter link as well).
     2. Rewrites all `[[events/2026-11-28T14-30-00|...]]` references across every linked Note and Event to point to `events/2026-11-27T09-00-00` with the updated timestamp label.
     3. **Re-sorts** the `## Events` footer in every linked Note so most-recent-at-the-top ordering remains exact.
     4. Updates SQLite (`FILES`, `EVENTS`, `LINKS`, `TODOS.source_path`, `SYNC_LEDGER`) and broadcasts `EventRescheduled` on `WindowEventBus` so open Event tabs, Note footers, and virtual Daily Notes (`2026-11-28` and `2026-11-27`) refresh live in place.

```mermaid
flowchart TD
    Trigger["User Moves Note (People/Sara -> Coworkers/Sara) OR Edits Event Timestamp"] --> Lookup["Query SQLite LINKS + Open Dirty Buffers"]
    Lookup --> Parse["Locate Exact AST Link Spans (Skip Fenced Code Blocks)"]
    Parse --> Batch["Atomic Write-Sync-Rename Target File & All Referencing Notes/Events"]
    Batch --> Resort["Re-Sort Affected Note '## Events' Footers (If Event Rescheduled)"]
    Resort --> Index["Transactionally Update SQLite (FILES, EVENTS, LINKS, TODOS, SYNC_LEDGER)"]
    Index --> Broadcast["Broadcast Path & Buffer Updates to All Open Panes / Windows"]
```

---

## 5. Editor, Rich Markdown, Web Links & Document Rendering

### Markdown Syntax & Code Block Capabilities
Built on **CodeMirror 6** with custom `StateField` and `ViewPlugin` extensions:

1. **Colored Highlights (Plain-Text Lossless Syntax)**:
   - Syntax: `=={yellow}important text==`, `=={green}approved==`, `=={red}blocker==`, `=={blue}reference==`, `=={purple}idea==` (with plain `==text==` defaulting to yellow for Obsidian compatibility), supporting both single-line and multi-line selections.
   - Selection floating toolbar, right-click editor context menu (Cut, Copy, Paste, Insert Table, formatting), multi-select formatting, and keyboard shortcuts (`Ctrl/Cmd+Shift+H` + color quick-keys `1–5`) apply/change highlight colors cleanly without polluting Markdown with raw HTML tags. Cross-platform color selection uses `ColorPickerPopover`.
2. **Interactive Inline Todos & Property Chips**:
   - `[category:: Security]` and `[due:: 2026-12-05]` render in Live Preview as compact colored pill badges right on the task line; clicking a pill opens a dropdown to reassign category or date inline, while placing the cursor inside reveals raw Markdown text.
3. **Fenced Code & Diagram Blocks (` ```lang `)**:
   - **Source Code**: Syntax highlighting via `Shiki` (TextMate grammars matching VS Code themes) with copy button and line numbers.
   - **Mermaid (` ```mermaid `)**: Rendered inline to interactive pan/zoom SVG diagrams with full HTML labels, native light/dark themes, and dark-mode shape outlines; clicking edits the underlying fenced source block.
   - **Additional Diagram & Data Blocks**: **D2** (` ```d2 `), **Graphviz/DOT** (` ```dot ` / ` ```graphviz `), **Vega / Vega-Lite** (` ```vega ` / ` ```vega-lite `), **LaTeX** (` ```latex `), **Math** (` ```math `), **CSV** (` ```csv `), **Timeline** (` ```timeline `), **Callout** (` ```callout `), **Query** (` ```query `), **JSON** (` ```json ` collapsible tree/code hybrid), and **Embedded Markdown** (` ```markdown `).
4. **Emojis & Smart Clipboard**:
   - Inline `:emoji_name:` autocomplete popup + native OS emoji picker support.
   - Rich clipboard handler:
     - Pasting an image writes `assets/images/paste-<timestamp>.png` and inserts `![[assets/images/paste-<timestamp>.png]]`.
     - Pasting external documents (`.pdf`, `.docx`, `.xlsx`, `.pptx`, etc.) copies them into their matching `assets/<type>/` subfolder and inserts `[[assets/<type>/...]]` or `![[assets/<type>/...]]`.
     - Pasting an `https://` URL over selected text wraps `[Selected Text](https://...)`; pasting a bare URL optionally fetches the page `<title>` asynchronously via `URLMetadataFetcher` to offer `[Page Title](https://...)`.
     - Copying selections puts both clean Markdown (`text/plain`) and styled HTML (`text/html`) onto the system clipboard for seamless pasting into Slack, Word, or email.

### Internal Document & External Web Link Modes

| Syntax | Target | Mode | Behavior |
| :--- | :--- | :--- | :--- |
| `[[assets/pdfs/Spec.pdf]]` or `[[Folder/Note]]` | **Internal Mind File** | **Embedded Link** | Renders an interactive file chip. Clicking opens the file in its **own new tab** inside Brain Dump; secondary action opens in the OS default external application (`xdg-open` / `open` / `ShellExecute`). |
| `![[assets/pdfs/Spec.pdf]]` | **Internal Mind File** | **Rendered In-Place** | Renders an interactive, read-only document viewport directly inside the Markdown note body (with page navigation, zoom, expand-to-tab, and external-app buttons). |
| `[Title](https://example.com)` or bare `https://...` | **External Web URL** | **External Link** | Renders with an external-link indicator, indexes the URL/domain in SQLite (`EXTERNAL_LINKS`) for search/backlinks, and opens safely in the **OS default browser** via `BrowserOpener`. |
| `![Title](https://example.com)` | **External Web URL** | **Bookmark Card** | Renders a clean, privacy-safe local **Web Bookmark Card** (title, domain, description summary, and cached favicon from `.braindump/cache/bookmarks/`) without heavy or tracking-prone iframes; clicking opens in the OS default browser. |

### Read-Only Renderers Matrix (In-Place & Tab View)

| File Type | Mind Subfolder | Extensions | Client-Side Engine | Capabilities |
| :--- | :--- | :--- | :--- | :--- |
| **Images** | `assets/images/` | `.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.svg` | Native `<img>` + zoom/lightbox controller | Resize width (`![[img.png\|400]]`), pan/zoom lightbox. |
| **PDF** | `assets/pdfs/` | `.pdf` | `pdfjs-dist` (Canvas + text layer) | Page selector (`#page=3`), text selection/copy, search, zoom. |
| **Word** | `assets/word/` | `.docx`, `.doc` | `docx-preview` + `jszip` | Paginated client-side layout, selectable text, zero external dependencies. |
| **Excel** | `assets/excel/` | `.xlsx`, `.xls`, `.csv` | Custom `jszip` XML / CSV parser (`workbook.ts`) | Multi-sheet tabs, frozen headers, cell copy, search. |
| **PowerPoint** | `assets/powerpoint/` | `.pptx`, `.ppt` | Custom `jszip` slide parser (`pptx.ts`) | Positioned slide deck rendering, slide counter, full-tab presentation view. |
| **HTML** | `assets/html/` | `.html`, `.htm` | `HtmlView` (`/__mind_html__` + `<iframe sandbox="allow-scripts">`) | Sandboxed interactive HTML report rendering without inheriting parent CSP. |

---

## 6. UI/UX Design, Multi-Pane Docking & Embedded HTML Mockups

### Window & Tab Mechanics (VS Code + Obsidian Best-of-Both)
1. **Strict New-Tab Navigation**: Clicking any file in the Explorer, Search, Todo View, or `[[WikiLink]]` opens that file in **its own dedicated tab** (or focuses its existing tab if already open in the active pane) — never overwriting the note you were just reading.
2. **Pinned Tabs**: Any tab can be pinned (`Pin Tab` context action or shortcut). Pinned tabs display a compact pin icon, move to the left of the tab strip, omit the hover close `×` button, and are skipped by "Close All Tabs".
3. **Resizable Multi-Pane Grid**: Any tab can be dragged to the top/bottom/left/right edge of any pane to create nested horizontal or vertical splits in the custom React workspace (`frontend/src/workspace/`), with smooth draggable sash dividers.
4. **Native Multi-Window Tear-Out & Re-Docking**:
   - Dragging a tab or entire pane outside the main window boundary (or clicking "Move to New Window") invokes Go's `WindowManager.SpawnDetachedWindow(layoutPayload)`.
   - Wails v3 opens a native OS `WebviewWindow` running the same React workspace shell synchronized via the Go `WindowEventBus`.
   - Clicking "Dock Back to Main Window" (or dragging onto a drop target) serializes the tab/pane state back into the primary window's pane tree and closes the secondary OS window seamlessly.
5. **Collapsible Left Tool Panel & Contextual Inspectors**:
   - **Activity Rail (44px)**: Always-visible icon strip (Mind Switcher, File Explorer, Daily Calendar, Categorized Todos `☑️`, Global Search, Trash & Version Recovery `🕒`, Audio Recorder, AI Assistant, Settings).
   - **Expandable Drawer (240–400px resizable)**: Clicking the active icon collapses the drawer down to just the 44px icon rail; clicking again expands it. Note tabs also offer a toggleable **Note-to-Note Backlinks & File History** drawer.
6. **Global OS Quick-Capture Palette & Signed Auto-Updater (Bottom Status Bar)**:
   - **Global Hotkey (`Ctrl/Cmd+Alt+Space`)**: Summons a compact frameless Wails v3 capture bar anywhere on the desktop to log an Event or Todo in seconds.
   - **Status Bar Left**: Active Mind selector badge, Save/WAL indicator, Per-Mind Sync status (`Synced 2m ago`, `Syncing 3 files...`, `Offline (4 pending)`, or `1 Sync Conflict`), Active Recording timer badge.
   - **Status Bar Right**: Asset/Trash cleanup status, Open Todo count badge, File format check indicator (`Format OK`), and **Signed GitHub Release Auto-Updater** badge (`⬆ Update v0.4.12 Ready` — verifies Ed25519/SHA-256 signature from GitHub Releases via `go-selfupdate` and applies in one click).
7. **Exact Workspace & Multi-Window Session Persistence (`SessionManager`)**:
   - Captures complete UI state continuously (debounced 300ms via `WriteFileAtomic` + synchronous flush on window close/app exit) across global `<AppConfigDir>/ui-session.json` and device-local `<MindRoot>/.braindump/workspace.json` (excluded from cloud sync so multi-monitor desktop layouts never clobber laptop layouts):
     - **Main & Undocked Windows**: Exact `(x, y, width, height)` coordinates, `maximized` / `fullscreen` flags, target monitor metadata, and Z-order across every window. On startup, `SessionManager` validates saved coordinates against currently connected OS display bounds so windows previously placed on an unplugged external monitor are safely clamped onto a visible screen rather than spawning off-screen.
     - **Pane & Split Hierarchy**: Full serialized workspace pane layout trees (horizontal/vertical splits and exact sash pixel/percentage ratios) for both the primary window and each undocked window.
     - **Tab & Editor Viewport State**: Open tab list per pane, tab order, **pinned tab flags**, active tab per pane, editor cursor/selection coordinates, `scrollTop` offset, folded sections, and viewer state (e.g., active PDF page/zoom or Excel worksheet).
     - **Tool Panel & Drawer State**: Left tool panel collapsed/expanded state, drawer width, active tool icon, expanded folders in File Explorer, active Todo View filter/group/sort selections, and Backlinks drawer visibility.
   - Switching between Minds saves the outgoing Mind's workspace and restores the incoming Mind's exact multi-window/pane layout; restarting Brain Dump restores the entire session pixel-for-pixel.

### Embedded HTML Mockup 1: Main Desktop Workspace & Live Event/Todo Split View

<div style="font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif; background: #181a1f; color: #dcdfe4; border: 1px solid #2c313a; border-radius: 8px; overflow: hidden; box-shadow: 0 8px 24px rgba(0,0,0,0.45); font-size: 13px; line-height: 1.45;">
  <!-- Top Window Titlebar -->
  <div style="background: #111317; padding: 6px 12px; display: flex; align-items: center; justify-content: space-between; border-bottom: 1px solid #282c34;">
    <div style="display: flex; align-items: center; gap: 8px;">
      <span style="display: inline-block; width: 10px; height: 10px; border-radius: 50%; background: #ff5f56;"></span>
      <span style="display: inline-block; width: 10px; height: 10px; border-radius: 50%; background: #ffbd2e;"></span>
      <span style="display: inline-block; width: 10px; height: 10px; border-radius: 50%; background: #27c93f;"></span>
      <strong style="margin-left: 8px; color: #e5c07b;">🧠 Brain Dump</strong>
      <span style="background: #21252b; color: #9da5b4; padding: 2px 8px; border-radius: 4px; font-size: 11px;">Mind: Work Mind ▾</span>
    </div>
    <div style="display: flex; gap: 8px; align-items: center;">
      <span style="background: #2c313c; color: #abb2bf; padding: 2px 10px; border-radius: 4px; font-size: 11px;">⌘P Quick Open / Search...</span>
      <span style="background: #3e4451; color: #61afef; padding: 2px 8px; border-radius: 4px; font-size: 11px;">+ New Event (⌘E)</span>
    </div>
  </div>

  <!-- Workspace Body -->
  <div style="display: flex; min-height: 460px;">
    <!-- Activity Icon Rail -->
    <div style="width: 42px; background: #111317; border-right: 1px solid #282c34; display: flex; flex-direction: column; align-items: center; padding: 10px 0; gap: 14px; font-size: 16px;">
      <span title="Explorer (Expanded)" style="border-left: 2px solid #61afef; width: 100%; text-align: center;">📁</span>
      <span title="Daily Notes Calendar" style="opacity: 0.65;">📅</span>
      <span title="Categorized Todos (4 Open)" style="opacity: 0.85;">☑️</span>
      <span title="Search" style="opacity: 0.65;">🔍</span>
      <span title="Audio Recorder (Recording)" style="color: #e06c75;">🎙️</span>
      <span title="AI Assistant" style="opacity: 0.65;">✨</span>
      <span style="margin-top: auto; opacity: 0.65;" title="Collapse Panel">⇤</span>
      <span style="opacity: 0.65;" title="Settings">⚙️</span>
    </div>

    <!-- Collapsible Explorer Drawer showing Typed Asset Subfolders -->
    <div style="width: 205px; background: #1e2127; border-right: 1px solid #282c34; padding: 10px; font-size: 12px;">
      <div style="font-size: 11px; text-transform: uppercase; color: #7f848e; font-weight: 600; margin-bottom: 8px;">Work Mind</div>
      <div style="padding: 2px 6px; color: #abb2bf;">▾ 📂 Projects</div>
      <div style="padding: 2px 6px 2px 20px; background: #2c313c; color: #ffffff; border-radius: 4px;">📄 Project-Alpha.md</div>
      <div style="padding: 2px 6px 2px 20px; color: #abb2bf;">📄 Cloud-Roadmap.md</div>
      <div style="padding: 2px 6px; color: #abb2bf; margin-top: 4px;">▾ 📂 assets</div>
      <div style="padding: 2px 6px 2px 20px; color: #9da5b4;">🖼️ images/</div>
      <div style="padding: 2px 6px 2px 20px; color: #9da5b4;">📕 pdfs/</div>
      <div style="padding: 2px 6px 2px 20px; color: #9da5b4;">📘 word/</div>
      <div style="padding: 2px 6px 2px 20px; color: #9da5b4;">📊 excel/</div>
      <div style="padding: 2px 6px 2px 20px; color: #9da5b4;">📽️ powerpoint/</div>
      <div style="padding: 2px 6px 2px 20px; color: #9da5b4;">🔊 audio/</div>
      <div style="padding: 2px 6px; color: #7f848e; margin-top: 4px;" title="Protected Lockbox Directory">🔒 events/ (48)</div>
    </div>

    <!-- Pane 1: Note Tab with Pinned Tabs, Bookmark Card, PDF Embed & Live Event Footer -->
    <div style="flex: 1.15; display: flex; flex-direction: column; border-right: 2px solid #282c34;">
      <!-- Tab Bar -->
      <div style="background: #14161a; display: flex; border-bottom: 1px solid #282c34; font-size: 12px;">
        <div style="padding: 6px 10px; background: #1e2127; color: #abb2bf; border-right: 1px solid #282c34;">📅 2026-11-28 📌</div>
        <div style="padding: 6px 12px; background: #181a1f; color: #ffffff; border-top: 2px solid #61afef; border-right: 1px solid #282c34;">📄 Project-Alpha.md 📌</div>
        <div style="padding: 6px 10px; color: #7f848e; border-right: 1px solid #282c34;">📊 Q4-Budget.xlsx ×</div>
        <div style="margin-left: auto; padding: 6px 8px; color: #7f848e;" title="Undock Pane to New Window">⧉</div>
      </div>

      <!-- Note Content -->
      <div style="padding: 14px 16px; flex: 1;">
        <h2 style="margin: 0 0 8px 0; font-size: 17px; color: #e5c07b;">Project Alpha</h2>
        <p style="margin: 0 0 10px 0;">Multi-cloud sync subsystem using <span style="background: rgba(152, 195, 121, 0.25); color: #98c379; padding: 1px 4px; border-radius: 3px;">Go CDK blob storage</span>. Status: <span style="background: rgba(229, 192, 123, 0.25); color: #e5c07b; padding: 1px 4px; border-radius: 3px;">Pending E2EE sign-off</span>.</p>

        <!-- Embedded Web Bookmark Card -->
        <div style="border: 1px solid #2c313a; border-left: 3px solid #61afef; border-radius: 5px; background: #21252b; padding: 7px 10px; margin-bottom: 10px; display: flex; justify-content: space-between; align-items: center;">
          <div>
            <div style="font-size: 12px; font-weight: 600; color: #dcdfe4;">🌐 Go Cloud Development Kit — Generic Blob Storage</div>
            <div style="font-size: 11px; color: #7f848e;">gocloud.dev • Vendor-agnostic Go APIs for AWS S3, GCP GCS, and Azure Blob</div>
          </div>
          <span style="font-size: 11px; color: #61afef;">Open Browser ⎋</span>
        </div>

        <!-- In-Place PDF Embed Preview -->
        <div style="border: 1px solid #2c313a; border-radius: 6px; background: #21252b; padding: 7px 10px; margin-bottom: 12px;">
          <div style="display: flex; justify-content: space-between; font-size: 11px; color: #9da5b4; margin-bottom: 5px;">
            <span>📕 <strong>assets/pdfs/alpha-architecture.pdf</strong> (In-Place • Page 1 / 4)</span>
            <span style="color: #61afef;">Open Tab ↗ | External App ⎋</span>
          </div>
          <div style="background: #ffffff; color: #222; padding: 6px 10px; border-radius: 3px; font-size: 11px;">
            <strong>1. Storage Overview:</strong> All encrypted chunks are addressed by SHA-256 content hash...
          </div>
        </div>

        <!-- Auto-Managed & Live-Streaming Events Footer -->
        <div style="border-top: 1px dashed #3e4451; padding-top: 8px;">
          <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 6px;">
            <strong style="color: #61afef; font-size: 12px;">## Events (Newest First)</strong>
            <span style="font-size: 10px; background: #1f3a2d; color: #98c379; padding: 1px 6px; border-radius: 10px;">● Live Updating</span>
          </div>
          <div style="background: #21252b; border-left: 3px solid #98c379; padding: 7px 10px; border-radius: 4px;">
            <div style="font-size: 11px; color: #61afef; font-weight: 600;">[[events/2026-11-28T10-45-00 | 2026-11-28 10:45 — Q4 Architecture Sync]]</div>
            <div style="font-size: 12px; color: #dcdfe4; margin-top: 4px;">☐ Finalize AES-256-GCM key derivation <span style="background: #3b2842; color: #c678dd; padding: 0 5px; border-radius: 3px; font-size: 10px;">Security</span> <span style="background: #2c313c; color: #e5c07b; padding: 0 5px; border-radius: 3px; font-size: 10px;">Due: Dec 5</span>▌</div>
          </div>
        </div>
      </div>
    </div>

    <!-- Pane 2: Active Event Editor + Recorder Bar -->
    <div style="flex: 1; display: flex; flex-direction: column; background: #181a1f;">
      <div style="background: #14161a; display: flex; border-bottom: 1px solid #282c34; font-size: 12px;">
        <div style="padding: 6px 12px; background: #181a1f; color: #ffffff; border-top: 2px solid #98c379; border-right: 1px solid #282c34;">⚡ 2026-11-28T10-45-00.md ×</div>
        <div style="margin-left: auto; padding: 6px 8px; color: #7f848e;" title="Undock Pane to New Window">⧉</div>
      </div>

      <!-- Active Meeting Recorder Banner -->
      <div style="background: #2b1d22; border-bottom: 1px solid #5a2e38; padding: 6px 12px; display: flex; justify-content: space-between; align-items: center; font-size: 11px;">
        <span style="color: #e06c75;">🔴 <strong>REC 14:22</strong> → assets/audio/2026-11-28T10-45-00.opus</span>
        <span style="background: #e06c75; color: #fff; padding: 2px 8px; border-radius: 3px;">Stop &amp; Transcribe ✨</span>
      </div>

      <!-- Event Markdown Source/Live Preview -->
      <div style="padding: 14px; font-family: 'JetBrains Mono', monospace; font-size: 12px; flex: 1;">
        <div style="display: flex; justify-content: space-between; align-items: center; background: #21252b; padding: 4px 8px; border-radius: 4px; margin-bottom: 8px; font-family: sans-serif; font-size: 11px;">
          <span style="color: #61afef; cursor: pointer;" title="Click to reschedule Event & update all links">📅 <strong>2026-11-28 10:45:00</strong> ✎ (Reschedule)</span>
          <span style="color: #98c379;">✓ Auto-saved</span>
        </div>
        <div style="color: #5c6370; margin-bottom: 8px;">---<br/>type: event<br/>links: ["[[Projects/Project-Alpha]]", "[[Coworkers/Sarah-Chen]]"]<br/>---</div>
        <div style="color: #e06c75; font-weight: bold; font-size: 14px; margin-bottom: 8px;"># Q4 Architecture Sync</div>
        <div style="margin-bottom: 6px;">Reviewed <span style="color: #61afef; text-decoration: underline;">[Go CDK Docs](https://gocloud.dev/howto/blob/)</span> with <span style="color: #61afef;">[[Coworkers/Sarah-Chen]]</span>.</div>
        <div>- [ ] Finalize AES-256-GCM key derivation <span style="color: #c678dd;">[category:: Security]</span> <span style="color: #e5c07b;">[due:: 2026-12-05]</span>▌</div>
      </div>
    </div>
  </div>

  <!-- Rich Status Bar -->
  <div style="background: #111317; border-top: 1px solid #282c34; padding: 4px 12px; display: flex; justify-content: space-between; font-size: 11px; color: #9da5b4;">
    <div style="display: flex; gap: 14px; align-items: center;">
      <span style="color: #98c379;">💾 Saved (WAL Active)</span>
      <span style="color: #98c379;">☁️ AWS S3 (E2EE): Synced 1m ago</span>
      <span style="color: #e06c75;">🎙️ Recording Active (14:22)</span>
      <span>☑️ 4 Open Todos</span>
    </div>
    <div style="display: flex; gap: 14px; align-items: center;">
      <span>🧹 Assets: Clean (2 in 7d trash)</span>
      <span>🪟 1 Undocked Window</span>
      <span style="color: #e5c07b;">⬆ Update v0.4.12 Ready</span>
    </div>
  </div>
</div>

### Embedded HTML Mockup 2: Categorized Todo List View (Bi-Directional Sync)

<div style="font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif; background: #181a1f; color: #dcdfe4; border: 1px solid #2c313a; border-radius: 8px; padding: 14px; margin-top: 16px; font-size: 12px;">
  <div style="display: flex; justify-content: space-between; align-items: center; border-bottom: 1px solid #2c313a; padding-bottom: 10px; margin-bottom: 12px;">
    <div style="display: flex; align-items: center; gap: 10px;">
      <strong style="font-size: 14px; color: #ffffff;">☑️ Work Mind Todos</strong>
      <span style="background: #21252b; color: #9da5b4; padding: 2px 8px; border-radius: 4px; font-size: 11px;">Group by: category ▾</span>
      <span style="background: #21252b; color: #9da5b4; padding: 2px 8px; border-radius: 4px; font-size: 11px;">Filter: Open Only ▾</span>
    </div>
    <span style="background: #2c313c; color: #61afef; padding: 3px 8px; border-radius: 4px; font-size: 11px;">⚙️ Manage Properties &amp; Categories</span>
  </div>

  <!-- Category Group: Security -->
  <div style="margin-bottom: 12px;">
    <div style="font-size: 11px; font-weight: 600; color: #c678dd; text-transform: uppercase; margin-bottom: 6px;">🟣 Security (2)</div>
    <div style="background: #21252b; border-radius: 5px; padding: 7px 10px; margin-bottom: 5px; display: flex; justify-content: space-between; align-items: center;">
      <div>
        <span>☐ <strong>Finalize AES-256-GCM key derivation spec</strong></span>
        <span style="background: #3e2723; color: #e06c75; padding: 1px 5px; border-radius: 3px; font-size: 10px; margin-left: 6px;">priority: High</span>
        <span style="background: #2c313c; color: #e5c07b; padding: 1px 5px; border-radius: 3px; font-size: 10px; margin-left: 4px;">due: 2026-12-05</span>
      </div>
      <span style="color: #61afef; font-size: 11px;">⚡ Event 2026-11-28 10:45 • [[Project-Alpha]] ↗</span>
    </div>
    <div style="background: #21252b; border-radius: 5px; padding: 7px 10px; display: flex; justify-content: space-between; align-items: center;">
      <div>
        <span>☐ Schedule penetration test window</span>
        <span style="background: #2c313c; color: #e5c07b; padding: 1px 5px; border-radius: 3px; font-size: 10px; margin-left: 6px;">due: 2026-12-15</span>
      </div>
      <span style="color: #61afef; font-size: 11px;">📄 [[Projects/Project-Alpha]] ↗</span>
    </div>
  </div>

  <!-- Category Group: Engineering (Recently Checked Off) -->
  <div>
    <div style="font-size: 11px; font-weight: 600; color: #98c379; text-transform: uppercase; margin-bottom: 6px;">🟢 Engineering — Recently Checked Off</div>
    <div style="background: #1b1e24; border-radius: 5px; padding: 7px 10px; display: flex; justify-content: space-between; align-items: center; opacity: 0.7;">
      <div>
        <span style="color: #98c379;">☑</span> <span style="text-decoration: line-through;">Share S3 IAM policy template with Sarah</span>
        <span style="color: #7f848e; font-size: 10px; margin-left: 6px;">Synced to events/2026-11-28T14-30-00.md ✓</span>
      </div>
      <span style="color: #61afef; font-size: 11px;">⚡ Event 2026-11-28 14:30 ↗</span>
    </div>
  </div>
</div>

### Embedded HTML Mockup 3: Interactive Sync Conflict Resolution Modal

<div style="font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif; background: #1e2127; color: #dcdfe4; border: 1px solid #e5c07b; border-radius: 8px; padding: 14px; margin-top: 16px; font-size: 12px;">
  <div style="display: flex; justify-content: space-between; align-items: center; border-bottom: 1px solid #2c313a; padding-bottom: 8px; margin-bottom: 10px;">
    <div>
      <strong style="color: #e5c07b; font-size: 14px;">⚠️ Sync Conflict Detected — Projects/Project-Alpha.md</strong>
      <div style="color: #9da5b4; font-size: 11px;">Mind: Work Mind (AWS S3 us-west-2 • E2EE Enabled) — Modified on both Desktop-Linux and MacBook</div>
    </div>
    <span style="background: #2c313c; padding: 3px 8px; border-radius: 4px;">1 of 1 Conflicts</span>
  </div>
  <div style="display: flex; gap: 10px;">
    <div style="flex: 1; background: #181a1f; border: 1px solid #3e4451; border-radius: 4px; padding: 8px;">
      <div style="font-weight: 600; color: #61afef; margin-bottom: 4px;">Local Version (Today 10:42)</div>
      <code style="display: block; color: #98c379;">+ Rollout target: December 12</code>
    </div>
    <div style="flex: 1; background: #181a1f; border: 1px solid #3e4451; border-radius: 4px; padding: 8px;">
      <div style="font-weight: 600; color: #c678dd; margin-bottom: 4px;">Remote Version (Today 10:39)</div>
      <code style="display: block; color: #e5c07b;">+ Rollout target: December 15 (per legal)</code>
    </div>
  </div>
  <div style="display: flex; justify-content: flex-end; gap: 8px; margin-top: 10px;">
    <span style="background: #2c313c; padding: 4px 10px; border-radius: 4px;">Keep Local</span>
    <span style="background: #2c313c; padding: 4px 10px; border-radius: 4px;">Keep Remote</span>
    <span style="background: #2c313c; padding: 4px 10px; border-radius: 4px;">Keep Both (Save Copy)</span>
    <span style="background: #61afef; color: #111317; font-weight: 600; padding: 4px 12px; border-radius: 4px;">Accept Merged Result</span>
  </div>
</div>

---

## 7. SQLite Index & Schema Design

Each Mind owns `.braindump/index.sqlite`. Markdown files and `assets/` on disk remain the **authoritative source of truth**; if `index.sqlite` is rebuilt, all links, external URLs, todos, and event timelines regenerate deterministically from disk.

```mermaid
erDiagram
    FILES ||--o{ LINKS : "source_path"
    FILES ||--o{ EXTERNAL_LINKS : "source_path"
    FILES ||--o{ TODOS : "source_path"
    FILES ||--o{ FILE_HISTORY : "path"
    FILES ||--o{ FILE_TAGS : "path"
    FILES ||--o| EVENTS : "path"
    FILES ||--o| SYNC_LEDGER : "path"

    FILES {
        text path PK "Relative path inside Mind"
        text kind "note | event | asset"
        text asset_category "images | pdfs | word | excel | powerpoint | audio | other"
        text title
        text sha256
        int mtime_unix_ns
        int size_bytes
    }

    EVENTS {
        text path PK
        text event_id
        text occurred_at_iso "Indexed for Daily Note & Timeline queries"
        text event_date "YYYY-MM-DD"
        text audio_asset_path
    }

    LINKS {
        int id PK
        text source_path FK
        text target_path "Normalized Mind-relative target (Note or Asset)"
        int is_embed "0 = link, 1 = rendered in-place"
        int line_number
    }

    EXTERNAL_LINKS {
        int id PK
        text source_path FK
        text url "Full https/http URL"
        text domain "Indexed hostname"
        text label
        int is_bookmark_card "0 = inline link, 1 = ![label](url) card"
        int line_number
    }

    TODOS {
        text todo_id PK "Deterministic hash of source_path + occurrence"
        text source_path FK
        int line_number
        text line_fingerprint "Content guard for safe two-way mutation"
        int completed "0 = open, 1 = checked"
        text body "Clean task text without property tags"
        text category "Primary indexed [category:: ...] value"
        text due_date "Optional [due:: YYYY-MM-DD]"
        text properties_json "All user-defined [key:: value] pairs"
    }

    TRASH_ITEMS {
        text trash_path PK "Path inside .braindump/trash/{notes,events,assets}/"
        text original_path "Original Mind-relative path"
        text item_kind "note | event | asset"
        text sha256
        int trashed_at_unix
        int purge_after_unix "trashed_at_unix + 7 days"
    }

    FILE_HISTORY {
        text snapshot_id PK
        text path FK
        text sha256
        text blob_path "zstd snapshot path in .braindump/history/"
        int created_at_unix
        int purge_after_unix "created_at_unix + 30 days"
    }

    FILE_TAGS {
        text path FK
        text tag
    }

    SYNC_LEDGER {
        text path PK
        text last_synced_sha256 "Base hash for 3-way conflict detection"
        text remote_etag
        int synced_at_unix
        text state "clean | dirty | conflict | pending_delete"
    }
```

- **Full-Text Search**: `files_fts` (`USING fts5(path, title, body, tokenize='porter unicode61')`) enables sub-20ms ranked search across notes, events, todo descriptions, external link titles/URLs, and extracted text of Office/PDF attachments.
- **JSON Property Indexing**: SQLite `json_extract(properties_json, '$.<key>')` + dedicated columns on `category` and `due_date` allow instant filtering and grouping across arbitrary user-defined Todo properties.

---

## 8. Per-Mind Cloud Sync, Encryption & Conflict Resolution

### Multi-Provider Architecture
Each Mind independently configures zero or one `SyncProvider` in `.braindump/mind.json` (credentials stored exclusively in OS `SecretStore` keyed by `mind_id`):

1. **Object Storage Providers (`AWS S3`, `GCP Cloud Storage`, `Azure Blob Storage`)**:
   - Implemented via a single `BlobSyncAdapter` backed by Go CDK (`gocloud.dev/blob`).
   - Uses a remote content-addressed object layout (`objects/<sha256>` + atomic remote `manifest.json` CAS update via ETag/generation preconditions) so renames or moving orphaned files to `.braindump/trash/` never re-upload large PDFs/recordings.
2. **GitHub Provider (`GitSyncAdapter`)**:
   - Backed by `go-git` over HTTPS Token / SSH key stored in `SecretStore`.
   - Commits clean Markdown and `assets/<type>/` directly to a dedicated branch so notes remain human-readable on GitHub web UI (or encrypted via `age` envelope if E2EE is toggled on). `.braindump/trash/` and `.braindump/index.sqlite` are excluded from remote sync while `pending_delete` entries cleanly remove pruned assets across synced devices.

### Optional Client-Side E2EE
- When enabled on a Mind, a random 256-bit Master Mind Key is generated, wrapped with the user's passphrase via `Argon2id` (`age` / AES-256-GCM), and stored locally in the OS Keychain.
- Every file blob and path entry in the remote manifest is encrypted **before** passing to `RemoteStore`. Fail-fast invariant: if E2EE is configured on a Mind and the key is unavailable, sync halts immediately with an explicit unlock prompt — never uploading plaintext.

### Status Bar State Machine
The `SyncEngine` emits structured real-time states to the bottom Status Bar:
- `Disabled (Local Only)`
- `Synced` (with relative `last_synced_at` timestamp)
- `Syncing` (progress `k / N` files + byte rate)
- `Offline` (with count of queued local changes waiting for connectivity)
- `Conflict (N)` (clickable warning badge opening the Side-by-Side Conflict Modal)
- `Auth / Config Error` (explicit actionable message)

---

## 9. Audio Recorder & AI Capabilities

### Cross-Platform Meeting Recorder (`internal/recorder`)
Captures **both** user microphone input and system speaker output so virtual meetings (Zoom, Meet, Teams, Slack huddles) are recorded without joining a bot to the call:

| OS | Microphone Capture | System Speaker Loopback | Mixing & Output |
| :--- | :--- | :--- | :--- |
| **Linux** | `malgo` / PipeWire input stream | PipeWire / PulseAudio `<default_sink>.monitor` stream | Dual-channel Opus/WAV (`Ch0: Mic`, `Ch1: Speaker`) saved to `assets/audio/` |
| **Windows** | `malgo` / WASAPI capture | Pure-Go WASAPI Loopback (`go-wca`) | Dual-channel Opus/WAV saved to `assets/audio/` |
| **macOS** | `malgo` / CoreAudio input | ScreenCaptureKit audio stream / CoreAudio Process Tap (macOS 14.2+) | Dual-channel Opus/WAV saved to `assets/audio/` |
| **Mobile (Phase 8)** | Native WebView/OS Mic capture | *Not supported due to iOS/Android OS sandbox restrictions* | Mono Opus voice memo saved to `assets/audio/` |

- **Workflow & Dual-Mode `Transcriber` Port**:
  - Starting a recording from the Activity Rail or inside an Event creates/locks `assets/audio/<timestamp>.opus` and links it in the Event frontmatter (`audio: "[[assets/audio/<timestamp>.opus]]"`), automatically protecting it from orphan pruning.
  - Stopping triggers the injected `Transcriber` port, which supports **both**:
    1. **Local Offline Transcription (`whisper.cpp`)**: Downloadable quantized Whisper models running 100% locally on CPU/GPU so confidential meetings never leave the device.
    2. **Cloud STT Providers**: OpenAI Whisper, Google Gemini, or Deepgram APIs using credentials stored in `SecretStore`.
  - Appends a timestamped transcript + optional AI summary (and extracted `- [ ]` action items!) directly into the Event note.

### User-Configurable AI Module (`internal/ai`)
- **Provider-Agnostic Port (`AIProvider`)**: Supports OpenAI-compatible endpoints, Anthropic Claude, Google Gemini, and local Ollama/LM Studio models. API keys live strictly in `SecretStore`.
- **Core Capabilities**:
  1. **Selection or Full-File Rewrite**: Tone/clarity/formatting transforms presented in an inline diff preview (`Accept` / `Discard`) before modifying the buffer.
  2. **Selection or Full-File Summary**: Generates concise bullet summaries (and optional suggested `- [ ]` todos) for long notes, Daily Notes, or meeting transcripts.
  3. **Research Workflow**: Multi-step prompt + Mind context retrieval (FTS5 local context + optional web fetch provider) that synthesizes cited research (with `[Source](https://...)` links and bookmark cards) directly into a new Note or Event.

---

## 10. Obsidian Vault Migration Pipeline

Designed specifically to convert the existing Obsidian vault and weekly meeting routine without touching or mutating the source vault directory.

### Source Patterns Handled
1. **Un-processed Daily Notes**: Daily note files (`YYYY-MM-DD.md`) containing raw meeting sections such as:
   `### [[note file]] - This is a meeting` followed by meeting notes (and any `- [ ]` tasks) that have not yet had the weekly script run.
2. **Processed Historical Meetings**:
   - Entries in `YYYY-MM-DD.md` that were already replaced by links during past weekly runs.
   - Corresponding historical meeting sections that were moved into target `[[note file]]`s — parsed back out into individual `events/<YYYY-MM-DDTHH-mm-ss>.md` files while cleaning the target note body and replacing moved sections with the canonical `## Events` footer (most recent at top).
3. **Attachment Re-Organization**:
   - Existing vault attachments (images, PDFs, Office docs, audio, HTML) are automatically sorted into `assets/images/`, `assets/pdfs/`, `assets/word/`, `assets/excel/`, `assets/powerpoint/`, `assets/audio/`, `assets/html/`, and `assets/other/`, rewriting Markdown links cleanly so zero broken links occur; unreferenced legacy attachments are listed in the dry-run report.
4. **Edge Cases & Ambiguous Headings**:
   - Meetings linking to multiple `[[notes]]`, missing explicit times (assigned deterministic sequential times on that daily note's date, e.g., `09-00-00`, `09-01-00`), or unlinked scratch text in daily notes (flagged in dry-run preview so the user chooses whether to convert to a general event or keep as a note).

```mermaid
flowchart LR
    Src["Source Obsidian Vault (Read-Only)"] --> Scan["Phase 1: AST, Todo & Attachment Scanner"]
    Scan --> Match["Correlate Daily Notes + Target Note Sections + Assets"]
    Match --> Report["Phase 2: Interactive Dry-Run Preview Report"]
    Report -->|"User Reviews & Approves"| Exec["Phase 3: Write New Mind + Typed assets/ Folders"]
    Exec --> Verify["Phase 4: Link, Todo & Checksum Integrity Verifier"]
```

---

## 11. Extensibility & Plugin Architecture

Following **KISS** and **YAGNI**, Phases 1–6 build Recorder, Todos, Asset Pruner, Sync, Office Viewers, and AI against clean internal Go ports and frontend service registries. In **Phase 7**, those exact boundaries are exposed externally:

1. **Backend Sandbox (`wazero` WebAssembly)**:
   - Third-party plugins compile to a single portable `.wasm` binary (from Go/TinyGo, Rust, or TypeScript/AssemblyScript) that runs identically on Linux, Windows, and macOS without CGo or OS-specific binaries.
   - Fine-grained capability manifest (`plugin.json`): plugins have zero filesystem or network access unless explicitly granted Mind-scoped host functions by the user.
2. **Frontend Extension Slots**:
   - Typed registration hooks for Activity Rail panels, custom fenced code-block renderers (`registerCodeBlockRenderer(lang, component)`), custom Todo property renderers, slash commands, and Status Bar items.

---

## 12. Testing Strategy (TDD) & Taskfile Tooling

### Test-First Requirement Across Every Layer
All code is developed strictly red-green-refactor using injected fakes (never `ENV=test` conditionals):

| Suite | Scope & Tooling | Examples |
| :--- | :--- | :--- |
| **Unit (`go test`, `vitest`)** | Pure domain logic with `InMemoryFS`, `FixedClock`, `FakeSecretStore`, `FakeAIProvider`, `FakeBrowserOpener`. | Auto-save debounce & WAL replay, AST link rewriter on file/folder move (`People/Sara` → `Coworkers/Sara` preserving aliases/headings & skipping code blocks), Event timestamp rescheduler & `## Events` footer re-sorting, `[key:: value]` Todo parser & mutator, `AssetRouter` & 7-day orphan pruner, fail-fast config validation. |
| **Integration** | Real SQLite (`modernc.org/sqlite`), temp Mind directories, Go CDK `memblob` & local bare Git repos. | Exact multi-window/pane/pinned-tab/cursor session restore across restart & unplugged-monitor bounds clamping, crash-recovery WAL restore after simulated mid-edit kill, Mind-wide link rewrite across 500 referencing Notes/Events on folder move & Event reschedule, bi-directional Todo check-off, orphan asset `.braindump/trash/` + `pending_delete` cloud sync, E2EE round-trip, `events/` lockbox protection. |
| **Performance & Load** | Go benchmarks & automated load harness. | Indexing & refactoring a synthetic Mind of **10,000 notes + 25,000 events + 50,000 todos + 5,000 assets** (<3s cold index, <25ms FTS5/Todo query, <150ms Mind-wide link rewrite for 1,000 backlinks, <16ms live keystroke preview & WAL write). |
| **Regression** | Golden-file corpus (`testdata/regression/`). | Tricky Markdown edge cases (moving files with spaces/unicode/headings, rescheduling same-second colliding events, todos inside blockquotes vs fenced code blocks, concurrent editor + Todo View edits, legacy Obsidian weekly-moved edge cases). |

### Developer `Taskfile.yml` Specification
Per repository standards, `Taskfile.yml` provides a single consistent CLI:
- `task` (default): Lists all available tasks with concise descriptions (`task --list-all`).
- `task test`: Runs the **complete** test suite (`test:unit`, `test:integration`, `test:regression`, `test:perf`, `test:load`, and frontend `vitest`).
- `task dev`: Launches Wails v3 live-reload development mode.
- `task build`: Produces production binaries for the host OS.
- `task lint`: Runs `gofmt`, `go vet`, and frontend `eslint` / `tsc --noEmit`.
- `task migrate:dry-run`: Runs the Obsidian vault migration scanner and outputs a dry-run report.

---

## 13. Phased Implementation Roadmap

### Phase 0 — Bootstrap, Composition Root & Taskfile Foundation
- Initialize Go module, Wails v3 desktop shell, React + TypeScript + Vite frontend, and `Taskfile.yml`.
- Implement fail-fast startup config loader, DI composition root, core ports (`MindFS`, `Clock`, `IndexRepo`, `SecretStore`, `BrowserOpener`, `WindowEventBus`), and test harnesses (unit/integration/perf/load/regression skeletons).

### Phase 1 — Minds, Durability, Link-Aware Refactoring & Multi-Window Shell
- Implement Mind creation/switching, `.braindump/` metadata, **Continuous Auto-Save + Write-Ahead Crash Recovery (`.braindump/wal/`) + 30-Day Version History (`.braindump/history/`) + Atomic File Writes**, SQLite FTS5 + WikiLink/ExternalLink/Todo indexer with `fsnotify` file watching, **Link-Aware File/Folder Move (`RefactorService`)**, **Unified 7-Day Soft-Delete Trash**, and **Signed GitHub Releases Auto-Updater** in the Status Bar.
- Build VS Code/Obsidian UI shell: Collapsible Left Tool Panel, Note-to-Note Backlinks & Version History drawers, Bottom Status Bar, custom multi-pane grid, strict one-tab-per-file navigation, tab pinning, Wails v3 native window tear-out & re-docking, and **Exact Multi-Window & Workspace Session Persistence/Restore (`workspace.json` + display-bounds clamping)**.

### Phase 2 — Rich Markdown Editor, Templates, Web Links, Typed Assets & Renderers
- Build CodeMirror 6 Live Preview editor with single/multi-line colored highlights (`=={color}text==`), **create-on-click unresolved `[[WikiLinks]]`**, **`templates/` engine**, emoji picker, fenced code & diagram renderers (`Shiki` source code, `Mermaid`, `D2`, `Graphviz`, `Vega`, `LaTeX`, `Math`, `CSV`, `Timeline`, `Callout`, `Query`, `JSON`, embedded `Markdown`), external web links (smart URL title paste, OS browser launch, and local `![Title](url)` Web Bookmark Cards), and smart clipboard/drop `AssetRouter` (`assets/images/`, `pdfs/`, `word/`, `excel/`, `powerpoint/`, `audio/`, `html/`, `other/`).
- Integrate `[[link]]` (open in new tab / external app) and `![[embed]]` (in-place read-only rendering) for Images, PDF (`pdfjs-dist`), Word (`docx-preview`), Excel/PowerPoint (`jszip` parsers), and HTML (`/__mind_html__` sandboxed iframe).

### Phase 3 — Automated Event Engine, Quick Capture, Todos, Asset Pruner & Daily Notes
- Implement guarded `events/` lockbox, `FormatGuard` on file open/save, automatic `## Events` footer maintenance (newest at top), **Interactive Event Date/Time Rescheduling (`RescheduleEvent`)**, **Global OS Hotkey Quick-Capture Window**, real-time cross-pane/cross-window live typing transclusion, and virtual read-only Daily Notes (oldest at top to newest at bottom).
- Implement **Bi-Directional Categorized Todos** (`- [ ] ... [category:: ...]` across Events and Notes, custom Mind property definitions, Todo View panel/tab, live two-way check-off sync).
- Implement **Scheduled Orphan Asset Pruner** (unsaved-buffer & active-recording guardrails, 7-day `.braindump/trash/` staging, and permanent purge).

### Phase 4 — Obsidian Vault Migration Utility
- Build CLI + in-app Migration Wizard with AST scanner for un-moved daily note meetings, already-moved historical meetings inside target notes, inline todos, and vault attachments (auto-sorted into typed `assets/<type>/` subfolders), interactive dry-run report, non-destructive output to a new Mind, and automated verification checks.

### Phase 5 — Per-Mind Cloud Sync & Optional E2EE
- Implement `BlobSyncAdapter` (AWS S3, GCP GCS, Azure Blob via Go CDK), `GitSyncAdapter` (GitHub), optional `age`/AES-256-GCM client-side E2EE with OS Keychain integration, pruned-asset `pending_delete` sync propagation, Status Bar sync state machine, and interactive side-by-side Conflict Resolution UI.

### Phase 6 — Cross-Platform Audio Recorder, Local/Cloud Transcription & AI Assistant
- Implement dual-channel Mic + System Speaker capture saved to `assets/audio/` (Linux PipeWire/PulseAudio, Windows WASAPI loopback, macOS ScreenCaptureKit), **dual-mode `Transcriber` (`whisper.cpp` offline local models + cloud STT APIs)** into Event notes, and BYO-model AI module (Selection/File Rewrite with diff preview, Summary + action-item extraction, and Research).

### Phase 7 — Sandboxed Plugin SDK (`wazero` + UI Extension Slots)
- Expose internal service boundaries to third-party `.wasm` backend plugins (`wazero`) with capability permissions and typed frontend UI slots.

### Phase 8 — Mobile Companion Targets (Android & iOS)
- Configure Wails v3 Android & iOS builds with a single-window responsive mobile navigation shell, full Mind cloud sync, Markdown/Event/Todo editing, read-only document viewing, and microphone voice-event recording.
