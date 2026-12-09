import { describe, expect, it } from "vitest";
import { parseDotGraph, renderDotSvg } from "./dotRenderer";

describe("dotRenderer", () => {
  it("parses digraph rankdir, chained edges, and node/edge labels", () => {
    const src = [
      "digraph G {",
      "  rankdir=LR;",
      '  API [label="API Gateway"];',
      '  API -> Worker -> SQLite [label="sync"];',
      "}",
    ].join("\n");

    const parsed = parseDotGraph(src);
    expect(parsed.rankdir).toBe("LR");
    expect(parsed.nodes.map((n) => n.id)).toEqual(["API", "Worker", "SQLite"]);
    expect(parsed.nodes[0].label).toBe("API Gateway");
    expect(parsed.edges).toHaveLength(2);
    expect(parsed.edges[0]).toMatchObject({ from: "API", to: "Worker", directed: true, label: "sync" });
    expect(parsed.edges[1]).toMatchObject({ from: "Worker", to: "SQLite", directed: true, label: "sync" });
  });

  it("renders a valid SVG without eval or WASM", () => {
    const svg = renderDotSvg("digraph G { A -> B; }", true);
    expect(svg).toContain("<svg");
    expect(svg).toContain(">A<");
    expect(svg).toContain(">B<");
    expect(svg).not.toContain("<script");
  });

  it("throws on empty or invalid DOT input", () => {
    expect(() => renderDotSvg("   ", true)).toThrow(/Empty/i);
    expect(() => renderDotSvg("not a dot graph", true)).toThrow(/Invalid DOT/i);
  });
});
