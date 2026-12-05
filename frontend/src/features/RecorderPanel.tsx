import { useEffect, useState } from "react";
import { ThemeIcon } from "../theme";

export interface RecorderStatus {
  recording: boolean;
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
  onStart: (eventPath: string) => Promise<void>;
  onStop: () => Promise<void>;
  onTranscribe?: (audioPath: string, eventPath: string) => Promise<void>;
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
  onStart,
  onStop,
  onTranscribe,
}: RecorderPanelProps) {
  const [eventPath, setEventPath] = useState(status.eventPath ?? "");
  const [isBusy, setIsBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (status.recording && status.eventPath) {
      setEventPath(status.eventPath);
    }
  }, [status.recording, status.eventPath]);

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
          <span className="bd-pill">{status.recording ? "Recording" : "Idle"}</span>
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
        <label htmlFor="recorder-event-path" style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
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
          <button
            type="button"
            className="bd-btn bd-btn-primary"
            disabled={isBusy}
            onClick={() => void runAction(onStop)}
          >
            Stop Recording
          </button>
        )}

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
