# GEMINI.md — Brain Dump Project Memory & Agent Instructions

This file provides persistent architectural memory and non-negotiable engineering rules for all agents and Orca worktree workers operating in this repository.

## 1. Authoritative References

- **Master Project Plan & Specifications:** [plans/PROJECT_PLAN.md](plans/PROJECT_PLAN.md)
- **Project Overview:** [README.md](README.md)
- **Ignore Rule:** **Always** ignore `DARIN.md` if present unless explicitly instructed otherwise.

## 2. Domain Invariants

- **Minds**: Isolated workspace directories (`<MindRoot>/`) containing `.braindump/` (`mind.json`, device-local `workspace.json`, `index.sqlite`, `wal/`, 30-day `history/`, `tmp/`, `cache/bookmarks/`, and unified 7-day `trash/`), `templates/`, typed `assets/`, guarded `events/`, and user Note folders.
- **Guarded `events/` Lockbox**: Events live exclusively at `events/YYYY-MM-DDTHH-mm-ss.md`. Direct user file moves into/out of `events/` are forbidden (`ErrProtectedEventsDir`); rescheduling an Event goes through `RefactorService.RescheduleEvent`, which renames the file, updates frontmatter, rewrites all incoming links across the Mind, and re-sorts affected Note `## Events` footers.
- **Hybrid Note Event Footers & Backlinks**: Linked Notes maintain an auto-verified `---` / `## Events` footer on disk (sorted **newest at top**, with legacy `<!-- braindump:events:start -->` ... `<!-- braindump:events:end -->` parsing preserved) that live-streams updates across panes/windows via Wails `WindowEventBus`. Regular Note-to-Note backlinks render dynamically in the UI from SQLite without mutating Note Markdown files. Unresolved `[[WikiLinks]]` create files **only on click** (or when user content is added to a Virtual Note), never mid-typing.
- **Virtual Daily Notes**: Read-only chronological views (`daily://YYYY-MM-DD`) compiled dynamically from `events/` sorted **oldest at top → newest at bottom**.
- **Bi-Directional Categorized Todos**: Standard `- [ ]` / `- [x]` tasks across both Events and Notes with inline `[key:: value]` properties (`[category:: ...]`, `[due:: YYYY-MM-DD]`). Toggling in Todo View or Markdown editors mutates the underlying `.md` line atomically (verified by line fingerprint) and syncs live across all open views.
- **Typed Assets & Safe Orphan Pruning**: Attachments route deterministically into `assets/{images,pdfs,word,excel,powerpoint,audio,html,other}/`. Scheduled `AssetPruner` skips files referenced in SQLite `LINKS`, open dirty buffers, active recordings, or a 30-minute creation window; moves orphans to `.braindump/trash/` for 7 days (`pending_delete` in `SYNC_LEDGER`); then purges permanently.
- **Durability & UI Session Restore**: 150ms `.braindump/wal/` crash journal + 500ms idle / 2.5s max-interval auto-save + atomic `tmp` + `fsync` + `rename` writes (`fsutil` retry helpers for transient Windows AV/indexer locks) + 30-day `zstd` `.braindump/history/` snapshots. Device-local `workspace.json` + global `ui-session.json` persist and restore exact window geometries (with unplugged-monitor bounds clamping), undocked windows, multi-pane splits, pinned/open tabs, scroll offsets, and cursors.

## 3. Non-Negotiable Engineering Rules

1. **Strict TDD**: Write failing tests **first** for every feature/fix across unit, integration, performance, load, and regression suites.
2. **KISS + YAGNI + SOLID**: Implement only what the current phase requires. Keep modules single-responsibility with narrow interfaces.
3. **Composition Root & Pure Dependency Injection**:
   - Wire concrete OS/cloud/DB adapters exclusively in the bootstrap composition root (`main.go` and `internal/bootstrap/container.go`).
   - **Never** branch on environment (`if env == "test"` or `if env == "dev"`) inside domain logic; inject explicit fakes (`InMemoryFS`, `FixedClock`, `FakeSecretStore`, `memblob`, etc.) in tests.
4. **Fail Fast (Zero Fallbacks)**: Validate all required configuration and secrets at startup/Mind load. Never silently degrade, use default credentials, or bypass encryption/security checks.
5. **Repository-Only Artifacts**: Store all plans, reviews, and architectural docs inside the repo (`plans/`, `docs/`) — never in external agent `brain/` or `.gemini/` directories.
6. **Taskfile CLI (`Taskfile.yml`)**: Default `task` command must list available tasks with descriptions; `task test` runs the full suite (unit, integration, performance, load, regression).
7. **Git Discipline**: Never run `git commit` or `git push` unless explicitly instructed by the user (and use the commit skill when instructed).
8. **Frontend Tooling Isolation**: All Node/npm/Vitest/Vite commands and `node_modules/` artifacts must stay strictly inside `frontend/`. Run frontend commands via `npm --prefix frontend ...` (or with `frontend/` as the working directory) — never run `npx --prefix frontend ...` or `npm install` from the repo root, which creates a stray root `node_modules/` directory.

## 4. Tech Stack Quick Reference

- **Backend / Shell**: Go 1.26+ & Wails v3 (native desktop multi-window; Phase 8 mobile single-window)
- **Database**: `modernc.org/sqlite` (CGo-free SQLite + FTS5) + `internal/semantic` (pure-Go MiniLM embeddings + RRF hybrid search)
- **Frontend**: React 19, TypeScript, Vite, custom multi-pane workspace, CodeMirror 6, `shiki`, `mermaid`, `katex`, `mathjs`, `vega-embed`, `dompurify`, `pdfjs-dist`, `docx-preview`, `jszip`
  - Note! **Always** check for vulnerabilities and ask to fix them!
- **Sync & Crypto**: `gocloud.dev/blob` (`s3blob`, `gcsblob`, `azureblob`, `memblob`), `go-git`, `filippo.io/age` / AES-256-GCM, OS Keychain (`go-keyring`)
- **Audio, STT & Updates**: `malgo` + OS loopback (PipeWire / `go-wca` WASAPI / ScreenCaptureKit), `whisper.cpp` + cloud STT, `go-selfupdate` (signed GitHub Releases)
- **Plugins (Phase 7)**: `tetratelabs/wazero` (sandboxed WebAssembly) + typed UI extension slots
