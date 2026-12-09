import { useEffect, useState } from "react";
import { renderDotSvg } from "./dotRenderer";
import { sanitizeSvg } from "./mermaidAdapter";
import type { CodeBlockRendererProps } from "./types";

export type DotRenderFn = (code: string, isDark: boolean) => Promise<string>;

export interface GraphvizBlockProps extends CodeBlockRendererProps {
  renderDot?: DotRenderFn;
}

async function defaultRenderDot(code: string, isDark: boolean): Promise<string> {
  return renderDotSvg(code, isDark);
}

function readIsDarkTheme(): boolean {
  if (typeof document === "undefined") return true;
  return document.documentElement?.dataset?.theme !== "light";
}

export function GraphvizBlock({ code, onEditSource, renderDot }: GraphvizBlockProps) {
  const [svg, setSvg] = useState<string>("");
  const [error, setError] = useState<string | null>(null);
  const [isDark, setIsDark] = useState<boolean>(readIsDarkTheme);

  useEffect(() => {
    if (typeof document === "undefined" || typeof MutationObserver === "undefined") {
      return undefined;
    }
    const observer = new MutationObserver(() => setIsDark(readIsDarkTheme()));
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme"],
    });
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    const trimmed = code.trim();
    if (!trimmed) {
      setSvg("");
      setError("Empty Graphviz DOT block.");
      return undefined;
    }

    let cancelled = false;
    setError(null);
    const fn = renderDot ?? defaultRenderDot;

    void fn(trimmed, isDark)
      .then((rawSvg) => {
        if (cancelled) return;
        setSvg(sanitizeSvg(rawSvg));
      })
      .catch((err: unknown) => {
        if (cancelled) return;
        setSvg("");
        setError(err instanceof Error ? err.message : String(err || "Failed to render Graphviz diagram."));
      });

    return () => {
      cancelled = true;
    };
  }, [code, isDark, renderDot]);

  return (
    <div
      className="bd-block bd-diagram-block bd-graphviz-block"
      data-testid="graphviz-block"
      onClick={onEditSource}
      title={onEditSource ? "Click to edit" : undefined}
      style={onEditSource ? { cursor: "pointer" } : undefined}
    >
      {error ? (
        <div className="bd-error">{error}</div>
      ) : (
        <div className="bd-diagram-svg" dangerouslySetInnerHTML={{ __html: svg }} />
      )}
    </div>
  );
}
