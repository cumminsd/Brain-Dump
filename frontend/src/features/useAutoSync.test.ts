import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useAutoSync } from "./useAutoSync";

describe("useAutoSync", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("coalesces rapid scheduleAutoSync calls and fires once after debounceMs", async () => {
    const onSync = vi.fn().mockResolvedValue(undefined);
    const { result } = renderHook(() =>
      useAutoSync({
        enabled: true,
        debounceMs: 3000,
        intervalMs: 60_000,
        onSync,
      }),
    );

    act(() => {
      result.current.scheduleAutoSync();
      vi.advanceTimersByTime(1000);
      result.current.scheduleAutoSync();
      vi.advanceTimersByTime(1000);
      result.current.scheduleAutoSync();
    });

    expect(onSync).not.toHaveBeenCalled();

    await act(async () => {
      vi.advanceTimersByTime(3000);
      await Promise.resolve();
    });

    expect(onSync).toHaveBeenCalledTimes(1);
  });

  it("does not trigger sync when disabled", async () => {
    const onSync = vi.fn().mockResolvedValue(undefined);
    const { result } = renderHook(() =>
      useAutoSync({
        enabled: false,
        debounceMs: 1000,
        intervalMs: 5000,
        onSync,
      }),
    );

    act(() => {
      result.current.scheduleAutoSync();
    });

    await act(async () => {
      vi.advanceTimersByTime(10_000);
      await Promise.resolve();
    });

    expect(onSync).not.toHaveBeenCalled();
  });

  it("runs periodic background sync and skips overlapping runs while in flight", async () => {
    let resolveFirst!: () => void;
    const onSync = vi
      .fn()
      .mockImplementationOnce(
        () =>
          new Promise<void>((resolve) => {
            resolveFirst = resolve;
          }),
      )
      .mockResolvedValue(undefined);

    const { unmount } = renderHook(() =>
      useAutoSync({
        enabled: true,
        debounceMs: 1000,
        intervalMs: 5000,
        onSync,
      }),
    );

    await act(async () => {
      vi.advanceTimersByTime(5000);
      await Promise.resolve();
    });
    expect(onSync).toHaveBeenCalledTimes(1);

    // Next interval fires while first sync is still pending -> skipped.
    await act(async () => {
      vi.advanceTimersByTime(5000);
      await Promise.resolve();
    });
    expect(onSync).toHaveBeenCalledTimes(1);

    await act(async () => {
      resolveFirst();
      await Promise.resolve();
    });

    // Next interval after completion -> runs.
    await act(async () => {
      vi.advanceTimersByTime(5000);
      await Promise.resolve();
    });
    expect(onSync).toHaveBeenCalledTimes(2);

    unmount();
    await act(async () => {
      vi.advanceTimersByTime(20_000);
      await Promise.resolve();
    });
    expect(onSync).toHaveBeenCalledTimes(2);
  });

  it("syncs immediately when a Mind opens or switches while sync is enabled", async () => {
    const onSync = vi.fn().mockResolvedValue(undefined);
    const { rerender } = renderHook(
      ({ enabled, syncKey }: { enabled: boolean; syncKey: string }) =>
        useAutoSync({
          enabled,
          syncKey,
          debounceMs: 5000,
          intervalMs: 30_000,
          onSync,
        }),
      { initialProps: { enabled: true, syncKey: "mind-1" } },
    );

    await act(async () => {
      await Promise.resolve();
    });
    expect(onSync).toHaveBeenCalledTimes(1);

    rerender({ enabled: true, syncKey: "mind-2" });
    await act(async () => {
      await Promise.resolve();
    });
    expect(onSync).toHaveBeenCalledTimes(2);
  });

  it("logs console.warn and invokes onError when onSync rejects, without blocking future runs", async () => {
    const warnSpy = vi.spyOn(console, "warn").mockImplementation(() => {});
    const onError = vi.fn();
    const syncError = new Error("S3 unreachable");
    const onSync = vi
      .fn()
      .mockRejectedValueOnce(syncError)
      .mockResolvedValueOnce(undefined);

    try {
      const { result } = renderHook(() =>
        useAutoSync({
          enabled: true,
          debounceMs: 1000,
          intervalMs: 60_000,
          onSync,
          onError,
        }),
      );

      act(() => {
        result.current.scheduleAutoSync();
      });

      await act(async () => {
        vi.advanceTimersByTime(1000);
        await Promise.resolve();
      });

      expect(warnSpy).toHaveBeenCalledWith(
        expect.stringContaining("Background sync failed"),
        syncError,
      );
      expect(onError).toHaveBeenCalledWith(syncError);

      // Next scheduled sync still runs after failure.
      act(() => {
        result.current.scheduleAutoSync();
      });
      await act(async () => {
        vi.advanceTimersByTime(1000);
        await Promise.resolve();
      });
      expect(onSync).toHaveBeenCalledTimes(2);
    } finally {
      warnSpy.mockRestore();
    }
  });

  it("starts syncing immediately and on interval when enabled transitions from false to true", async () => {
    const onSync = vi.fn().mockResolvedValue(undefined);
    const { rerender } = renderHook(
      ({ enabled, syncKey }: { enabled: boolean; syncKey: string }) =>
        useAutoSync({
          enabled,
          syncKey,
          debounceMs: 1000,
          intervalMs: 5000,
          onSync,
        }),
      { initialProps: { enabled: false, syncKey: "mind-1" } },
    );

    await act(async () => {
      vi.advanceTimersByTime(10_000);
      await Promise.resolve();
    });
    expect(onSync).not.toHaveBeenCalled();

    rerender({ enabled: true, syncKey: "mind-1" });
    await act(async () => {
      await Promise.resolve();
    });
    expect(onSync).toHaveBeenCalledTimes(1);

    await act(async () => {
      vi.advanceTimersByTime(5000);
      await Promise.resolve();
    });
    expect(onSync).toHaveBeenCalledTimes(2);
  });
});
