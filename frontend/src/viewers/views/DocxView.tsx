import { useEffect, useRef, useState } from "react";
import type { DocxRenderer } from "../types";

export interface DocxViewProps {
  data: ArrayBuffer;
  render: DocxRenderer;
  zoom: number;
}

/** Renders into a dedicated, style-contained host so docx CSS cannot leak into the app. */
export function DocxView({ data, render, zoom }: DocxViewProps) {
  const hostRef = useRef<HTMLDivElement>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;
    let cancelled = false;
    host.replaceChildren();
    render(data, host).catch((err: unknown) => {
      if (!cancelled) setError(`Could not render document: ${(err as Error).message}`);
    });
    return () => {
      cancelled = true;
    };
  }, [data, render]);

  return (
    <div className="bd-scroll">
      {error && <p role="alert">{error}</p>}
      <div ref={hostRef} className="bd-docx-host" style={{ zoom }} />
    </div>
  );
}
