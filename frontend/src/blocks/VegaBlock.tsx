import { useEffect, useMemo, useRef, useState } from "react";
import type { CodeBlockRendererProps } from "./types";

export interface VegaEmbedHandle {
  finalize: () => void;
}

export type VegaEmbedFn = (
  el: HTMLElement,
  spec: Record<string, unknown>,
  opts: { renderer: "svg"; actions: false; mode?: "vega-lite" | "vega" },
) => Promise<VegaEmbedHandle>;

export interface VegaBlockProps extends CodeBlockRendererProps {
  embedFn?: VegaEmbedFn;
}

async function defaultVegaEmbed(
  el: HTMLElement,
  spec: Record<string, unknown>,
  opts: { renderer: "svg"; actions: false; mode?: "vega-lite" | "vega" },
): Promise<VegaEmbedHandle> {
  const [{ default: vegaEmbed }, { expressionInterpreter }] = await Promise.all([
    import("vega-embed"),
    import("vega-interpreter"),
  ]);
  const result = await vegaEmbed(el, spec as never, {
    ...opts,
    ast: true,
    expr: expressionInterpreter,
  } as never);
  return { finalize: () => result.finalize() };
}

const DARK_VEGA_CONFIG: Record<string, Record<string, string>> = {
  axis: {
    domainColor: "#4b5263",
    gridColor: "#2c313c",
    tickColor: "#4b5263",
    labelColor: "#d7dae0",
    titleColor: "#e6edf3",
  },
  legend: {
    labelColor: "#d7dae0",
    titleColor: "#e6edf3",
  },
  title: {
    color: "#e6edf3",
    subtitleColor: "#9da5b4",
  },
  header: {
    labelColor: "#d7dae0",
    titleColor: "#e6edf3",
  },
  view: {
    stroke: "#2c313c",
  },
};

function readIsDarkTheme(): boolean {
  if (typeof document === "undefined") return true;
  return document.documentElement?.dataset?.theme !== "light";
}

function withDarkThemeConfig(spec: Record<string, unknown>): Record<string, unknown> {
  const existingConfig =
    spec.config && typeof spec.config === "object" && !Array.isArray(spec.config)
      ? (spec.config as Record<string, unknown>)
      : {};
  const mergedConfig: Record<string, unknown> = { ...existingConfig };
  for (const [section, defaults] of Object.entries(DARK_VEGA_CONFIG)) {
    const existingSection =
      existingConfig[section] &&
      typeof existingConfig[section] === "object" &&
      !Array.isArray(existingConfig[section])
        ? (existingConfig[section] as Record<string, unknown>)
        : {};
    mergedConfig[section] = { ...defaults, ...existingSection };
  }
  return { ...spec, config: mergedConfig };
}

export function VegaBlock({ code, language, onEditSource, embedFn }: VegaBlockProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const [renderError, setRenderError] = useState<string | null>(null);
  const [isDark, setIsDark] = useState<boolean>(readIsDarkTheme);

  useEffect(() => {
    if (typeof document === "undefined" || typeof MutationObserver === "undefined") {
      return undefined;
    }
    const root = document.documentElement;
    const observer = new MutationObserver(() => {
      setIsDark(readIsDarkTheme());
    });
    observer.observe(root, { attributes: true, attributeFilter: ["data-theme"] });
    return () => observer.disconnect();
  }, []);

  const parsed = useMemo(() => {
    const trimmed = code.trim();
    if (!trimmed) {
      return { spec: null, error: "Empty chart specification." };
    }
    try {
      const obj = JSON.parse(trimmed) as unknown;
      if (!obj || typeof obj !== "object" || Array.isArray(obj)) {
        return { spec: null, error: "Invalid Vega spec JSON: expected an object." };
      }
      const baseSpec = obj as Record<string, unknown>;
      const withBg =
        baseSpec.background === undefined ? { ...baseSpec, background: "transparent" } : baseSpec;
      return {
        spec: isDark ? withDarkThemeConfig(withBg) : withBg,
        error: null,
      };
    } catch (err: unknown) {
      return {
        spec: null,
        error: `Invalid Vega spec JSON: ${err instanceof Error ? err.message : "parse error"}`,
      };
    }
  }, [code, isDark]);

  useEffect(() => {
    const el = containerRef.current;
    if (!el || !parsed.spec) {
      return undefined;
    }

    let cancelled = false;
    let handle: VegaEmbedHandle | null = null;
    setRenderError(null);

    const runEmbed = embedFn ?? defaultVegaEmbed;
    const mode = language === "vega" ? "vega" : "vega-lite";

    void runEmbed(el, parsed.spec, { renderer: "svg", actions: false, mode })
      .then((res) => {
        if (cancelled) {
          res.finalize();
          return;
        }
        handle = res;
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          setRenderError(err instanceof Error ? err.message : "Failed to render chart.");
        }
      });

    return () => {
      cancelled = true;
      handle?.finalize();
      el.innerHTML = "";
    };
  }, [embedFn, language, parsed.spec]);

  const error = parsed.error ?? renderError;

  return (
    <div
      className="bd-block bd-vega-block"
      data-testid="vega-block"
      onClick={onEditSource}
      title={onEditSource ? "Click to edit" : undefined}
      style={onEditSource ? { cursor: "pointer" } : undefined}
    >
      {error ? (
        <div className="bd-vega-error">{error}</div>
      ) : (
        <div ref={containerRef} className="bd-vega-chart" />
      )}
    </div>
  );
}
