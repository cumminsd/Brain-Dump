import { EditorSelection, EditorState, Text } from "@codemirror/state";
import type { EditorView } from "@codemirror/view";
import { describe, expect, it } from "vitest";
import {
  activeLineNumbers,
  fencedLineNumbers,
  inactiveViewportLines,
  isFenceLine,
  maskInlineCode,
} from "./markdownScan";

describe("markdownScan", () => {
  it("detects fence delimiter lines with up to 3 leading spaces", () => {
    expect(isFenceLine("```ts")).toBe(true);
    expect(isFenceLine("   ~~~python")).toBe(true);
    expect(isFenceLine("    ```ts")).toBe(false);
    expect(isFenceLine("plain text")).toBe(false);
  });

  it("collects 1-based fenced line numbers and caches per Text instance", () => {
    const doc = Text.of([
      "# Heading",
      "```ts",
      "const x = 1;",
      "```",
      "After fence",
      "~~~",
      "unclosed fence",
    ]);

    const first = fencedLineNumbers(doc);
    const second = fencedLineNumbers(doc);
    expect(first).toBe(second);
    expect([...first]).toEqual([2, 3, 4, 6, 7]);
  });

  it("collects active line numbers across multiple selection ranges", () => {
    const state = EditorState.create({
      doc: "line 1\nline 2\nline 3\nline 4\nline 5",
      extensions: [EditorState.allowMultipleSelections.of(true)],
      selection: EditorSelection.create([
        EditorSelection.range(0, 8), // lines 1-2
        EditorSelection.cursor(24), // line 4
      ]),
    });

    expect([...activeLineNumbers(state)]).toEqual([1, 2, 4]);
  });

  it("returns inactive non-fenced lines within the viewport", () => {
    const state = EditorState.create({
      doc: "# Title\nActive line\n```js\ncode()\n```\nVisible inactive\nOut of viewport",
      selection: EditorSelection.cursor(10), // line 2 ("Active line")
    });
    const viewportEnd = state.doc.line(6).to;
    const fakeView = {
      state,
      viewport: { from: 0, to: viewportEnd },
    } as unknown as EditorView;

    const lines = inactiveViewportLines(fakeView);
    expect(lines).toEqual([
      { number: 1, from: state.doc.line(1).from, text: "# Title" },
      { number: 6, from: state.doc.line(6).from, text: "Visible inactive" },
    ]);
  });

  it("masks inline code spans with equal-length placeholders", () => {
    const src = "See `**bold**` and ``a `b` c`` and `unclosed";
    const masked = maskInlineCode(src);
    expect(masked.length).toBe(src.length);
    expect(masked.startsWith("See ")).toBe(true);
    expect(masked).not.toContain("**bold**");
    expect(masked).toContain("and `unclosed");
    expect(masked.slice(4, 14)).toBe("\uE000".repeat(10));
  });
});
