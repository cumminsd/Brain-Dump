import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { useOptimisticTodoToggle } from "./useOptimisticTodoToggle";

function deferred<T = void>() {
  let resolve!: (value: T | PromiseLike<T>) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe("useOptimisticTodoToggle", () => {
  it("applies optimistic override while pending and clears on resolve", async () => {
    const d = deferred();
    const calls: Array<{ id: string; completed: boolean }> = [];
    const { result } = renderHook(() =>
      useOptimisticTodoToggle((id, completed) => {
        calls.push({ id, completed });
        return d.promise;
      }),
    );

    expect(result.current.isCompleted("t1", false)).toBe(false);
    expect(result.current.toggleError).toBeNull();

    let togglePromise!: Promise<void>;
    act(() => {
      togglePromise = result.current.handleToggle("t1", true);
    });

    expect(calls).toEqual([{ id: "t1", completed: true }]);
    expect(result.current.isCompleted("t1", false)).toBe(true);

    await act(async () => {
      d.resolve();
      await togglePromise;
    });

    // Override cleared; falls back to server value
    expect(result.current.isCompleted("t1", false)).toBe(false);
    expect(result.current.isCompleted("t1", true)).toBe(true);
    expect(result.current.toggleError).toBeNull();
  });

  it("rolls back optimistic override and sets toggleError on rejection", async () => {
    const d = deferred();
    const { result } = renderHook(() => useOptimisticTodoToggle(() => d.promise));

    let togglePromise!: Promise<void>;
    act(() => {
      togglePromise = result.current.handleToggle("t1", true);
    });
    expect(result.current.isCompleted("t1", false)).toBe(true);

    await act(async () => {
      d.reject(new Error("Disk full"));
      await togglePromise;
    });

    expect(result.current.isCompleted("t1", false)).toBe(false);
    expect(result.current.toggleError).toBe("Disk full");

    act(() => {
      result.current.clearToggleError();
    });
    expect(result.current.toggleError).toBeNull();
  });

  it("uses fallback error message for non-Error rejections", async () => {
    const { result } = renderHook(() =>
      useOptimisticTodoToggle(() => Promise.reject("boom")),
    );

    await act(async () => {
      await result.current.handleToggle("t1", true);
    });

    expect(result.current.toggleError).toBe("Failed to update todo");
  });

  it("ignores stale resolution or rejection from superseded concurrent toggles", async () => {
    const first = deferred();
    const second = deferred();
    let count = 0;
    const { result } = renderHook(() =>
      useOptimisticTodoToggle(() => {
        count += 1;
        return count === 1 ? first.promise : second.promise;
      }),
    );

    let p1!: Promise<void>;
    let p2!: Promise<void>;
    act(() => {
      p1 = result.current.handleToggle("t1", true);
    });
    expect(result.current.isCompleted("t1", false)).toBe(true);

    act(() => {
      p2 = result.current.handleToggle("t1", false);
    });
    expect(result.current.isCompleted("t1", true)).toBe(false);

    // First (stale) toggle rejects — must not clear second's override or set error
    await act(async () => {
      first.reject(new Error("stale failure"));
      await p1;
    });
    expect(result.current.isCompleted("t1", true)).toBe(false);
    expect(result.current.toggleError).toBeNull();

    // Second (latest) toggle resolves — now override is cleared
    await act(async () => {
      second.resolve();
      await p2;
    });
    expect(result.current.isCompleted("t1", true)).toBe(true);
    expect(result.current.toggleError).toBeNull();
  });

  it("is a no-op when onToggleTodo is omitted", async () => {
    const { result } = renderHook(() => useOptimisticTodoToggle());

    await act(async () => {
      await result.current.handleToggle("t1", true);
    });

    expect(result.current.isCompleted("t1", false)).toBe(false);
    expect(result.current.toggleError).toBeNull();
  });
});
