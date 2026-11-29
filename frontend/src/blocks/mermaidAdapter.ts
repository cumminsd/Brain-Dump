export interface MermaidRenderResult {
  svg: string;
}

/** Port for turning a Mermaid definition into SVG markup. */
export interface MermaidAdapter {
  render(id: string, definition: string): Promise<MermaidRenderResult>;
}

/** Real Mermaid renderer. Mermaid loads lazily on first use, in strict security mode. */
export function createMermaidAdapter(): MermaidAdapter {
  let mermaid: Promise<typeof import("mermaid").default> | undefined;

  return {
    async render(id, definition) {
      mermaid ??= import("mermaid").then(({ default: m }) => {
        m.initialize({ startOnLoad: false, securityLevel: "strict" });
        return m;
      });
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

const FORBIDDEN_TAGS = "script, iframe, object, embed";

/**
 * Defense in depth: strips active content from SVG even though Mermaid runs
 * in strict mode. Parsing through an inert <template> never executes anything.
 */
export function sanitizeSvg(svg: string): string {
  const template = document.createElement("template");
  template.innerHTML = svg;

  template.content.querySelectorAll(FORBIDDEN_TAGS).forEach((el) => el.remove());
  template.content.querySelectorAll("*").forEach((el) => {
    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toLowerCase();
      const isHandler = name.startsWith("on");
      const isScriptUrl =
        (name === "href" || name === "xlink:href") &&
        /^\s*javascript:/i.test(attr.value);
      if (isHandler || isScriptUrl) el.removeAttribute(attr.name);
    }
  });
  return template.innerHTML;
}
