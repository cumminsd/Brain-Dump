import { EditorSelection, EditorState, Text } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { describe, expect, it, vi } from "vitest";
import { highlightExtension } from "./highlightExtension";
import { livePreviewExtension } from "./livePreviewExtension";

describe("livePreviewExtension — Lossless Plain-Text Live Preview", () => {
  it("hides raw Markdown markers on inactive lines and reveals raw syntax immediately when cursor enters the line", () => {
    const parent = document.createElement("div");
    const doc = [
      "Cursor starts on line 1",
      "# Project Alpha",
      "Use **bold** and *italic* and `code` with =={green}highlight==.",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0), // Line 1 active; lines 2 & 3 inactive
        extensions: [highlightExtension(), livePreviewExtension()],
      }),
      parent,
    });

    // Underlying buffer is 100% byte-for-byte plain Markdown
    expect(view.state.doc.toString()).toBe(doc);

    const lines = parent.querySelectorAll(".cm-line");
    expect(lines.length).toBe(3);

    // Line 2 ("# Project Alpha") is inactive: "#" marker is hidden, heading class applied
    expect(lines[1].textContent).toBe("Project Alpha");
    expect(lines[1].className).toContain("cm-bd-h1");

    // Line 3 is inactive: **, *, `, =={green}, == markers are hidden
    expect(lines[2].textContent).toBe("Use bold and italic and code with highlight.");
    expect(lines[2].querySelector(".cm-bd-bold")?.textContent).toBe("bold");
    expect(lines[2].querySelector(".cm-bd-italic")?.textContent).toBe("italic");
    expect(lines[2].querySelector(".cm-bd-inline-code")?.textContent).toBe("code");

    // Move cursor onto Line 2 -> raw "# Project Alpha" immediately revealed, while heading styling remains!
    const line2Pos = view.state.doc.line(2).from + 2;
    view.dispatch({ selection: EditorSelection.cursor(line2Pos) });
    const updatedLinesAfterL2 = parent.querySelectorAll(".cm-line");
    expect(updatedLinesAfterL2[1].textContent).toBe("# Project Alpha");
    expect(updatedLinesAfterL2[1].className).toContain("cm-bd-h1");
    // Line 3 is still inactive
    expect(updatedLinesAfterL2[2].textContent).toBe(
      "Use bold and italic and code with highlight.",
    );

    // Move cursor onto Line 3 -> raw Markdown markers immediately revealed!
    const line3Pos = view.state.doc.line(3).from + 5;
    view.dispatch({ selection: EditorSelection.cursor(line3Pos) });
    const updatedLinesAfterL3 = parent.querySelectorAll(".cm-line");
    expect(updatedLinesAfterL3[2].textContent).toBe(
      "Use **bold** and *italic* and `code` with =={green}highlight==.",
    );
    // Line 2 is now inactive again -> "#" hidden again
    expect(updatedLinesAfterL3[1].textContent).toBe("Project Alpha");

    // Underlying buffer never mutated
    expect(view.state.doc.toString()).toBe(doc);
    view.destroy();
  });

  it("never strips Markdown characters inside fenced code blocks even when cursor is on another line", () => {
    const parent = document.createElement("div");
    const doc = [
      "Active line 1",
      "```python",
      "# comment with **stars** and =={red}not highlight==",
      "```",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [highlightExtension(), livePreviewExtension()],
      }),
      parent,
    });

    const lines = parent.querySelectorAll(".cm-line");
    expect(lines[2].textContent).toBe(
      "# comment with **stars** and =={red}not highlight==",
    );
    view.destroy();
  });

  it("renders --- as a horizontal rule widget on inactive lines and reveals --- when active", () => {
    const parent = document.createElement("div");
    const doc = ["Top", "---", "## Events"].join("\n");
    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [livePreviewExtension()],
      }),
      parent,
    });

    expect(parent.querySelector(".cm-bd-hr")).not.toBeNull();

    const hrPos = view.state.doc.line(2).from;
    view.dispatch({ selection: EditorSelection.cursor(hrPos) });
    expect(parent.querySelector(".cm-bd-hr")).toBeNull();
    expect(parent.querySelectorAll(".cm-line")[1].textContent).toBe("---");
    view.destroy();
  });

  it("renders bold+italic, strikethrough, blockquotes, and lists on inactive lines", () => {
    const parent = document.createElement("div");
    const doc = [
      "Active line",
      "***both*** and ~~struck~~",
      "> Quoted thought",
      "- Bullet item",
      "1. Numbered item",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [livePreviewExtension()],
      }),
      parent,
    });

    const lines = parent.querySelectorAll(".cm-line");
    expect(lines[1].textContent).toBe("both and struck");
    expect(lines[1].querySelector(".cm-bd-bold-italic")?.textContent).toBe("both");
    expect(lines[1].querySelector(".cm-bd-strike")?.textContent).toBe("struck");

    expect(lines[2].className).toContain("cm-bd-blockquote");
    expect(lines[2].textContent).toBe("Quoted thought");

    expect(lines[3].querySelector(".cm-bd-bullet")?.textContent).toBe("•");
    expect(lines[4].querySelector(".cm-bd-list-num")?.textContent).toBe("1.");

    view.destroy();
  });

  it("renders fenced code blocks inline with language badge and syntax highlighting", () => {
    const parent = document.createElement("div");
    const doc = ["Intro", "```go", 'package main', 'func main() { return }', "```"].join("\n");
    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [livePreviewExtension()],
      }),
      parent,
    });

    const lines = parent.querySelectorAll(".cm-line");
    expect(lines[1].className).toContain("cm-bd-codeblock-open");
    expect(lines[1].querySelector(".cm-bd-code-lang")?.textContent).toBe("go");
    const copyBtn = lines[1].querySelector(".cm-bd-code-copy") as HTMLButtonElement | null;
    expect(copyBtn).not.toBeNull();
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText } });
    copyBtn!.click();
    expect(writeText).toHaveBeenCalledWith("package main\nfunc main() { return }");
    expect(lines[2].className).toContain("cm-bd-codeblock-line");
    expect(lines[2].querySelector(".cm-bd-token-keyword")?.textContent).toBe("package");
    expect(lines[3].querySelector(".cm-bd-token-keyword")?.textContent).toBe("func");
    expect(lines[4].className).toContain("cm-bd-codeblock-close");

    view.destroy();
  });

  it("upgrades fenced code blocks with async Shiki tokens while keeping lines natively editable", async () => {
    const parent = document.createElement("div");
    const doc = ["Intro", "```python", "def greet(name):", "    return name", "```"].join("\n");
    const highlightTokens = vi.fn().mockResolvedValue([
      [
        { content: "def", type: "shiki", color: "#c678dd" },
        { content: " ", type: "shiki", color: "#abb2bf" },
        { content: "greet", type: "shiki", color: "#61afef" },
        { content: "(name):", type: "shiki", color: "#abb2bf" },
      ],
      [
        { content: "    ", type: "shiki", color: "#abb2bf" },
        { content: "return", type: "shiki", color: "#c678dd" },
        { content: " name", type: "shiki", color: "#abb2bf" },
      ],
    ]);

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [livePreviewExtension({ highlighter: { highlightTokens } })],
      }),
      parent,
    });

    expect(highlightTokens).toHaveBeenCalledWith("def greet(name):\n    return name", "python");

    await vi.waitFor(() => {
      const colored = parent.querySelectorAll(".cm-bd-codeblock-line [style*='color']");
      expect(colored.length).toBeGreaterThan(0);
    });

    const lines = parent.querySelectorAll(".cm-line");
    const defSpan = Array.from(lines[2].querySelectorAll("span")).find((s) => s.textContent === "def");
    expect(defSpan?.getAttribute("style")).toContain("color: rgb(198, 120, 221)");

    // Moving cursor inside the block keeps it natively editable AND Shiki-highlighted
    view.dispatch({ selection: EditorSelection.cursor(view.state.doc.line(3).from) });
    const defSpanAfterCursor = Array.from(
      parent.querySelectorAll(".cm-line")[2].querySelectorAll("span"),
    ).find((s) => s.textContent === "def");
    expect(defSpanAfterCursor?.getAttribute("style")).toContain("color: rgb(198, 120, 221)");

    view.destroy();
  });

  it("caches fenced code block ranges in a StateField so cursor-only movements do not scan all lines", () => {
    const parent = document.createElement("div");
    const lines = [
      "Top line",
      "```mermaid",
      "graph TD",
      "  A --> B",
      "```",
      ...Array.from({ length: 120 }, (_, i) => `Paragraph line ${i + 1}`),
    ];
    const view = new EditorView({
      state: EditorState.create({
        doc: lines.join("\n"),
        selection: EditorSelection.cursor(0),
        extensions: [
          livePreviewExtension({
            shouldRenderFencedBlock: (lang) => lang === "mermaid",
            renderFencedBlock: () => {
              const dom = document.createElement("div");
              dom.textContent = "Mermaid preview";
              return { dom };
            },
          }),
        ],
      }),
      parent,
    });

    const lineSpy = vi.spyOn(Text.prototype, "line");
    // Move cursor on line 1 (non-doc-changing transaction)
    view.dispatch({ selection: EditorSelection.cursor(3) });
    // With 125 lines, a full O(lines) fence scan in transactionFilter + decorateFencedCodeBlocks
    // would call doc.line() 250+ times. Cached StateField + viewport-only decoration should be much smaller.
    expect(lineSpy.mock.calls.length).toBeLessThan(60);

    lineSpy.mockRestore();
    view.destroy();
  });
});
