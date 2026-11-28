# 🧠 Brain Dump

**Brain Dump** is a local-first, Markdown-native knowledge, event, and task workspace inspired by **Obsidian**, **VS Code**, and **Orca-IDE** — built to eliminate manual note gardening through automatic chronological event linking, bi-directional inline todos, managed attachment hygiene, multi-pane/multi-window editing, and per-workspace cloud sync.

📄 **Detailed Architecture & Engineering Roadmap:** [plans/PROJECT_PLAN.md](file:///home/darin/Code/Darin/note-taker/plans/PROJECT_PLAN.md)

---

## Core Concepts

- **Minds**: Isolated local workspaces on disk (similar to Obsidian vaults, e.g., *Work Mind*, *Personal Mind*), each with its own SQLite FTS5 index, custom Todo property schema, and independent sync & encryption settings.
- **Notes**: Standard, portable Markdown files organized however you like. Moving or renaming any Note or folder (e.g., `People/Sara` → `Coworkers/Sara`) automatically rewrites incoming links across the entire Mind. Whenever an Event links to a Note, Brain Dump maintains a verified `## Events` section at the bottom of the Note (sorted **most recent at the top**) and streams updates live in the UI as you type.
- **Events (`events/`)**: Meetings, phone calls, recorded sessions, and quick logs stored as individual timestamped files (`events/YYYY-MM-DDTHH-mm-ss.md`) inside a protected `events/` directory. Changing an Event's date/time stamp via its header picker automatically renames the Event file, updates all links across the Mind, and re-sorts affected Note footers and Daily Notes.
- **Zero-Data-Loss Durability & Version History**: Sub-second write-ahead crash journaling (`.braindump/wal/`), frequent debounced/bounded auto-saves, atomic `fsync` + rename writes, **30-day local version snapshots** (`.braindump/history/` with diff/restore), and a unified **7-day soft-delete Trash** across Notes, Events, and pruned Assets.
- **Templates & Global Quick Capture**: Create Notes and Events from customizable `templates/` or trigger a global OS shortcut (`Ctrl/Cmd+Alt+Space`) to log an instant Event or Todo from anywhere.
- **Virtual Daily Notes**: Read-only daily timelines compiled dynamically from that day's Events (sorted **oldest at the top to most recent at the bottom**) — never requiring manual copy-pasting or weekly cleanup scripts.
- **Categorized Inline Todos**: Standard `- [ ]` tasks written directly inside Events or Notes with user-defined inline properties (`[category:: Legal] [due:: 2026-12-05]`) that aggregate into a filterable Todo View with **live two-way check-off sync**.
- **Typed & Self-Pruning Assets (`assets/`)**: Embedded and attached files are automatically organized into file-type subfolders (`images/`, `pdfs/`, `word/`, `excel/`, `powerpoint/`, `audio/`, `other/`) and regularly pruned (via a safe 7-day `.braindump/trash/` staging window) when no longer referenced by any Markdown file.

---

## Key Features

### Rich Markdown, Web Links & In-Place Document Rendering
- **Lossless Live-Preview Editor (CodeMirror 6)**: Plain Markdown on disk with contextual syntax hiding, first-class **colored highlights** (`=={yellow}text==`, `=={green}text==`, etc.), inline Todo property pills, emojis, and seamless cross-app clipboard support.
- **Interactive Fenced Blocks**: Syntax-highlighted source code, interactive **Mermaid** diagrams, collapsible **JSON** inspectors, and nested **Markdown** embeds.
- **Internal File & External Web Linking**:
  - `[[file.ext]]` — Opens internal documents in their own Brain Dump tab or external OS application.
  - `![[file.ext]]` — Renders read-only directly in place for **Images**, **PDF**, **Word (`.docx`)**, **Excel (`.xlsx`)**, and **PowerPoint (`.pptx`)**.
  - `[Title](https://...)` & `![Title](https://...)` — Opens external URLs in the OS default browser, auto-titles pasted links, indexes URLs in SQLite, and renders clean offline-cached **Web Bookmark Cards** without heavy iframes.

### IDE-Grade Workspace UI
- **VS Code Tab Model**: Every clicked file opens in its own tab (never clobbering your active tab), with **tab pinning** to protect key notes from accidental closure.
- **Multi-Pane, Native Multi-Window & Exact Session Restore**: Split panes horizontally or vertically (`Dockview`), tear tabs or panes out into standalone OS windows across monitors, re-dock them at any time, and automatically restore exact window positions (with unplugged-monitor safety clamping), pane splits, pinned/open tabs, scroll offsets, and cursor positions on restart or Mind switch.
- **Collapsible Tool Rail, Backlinks & Rich Status Bar**: Left icon rail expands into full tool drawers (Explorer, Calendar, Categorized Todos, Search, Version/Trash Recovery, Recorder, AI), dynamic Note-to-Note Backlinks keep Markdown files clean, and the bottom status bar surfaces sync state, active recordings, open todo count, and **one-click signed GitHub Release updates**.

### Per-Mind Sync, Audio Recorder & AI
- **Multi-Cloud & Git Sync**: Independent sync per Mind via **AWS S3**, **Google Cloud Storage**, **Azure Blob Storage**, or **GitHub**, with optional client-side end-to-end encryption (E2EE) and interactive side-by-side conflict resolution.
- **Meeting Audio Recorder & Offline/Cloud Transcription**: Captures both **microphone and system speaker loopback** on desktop (Linux, Windows, macOS) into `assets/audio/`, with support for both **100% local offline transcription (`whisper.cpp`)** and cloud STT APIs.
- **BYO-Model AI**: Connect OpenAI, Anthropic, Gemini, or local Ollama endpoints for selection/file rewrites, summaries, meeting distillation, and cited research.
- **Obsidian Vault Converter**: Non-destructive migration pipeline with dry-run preview to extract un-processed daily note entries, previously moved meeting blocks, inline tasks, and attachments (auto-sorted into `assets/<type>/`) into canonical Brain Dump format.
- **Sandboxed Plugins**: Extensible via cross-platform WebAssembly (`wazero`) backend plugins and typed UI slots.

---

## Architecture Overview

```mermaid
flowchart LR
    UI["React + Dockview + CodeMirror 6 (Multi-Window UI)"] <-->|"Wails v3 IPC & Event Bus"| Core["Go Domain Services (DI Composition Root)"]
    Core --> FS["Sandboxed Mind FS (Notes + Guarded events/ + Typed assets/)"]
    Core --> DB["SQLite Index (FTS5 + Links + URLs + Todos + Trash)"]
    Core --> Sync["Sync Engine (AWS S3 / GCS / Azure / GitHub + E2EE)"]
    Core --> Audio["Audio Loopback + Mic (PipeWire / WASAPI / ScreenCaptureKit)"]
    Core --> AI["BYO AI & Transcription Providers"]
```

### Tech Stack
- **Backend & Native Shell**: Go + [Wails v3](https://wails.io/)
- **Local Index**: SQLite (`modernc.org/sqlite` with FTS5)
- **Frontend**: TypeScript, React, Vite, Dockview, CodeMirror 6, `pdf.js`, `@silurus/ooxml` (WASM)
- **Cloud & Git Sync**: Go CDK (`gocloud.dev/blob`) + `go-git` + `age` / OS Keychain
- **Task Runner**: [Taskfile](https://taskfile.dev/) (`task` to list commands, `task test` to run unit, integration, performance, load, and regression suites)

---

## Platform Roadmap

| Phase | Milestone | Target |
| :--- | :--- | :--- |
| **Phase 0** | Bootstrap, Fail-Fast Config, DI Composition Root & `Taskfile.yml` | Core |
| **Phase 1** | Minds, Crash-Safe Auto-Save, Link-Aware File Moves & Multi-Window Shell | Linux, macOS, Windows |
| **Phase 2** | CodeMirror 6 Live Preview, Web Links/Cards, Typed `assets/` & Office Renderers | Desktop |
| **Phase 3** | Guarded `events/`, Event Rescheduling, Bi-Directional Todos, Orphan Pruner & Daily Notes | Desktop |
| **Phase 4** | Obsidian Vault Migration CLI & Interactive Dry-Run Wizard | Desktop / CLI |
| **Phase 5** | Per-Mind Cloud Sync (AWS, GCP, Azure, GitHub), E2EE & Conflict UI | Desktop |
| **Phase 6** | Dual-Channel Meeting Recorder (Mic + Speaker) & BYO AI Module | Desktop |
| **Phase 7** | Sandboxed WebAssembly (`wazero`) Plugin SDK & UI Slots | Desktop |
| **Phase 8** | Mobile Companion Builds (Single-Window UI, Sync & Mic Capture) | Android, iOS |

See [plans/PROJECT_PLAN.md](file:///home/darin/Code/Darin/note-taker/plans/PROJECT_PLAN.md) for full specifications, data schemas, UI mockups, and TDD strategy.
