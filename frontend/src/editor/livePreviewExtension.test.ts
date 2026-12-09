import { EditorSelection, EditorState, Text } from "@codemirror/state";
import { EditorView, lineNumbers } from "@codemirror/view";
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

    const hr = parent.querySelector(".cm-bd-hr");
    expect(hr).not.toBeNull();
    const style = getComputedStyle(hr as Element);
    expect(style.marginTop).toBe("3px");
    expect(style.marginBottom).toBe("3px");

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

  it("renders subscript (~text~, <sub>text</sub>) and superscript (^text^, <sup>text</sup>) without breaking strikethrough or inline code", () => {
    const parent = document.createElement("div");
    const doc = [
      "Active line",
      "Water is H~2~O, area is x^2^, ~~struck~~, <sub>a</sub>, <sup>b</sup>, and `c^d^`.",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [livePreviewExtension()],
      }),
      parent,
    });

    const line = parent.querySelectorAll(".cm-line")[1];
    expect(line.textContent).toBe("Water is H2O, area is x2, struck, a, b, and c^d^.");
    const subs = Array.from(line.querySelectorAll(".cm-bd-sub")).map((el) => el.textContent);
    const sups = Array.from(line.querySelectorAll(".cm-bd-sup")).map((el) => el.textContent);
    expect(subs).toEqual(["2", "a"]);
    expect(sups).toEqual(["2", "b"]);
    expect(line.querySelector(".cm-bd-strike")?.textContent).toBe("struck");

    // Moving cursor onto line 2 reveals raw Markdown
    view.dispatch({ selection: EditorSelection.cursor(view.state.doc.line(2).from) });
    expect(parent.querySelectorAll(".cm-line")[1].textContent).toBe(doc.split("\n")[1]);
    view.destroy();
  });

  it("renders extended cheat-sheet syntax: emojis, footnotes, heading IDs, and definition lists", () => {
    const parent = document.createElement("div");
    const doc = [
      "Active line",
      "### Custom Heading {#custom-id}",
      "Gone camping :tent: :joy: and `not :tent:`.",
      "Sentence with footnote[^1].",
      "[^1]: Footnote body.",
      "Term",
      ": Definition text",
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
    expect(lines[1].textContent).toBe("Custom Heading");
    expect(lines[2].textContent).toBe("Gone camping ⛺ 😂 and not :tent:.");
    expect(lines[3].querySelector(".cm-bd-footnote-ref")?.textContent).toBe("1");
    expect(lines[4].querySelector(".cm-bd-footnote-def")?.textContent).toBe("[^1]:");
    expect(lines[6].className).toContain("cm-bd-def-item");
    expect(lines[6].textContent).toBe("Definition text");

    view.destroy();
  });

  it("applies generous top spacing above headers except the first visible line", () => {
    const parent = document.createElement("div");
    const doc = ["# Top", "## Second", "### Third", "#### Fourth"].join("\n");
    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [livePreviewExtension()],
      }),
      parent,
    });

    const lines = parent.querySelectorAll(".cm-line");
    expect(getComputedStyle(lines[0]).paddingTop).toBe("0px");
    expect(getComputedStyle(lines[1]).paddingTop).toBe("30px");
    expect(getComputedStyle(lines[2]).paddingTop).toBe("24px");
    expect(getComputedStyle(lines[3]).paddingTop).toBe("18px");

    view.dispatch({ selection: EditorSelection.cursor(doc.length) });
    const updatedLines = parent.querySelectorAll(".cm-line");
    expect(getComputedStyle(updatedLines[0]).paddingTop).toBe("0px");
    view.destroy();
  });

  it("indents unordered and ordered lists across multiple nesting levels", () => {
    const parent = document.createElement("div");
    const doc = [
      "Cursor line",
      "- Level 0",
      "  - Level 1",
      "    - Level 2",
      "1. Ordered 0",
      "  1. Ordered 1",
      "\t1. Tab ordered 1",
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
    expect(lines[1].className).toContain("cm-bd-list-item");
    expect((lines[1] as HTMLElement).style.paddingLeft).toBe("18px");
    expect(lines[1].querySelector(".cm-bd-bullet")?.textContent).toBe("•");

    expect((lines[2] as HTMLElement).style.paddingLeft).toBe("40px");
    expect(lines[2].querySelector(".cm-bd-bullet")?.textContent).toBe("◦");

    expect((lines[3] as HTMLElement).style.paddingLeft).toBe("62px");
    expect(lines[3].querySelector(".cm-bd-bullet")?.textContent).toBe("▪");

    expect((lines[4] as HTMLElement).style.paddingLeft).toBe("18px");
    expect(lines[4].querySelector(".cm-bd-list-num")?.textContent).toBe("1.");

    expect((lines[5] as HTMLElement).style.paddingLeft).toBe("40px");
    expect(lines[5].querySelector(".cm-bd-list-num")?.textContent).toBe("1.");

    expect((lines[6] as HTMLElement).style.paddingLeft).toBe("40px");

    view.destroy();
  });

  it("adds top and bottom spacing around list blocks without spacing between consecutive items", () => {
    const parent = document.createElement("div");
    const doc = [
      "Intro paragraph",
      "- First item",
      "  - Middle item",
      "- Last item",
      "Outro paragraph",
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
    expect(lines[1].className).toContain("cm-bd-list-first");
    expect(lines[1].className).not.toContain("cm-bd-list-last");
    expect(getComputedStyle(lines[1]).paddingTop).toBe("10px");

    expect(lines[2].className).not.toContain("cm-bd-list-first");
    expect(lines[2].className).not.toContain("cm-bd-list-last");

    expect(lines[3].className).toContain("cm-bd-list-last");
    expect(lines[3].className).not.toContain("cm-bd-list-first");
    expect(getComputedStyle(lines[3]).paddingBottom).toBe("10px");

    // Moving cursor onto a list item keeps its indentation and list-boundary padding steady
    view.dispatch({ selection: EditorSelection.cursor(view.state.doc.line(2).from + 2) });
    const activeLines = parent.querySelectorAll(".cm-line");
    expect(activeLines[1].className).toContain("cm-bd-list-item");
    expect(activeLines[1].className).toContain("cm-bd-list-first");
    expect((activeLines[1] as HTMLElement).style.paddingLeft).toBe("18px");
    expect(activeLines[1].textContent).toBe("- First item");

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

  it("hides gutter line numbers for hidden lines of rendered fenced blocks", () => {
    const parent = document.createElement("div");
    const doc = ["Intro", "```math", "a = 1", "a =>", "```"].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [
          lineNumbers(),
          livePreviewExtension({
            shouldRenderFencedBlock: (lang) => lang === "math",
            renderFencedBlock: () => {
              const dom = document.createElement("div");
              dom.textContent = "1";
              return { dom };
            },
          }),
        ],
      }),
      parent,
    });

    expect(parent.querySelectorAll(".cm-gutterElement.cm-bd-gutter-hidden").length).toBe(3);
    const visibleNums = Array.from(
      parent.querySelectorAll(".cm-lineNumbers .cm-gutterElement:not(.cm-bd-gutter-hidden)"),
    )
      .map((el) => el.textContent?.trim())
      .filter((t) => Boolean(t));
    expect(visibleNums).toContain("2");
    expect(visibleNums).not.toContain("5");

    view.dispatch({ selection: EditorSelection.cursor(view.state.doc.line(2).from) });
    expect(parent.querySelectorAll(".cm-gutterElement.cm-bd-gutter-hidden").length).toBe(0);

    view.destroy();
  });

  it("renders a help button next to copy on code blocks and opens a help popover", () => {
    const parent = document.createElement("div");
    const doc = ["```go", "package main", "```"].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(doc.length),
        extensions: [livePreviewExtension()],
      }),
      parent,
    });

    const helpBtn = parent.querySelector(".cm-bd-code-help") as HTMLButtonElement | null;
    expect(helpBtn).not.toBeNull();
    helpBtn!.click();

    const dialog = document.body.querySelector('[role="dialog"][aria-label="Code block help"]');
    expect(dialog).not.toBeNull();
    expect(dialog!.textContent).toContain("javascript");

    const closeBtn = dialog!.querySelector('button[aria-label="Close help"]') as HTMLButtonElement;
    closeBtn.click();
    expect(document.body.querySelector('[role="dialog"][aria-label="Code block help"]')).toBeNull();

    view.destroy();
  });

  it("opens Docs link in help popover via onOpenExternalUrl", () => {
    const parent = document.createElement("div");
    const onOpenExternalUrl = vi.fn();
    const doc = ["```vega-lite", "{}", "```"].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(doc.length),
        extensions: [livePreviewExtension({ onOpenExternalUrl })],
      }),
      parent,
    });

    const helpBtn = parent.querySelector(".cm-bd-code-help") as HTMLButtonElement | null;
    expect(helpBtn).not.toBeNull();
    helpBtn!.click();

    const dialog = document.body.querySelector('[role="dialog"][aria-label="Code block help"]');
    expect(dialog).not.toBeNull();
    const docsLink = dialog!.querySelector(".cm-bd-code-help-link") as HTMLElement | null;
    expect(docsLink).not.toBeNull();
    docsLink!.click();

    expect(onOpenExternalUrl).toHaveBeenCalledWith("https://vega.github.io/vega-lite/docs/");

    dialog!.remove();
    view.destroy();
  });

  it("places cursor at the bottom line when entering a rendered code block from below", () => {
    const parent = document.createElement("div");
    const doc = ["```math", "a = 1", "a =>", "```", "Below"].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(doc.length),
        extensions: [
          livePreviewExtension({
            shouldRenderFencedBlock: (lang) => lang === "math",
            renderFencedBlock: () => {
              const dom = document.createElement("div");
              dom.textContent = "1";
              return { dom };
            },
          }),
        ],
      }),
      parent,
    });

    // Simulate ArrowUp landing inside the rendered block (e.g. on openLine) from below
    view.dispatch({
      selection: EditorSelection.cursor(view.state.doc.line(1).from),
      userEvent: "select",
    });

    expect(view.state.selection.main.head).toBe(view.state.doc.line(4).from);
    view.destroy();
  });

  it("renders headings, bullets, and numbered lists inside blockquotes", () => {
    const parent = document.createElement("div");
    const doc = ["> ### Quoted Heading", "> - Quoted bullet", "> 1. Quoted item", "Active"].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(doc.length),
        extensions: [livePreviewExtension()],
      }),
      parent,
    });

    const lines = parent.querySelectorAll(".cm-line");
    expect(lines[0].className).toContain("cm-bd-blockquote");
    expect(lines[0].className).toContain("cm-bd-h3");
    expect(lines[1].className).toContain("cm-bd-blockquote");
    expect(lines[1].querySelector(".cm-bd-bullet")).not.toBeNull();
    expect(lines[2].className).toContain("cm-bd-blockquote");
    expect(lines[2].querySelector(".cm-bd-list-num")).not.toBeNull();

    view.destroy();
  });
});
