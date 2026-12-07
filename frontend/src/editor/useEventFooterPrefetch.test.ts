import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useEventFooterPrefetch } from "./useEventFooterPrefetch";
import type { DailyEventEntry } from "../features/types";

const NOTE_WITH_FOOTER = [
  "# Project Note",
  "",
  "<!-- braindump:events:start -->",
  "## Events",
  "- [[events/2026-12-01T10-00-00.md|Kickoff]]",
  "<!-- braindump:events:end -->",
].join("\n");

describe("useEventFooterPrefetch", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("logs console.warn when loadEventCard fails", async () => {
    const warnSpy = vi.spyOn(console, "warn").mockImplementation(() => {});
    const loadError = new Error("disk read failed");
    const loadEventCard = vi.fn().mockRejectedValue(loadError);
    const lastScrollAtRef = { current: 0 };

    try {
      renderHook(() =>
        useEventFooterPrefetch({
          value: NOTE_WITH_FOOTER,
          isEvent: false,
          isSourceMode: false,
          loadEventCard,
          lastScrollAtRef,
        }),
      );

      await act(async () => {
        await Promise.resolve();
      });

      expect(loadEventCard).toHaveBeenCalledWith("events/2026-12-01T10-00-00.md");
      expect(warnSpy).toHaveBeenCalledWith(
        expect.stringContaining("events/2026-12-01T10-00-00.md"),
        loadError,
      );
    } finally {
      warnSpy.mockRestore();
    }
  });

  it("resets prefetchedCardsRef cache when loadEventCard changes across Mind switches", async () => {
    const firstCard: DailyEventEntry = {
      id: "evt-1",
      path: "events/2026-12-01T10-00-00.md",
      title: "Mind A Event",
      createdAt: "2026-12-01T10:00:00",
      body: "Body from Mind A",
    };
    const secondCard: DailyEventEntry = {
      id: "evt-1",
      path: "events/2026-12-01T10-00-00.md",
      title: "Mind B Event",
      createdAt: "2026-12-01T10:00:00",
      body: "Body from Mind B",
    };

    const loadMindA = vi.fn().mockResolvedValue(firstCard);
    const loadMindB = vi.fn().mockResolvedValue(secondCard);
    const lastScrollAtRef = { current: 0 };

    const { result, rerender } = renderHook(
      ({ loader }: { loader: (path: string) => Promise<DailyEventEntry | null> }) =>
        useEventFooterPrefetch({
          value: NOTE_WITH_FOOTER,
          isEvent: false,
          isSourceMode: false,
          loadEventCard: loader,
          lastScrollAtRef,
        }),
      { initialProps: { loader: loadMindA } },
    );

    await act(async () => {
      await Promise.resolve();
      vi.advanceTimersByTime(400);
    });

    expect(loadMindA).toHaveBeenCalledTimes(1);
    expect(result.current.footerEvents[0].body).toBe("Body from Mind A");

    rerender({ loader: loadMindB });

    await act(async () => {
      await Promise.resolve();
      vi.advanceTimersByTime(400);
    });

    expect(loadMindB).toHaveBeenCalledTimes(1);
    expect(result.current.footerEvents[0].body).toBe("Body from Mind B");
  });
});
