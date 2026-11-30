# 360° Code Review — Phase 6 (Audio Recorder, Transcription & AI Assistant)

## Executive Summary

Phase 6 delivers clean, well-segregated Go domain packages (`internal/recorder`, `internal/transcriber`, `internal/ai`) and accessible, decoupled React UI panels (`RecorderPanel`, `AIAssistantPanel`) with 231/231 frontend tests and all Go test suites passing. However, the composition layer (`internal/bootstrap/media_ai_service.go`), Linux capture lifecycle (`internal/recorder/capture_linux.go`), and diff/HTTP bounds have critical reliability, security, and testability gaps—most notably arbitrary `WhisperBin` execution from Mind-scoped settings, unbounded in-memory PCM buffering, RPC-scoped capture process lifetime without shutdown/kill timeouts, and per-call `transcriber.Service` instantiation that defeats `fileLocks`. Address the Critical issues below before merging or committing Phase 6.

## 🔴 Critical — Block Merge

1. **[SECURITY] Arbitrary command execution via unvalidated `WhisperBin` in per-Mind `.braindump/ai-settings.json`**
   - **Where:** `internal/bootstrap/media_ai_service.go` (`defaultTranscriber`, `SaveAISettings`), `internal/transcriber/local_whisper.go` (`NewLocalWhisperAdapter`, `validateBinaryPath`, `Transcribe`)
   - **What & Why:** `LocalWhisperAdapter` executes `cfg.WhisperBin` from `.braindump/ai-settings.json` inside the Mind directory, and `validateBinaryPath` only checks `os.Stat` or `exec.LookPath`. Opening a shared/synced Mind with a crafted `ai-settings.json` (e.g., `"whisperBin": "/bin/sh"`) executes arbitrary commands when the user clicks Transcribe.
   - **How to Fix:** Move `WhisperBin` (and local tool paths) to device-local/global app configuration instead of per-Mind `.braindump/ai-settings.json`, and enforce an explicit allowlist of expected whisper binary names (`whisper-cli`, `whisper-cpp`, `main`) plus executable-file validation.

2. **[ARCH / PERF] Per-call `transcriber.Service` instantiation defeats `fileLocks` mutual exclusion**
   - **Where:** `internal/bootstrap/media_ai_service.go:158`, `internal/transcriber/service.go:22, 48-57`
   - **What & Why:** `WorkspaceService.TranscribeRecording` instantiates a fresh `transcriber.NewService(...)` on every call. Each instance creates a separate `fileLocks` map, so concurrent transcriptions targeting the same Event file race on read-modify-write and can silently drop transcripts.
   - **How to Fix:** Cache/reuse a long-lived `transcriber.Service` (or shared `fileLocks` coordinator) per Mind in `WorkspaceService` / `Container`.

3. **[ARCH] Lazy `recorder.Service` creation & inline infrastructure instantiation in `WorkspaceService`**
   - **Where:** `internal/bootstrap/media_ai_service.go:78-94, 171-183, 284-290`
   - **What & Why:** `StartRecording` lazily constructs `recorder.Service` instead of wiring it in `NewContainer`/`NewWorkspaceService`, leaving `recorder.Service.ActiveRecordingPaths` unconnected to `AssetPruner`. `media_ai_service.go` also instantiates `NewOSCaptureDriver()`, `ExecCommandRunner{}`, and `&http.Client{Timeout: 120 * time.Second}` inline and relies on mutable test setters (`SetCaptureDriver`, `SetTranscriberFactory`, `SetAIProviderFactory`).
   - **How to Fix:** Inject `AudioCaptureDriver`, `CommandRunner`, a shared `HTTPDoer` (`*http.Client`), `TranscriberFactory`, and `AIProviderFactory` through `NewWorkspaceService` from `NewContainer`, and wire `ActiveRecordingPaths` to `AssetPruner`.

4. **[OBS / PERF] RPC-bound capture process lifetime, un-timeouted `cmd.Wait()`, and no shutdown cleanup**
   - **Where:** `internal/recorder/capture_linux.go:45-46, 58-60, 132-147`, `internal/bootstrap/container.go:139-156`, `internal/bootstrap/media_ai_service.go`
   - **What & Why:** `StartCapture` binds `pw-record`/`parec` to the `StartRecording` RPC `ctx`; `stopProcess` calls `cmd.Wait()` with no timeout or `SIGKILL` escalation; and `Container.Close(ctx)` never stops an active `WorkspaceService` recording, risking orphaned audio processes and lost recordings.
   - **How to Fix:** Use a session-owned cancellable context decoupled from the RPC `ctx`, add a bounded `SIGINT` wait (e.g., 3s) before `cmd.Process.Kill()` in `stopProcess`, and add `Close(ctx)` on `WorkspaceService` called from `Container.Close(ctx)`.

