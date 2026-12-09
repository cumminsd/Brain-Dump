import { useEffect, useState } from "react";
import { renderD2Svg } from "./d2Renderer";
import { sanitizeSvg } from "./mermaidAdapter";
import type { CodeBlockRendererProps } from "./types";

export type D2RenderFn = (code: string, isDark: boolean) => Promise<string>;

export interface D2BlockProps extends CodeBlockRendererProps {
  renderD2?: D2RenderFn;
}

async function defaultRenderD2(code: string, isDark: boolean): Promise<string> {
  return renderD2Svg(code, isDark);
}

function readIsDarkTheme(): boolean {
  if (typeof document === "undefined") return true;
  return document.documentElement?.dataset?.theme !== "light";
}

export function D2Block({ code, onEditSource, renderD2 }: D2BlockProps) {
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
      setError("Empty D2 diagram block.");
      return undefined;
    }

    let cancelled = false;
    setError(null);
    const fn = renderD2 ?? defaultRenderD2;

    void fn(trimmed, isDark)
      .then((rawSvg) => {
        if (cancelled) return;
        setSvg(sanitizeSvg(rawSvg));
      })
      .catch((err: unknown) => {
        if (cancelled) return;
        setSvg("");
        setError(err instanceof Error ? err.message : String(err || "Failed to render D2 diagram."));
      });

    return () => {
      cancelled = true;
    };
  }, [code, isDark, renderD2]);

  return (
    <div
      className="bd-block bd-diagram-block bd-d2-block"
      data-testid="d2-block"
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
