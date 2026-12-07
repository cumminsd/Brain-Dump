import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useCopy } from "./useCopy";

describe("useCopy", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it("calls injected copy handler, sets copied=true, and resets after 1500ms", async () => {
    vi.useFakeTimers();
    const copiedTexts: string[] = [];
    const { result } = renderHook(() =>
      useCopy((text) => {
        copiedTexts.push(text);
      }),
    );

    expect(result.current.copied).toBe(false);

    await act(async () => {
      await result.current.copy("hello world");
    });

    expect(copiedTexts).toEqual(["hello world"]);
    expect(result.current.copied).toBe(true);

    act(() => {
      vi.advanceTimersByTime(1499);
    });
    expect(result.current.copied).toBe(true);

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(result.current.copied).toBe(false);
  });

  it("resets the 1500ms timer when copy is invoked again before timeout", async () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useCopy(() => undefined));

    await act(async () => {
      await result.current.copy("first");
    });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(result.current.copied).toBe(true);

    await act(async () => {
      await result.current.copy("second");
    });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(result.current.copied).toBe(true);

    act(() => {
      vi.advanceTimersByTime(500);
    });
    expect(result.current.copied).toBe(false);
  });

  it("clears pending timeout on unmount", async () => {
    vi.useFakeTimers();
    const { result, unmount } = renderHook(() => useCopy(() => undefined));

    await act(async () => {
      await result.current.copy("cleanup");
    });
    expect(result.current.copied).toBe(true);

    unmount();
    act(() => {
      vi.advanceTimersByTime(2000);
    });
  });
});