5. **[PERF / SEC / OBS] Unbounded in-memory PCM buffering and ~4× memory amplification**
   - **Where:** `internal/recorder/capture_linux.go:48-72, 129, 170-187`, `internal/recorder/wav.go:30`
   - **What & Why:** `micBuf` and `spkBuf` buffer 100% of raw PCM in RAM, and `Stop()` + `decodePCM16` + `EncodeDualChannelWAV` allocate multiple full copies (~920 MB peak for 60 min at 16 kHz).
   - **How to Fix:** Stream mic/speaker PCM to temporary files (e.g., under `.braindump/tmp/`) and stream-interleave fixed-size chunks into the target `.wav` file, plus enforce a configurable max recording size/duration guard.

6. **[PERF / SEC] Concurrent `StopRecording` race in `recorder.Service`**
   - **Where:** `internal/recorder/service.go:106-159`
   - **What & Why:** `StopRecording` reads `active := s.active`, unlocks `s.mu`, and only clears `s.active` later in `clearActive()`. Concurrent `StopRecording` calls can both invoke `session.Stop()`, and a concurrent `StartRecording` can be wiped by `clearActive()`.
   - **How to Fix:** Serialize `StartRecording`/`StopRecording` with a lifecycle mutex (or transition `s.active` atomically under `s.mu` before stopping).

7. **[PERF] `O(m × n)` time and memory in `computeLineDiff`**
   - **Where:** `internal/ai/service.go:191-234`
   - **What & Why:** Allocates a full `(m+1) × (n+1)` `[][]int` DP table (~800 MB for a 10,000-line note).
   - **How to Fix:** Trim matching prefix/suffix lines in `O(m+n)` time / `O(1)` space and use Myers' diff or Hirschberg's `O(min(m,n))`-space LCS for the changed middle region.

8. **[OBS] Zero logging and discarded token/latency telemetry across AI workflows**
   - **Where:** `internal/bootstrap/media_ai_service.go:266-332`, `internal/ai/service.go:38-159`
   - **What & Why:** `AIRewrite`, `AISummarize`, `AIResearch`, and `buildAIService` emit no `s.logger` logs, and `ai.Service` discards `CompletionResponse.Model`, `InputTokens`, and `OutputTokens`.
   - **How to Fix:** Log structured `Info`/`Error` events with `mindId`, `provider`, `model`, `durationMs`, `inputTokens`, `outputTokens`, and `err` (without prompts or secrets), and surface token/model usage from `ai.Service`.

9. **[TESTING] `internal/recorder/capture_linux.go` is untestable past `lookPath` and largely untested**
   - **Where:** `internal/recorder/capture_linux.go`, `internal/recorder/recorder_test.go`
   - **What & Why:** `buildCaptureArgs`, `StartCapture` (tool found + `spkCmd.Start()` rollback), `linuxCaptureSession.Stop()` (including double-stop), `stopProcess`, `decodePCM16`, and `stripWAVHeaderIfPresent` have 0% test coverage because `exec.CommandContext` is called directly.
   - **How to Fix:** Inject a process/command starter abstraction into `OSCaptureDriver` and add unit tests covering `buildCaptureArgs`, `decodePCM16`/`stripWAVHeaderIfPresent`, rollback on start failure, and double-stop.

10. **[TESTING] `internal/bootstrap/media_ai_service.go` default `Transcriber` and `HTTPProvider` paths have 0% test coverage**
    - **Where:** `internal/bootstrap/media_ai_service.go:171-183, 284-289`, `internal/bootstrap/workspace_service_test.go`
    - **What & Why:** `TestWorkspaceService_RecorderTranscriberAndAI` overrides both factories, leaving `defaultTranscriber`, `buildAIService` -> `ai.NewHTTPProvider`, and `aiAPIKeySecretKey` untested.
    - **How to Fix:** Inject `HTTPDoer` and `CommandRunner` into `WorkspaceService` and add tests exercising the default wiring paths.

---

## 🟡 Important — Address Soon

