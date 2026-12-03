import DOMPurify from "dompurify";

export interface MermaidRenderResult {
  svg: string;
}

/** Port for turning a Mermaid definition into SVG markup. */
export interface MermaidAdapter {
  render(id: string, definition: string): Promise<MermaidRenderResult>;
}

type MermaidModule = (typeof import("mermaid"))["default"];

const loadMermaid = (): Promise<MermaidModule> => import("mermaid").then((m) => m.default);

/**
 * Real Mermaid renderer. Mermaid loads lazily on first use, in strict security mode.
 * HTML labels are off because `sanitizeSvg` forbids <foreignObject>, which HTML labels need.
 */
export function createMermaidAdapter(load: () => Promise<MermaidModule> = loadMermaid): MermaidAdapter {
  let mermaid: Promise<MermaidModule> | undefined;
  let initializedLight: boolean | undefined;

  const initForTheme = (m: MermaidModule, isLight: boolean) => {
    m.initialize({
      startOnLoad: false,
      theme: "base",
      themeVariables: isLight
        ? {
            darkMode: false,
            background: "#ffffff",
            primaryColor: "#e2e8f0",
            primaryTextColor: "#0f172a",
            primaryBorderColor: "#64748b",
            secondaryColor: "#f1f5f9",
            secondaryTextColor: "#0f172a",
            tertiaryColor: "#e2e8f0",
            tertiaryTextColor: "#0f172a",
            lineColor: "#334155",
            textColor: "#0f172a",
            nodeTextColor: "#0f172a",
            edgeLabelBackground: "#ffffff",
          }
        : {
            darkMode: true,
            background: "#1e2127",
            primaryColor: "#d1d5db",
            primaryTextColor: "#111827",
            primaryBorderColor: "#9ca3af",
            secondaryColor: "#e5e7eb",
            secondaryTextColor: "#111827",
            tertiaryColor: "#374151",
            tertiaryTextColor: "#f3f4f6",
            lineColor: "#cbd5e1",
            textColor: "#f3f4f6",
            nodeTextColor: "#111827",
            edgeLabelBackground: "#282c34",
          },
      themeCSS: isLight
        ? ".edgeLabel, .edgeLabel text, .edgeLabel tspan, .edgeLabel span, .edgeLabel p { fill: #0f172a !important; color: #0f172a !important; }"
        : ".edgeLabel, .edgeLabel text, .edgeLabel tspan, .edgeLabel span, .edgeLabel p { fill: #f3f4f6 !important; color: #f3f4f6 !important; }",
      securityLevel: "strict",
      htmlLabels: false,
      flowchart: { htmlLabels: false },
    });
    initializedLight = isLight;
  };

  return {
    async render(id, definition) {
      const isLight =
        typeof document !== "undefined" && document.documentElement?.dataset?.theme === "light";
      if (!mermaid) {
        const loading = load().then((m) => {
          initForTheme(m, isLight);
          return m;
        });
        // A failed import must not poison the session: let the next render retry.
        loading.catch(() => {
          if (mermaid === loading) mermaid = undefined;
        });
        mermaid = loading;
      }
      const m = await mermaid;
      if (initializedLight !== isLight) {
        initForTheme(m, isLight);
      }
      const { svg } = await m.render(id, definition);
      return { svg };
    },
  };
}

let sharedAdapter: MermaidAdapter | undefined;

export function getDefaultMermaidAdapter(): MermaidAdapter {
  sharedAdapter ??= createMermaidAdapter();
  return sharedAdapter;
}

const SAFE_HREF = /^(https?:|#)/i;
const HREF_ATTRIBUTES = ["href", "xlink:href"];

// Own instance so these hooks never affect other DOMPurify users.
const purify = DOMPurify(window);

purify.addHook("uponSanitizeAttribute", (_node, data) => {
  if (HREF_ATTRIBUTES.includes(data.attrName) && !SAFE_HREF.test(data.attrValue.trim())) {
    data.keepAttr = false;
  }
});

// A <use> without a same-document reference would load an external resource.
purify.addHook("afterSanitizeAttributes", (node) => {
  if (node.nodeName.toLowerCase() === "use" && !HREF_ATTRIBUTES.some((a) => node.getAttribute(a)?.startsWith("#"))) {
    node.remove();
  }
});

// Allow Mermaid's inline <style> rules while stripping external/active CSS constructs.
purify.addHook("afterSanitizeElements", (node) => {
  if (node.nodeName.toLowerCase() === "style" && node.textContent) {
    node.textContent = node.textContent
      .replace(/@import\b[^;]*;?/gi, "")
      .replace(/url\s*\([^)]*\)/gi, "none")
      .replace(/expression\s*\([^)]*\)/gi, "none");
  }
});

/**
 * Defense in depth: strips active content from SVG even though Mermaid runs
 * in strict mode. Only http(s) and in-document (#) link targets survive.
 */
export function sanitizeSvg(svg: string): string {
  return purify.sanitize(svg, {
    USE_PROFILES: { svg: true, svgFilters: true },
    ADD_TAGS: ["use", "style"], // same-document <use> + sanitized Mermaid <style>
    FORBID_TAGS: ["foreignObject", "script", "iframe", "object", "embed"],
  });
}
