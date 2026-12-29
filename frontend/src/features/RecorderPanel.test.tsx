import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { RecorderPanel } from "./RecorderPanel";

describe("RecorderPanel", () => {
  it("renders idle state with MM:SS timer and starts recording with optional event path", async () => {
    const onStart = vi.fn().mockResolvedValue(undefined);
    render(
      <RecorderPanel
        status={{ recording: false, elapsedSeconds: 0 }}
        onStart={onStart}
        onStop={vi.fn()}
      />,
    );

    expect(screen.getByText("00:00")).toBeInTheDocument();
    expect(screen.getByText(/Idle/i)).toBeInTheDocument();

    const eventInput = screen.getByLabelText(/Target Event Path/i);
    fireEvent.change(eventInput, { target: { value: "events/2026-11-29T10-00-00.md" } });

    fireEvent.click(screen.getByRole("button", { name: /Start Recording/i }));
    await waitFor(() => {
      expect(onStart).toHaveBeenCalledWith("events/2026-11-29T10-00-00.md");
    });
  });

  it("renders active recording state with live MM:SS timer and stops recording", async () => {
    const onStop = vi.fn().mockResolvedValue(undefined);
    render(
      <RecorderPanel
        status={{
          recording: true,
          elapsedSeconds: 125,
          audioPath: "assets/audio/rec-1.wav",
          eventPath: "events/2026-11-29T10-00-00.md",
        }}
        onStart={vi.fn()}
        onStop={onStop}
      />,
    );

    expect(screen.getByText("02:05")).toBeInTheDocument();
    expect(screen.getByText(/Recording/i, { selector: ".bd-pill" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Start Recording/i })).not.toBeInTheDocument();

    const stopBtn = screen.getByRole("button", { name: /Stop Recording/i });
    fireEvent.click(stopBtn);
    await waitFor(() => {
      expect(onStop).toHaveBeenCalledTimes(1);
    });
  });

  it("renders Pause and Resume buttons during an active recording", async () => {
    const onPause = vi.fn().mockResolvedValue(undefined);
    const onResume = vi.fn().mockResolvedValue(undefined);
    const { rerender } = render(
      <RecorderPanel
        status={{ recording: true, paused: false, elapsedSeconds: 30 }}
        onStart={vi.fn()}
        onStop={vi.fn()}
        onPause={onPause}
        onResume={onResume}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /^Pause$/i }));
    await waitFor(() => expect(onPause).toHaveBeenCalledTimes(1));

    rerender(
      <RecorderPanel
        status={{ recording: true, paused: true, elapsedSeconds: 30 }}
        onStart={vi.fn()}
        onStop={vi.fn()}
        onPause={onPause}
        onResume={onResume}
      />,
    );

    expect(screen.getByText(/Paused/i, { selector: ".bd-pill" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /^Resume$/i }));
    await waitFor(() => expect(onResume).toHaveBeenCalledTimes(1));
  });

  it("shows Transcribe Recording button after stopping and renders transcript preview", async () => {
    const onTranscribe = vi.fn().mockResolvedValue(undefined);
    const lastResult = {
      audioPath: "assets/audio/meeting.wav",
      eventPath: "events/2026-11-29T10-00-00.md",
      durationSeconds: 65,
    };

    render(
      <RecorderPanel
        status={{ recording: false, elapsedSeconds: 0 }}
        lastResult={lastResult}
        transcript={{ text: "Action item: ship Phase 6 UI.", provider: "whisper.cpp" }}
        onStart={vi.fn()}
        onStop={vi.fn()}
        onTranscribe={onTranscribe}
      />,
    );

    expect(screen.getByText("assets/audio/meeting.wav")).toBeInTheDocument();
    expect(screen.getByText("01:05")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Transcribe Recording/i }));
    await waitFor(() => {
      expect(onTranscribe).toHaveBeenCalledWith(
        "assets/audio/meeting.wav",
        "events/2026-11-29T10-00-00.md",
      );
    });

    expect(screen.getByText("whisper.cpp")).toBeInTheDocument();
    expect(screen.getByText("Action item: ship Phase 6 UI.")).toBeInTheDocument();
  });

  it("exports last recording in the selected format via Export As", async () => {
    const onExportAudio = vi.fn().mockResolvedValue(undefined);
    render(
      <RecorderPanel
        status={{ recording: false, elapsedSeconds: 0 }}
        lastResult={{
          audioPath: "assets/audio/meeting.flac",
          eventPath: "events/2026-11-29T10-00-00.md",
          durationSeconds: 65,
        }}
        exportFormats={["wav", "mp3"]}
        onStart={vi.fn()}
        onStop={vi.fn()}
        onExportAudio={onExportAudio}
      />,
    );

    const exportSelect = screen.getByLabelText("Export last recording as") as HTMLSelectElement;
    expect(exportSelect).toHaveClass("bd-btn");
    fireEvent.change(exportSelect, { target: { value: "wav" } });
    await waitFor(() => {
      expect(onExportAudio).toHaveBeenCalledWith("assets/audio/meeting.flac", "wav");
    });
  });

  it("loads and plays back last recording when Play is clicked", async () => {
    const onLoadAudioUrl = vi.fn().mockResolvedValue("data:audio/flac;base64,ZmxhYw==");
    render(
      <RecorderPanel
        status={{ recording: false, elapsedSeconds: 0 }}
        lastResult={{
          audioPath: "assets/audio/meeting.flac",
          eventPath: "events/2026-11-29T10-00-00.md",
          durationSeconds: 65,
        }}
        onStart={vi.fn()}
        onStop={vi.fn()}
        onLoadAudioUrl={onLoadAudioUrl}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /^Play$/i }));
    await waitFor(() => expect(onLoadAudioUrl).toHaveBeenCalledWith("assets/audio/meeting.flac"));
    const audioEl = await screen.findByLabelText("Recording playback");
    expect(audioEl).toHaveAttribute("src", "data:audio/flac;base64,ZmxhYw==");
  });

  it("disables buttons while busy and displays role=alert on error", async () => {
    let rejectStart!: (err: Error) => void;
    const onStart = vi.fn(
      () =>
        new Promise<void>((_resolve, reject) => {
          rejectStart = reject;
        }),
    );

    render(
      <RecorderPanel
        status={{ recording: false, elapsedSeconds: 0 }}
        onStart={onStart}
        onStop={vi.fn()}
      />,
    );

    const startBtn = screen.getByRole("button", { name: /Start Recording/i });
    fireEvent.click(startBtn);
    expect(startBtn).toBeDisabled();

    rejectStart(new Error("Microphone permission denied"));
    await waitFor(() => {
      expect(screen.getByRole("alert")).toHaveTextContent("Microphone permission denied");
    });
    expect(startBtn).not.toBeDisabled();
  });

  it("handles onStop and onTranscribe rejections and standalone result without eventPath", async () => {
    const onStop = vi.fn().mockRejectedValue(new Error("Stop failed"));
    const onTranscribe = vi.fn().mockRejectedValue(new Error("STT failed"));

    const { rerender } = render(
      <RecorderPanel
        status={{ recording: true, elapsedSeconds: 5, audioPath: "assets/audio/a.wav" }}
        onStart={vi.fn()}
        onStop={onStop}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /Stop Recording/i }));
    await waitFor(() => {
      expect(screen.getByRole("alert")).toHaveTextContent("Stop failed");
    });

    rerender(
      <RecorderPanel
        status={{ recording: false, elapsedSeconds: 0 }}
        lastResult={{ audioPath: "assets/audio/standalone.wav", eventPath: "", durationSeconds: 12 }}
        onStart={vi.fn()}
        onStop={onStop}
        onTranscribe={onTranscribe}
      />,
    );

    expect(screen.getByText(/assets\/audio\/standalone\.wav/i)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Transcribe Recording/i }));
    await waitFor(() => {
      expect(screen.getByRole("alert")).toHaveTextContent("STT failed");
    });
  });
});
