import { describe, expect, it } from "vitest";
import { parseD2Graph, renderD2Svg } from "./d2Renderer";

describe("d2Renderer", () => {
  it("parses direction, node labels, and directed/bidirectional/undirected edges", () => {
    const src = [
      "# System architecture",
      "direction: right",
      "client: Web Client",
      "api: API Server",
      "client -> api: HTTPS",
      "api <-> db: SQLite",
      "db -- cache",
    ].join("\n");

    const parsed = parseD2Graph(src);
    expect(parsed.rankdir).toBe("LR");
    expect(parsed.nodes.map((n) => [n.id, n.label])).toEqual([
      ["client", "Web Client"],
      ["api", "API Server"],
      ["db", "db"],
      ["cache", "cache"],
    ]);
    expect(parsed.edges).toEqual([
      { from: "client", to: "api", label: "HTTPS", directed: true, bidirectional: false },
      { from: "api", to: "db", label: "SQLite", directed: true, bidirectional: true },
      { from: "db", to: "cache", label: undefined, directed: false, bidirectional: false },
    ]);
  });

  it("renders a valid SVG without WASM or Web Workers", () => {
    const svg = renderD2Svg("a -> b: hello", true);
    expect(svg).toContain("<svg");
    expect(svg).toContain(">a<");
    expect(svg).toContain(">b<");
    expect(svg).toContain(">hello<");
  });

  it("throws on empty D2 input", () => {
    expect(() => renderD2Svg("   ", false)).toThrow(/Empty/i);
  });
});
