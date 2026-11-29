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
    let cancelled = false;
    doc.renderPage(page, canvas, zoom).then(
      () => {
        if (!cancelled) setError(null);
      },
      (err: unknown) => {
        if (!cancelled) setError(`Could not render page ${page}: ${(err as Error).message}`);
      },
    );
    return () => {
      cancelled = true;
    };
  }, [doc, page, zoom]);

  return (
    <div className="bd-scroll">
      {error && <p role="alert">{error}</p>}
      <canvas ref={canvasRef} className="bd-pdf-canvas" aria-label={`PDF page ${page}`} />
    </div>
  );
}
