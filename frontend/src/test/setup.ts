import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterEach } from "vitest";

// vitest runs with `globals: false`, so Testing Library cannot auto-register
// its cleanup; unmount rendered trees explicitly after every test.
afterEach(() => {
  cleanup();
});

// jsdom has no ResizeObserver (Dockview and others need one).
if (typeof globalThis.ResizeObserver === "undefined") {
  class NoopResizeObserver implements ResizeObserver {
    observe(): void {}
    unobserve(): void {}
    disconnect(): void {}
  }
  globalThis.ResizeObserver = NoopResizeObserver;
}
