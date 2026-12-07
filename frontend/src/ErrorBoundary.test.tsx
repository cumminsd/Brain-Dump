import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ErrorBoundary, registerGlobalErrorHandlers } from "./ErrorBoundary";

function ThrowingChild({ shouldThrow }: { shouldThrow: boolean }) {
  if (shouldThrow) {
    throw new Error("Boom in render");
  }
  return <div>Healthy child content</div>;
}

describe("ErrorBoundary", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("renders children when no error is thrown", () => {
    render(
      <ErrorBoundary>
        <ThrowingChild shouldThrow={false} />
      </ErrorBoundary>,
    );
    expect(screen.getByText("Healthy child content")).toBeInTheDocument();
  });

  it("catches render errors, logs them, and displays Reload and Reset View recovery actions", () => {
    const consoleSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    const onReload = vi.fn();
    const onReset = vi.fn();
    let shouldThrow = true;

    const { rerender } = render(
      <ErrorBoundary onReload={onReload} onReset={onReset}>
        <ThrowingChild shouldThrow={shouldThrow} />
      </ErrorBoundary>,
    );

    expect(screen.getByRole("alert")).toBeInTheDocument();
    expect(screen.getByText(/Something went wrong/i)).toBeInTheDocument();
    expect(screen.getByText(/Boom in render/i)).toBeInTheDocument();
    expect(consoleSpy).toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: /Reload/i }));
    expect(onReload).toHaveBeenCalledTimes(1);

    shouldThrow = false;
    rerender(
      <ErrorBoundary onReload={onReload} onReset={onReset}>
        <ThrowingChild shouldThrow={shouldThrow} />
      </ErrorBoundary>,
    );
    fireEvent.click(screen.getByRole("button", { name: /Reset View/i }));
    expect(onReset).toHaveBeenCalledTimes(1);
    expect(screen.getByText("Healthy child content")).toBeInTheDocument();
  });

  it("registers global error and unhandledrejection listeners that log errors and clean up", () => {
    const consoleSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    const cleanup = registerGlobalErrorHandlers(window);

    window.dispatchEvent(new ErrorEvent("error", { message: "Uncaught window error", error: new Error("Uncaught window error") }));
    expect(consoleSpy).toHaveBeenCalledWith(
      "[GlobalError]",
      expect.any(Error),
    );

    const rejectionEvent = new Event("unhandledrejection") as PromiseRejectionEvent;
    Object.defineProperty(rejectionEvent, "reason", {
      value: new Error("Unhandled promise rejection"),
    });
    window.dispatchEvent(rejectionEvent);
    expect(consoleSpy).toHaveBeenCalledWith(
      "[UnhandledRejection]",
      expect.any(Error),
    );

    cleanup();
    consoleSpy.mockClear();

    window.dispatchEvent(new ErrorEvent("error", { message: "After cleanup" }));
    expect(consoleSpy).not.toHaveBeenCalled();
  });
});
