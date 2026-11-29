import { EditorSelection, EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { describe, expect, it } from "vitest";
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

    // Move cursor onto Line 2 -> raw "# Project Alpha" immediately revealed!
    const line2Pos = view.state.doc.line(2).from + 2;
    view.dispatch({ selection: EditorSelection.cursor(line2Pos) });
    const updatedLinesAfterL2 = parent.querySelectorAll(".cm-line");
    expect(updatedLinesAfterL2[1].textContent).toBe("# Project Alpha");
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
});
