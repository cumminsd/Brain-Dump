import { useEffect, useId, useState } from "react";
import {
  getDefaultMermaidAdapter,
  sanitizeSvg,
  type MermaidAdapter,
} from "./mermaidAdapter";
import type { CodeBlockRendererProps } from "./types";

export interface MermaidBlockProps extends CodeBlockRendererProps {
  adapter?: MermaidAdapter;
}

const ZOOM_STEP = 25;
const ZOOM_MIN = 25;
const ZOOM_MAX = 400;
const ZOOM_DEFAULT = 100;

type RenderState =
  | { status: "rendering" }
  | { status: "ready"; svg: string }
  | { status: "error"; message: string };

export function MermaidBlock({ code, adapter, hideHeader = false, onEditSource }: MermaidBlockProps) {
  const port = adapter ?? getDefaultMermaidAdapter();
  const renderId = `mermaid-${useId().replace(/[^a-zA-Z0-9]/g, "")}`;
  const isEmpty = code.trim() === "";
  const [result, setResult] = useState<{ code: string; state: RenderState } | null>(null);
  const [zoom, setZoom] = useState(ZOOM_DEFAULT);
  const [themeTick, setThemeTick] = useState(0);

  useEffect(() => {
    if (typeof document === "undefined" || typeof MutationObserver === "undefined") return;
    const observer = new MutationObserver(() => {
      setThemeTick((t) => t + 1);
    });
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme"],
    });
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    if (isEmpty) return;
    let cancelled = false;
    port.render(renderId, code).then(
      ({ svg }) => {
        if (!cancelled) setResult({ code, state: { status: "ready", svg: sanitizeSvg(svg) } });
      },
      (err: unknown) => {
        if (cancelled) return;
        const message = err instanceof Error ? err.message : String(err);
        setResult({ code, state: { status: "error", message } });
      },
    );
    return () => {
      cancelled = true;
    };
  }, [port, renderId, code, isEmpty, themeTick]);

  const state: RenderState = isEmpty
    ? { status: "error", message: "Mermaid diagram is empty." }
    : result?.code === code
      ? result.state
      : { status: "rendering" };

  return (
    <figure className="bd-block bd-mermaid-block" data-testid="mermaid-block">
      {!hideHeader && (
        <figcaption className="bd-block-header">
          <span className="bd-block-label">mermaid</span>
          <span className="bd-block-actions">
            {state.status === "ready" && (
              <>
                <button
                  type="button"
                  aria-label="Zoom out"
                  onClick={() => setZoom((z) => Math.max(ZOOM_MIN, z - ZOOM_STEP))}
                >
                  −
                </button>
                <span data-testid="mermaid-zoom-level">{zoom}%</span>
                <button
                  type="button"
                  aria-label="Zoom in"
                  onClick={() => setZoom((z) => Math.min(ZOOM_MAX, z + ZOOM_STEP))}
                >
                  +
                </button>
                <button type="button" aria-label="Reset zoom" onClick={() => setZoom(ZOOM_DEFAULT)}>
                  Reset
                </button>
              </>
            )}
            {onEditSource && (
              <button type="button" onClick={onEditSource}>
                Edit Source
              </button>
            )}
          </span>
        </figcaption>
      )}

      {state.status === "error" && (
        <>
          <div role="alert" className="bd-error" data-testid="mermaid-syntax-error">
            {state.message}
          </div>
          <pre className="bd-code">{code}</pre>
        </>
      )}
      {state.status === "rendering" && <div className="bd-muted">Rendering diagram…</div>}
      {state.status === "ready" && (
        <div
          className="bd-mermaid-scroll"
          onClick={hideHeader ? onEditSource : undefined}
          style={hideHeader && onEditSource ? { cursor: "pointer" } : undefined}
        >
          <div
            className="bd-mermaid-viewport"
            data-testid="mermaid-svg-viewport"
            style={{ transform: `scale(${zoom / 100})`, transformOrigin: "top left" }}
            dangerouslySetInnerHTML={{ __html: state.svg }}
          />
        </div>
      )}
    </figure>
  );
}
