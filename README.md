# 🧠 Brain Dump

**Brain Dump** is a local-first Markdown workspace inspired by **Obsidian, VS Code, and others** — and it is **very opinionated** about how note-taking should be done.

Most note apps give you a blank slate and leave you to build a second brain out of plugins, templates, and weekly cleanup habits. Brain Dump takes a stand instead: you shouldn't have to garden your notes just to stay organized. Time-based **Events** (meetings, calls, quick thoughts) belong in their own chronological log and should link back to your **Notes** automatically. **Daily Notes** should compile themselves from what actually happened that day. **Todos** written in the middle of a meeting should show up in one place and stay in sync when you check them off. And **attachments** should sort and clean themselves up without leaving dead files behind.

Everything stays on your machine as plain Markdown files inside isolated **Minds**, wrapped in an IDE-style multi-pane, multi-window editor with built-in cloud sync, meeting audio recording, and bring-your-own-model AI.

> Looking for the full engineering spec and architecture? See [plans/PROJECT_PLAN.md](plans/PROJECT_PLAN.md) and [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

---

## How Brain Dump Thinks About Notes

- **Minds**: Isolated local workspaces on disk (like *Work* or *Personal*), each with its own full-text search index, todo categories, and independent sync & encryption settings. All Minds plus global `settings.json` and `minds-registry.json` are consolidated under `<DefaultMindsDir>/` (with shared config in `<DefaultMindsDir>/.braindump/` using portable relative paths) so backing up one folder captures your entire workspace, while machine-local/regenerable files (`secrets.json`, `ui-session.json`, `models/`, `logs/`, `updates/`) stay in `<AppDataDir>/`.
- **Events (`events/`)**: Meetings, phone calls, and quick logs live as timestamped Markdown files (`events/YYYY-MM-DDTHH-mm-ss.md`) in a guarded `events/` folder. Link a Note from an Event, and Brain Dump automatically maintains an `Events` section at the bottom of that Note (newest first) and updates it live across open panes.
- **Virtual Daily Notes**: Read-only daily timelines built automatically from that day's Events (oldest at the top to newest at the bottom). No manual copy-pasting or daily note maintenance.
- **Notes**: Portable Markdown files organized in whatever folders make sense to you (with **Virtual Notes** for unresolved links that stay in memory until you add content, plus **Merge Note Into** and **Mind Health** checks for duplicate names or unresolved links). Move or rename a Note or folder and Brain Dump rewrites every incoming link across your Mind automatically.
- **Two-Way Inline Todos**: Write standard `- [ ]` tasks anywhere in an Event or Note (or create standalone todos in `todos.md`) with inline properties like `[category:: Legal] [due:: 2026-12-05]`. Check a box or edit properties inline in the Todos view or in the file itself and both stay in sync.
- **Self-Organizing Assets (`assets/`)**: Pasted or dropped files automatically route into `images/`, `pdfs/`, `word/`, `excel/`, `powerpoint/`, `audio/`, `html/`, or `other/`, and unused attachments are safely moved to a 7-day trash before permanent cleanup.
- **Built Not to Lose Data**: Sub-second crash journaling, frequent auto-save, atomic file writes, 30-day local version snapshots with diff/restore, and a 7-day soft-delete trash for Notes, Events, and Assets.

---

## Key Features

### Markdown Without the Friction
- **Live Preview + Source Mode (CodeMirror 6)**: Edit clean rendered Markdown with single- and multi-line highlights (`=={yellow}text==`, etc.), clickable todo properties, right-click editor context menu, multi-select formatting, and emojis — or flip to raw Source Mode with one click. Frontmatter stays tucked into a clean properties modal instead of cluttering your writing.
- **Interactive Code & Diagram Blocks**: Syntax-highlighted code (`shiki`), live **Mermaid** diagrams (with HTML labels and adaptive light/dark themes), **D2**, **Graphviz (DOT)**, **Vega/Vega-Lite**, **LaTeX** & **Math**, **CSV**, **Timeline**, **Callout**, **Query**, collapsible **JSON**, and nested Markdown embeds.
- **Documents & Web Links in Place**:
  - `[[file.ext]]` opens internal files in a tab or your OS default app (and **Open Link** in the Activity Rail / Quick Switcher lets you jump to or create any target).
  - `![[file.ext]]` renders **Images**, **PDFs**, **Word (`.docx`)**, **Excel (`.xlsx` / `.csv`)**, **PowerPoint (`.pptx`)**, and **HTML (`.html` / `.htm`)** (sandboxed via `/__mind_html__`) right inside your note.
  - External URLs auto-fetch page titles and render clean offline-cached bookmark cards.

### An IDE-Style Workspace
- **VS Code-Style Tabs**: Clicking files opens new tabs instead of replacing what you're reading, with tab pinning and tab-menu rename/reschedule.
- **Multi-Pane & Multi-Window**: Split panes horizontally or vertically, tear tabs out into separate OS windows across monitors, and reopen right where you left off (exact window positions, pane splits, tabs, scroll positions, and cursors).
- **Quick Capture & Templates**: Create Notes or Events from `templates/` or hit `Ctrl/Cmd+Alt+Space` anywhere on your desktop to log a quick Event or Todo.

### Sync, Audio Recording & AI
- **Per-Mind Sync & E2EE**: Sync each Mind independently via **AWS S3**, **Google Cloud Storage**, **Azure Blob Storage**, or **GitHub**, with optional client-side encryption and side-by-side conflict resolution. *(Do not place your Minds folder inside third-party live-sync folders like OneDrive, Dropbox, iCloud, or Google Drive — use Brain Dump's built-in sync instead to avoid database and settings conflicts.)*
- **Meeting Recorder & Transcription**: Record both **microphone and system audio** on Linux, Windows, and macOS, and transcribe locally with `whisper.cpp` or a cloud STT provider.
- **Bring Your Own AI**: Connect OpenAI, Anthropic, Gemini, or local Ollama for rewrites, summaries, meeting distillation, and cited research.
- **Obsidian Vault Importer**: Non-destructive dry-run wizard to migrate existing Obsidian vaults, daily logs, tasks, and attachments into Brain Dump.
- **Sandboxed Plugins**: Extend Brain Dump with WebAssembly (`wazero`) plugins and typed UI slots.

---

## Architecture Overview

```mermaid
flowchart LR
    UI["React + Custom Multi-Pane Workspace + CodeMirror 6"] <-->|"Wails v3 IPC & Event Bus"| Core["Go Domain Services (DI Composition Root)"]
    Core --> FS["Sandboxed Mind FS (Notes + Guarded events/ + Typed assets/)"]
    Core --> DB["SQLite Index (FTS5 + Links + URLs + Todos + Trash)"]
    Core --> Sync["Sync Engine (AWS S3 / GCS / Azure / GitHub + E2EE)"]
    Core --> Audio["Audio Loopback + Mic (PipeWire / WASAPI / ScreenCaptureKit)"]
    Core --> AI["BYO AI & Transcription Providers"]
```

### Tech Stack
- **Backend & Native Shell**: Go + [Wails v3](https://wails.io/)
- **Local Index**: SQLite (`modernc.org/sqlite` with FTS5)
- **Frontend**: TypeScript, React 19, Vite, custom multi-pane/multi-window workspace, CodeMirror 6, `shiki`, `mermaid`, `katex`, `mathjs`, `vega-embed`, `dompurify`, `pdfjs-dist`, `docx-preview`, `jszip`
- **Cloud & Git Sync**: Go CDK (`gocloud.dev/blob`) + `go-git` + `age` / OS Keychain
- **Task Runner**: [Taskfile](https://taskfile.dev/) (`task` to list commands, `task test` to run the full test suite)

---

## Roadmap

| Phase | Milestone | Target |
| :--- | :--- | :--- |
| **Phase 0** | Bootstrap, Fail-Fast Config, DI Composition Root & `Taskfile.yml` | Core |
| **Phase 1** | Minds, Crash-Safe Auto-Save, Link-Aware File Moves & Multi-Window Shell | Linux, Windows (macOS CI builds temporarily disabled) |
| **Phase 2** | CodeMirror 6 Live Preview, Web Links/Cards, Typed `assets/` & Office Renderers | Desktop |
| **Phase 3** | Guarded `events/`, Event Rescheduling, Bi-Directional Todos, Orphan Pruner & Daily Notes | Desktop |
| **Phase 4** | Obsidian Vault Migration CLI & Interactive Dry-Run Wizard | Desktop / CLI |
| **Phase 5** | Per-Mind Cloud Sync (AWS, GCP, Azure, GitHub), E2EE & Conflict UI | Desktop |
| **Phase 6** | Dual-Channel Meeting Recorder (Mic + Speaker) & BYO AI Module | Desktop |
| **Phase 7** | Sandboxed WebAssembly (`wazero`) Plugin SDK & UI Slots | Desktop |
| **Phase 8** | Mobile Companion Builds (Single-Window UI, Sync & Mic Capture) | Android, iOS |

See [plans/PROJECT_PLAN.md](plans/PROJECT_PLAN.md) for the full technical specifications, schemas, and design details.
