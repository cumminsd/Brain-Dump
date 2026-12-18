import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useNoteBuffers } from "./useNoteBuffers";

describe("useNoteBuffers", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("loads a note once, debounces saves, and flushes pending saves on unmount", async () => {
    const readNote = vi.fn().mockResolvedValue({
      relPath: "notes/a.md",
      title: "a",
      content: "# A\n\nInitial",
      isEvent: false,
    });
    const saveNote = vi.fn().mockResolvedValue(undefined);
    const onError = vi.fn();
    const onAfterSave = vi.fn().mockResolvedValue(undefined);

    const { result, unmount } = renderHook(() =>
      useNoteBuffers({
        readNote,
        saveNote,
        onError,
        onAfterSave,
      }),
    );

    act(() => {
      result.current.ensureNoteLoaded("notes/a.md");
    });

    vi.useRealTimers();
    await waitFor(() => {
      expect(result.current.loadedNotes["notes/a.md"]).toBe(true);
    });
    expect(result.current.noteBuffers["notes/a.md"]).toBe("# A\n\nInitial");
    expect(readNote).toHaveBeenCalledTimes(1);

    vi.useFakeTimers();
    act(() => {
      result.current.handleNoteChange("notes/a.md", "# A\n\nUpdated");
    });
    expect(result.current.saveState).toBe("unsaved");
    expect(saveNote).not.toHaveBeenCalled();

    // Unmount before 500ms timer fires -> should flush immediately
    unmount();
    expect(saveNote).toHaveBeenCalledWith("notes/a.md", "# A\n\nUpdated");
  });

  it("resets buffers and cancels pending timers on resetNoteBuffers", () => {
    const saveNote = vi.fn().mockResolvedValue(undefined);
    const { result } = renderHook(() =>
      useNoteBuffers({
        readNote: vi.fn(),
        saveNote,
        onError: vi.fn(),
      }),
    );

    act(() => {
      result.current.handleNoteChange("notes/b.md", "Draft");
    });
    expect(result.current.noteBuffers["notes/b.md"]).toBe("Draft");

    act(() => {
      result.current.resetNoteBuffers();
    });
    expect(result.current.noteBuffers).toEqual({});
    expect(result.current.saveState).toBe("saved");

    act(() => {
      vi.advanceTimersByTime(600);
    });
    expect(saveNote).not.toHaveBeenCalled();
  });

  it("formats markdown tables when saving a note", async () => {
    const saveNote = vi.fn().mockResolvedValue(undefined);
    const { result } = renderHook(() =>
      useNoteBuffers({
        readNote: vi.fn(),
        saveNote,
        onError: vi.fn(),
      }),
    );

    const ragged = [
      "# Note",
      "| Name | Role |",
      "| --- | --- |",
      "| Ada | Engineer |",
    ].join("\n");

    act(() => {
      result.current.handleNoteChange("notes/table.md", ragged);
    });

    await act(async () => {
      vi.advanceTimersByTime(600);
    });

    expect(saveNote).toHaveBeenCalledWith(
      "notes/table.md",
      [
        "# Note",
        "| Name | Role     |",
        "| ---- | -------- |",
        "| Ada  | Engineer |",
      ].join("\n"),
    );
  });

  it("does not overwrite active or in-flight edits when ensureNoteLoaded or event-save reload resolves", async () => {
    let resolveNoteRead!: (doc: { relPath: string; title: string; content: string; isEvent: boolean }) => void;
    const readNote = vi.fn().mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveNoteRead = resolve;
        }),
    );
    const saveNote = vi.fn().mockResolvedValue(undefined);
    const { result } = renderHook(() =>
      useNoteBuffers({
        readNote,
        saveNote,
        onError: vi.fn(),
      }),
    );

    act(() => {
      result.current.ensureNoteLoaded("notes/a.md");
    });
    act(() => {
      result.current.handleNoteChange("notes/a.md", "# A\n\nUser typed first");
    });

    await act(async () => {
      resolveNoteRead({
        relPath: "notes/a.md",
        title: "a",
        content: "# A\n\nStale disk content",
        isEvent: false,
      });
    });

    expect(result.current.noteBuffers["notes/a.md"]).toBe("# A\n\nUser typed first");
  });
});