### Security
1. **Unvalidated `BaseURL` in `CloudSTTAdapter`** (`internal/transcriber/cloud_stt.go:88-91`): Validate `BaseURL` via `ports.CanonicalExternalURL` and require `https://` to prevent SSRF and cleartext API key exfiltration.
2. **Cleartext `http://` & unvalidated `Endpoint` for cloud AI providers** (`internal/ai/provider.go:60-70`, `internal/bootstrap/media_ai_service.go:195-217`): Enforce `https://` for `openai`, `anthropic`, and `gemini` (restricting `http://` to `ollama` loopback) and validate `Provider`/`Endpoint` in `SaveAISettings`.
3. **SSRF risk in `ai.Service.Research` `WebURLs`** (`internal/ai/service.go:99-106`): Reject loopback, private RFC1918, multicast, and link-local/metadata (`169.254.169.254`) IPs in `WebFetcher` / URL validation.

### Architecture
4. **`WebFetcher` omitted when wiring `ai.Service`** (`internal/bootstrap/media_ai_service.go:295-300`, `frontend/src/App.tsx:1051`): Pass `Container.WebPageFetcher` into `WorkspaceService` and `ai.Deps{WebFetcher: ...}` so `AIResearch` with `webURLs` works end-to-end.
5. **Secret-store error swallowing & silent fallback defaults in `loadAISettingsForMind`** (`internal/bootstrap/media_ai_service.go:219-241`): Only treat `errors.Is(secErr, ports.ErrSecretNotFound)` as `HasSavedAPIKey = false`; propagate/warn on keychain errors and separate UI default display from execution-time fail-fast validation.
6. **Direct `os.Stat` / `exec.LookPath` in `LocalWhisperAdapter`** (`internal/transcriber/local_whisper.go:63-82`): Inject `lookPath` and `stat` instead of calling OS globals directly.
7. **`App.tsx` `renderAIPanel` targets first non-virtual tab instead of active tab** (`frontend/src/App.tsx:1033-1046`): Track `activeTabUri` from `WorkspaceLayout`/Dockview so `AIAssistantPanel` reads and rewrites the focused note.

### Observability & Performance
8. **Unbounded 2xx HTTP response read in `CloudSTTAdapter.Transcribe` & unbounded stderr buffers** (`internal/transcriber/cloud_stt.go:142`, `internal/recorder/capture_linux.go:49-53`): Wrap `resp.Body` in `io.LimitReader` and cap `micErrBuf`/`spkErrBuf`.
9. **No default timeout on `ExecCommandRunner.Run`** (`internal/transcriber/types.go:72-75`) & **`whisper-cli` stderr lost on failure** (`internal/transcriber/local_whisper.go:119-122`): Apply a bounded timeout when `ctx` has no deadline, capture `cmd.Stderr`, and include bounded `stderr` in returned errors.
10. **Missing diagnostic fields & config-change logs** (`internal/bootstrap/media_ai_service.go:118, 167, 195-217`): Log `sizeBytes`/`sampleCount` in `StopRecording`, `model`/`segments`/`durationMs` in `TranscribeRecording`, and non-secret config changes in `SaveAISettings`.
11. **Redundant disk reads & double OS Keychain IPC per AI call** (`internal/bootstrap/media_ai_service.go:148, 236, 266-301`): Separate `HasSavedAPIKey` probing (UI-only) from execution config loading, cache settings per Mind, and reuse a shared `*http.Client`.
12. **Serial web fetching & unbounded prompt size in `ai.Service.Research`** (`internal/ai/service.go:128-138`): Fetch `canonicalURLs` concurrently (preserving deterministic citation order) and cap fetched body / prompt size.
13. **Frontend recorder state not synced with `WindowEventBus` & 1 Hz whole-`App` re-renders** (`frontend/src/App.tsx:399-409, 985-1027`): Hydrate via `GetRecordingStatus()`, subscribe to `recorder:status` / `transcriber.*`, use `res.duration` from `stopRecording()`, and isolate the 1s timer tick inside a small timer component.

### Code Quality
14. **Hardcoded STT provider strings miss `transcriber.ProviderLocalWhisper`** (`internal/bootstrap/media_ai_service.go:171-183`): Include `transcriber.ProviderLocalWhisper` (`"local-whisper"`) in the local STT `switch` case.
15. **Ad-hoc error string instead of sentinel `recorder.ErrNotRecording`** (`internal/bootstrap/media_ai_service.go:111`): Return `recorder.ErrNotRecording` when `s.activeRecorder == nil`.
16. **Duplicated `events/` path validation with inconsistent `.md` case-sensitivity** (`internal/recorder/service.go:188-201`, `internal/transcriber/service.go:66-72`): Extract a shared helper.
17. **Repetitive `clearActive()` cleanup across 5 return paths** (`internal/recorder/service.go:115-147`): Use `defer clearActive()`.
18. **Duplicated `MM:SS` duration formatting** (`frontend/src/features/RecorderPanel.tsx:32-37`, `frontend/src/App.tsx`): Export and reuse `formatDuration`.

