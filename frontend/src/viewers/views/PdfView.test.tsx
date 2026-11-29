import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { PdfDocument } from "../types";
import { PdfView } from "./PdfView";

function recordingDoc() {
  const signals: AbortSignal[] = [];
  const doc: PdfDocument = {
    numPages: 3,
    renderPage: (_page, _canvas, _scale, signal) => {
      if (signal) signals.push(signal);
      return new Promise<void>(() => undefined); // never settles: render "in flight"
    },
    destroy: () => undefined,
  };
  return { doc, signals };
}

describe("PdfView render cancellation", () => {
  it("aborts the in-flight render before starting a render for a new page", () => {
    const { doc, signals } = recordingDoc();
    const { rerender } = render(<PdfView doc={doc} page={1} zoom={1} />);
    expect(signals).toHaveLength(1);
    expect(signals[0].aborted).toBe(false);
    rerender(<PdfView doc={doc} page={2} zoom={1} />);
    expect(signals).toHaveLength(2);
    expect(signals[0].aborted).toBe(true);
    expect(signals[1].aborted).toBe(false);
  });

  it("aborts the in-flight render when zoom changes", () => {
    const { doc, signals } = recordingDoc();
    const { rerender } = render(<PdfView doc={doc} page={1} zoom={1} />);
    rerender(<PdfView doc={doc} page={1} zoom={1.5} />);
    expect(signals[0].aborted).toBe(true);
  });

  it("aborts the in-flight render on unmount", () => {
    const { doc, signals } = recordingDoc();
    const { unmount } = render(<PdfView doc={doc} page={1} zoom={1} />);
    unmount();
    expect(signals[0].aborted).toBe(true);
  });

  it("does not surface an error for a render that was cancelled", async () => {
    const rejectors: Array<(e: Error) => void> = [];
    const doc: PdfDocument = {
      numPages: 1,
      renderPage: () => new Promise<void>((_res, rej) => rejectors.push(rej)),
      destroy: () => undefined,
    };
    const { rerender, queryByRole } = render(<PdfView doc={doc} page={1} zoom={1} />);
    rerender(<PdfView doc={doc} page={1} zoom={2} />);
    rejectors[0](new Error("cancelled"));
    await Promise.resolve();
    expect(queryByRole("alert")).toBeNull();
  });
});
