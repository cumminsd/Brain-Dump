import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import {
  SourceCodeBlock,
  createShikiHighlighterAdapter,
  type SyntaxHighlighterPort,
  type SyntaxToken,
} from "./index";

afterEach(() => {
  cleanup();
});

describe("SourceCodeBlock — Instant Sync Fallback Tokens, Lazy Shiki Highlighting, Line Numbers, Copy & Edit", () => {
  const sampleGoCode = [
    "package main",
    "",
    'import "fmt"',
    "",
    "func main() {",
    '  fmt.Println("Brain Dump", 42) // greet',
    "}",
  ].join("\n");

  it("renders synchronous fallback tokens immediately on initial paint without flashing blank", () => {
    // Pending highlighter that never resolves yet — initial paint must already show full code & sync tokens
    const neverResolvingHighlighter: SyntaxHighlighterPort = {
      highlightTokens: () => new Promise<SyntaxToken[][]>(() => {}),
    };

    const { container } = render(
      <SourceCodeBlock
        code={sampleGoCode}
        language="go"
        highlighter={neverResolvingHighlighter}
      />,
    );

    expect(screen.getByTestId("source-code-language")).toHaveTextContent("go");
    expect(container.textContent).toContain("package main");
    expect(container.textContent).toContain('fmt.Println("Brain Dump", 42)');

    const keywordTokens = container.querySelectorAll('[data-token-type="keyword"]');
    const stringTokens = container.querySelectorAll('[data-token-type="string"]');
    const commentTokens = container.querySelectorAll('[data-token-type="comment"]');
    expect(keywordTokens.length).toBeGreaterThanOrEqual(3); // package, import, func
    expect(stringTokens.length).toBeGreaterThanOrEqual(2);
    expect(commentTokens.length).toBeGreaterThanOrEqual(1);
  });

  it("upgrades token styles asynchronously when lazy syntax highlighter resolves", async () => {
    let resolveHighlight!: (lines: SyntaxToken[][]) => void;
    const fakeShiki: SyntaxHighlighterPort = {
      highlightTokens: vi.fn(
        () =>
          new Promise<SyntaxToken[][]>((resolve) => {
            resolveHighlight = resolve;
          }),
      ),
    };

    const { container } = render(
      <SourceCodeBlock
        code="const answer = 42;"
        language="typescript"
        highlighter={fakeShiki}
      />,
    );

    expect(fakeShiki.highlightTokens).toHaveBeenCalledWith(
      "const answer = 42;",
      "typescript",
    );

    await act(async () => {
      resolveHighlight([
        [
          { content: "const", color: "#c678dd", type: "shiki" },
          { content: " answer = ", color: "#abb2bf", type: "shiki" },
          { content: "42", color: "#d19a66", type: "shiki" },
          { content: ";", color: "#abb2bf", type: "shiki" },
        ],
      ]);
    });

    await waitFor(() => {
      const coloredSpan = container.querySelector('[data-highlighter="shiki"]');
      expect(coloredSpan).not.toBeNull();
    });
  });

  it("loads real Shiki grammar lazily via createShikiHighlighterAdapter", async () => {
    const adapter = createShikiHighlighterAdapter();
    const lines = await adapter.highlightTokens("const x: number = 7;", "ts");
    expect(lines.length).toBe(1);
    expect(lines[0].map((t) => t.content).join("")).toBe("const x: number = 7;");
    expect(lines[0].some((t) => Boolean(t.color))).toBe(true);
  });

  it("renders optional line numbers, copies code, and invokes onEditSource callback", async () => {
    const onCopy = vi.fn().mockResolvedValue(undefined);
    const onEditSource = vi.fn();

    const { rerender } = render(
      <SourceCodeBlock
        code={"line one\nline two\nline three"}
        language="python"
        showLineNumbers={true}
        onCopy={onCopy}
        onEditSource={onEditSource}
        highlighter={{ highlightTokens: async () => [] }}
      />,
    );

    expect(screen.getAllByTestId("code-line-number")).toHaveLength(3);

    fireEvent.click(screen.getByRole("button", { name: /Copy code/i }));
    expect(onCopy).toHaveBeenCalledWith("line one\nline two\nline three");
    await waitFor(() => {
      expect(screen.getByRole("button", { name: /Copied/i })).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: /Edit Source/i }));
    expect(onEditSource).toHaveBeenCalledTimes(1);

    // Hides line numbers when showLineNumbers={false}
    rerender(
      <SourceCodeBlock
        code={"line one\nline two\nline three"}
        language="python"
        showLineNumbers={false}
        highlighter={{ highlightTokens: async () => [] }}
      />,
    );
    expect(screen.queryAllByTestId("code-line-number")).toHaveLength(0);
  });
});
