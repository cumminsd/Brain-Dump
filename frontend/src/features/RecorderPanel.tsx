import { useEffect, useState } from "react";
import { ThemeIcon } from "../theme";

export interface RecorderStatus {
  recording: boolean;
  paused?: boolean;
  elapsedSeconds: number;
  audioPath?: string;
  eventPath?: string;
}

export interface RecorderResult {
  audioPath: string;
  eventPath: string;
  durationSeconds: number;
}

export interface RecorderTranscript {
  text: string;
  provider: string;
}

export interface RecorderPanelProps {
  status: RecorderStatus;
  lastResult?: RecorderResult | null;
  transcript?: RecorderTranscript | null;
  exportFormats?: string[];
  onStart: (eventPath: string) => Promise<void>;
  onStop: () => Promise<void>;
  onPause?: () => Promise<void>;
  onResume?: () => Promise<void>;
  onTranscribe?: (audioPath: string, eventPath: string) => Promise<void>;
  onExportAudio?: (audioPath: string, format: string) => Promise<void>;
  onLoadAudioUrl?: (audioPath: string) => Promise<string>;
}

/** Formats elapsed seconds as zero-padded MM:SS. */
export function formatDuration(totalSeconds: number): string {
  const safeSeconds = Math.max(0, Math.floor(totalSeconds));
  const mins = Math.floor(safeSeconds / 60);
  const secs = safeSeconds % 60;
  return `${String(mins).padStart(2, "0")}:${String(secs).padStart(2, "0")}`;
}

