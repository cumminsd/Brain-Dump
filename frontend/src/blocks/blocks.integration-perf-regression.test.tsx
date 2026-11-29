import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import {
  FencedCodeBlock,
  MermaidBlock,
  WebBookmarkCard,
  createDefaultCodeBlockRegistry,
  parseJsonWithDiagnostics,
  tokenizeSourceSync,
} from "./index";

afterEach(() => {
  cleanup();
});

describe("Blocks Integration, Performance/Load & Regression Suite", () => {
  it("integration: renders mixed fenced blocks and web bookmark cards together in a single Note view", async () => {
    const registry = createDefaultCodeBlockRegistry({
      mermaidAdapter: {
        render: async (_id, def) => ({
          svg: `<svg data-testid="int-svg"><text>${def.length}</text></svg>`,
        }),
      },
      highlighter: {
        highlightTokens: async () => [],
      },
    });
    const onOpenExternalUrl = vi.fn();

    render(
      <div>
        <FencedCodeBlock
          registry={registry}
          language="go"
          code={'func Verify() error { return nil }'}
        />
        <FencedCodeBlock
          registry={registry}
          language="mermaid"
          code={"graph TD\n  A-->B"}
        />
        <FencedCodeBlock
          registry={registry}
          language="json"
          code={'{"status":"ok","items":[1,2,3]}'}
        />
        <FencedCodeBlock
          registry={registry}
          language="markdown"
          code={"### Embedded Note\n- =={purple}Idea spark=="}
        />
        <WebBookmarkCard
          url="https://example.com/spec"
          fallbackTitle="Architecture Spec"
          offline={true}
          onOpenExternalUrl={onOpenExternalUrl}
        />
      </div>,
    );

    expect(screen.getByTestId("source-code-language")).toHaveTextContent("go");
    expect(screen.getByTestId("json-status-badge")).toHaveTextContent("Valid JSON");
    expect(screen.getByText("Idea spark")).toHaveAttribute(
      "data-highlight-color",
      "purple",
    );
    expect(screen.getByText("Architecture Spec")).toBeInTheDocument();

    await waitFor(() => {
      expect(screen.getByTestId("int-svg")).toBeInTheDocument();
    });
  });

  it("performance & load: tokenizes 1,500 lines of source code and validates 1,000-key JSON under 150ms", () => {
    const largeSource = Array.from(
      { length: 1500 },
      (_, i) => `const item_${i} = "value_${i}"; // line ${i}`,
    ).join("\n");

    const t0 = performance.now();
    const tokenized = tokenizeSourceSync(largeSource, "typescript");
    const syncElapsed = performance.now() - t0;

    expect(tokenized).toHaveLength(1500);
    expect(syncElapsed).toBeLessThan(150);

    const largeObj: Record<string, unknown> = {};
    for (let i = 0; i < 1000; i++) {
      largeObj[`key_${i}`] = { index: i, active: i % 2 === 0, tags: ["a", "b"] };
    }
    const largeJson = JSON.stringify(largeObj);

    const t1 = performance.now();
    const parsed = parseJsonWithDiagnostics(largeJson);
    const jsonElapsed = performance.now() - t1;

    expect(parsed.valid).toBe(true);
    expect(jsonElapsed).toBeLessThan(150);

    // Load: resolve 500 mixed language lookups through CodeBlockRegistry rapidly
    const registry = createDefaultCodeBlockRegistry();
    const langs = ["go", "mermaid", "json", "markdown", "rust", "jsonc", "md", "ts"];
    const t2 = performance.now();
    for (let i = 0; i < 500; i++) {
      expect(registry.resolveRenderer(langs[i % langs.length])).toBeDefined();
    }
    expect(performance.now() - t2).toBeLessThan(50);
  });

  it("regression: sanitizes malicious script/event-handler payloads in Mermaid SVG output", async () => {
    const untrustedSvg =
      '<svg viewBox="0 0 100 50" onload="window.__pwned=true"><script>window.__pwned=true</script><g onclick="alert(1)"><text>Safe Node</text></g></svg>';

    const { container } = render(
      <MermaidBlock
        language="mermaid"
        code="graph TD; A-->B"
        adapter={{ render: async () => ({ svg: untrustedSvg }) }}
      />,
    );

    await waitFor(() => {
      expect(screen.getByText("Safe Node")).toBeInTheDocument();
    });

    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("[onload]")).toBeNull();
    expect(container.querySelector("[onclick]")).toBeNull();
  });

  it("regression: handles truncated EOF JSON, unicode keys, CRLF newlines, and javascript: links in EmbeddedMarkdown", () => {
    const eofJson = '{\n  "emoji": "🧠",\n  "unterminated": [1, 2';
    const result = parseJsonWithDiagnostics(eofJson);
    expect(result.valid).toBe(false);
    if (!result.valid) {
      expect(result.error.line).toBe(3);
      expect(result.error.offset).toBeGreaterThan(0);
    }

    const crlfTokens = tokenizeSourceSync("let a = 1;\r\nlet b = 2;", "js");
    expect(crlfTokens).toHaveLength(2);
    expect(crlfTokens[0].map((t) => t.content).join("")).not.toContain("\r");

    const registry = createDefaultCodeBlockRegistry();
    const { container } = render(
      <FencedCodeBlock
        registry={registry}
        language="markdown"
        code={'Click [evil](javascript:alert(1)) and ==unclosed highlight'}
      />,
    );

    // Unsafe javascript: markdown link must not render an executable href="javascript:..."
    expect(container.querySelector('a[href^="javascript:"]')).toBeNull();
    expect(container.textContent).toContain("==unclosed highlight");
  });
});
