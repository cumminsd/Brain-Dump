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
 * HTML labels are enabled so Markdown strings, rich formatting, and modern flowchart shapes render.
 */
export function createMermaidAdapter(load: () => Promise<MermaidModule> = loadMermaid): MermaidAdapter {
  let mermaid: Promise<MermaidModule> | undefined;
  let initializedLight: boolean | undefined;

  const initForTheme = (m: MermaidModule, isLight: boolean) => {
    m.initialize({
      startOnLoad: false,
      theme: isLight ? "default" : "dark",
      ...(isLight
        ? {}
        : {
            themeVariables: {
              primaryBorderColor: "#c7d2fe",
              nodeBorder: "#c7d2fe",
              clusterBorder: "#94a3b8",
              lineColor: "#cbd5e1",
              actorBorder: "#c7d2fe",
              mainBkg: "#2b303b",
              strokeWidth: 1.5,
            },
            themeCSS: [
              ".node rect, .node circle, .node ellipse, .node polygon, .node path { stroke: #c7d2fe !important; stroke-width: 1.5px !important; }",
              ".cluster rect, .cluster polygon { stroke: #94a3b8 !important; stroke-width: 1.5px !important; }",
            ].join(" "),
          }),
      securityLevel: "strict",
      suppressErrorRendering: true,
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
      try {
        const { svg } = await m.render(id, definition);
        return { svg };
      } finally {
        if (typeof document !== "undefined") {
          // Mermaid can append a temporary render/error container (`d${id}`) directly to document.body.
          const stray = document.getElementById(`d${id}`);
          if (stray && stray.parentElement === document.body) {
            stray.remove();
          }
        }
      }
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
const URL_ATTRIBUTES = ["href", "xlink:href", "src"];

// Own instance so these hooks never affect other DOMPurify users.
const purify = DOMPurify(window);

purify.addHook("uponSanitizeAttribute", (_node, data) => {
  if (URL_ATTRIBUTES.includes(data.attrName) && !SAFE_HREF.test(data.attrValue.trim())) {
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
    USE_PROFILES: { svg: true, svgFilters: true, html: true },
    ADD_TAGS: ["use", "style", "foreignObject"], // same-document <use>, sanitized Mermaid <style>, and HTML labels
    FORBID_TAGS: ["script", "iframe", "object", "embed"],
    HTML_INTEGRATION_POINTS: { foreignobject: true },
  });
}