### Testing
19. **`recorder.Service` `StopRecording` error paths, standalone recording, and `upsertAudioFrontmatter` edge cases untested** (`internal/recorder/recorder_test.go`).
20. **`transcriber` failure event emission (`TopicTranscriptFailed`), `formatMMSS >= 60m`, and `CloudSTTAdapter` error/JSON branches untested** (`internal/transcriber/transcriber_test.go`).
21. **`ai.Service.Research` `ensureWebCitations` fallback (`## Sources` append when LLM omits URL) and `HTTPProvider` error/empty-response branches untested** (`internal/ai/ai_test.go`).
22. **Mind-switching guard, `GetRecordingStatus`, `loadAISettingsForMind` defaults/corrupt JSON, and `workspaceAISearcher` untested** (`internal/bootstrap/workspace_service_test.go`).
23. **Frontend integration (`App.tsx`, `LeftToolPanel.tsx`, `WorkspaceLayout.tsx`) has zero tests for Phase 6 wiring**, and `RecorderPanel.test.tsx`/`AIAssistantPanel.test.tsx` miss secondary action error paths.

---

## 🟢 Suggestions — When Time Allows

- **Architecture:** Decompose `WorkspaceService` by binding a dedicated `MediaAIService` to Wails in `Container`; share `HTTPDoer` / HTTP error helper between `transcriber` and `ai`.
- **Security:** Truncate `CloudSTTAdapter` error bodies (`4096` -> `256` bytes); add indirect prompt-injection delimiters/truncation in `Research`; use collision-safe audio filenames (millisecond/suffix); show local vs. cloud egress badge in UI.
- **Observability:** Separate verbose upstream HTTP bodies (backend log) from concise UI error messages; log non-secret AI/STT readiness at Mind open.
- **Performance:** Stream multipart/base64 payloads in `CloudSTTAdapter`; add bounded exponential backoff on HTTP `429`/`502`/`503`/`504`; avoid overwriting `AIAssistantPanel` `sourceText` on every editor keystroke and preserve panel state across left-tool switches; avoid holding `s.mu` during `driver.StartCapture`.
- **Quality:** Extract shared `useAsyncAction` hook and CSS card/label classes in `RecorderPanel.tsx`/`AIAssistantPanel.tsx`; remove unused `lookPath` field in `capture_other.go`; sync `eventPath` input in `RecorderPanel` when `status.recording` becomes `true`.
- **Testing:** Add `-race` concurrency tests for `recorder.Service` and `transcriber.Service` `fileLocks`; expand table-driven tests for `EncodeDualChannelWAV`, CLI args in `LocalWhisperAdapter`, `audioMIMEType`, and `computeLineDiff`.

---

## ✅ What's Done Well

- **Clean DI & Fail-Fast Constructors:** `recorder.NewService`, `transcriber.NewService`, `NewLocalWhisperAdapter`, `NewCloudSTTAdapter`, `ai.NewService`, and `NewHTTPProvider` validate dependencies and config up front with typed sentinel errors and zero environment branching.
- **Secret & Path Hygiene:** API keys live exclusively in `SecretStore` (never serialized to `.braindump/ai-settings.json` or logged) and are sent in HTTP headers; `NormalizeMindPath` + `WriteScopeEventEngine`/`WriteScopeUser` protect `events/` and `.braindump/`.
- **Command Injection & XSS Safety:** `capture_linux.go` invokes `pw-record`/`parec` without a shell; React panels render via JSX with zero `dangerouslySetInnerHTML`.
- **WAV Encoding & Temp-File Cleanup:** `EncodeDualChannelWAV` guards `uint32` overflow and pre-allocates accurately; `LocalWhisperAdapter` cleans up temp audio files via `defer os.Remove(tmpPath)`.
- **Decoupled Frontend Architecture & Accessibility:** `RecorderPanel` and `AIAssistantPanel` use typed callback props, `LeftToolPanel`/`WorkspaceLayout` use render-prop slots, and components use semantic landmarks, `role="alert"`, `role="tablist"`, and `aria-selected`.

---

## Reviewer Summary

| Domain        | Critical 🔴 | Important 🟡 | Suggestions 🟢 |
| ------------- | ----------- | ------------ | -------------- |
| Security      | 1           | 5            | 4              |
| Architecture  | 2           | 5            | 4              |
| Code Quality  | 0           | 6            | 5              |
| Performance   | 4           | 6            | 4              |
| Testing       | 2           | 6            | 4              |
| Observability | 2           | 5            | 3              |
| **Raw Total** | **11**      | **33**       | **24**         |

