import { describe, expect, it, vi } from "vitest";
import { createMermaidAdapter, sanitizeSvg } from "./mermaidAdapter";

describe("sanitizeSvg", () => {
  it("keeps ordinary diagram markup", () => {
    const out = sanitizeSvg('<svg viewBox="0 0 10 10"><g><rect width="5" height="5"></rect><text>A</text></g></svg>');
    expect(out).toContain("<rect");
    expect(out).toContain("<text>A</text>");
  });
  it("removes script, iframe, object, embed and event handlers", () => {
    const out = sanitizeSvg(
      '<svg onload="x()"><script>alert(1)</script><iframe src="https://e.x"></iframe><object data="a"></object><embed src="a"/><rect onclick="x()"/></svg>',
    );
    expect(out).not.toMatch(/script|iframe|object|embed|onload|onclick/i);
  });
  it("preserves safe <foreignObject> HTML labels while stripping dangerous tags and handlers inside them", () => {
    const out = sanitizeSvg(
      '<svg><foreignObject width="120" height="40"><div xmlns="http://www.w3.org/1999/xhtml"><span class="nodeLabel"><p><b>Bold</b><br/>Line 2</p></span><script>alert(1)</script><img src="javascript:alert(1)" onerror="x()"/></div></foreignObject></svg>',
    );
    expect(out).toContain("<foreignObject");
    expect(out).toContain("<b>Bold</b>");
    expect(out).toContain("Line 2");
    expect(out).not.toMatch(/script|onerror|javascript:/i);
  });
  it("strips external urls from <style> blocks while preserving safe CSS", () => {
    const out = sanitizeSvg("<svg><style>rect{fill:url(https://evil.example/x)}</style><rect/></svg>");
    expect(out).not.toMatch(/evil\.example/i);
    expect(out).toContain("fill:none");
  });
  it.each(["javascript:alert(1)", "data:text/html,<script>1</script>", "vbscript:msgbox(1)", "  JaVaScRiPt:alert(1)"])(
    "strips %s hrefs",
    (href) => {
      const out = sanitizeSvg(`<svg><a href="${href}"><text>x</text></a><a xlink:href="${href}"><text>y</text></a></svg>`);
      expect(out).not.toMatch(/href=/i);
    },
  );
  it("keeps http(s) and fragment hrefs", () => {
    const out = sanitizeSvg('<svg><a href="https://example.com"><text>x</text></a><a href="#node1"><text>y</text></a></svg>');
    expect(out).toContain('href="https://example.com"');
    expect(out).toContain('href="#node1"');
  });
  it("drops <use> pointing at external resources but keeps same-document references", () => {
    const external = sanitizeSvg('<svg><use href="https://evil.example/s.svg#a"></use><use xlink:href="data:image/svg+xml,<svg/>"></use></svg>');
    expect(external).not.toMatch(/<use/i);
    expect(sanitizeSvg('<svg><defs><g id="a"></g></defs><use href="#a"></use></svg>')).toContain("<use");
  });
});

describe("createMermaidAdapter", () => {
  const fakeMermaid = () => ({
    initialize: vi.fn(),
    render: vi.fn().mockResolvedValue({ svg: "<svg></svg>" }),
  });

  it("retries the lazy import after a transient load failure instead of caching the rejection", async () => {
    const mermaid = fakeMermaid();
    const load = vi.fn().mockRejectedValueOnce(new Error("chunk failed")).mockResolvedValue(mermaid);
    const adapter = createMermaidAdapter(load as never);
    await expect(adapter.render("a", "graph TD")).rejects.toThrow("chunk failed");
    await expect(adapter.render("a", "graph TD")).resolves.toEqual({ svg: "<svg></svg>" });
    expect(load).toHaveBeenCalledTimes(2);
  });

  it("initializes once in strict mode", async () => {
    const mermaid = fakeMermaid();
    const adapter = createMermaidAdapter((async () => mermaid) as never);
    await adapter.render("a", "graph TD");
    await adapter.render("b", "graph TD");
    expect(mermaid.initialize).toHaveBeenCalledTimes(1);
    expect(mermaid.initialize).toHaveBeenCalledWith(
      expect.objectContaining({
        securityLevel: "strict",
        suppressErrorRendering: true,
      }),
    );
  });

  it("cleans up stray Mermaid d<id> containers appended to document.body on render or error", async () => {
    const mermaid = {
      initialize: vi.fn(),
      render: vi.fn().mockImplementation(async (id: string) => {
        const stray = document.createElement("div");
        stray.id = `d${id}`;
        document.body.appendChild(stray);
        throw new Error("Syntax error in text");
      }),
    };
    const adapter = createMermaidAdapter((async () => mermaid) as never);
    await expect(adapter.render("mermaid123", "bad")).rejects.toThrow("Syntax error in text");
    expect(document.getElementById("dmermaid123")).toBeNull();
  });

  it("preserves safe Mermaid <style> rules while stripping @import and url()", async () => {
    const { sanitizeSvg } = await import("./mermaidAdapter");
    const dirty =
      '<svg><style>@import "https://evil.test/x.css"; .node rect { fill: #282c34; background: url(https://evil.test/a.png); }</style><rect class="node"/></svg>';
    const clean = sanitizeSvg(dirty);
    expect(clean).toContain("<style>");
    expect(clean).toContain("fill: #282c34");
    expect(clean).not.toContain("@import");
    expect(clean).not.toContain("evil.test");
  });

  it("switches between Mermaid dark (with high-contrast outlines) and default themes when data-theme changes", async () => {
    const mermaid = fakeMermaid();
    const adapter = createMermaidAdapter((async () => mermaid) as never);
    document.documentElement.dataset.theme = "dark";
    await adapter.render("a", "graph TD");
    expect(mermaid.initialize).toHaveBeenLastCalledWith(
      expect.objectContaining({
        theme: "dark",
        themeCSS: expect.stringContaining(".node polygon"),
        themeVariables: expect.objectContaining({
          nodeBorder: expect.any(String),
          clusterBorder: expect.any(String),
          lineColor: expect.any(String),
          strokeWidth: expect.any(Number),
        }),
      }),
    );

    document.documentElement.dataset.theme = "light";
    await adapter.render("b", "graph TD");
    expect(mermaid.initialize).toHaveBeenLastCalledWith(
      expect.objectContaining({ theme: "default" }),
    );
    delete document.documentElement.dataset.theme;
  });
});