export function RecorderPanel({
  status,
  lastResult,
  transcript,
  exportFormats = ["wav"],
  onStart,
  onStop,
  onPause,
  onResume,
  onTranscribe,
  onExportAudio,
  onLoadAudioUrl,
}: RecorderPanelProps) {
  const [eventPath, setEventPath] = useState(status.eventPath ?? "");
  const [isBusy, setIsBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [playbackUrl, setPlaybackUrl] = useState<{ path: string; url: string } | null>(null);

  useEffect(() => {
    if (status.recording && status.eventPath) {
      setEventPath(status.eventPath);
    }
  }, [status.recording, status.eventPath]);

  useEffect(() => {
    if (!lastResult || (playbackUrl && playbackUrl.path !== lastResult.audioPath)) {
      setPlaybackUrl(null);
    }
  }, [lastResult, playbackUrl]);

  const runAction = async (action: () => Promise<void>) => {
    setError(null);
    setIsBusy(true);
    try {
      await action();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setIsBusy(false);
    }
  };

  return (
    <section className="bd-feature-panel" aria-label="Audio Recorder">
      <header className="bd-feature-toolbar">
        <div className="bd-feature-controls">
          <ThemeIcon name="recorder" size={15} />
          <strong>Audio Recorder</strong>
          <span className="bd-pill">
            {status.recording ? (status.paused ? "Paused" : "Recording") : "Idle"}
          </span>
        </div>
        <span
          className="bd-pill"
          aria-label="Recording timer"
          style={{ fontVariantNumeric: "tabular-nums" }}
        >
          {formatDuration(status.elapsedSeconds)}
        </span>
      </header>

      {error ? (
        <div role="alert" className="bd-alert-error">
          <ThemeIcon name="warning" size={13} /> {error}
        </div>
      ) : null}

      <div className="bd-feature-controls" style={{ flexDirection: "column", alignItems: "stretch" }}>
        <label htmlFor="recorder-event-path" style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}>
          Target Event Path (optional)
        </label>
        <input
          id="recorder-event-path"
          type="text"
          className="bd-input"
          value={eventPath}
          onChange={(e) => setEventPath(e.target.value)}
          placeholder="events/2026-11-29T10-00-00.md"
          disabled={status.recording || isBusy}
        />
      </div>

      <div className="bd-feature-controls">
        {!status.recording ? (
          <button
            type="button"
            className="bd-btn bd-btn-primary"
            disabled={isBusy}
            onClick={() => void runAction(() => onStart(eventPath.trim()))}
          >
            Start Recording
          </button>
        ) : (
          <>
            {!status.paused && onPause ? (
              <button
                type="button"
                className="bd-btn"
                disabled={isBusy}
                onClick={() => void runAction(onPause)}
              >
                Pause
              </button>
            ) : null}
            {status.paused && onResume ? (
              <button
                type="button"
                className="bd-btn bd-btn-primary"
                disabled={isBusy}
                onClick={() => void runAction(onResume)}
              >
                Resume
              </button>
            ) : null}
            <button
              type="button"
              className="bd-btn bd-btn-primary"
              disabled={isBusy}
              onClick={() => void runAction(onStop)}
            >
              Stop Recording
            </button>
          </>
        )}

        {!status.recording && lastResult && onLoadAudioUrl ? (
          <button
            type="button"
            className="bd-btn"
            disabled={isBusy}
            style={{ display: "inline-flex", alignItems: "center", gap: "4px" }}
            onClick={() => {
              if (playbackUrl?.path === lastResult.audioPath) {
                if (playbackUrl.url.startsWith("blob:") && typeof URL.revokeObjectURL === "function") {
                  URL.revokeObjectURL(playbackUrl.url);
                }
                setPlaybackUrl(null);
                return;
              }
              void runAction(async () => {
                const url = await onLoadAudioUrl(lastResult.audioPath);
                setPlaybackUrl({ path: lastResult.audioPath, url });
              });
            }}
          >
            <ThemeIcon name="play" size={12} />
            <span>{playbackUrl?.path === lastResult.audioPath ? "Hide Player" : "Play"}</span>
          </button>
        ) : null}

        {!status.recording && lastResult && onTranscribe ? (
          <button
            type="button"
            className="bd-btn"
            disabled={isBusy}
            onClick={() =>
              void runAction(() => onTranscribe(lastResult.audioPath, lastResult.eventPath))
            }
          >
            Transcribe Recording
          </button>
        ) : null}

        {!status.recording && lastResult && onExportAudio ? (
          <select
            aria-label="Export last recording as"
            className="bd-btn"
            value=""
            disabled={isBusy}
            style={{ width: "auto" }}
            onChange={(e) => {
              const fmt = e.target.value;
              if (!fmt) return;
              void runAction(() => onExportAudio(lastResult.audioPath, fmt));
            }}
          >
            <option value="">Export As...</option>
            {exportFormats.map((fmt) => (
              <option key={fmt} value={fmt}>
                {fmt.toUpperCase()} (.{fmt})
              </option>
            ))}
          </select>
        ) : null}
      </div>

      {!status.recording && lastResult ? (
        <div
          style={{
            background: "var(--bd-bg-elevated, #21252b)",
            border: "1px solid var(--bd-border, #2c313a)",
            borderRadius: "6px",
            padding: "8px 10px",
            display: "flex",
            flexDirection: "column",
            gap: "4px",
            fontSize: "12px",
          }}
        >
          <div className="bd-feature-controls" style={{ justifyContent: "space-between" }}>
            <strong>Last Recording</strong>
            <span className="bd-pill">{formatDuration(lastResult.durationSeconds)}</span>
          </div>
          <span>{lastResult.audioPath}</span>
          {lastResult.eventPath ? (
            <span style={{ color: "var(--bd-text-muted, #9da5b4)" }}>Event: {lastResult.eventPath}</span>
          ) : null}
          {playbackUrl?.path === lastResult.audioPath ? (
            <audio
              aria-label="Recording playback"
              controls
              autoPlay
              src={playbackUrl.url}
              onError={(e) => {
                const mediaErr = e.currentTarget.error;
                const detail = mediaErr
                  ? ` (code ${mediaErr.code}${mediaErr.message ? `: ${mediaErr.message}` : ""})`
                  : "";
                setError(`Failed to play audio recording${detail}.`);
              }}
              style={{ width: "100%", height: "32px", marginTop: "4px" }}
            />
          ) : null}
        </div>
      ) : null}

      {transcript ? (
        <div
          style={{
            background: "var(--bd-bg-elevated, #21252b)",
            border: "1px solid var(--bd-border, #2c313a)",
            borderRadius: "6px",
            padding: "8px 10px",
            display: "flex",
            flexDirection: "column",
            gap: "6px",
          }}
        >
          <div className="bd-feature-controls" style={{ justifyContent: "space-between" }}>
            <strong>Transcript Preview</strong>
            <span className="bd-pill">{transcript.provider}</span>
          </div>
          <p style={{ margin: 0, whiteSpace: "pre-wrap", fontSize: "12px" }}>{transcript.text}</p>
        </div>
      ) : null}
    </section>
  );
}