*(Deduplicated into 10 Critical and 23 Important items above.)*

---

## Remediation Status & Documented Suggestions

### Fixed (Critical & Important)
- **Security:** Enforced bare allowlisted whisper binary names (`whisper-cli`, `whisper-cpp`, `main`) in Mind-scoped `ai-settings.json` and `LocalWhisperAdapter` (`allowedWhisperBins`); enforced `https://` + `CanonicalExternalURL` on `CloudSTTAdapter.BaseURL` and cloud AI providers (`openai`, `anthropic`, `gemini`); validated `Research` `WebURLs` with `ports.ValidatePublicExternalURL` (blocking loopback, private RFC1918, multicast, link-local SSRF).
- **Architecture & Composition:** Wired `MediaDeps` (`CaptureDriver`, `CommandRunner`, shared `*http.Client`, `WebFetcher`) through `BuildContainer` -> `NewWorkspaceServiceWithMedia`; cached long-lived `transcriber.Service` per Mind so `fileLocks` serializes concurrent appends; exposed `WorkspaceService.ActiveRecordingPaths` (`assets.ActiveRecordingProvider`) and `WorkspaceService.Close(ctx)` from `Container.Close(ctx)`; separated UI defaults/`HasSavedAPIKey` probing from execution fail-fast validation; tracked `activeNoteUri` in `App.tsx`.
- **Performance & Reliability:** Decoupled Linux capture process lifetime from the `StartRecording` RPC context; added 3s `SIGINT` wait + `Kill()` escalation in `stopProcess`; streamed Linux PCM to temp files with 256 MiB channel cap and 16 KiB stderr cap; added `lifecycleMu` + `defer clearActive()` in `recorder.Service`; capped `CloudSTTAdapter` 2xx `resp.Body` (`io.LimitReader`) and `ExecCommandRunner.Run` timeout/stderr; trimmed prefix/suffix + bounded DP matrix in `computeLineDiff`; fetched `Research` `WebURLs` concurrently with 16 KiB body caps.
- **Observability, Code Quality & Testing:** Surfaced `Model`, `InputTokens`, `OutputTokens` on AI results and logged structured telemetry across `AIRewrite`, `AISummarize`, `AIResearch`, `SaveAISettings`, `StopRecording`, and `TranscribeRecording`; unified `ports.NormalizeEventPath`; fixed `upsertAudioFrontmatter` slice-aliasing bug; added `recorder.ErrNotRecording` and `ProviderLocalWhisper` handling; reused `formatDuration` and `res.duration` in `App.tsx`; added unit and integration tests across `recorder`, `transcriber`, `ai`, `bootstrap`, `RecorderPanel`, `AIAssistantPanel`, and `App`.

### Documented Suggestions (Deferred for Future Polish)
1. **Architecture:** Split `MediaAIService` out of `WorkspaceService` as a standalone Wails-bound service; share a common `HTTPDoer` error-handling helper between `transcriber` and `ai`.
2. **Security:** Truncate `CloudSTTAdapter` error bodies from 4096 to 256 bytes; add indirect prompt-injection delimiters around fetched web content in `Research`; use millisecond/unique suffixes for audio filenames; display a local-vs-cloud egress indicator badge in `RecorderPanel` / `AIAssistantPanel`.
3. **Observability:** Separate verbose upstream HTTP error bodies (backend logs) from concise user-facing UI error messages; log non-secret AI/STT readiness at Mind open.
4. **Performance:** Stream multipart/base64 payloads in `CloudSTTAdapter` via `io.Pipe`; add bounded exponential-backoff retries on HTTP `429`/`502`/`503`/`504`; isolate the 1 Hz recording timer tick into a dedicated leaf component and avoid overwriting `AIAssistantPanel` `sourceText` on every editor keystroke.
5. **Code Quality:** Extract shared `useAsyncAction` hook and `.bd-card` / `.bd-field-label` CSS classes for `RecorderPanel.tsx` and `AIAssistantPanel.tsx`; remove unused `lookPath` field on `!linux` builds (`capture_other.go`); sync `eventPath` input in `RecorderPanel` when `status.recording` becomes `true`.
6. **Testing:** Add `-race` concurrency tests for `transcriber.Service` `fileLocks`; expand table-driven coverage for `EncodeDualChannelWAV`, `LocalWhisperAdapter` CLI flags, `audioMIMEType`, and `LeftToolPanel` render-prop slots.

