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

  return {
    async render(id, definition) {
      if (!mermaid) {
        const loading = load().then((m) => {
          m.initialize({
            startOnLoad: false,
            securityLevel: "strict",
            htmlLabels: false,
            flowchart: { htmlLabels: false },
          });
          return m;
        });
        // A failed import must not poison the session: let the next render retry.
        loading.catch(() => {
          if (mermaid === loading) mermaid = undefined;
        });
        mermaid = loading;
      }
      const { svg } = await (await mermaid).render(id, definition);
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

/**
 * Defense in depth: strips active content from SVG even though Mermaid runs
 * in strict mode. Only http(s) and in-document (#) link targets survive.
 */
export function sanitizeSvg(svg: string): string {
  return purify.sanitize(svg, {
    USE_PROFILES: { svg: true, svgFilters: true },
    ADD_TAGS: ["use"], // same-document references only; the hooks above drop the rest
    FORBID_TAGS: ["foreignObject", "script", "iframe", "object", "embed", "style"],
  });
}
