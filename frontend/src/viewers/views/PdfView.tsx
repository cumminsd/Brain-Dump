import { useEffect, useRef, useState } from "react";
import type { PdfDocument } from "../types";

export interface PdfViewProps {
  doc: PdfDocument;
  page: number;
  zoom: number;
}

export function PdfView({ doc, page, zoom }: PdfViewProps) {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const controller = new AbortController();
    const { signal } = controller;
    doc.renderPage(page, canvas, zoom, signal).then(
      () => {
        if (!signal.aborted) setError(null);
      },
      (err: unknown) => {
        if (!signal.aborted) setError(`Could not render page ${page}: ${(err as Error).message}`);
      },
    );
    // Cancel the pdf.js render task so a stale page/zoom never paints over the new one.
    return () => controller.abort();
  }, [doc, page, zoom]);

  return (
    <div className="bd-scroll">
      {error && <p role="alert">{error}</p>}
      <canvas ref={canvasRef} className="bd-pdf-canvas" aria-label={`PDF page ${page}`} />
    </div>
  );
}
