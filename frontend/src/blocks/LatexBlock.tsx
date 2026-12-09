import { useMemo } from "react";
import katex from "katex";
import "katex/dist/katex.min.css";
import type { CodeBlockRendererProps } from "./types";

function stripDisplayMathFences(raw: string): string {
  const trimmed = raw.trim();
  if (trimmed.startsWith("$$") && trimmed.endsWith("$$") && trimmed.length >= 4) {
    return trimmed.slice(2, -2).trim();
  }
  return trimmed;
}

export function LatexBlock({ code, onEditSource }: CodeBlockRendererProps) {
  const source = useMemo(() => stripDisplayMathFences(code), [code]);
  const html = useMemo(() => {
    if (!source) return "";
    return katex.renderToString(source, {
      displayMode: true,
      throwOnError: false,
      strict: false,
    });
  }, [source]);

  return (
    <div
      className="bd-block bd-latex-block"
      data-testid="latex-block"
      onClick={onEditSource}
      title={onEditSource ? "Click to edit" : undefined}
      style={onEditSource ? { cursor: "pointer" } : undefined}
    >
      {!source ? (
        <div className="bd-latex-empty">Empty LaTeX block.</div>
      ) : (
        <div
          className="bd-latex-rendered"
          dangerouslySetInnerHTML={{ __html: html }}
        />
      )}
    </div>
  );
}
