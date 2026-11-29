import type { PdfDocument, PdfEngine } from "../types";

/** Production PDF engine backed by pdfjs-dist. pdf.js is loaded lazily on first open. */
export function createPdfJsEngine(): PdfEngine {
  return {
    async open(data: ArrayBuffer): Promise<PdfDocument> {
      const pdfjs = await import("pdfjs-dist");
      pdfjs.GlobalWorkerOptions.workerSrc = new URL(
        "pdfjs-dist/build/pdf.worker.min.mjs",
        import.meta.url,
      ).toString();
      const task = pdfjs.getDocument({ data: new Uint8Array(data) });
      const doc = await task.promise;
      return {
        numPages: doc.numPages,
        async renderPage(pageNumber, canvas, scale, signal) {
          if (signal?.aborted) return;
          const page = await doc.getPage(pageNumber);
          const viewport = page.getViewport({ scale: scale * (window.devicePixelRatio || 1) });
          canvas.width = viewport.width;
          canvas.height = viewport.height;
          canvas.style.width = `${viewport.width / (window.devicePixelRatio || 1)}px`;
          if (signal?.aborted) return;
          const renderTask = page.render({ canvas, viewport });
          const cancel = () => renderTask.cancel();
          signal?.addEventListener("abort", cancel, { once: true });
          try {
            await renderTask.promise;
          } catch (err) {
            // A cancelled render is expected, not a failure.
            if (!(err instanceof pdfjs.RenderingCancelledException)) throw err;
          } finally {
            signal?.removeEventListener("abort", cancel);
          }
        },
        destroy() {
          void task.destroy();
        },
      };
    },
  };
}
