import { indentWithTab } from "@codemirror/commands";
import { indentUnit } from "@codemirror/language";
import { EditorSelection, EditorState } from "@codemirror/state";
import { EditorView, keymap } from "@codemirror/view";
import { fireEvent } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import {
  computeOrderedListRenumberChanges,
  orderedListRenumberExtension,
  skipOrderedListRenumber,
} from "./orderedListRenumber";

describe("orderedListRenumber", () => {
  it("renumbers top-level and nested ordered lists while ignoring fenced code blocks", () => {
    const doc = [
      "1. First",
      "  3. Sub A",
      "  9. Sub B",
      "    5. Deep",
      "  - Unordered sub-note",
      "4. Second",
      "",
      "3. New list",
      "```md",
      "1. Code",
      "9. Unchanged",
      "```",
    ].join("\n");

    const state = EditorState.create({ doc });
    const changes = computeOrderedListRenumberChanges(state.doc);
    const nextDoc = state.update({ changes }).state.doc.toString();

    expect(nextDoc).toBe(
      [
        "1. First",
        "  1. Sub A",
        "  2. Sub B",
        "    1. Deep",
        "  - Unordered sub-note",
        "2. Second",
        "",
        "1. New list",
        "```md",
        "1. Code",
        "9. Unchanged",
        "```",
      ].join("\n"),
    );
  });

  it("automatically renumbers on Tab, Shift-Tab, and item deletion, while respecting skip annotation", () => {
    const parent = document.createElement("div");
    const view = new EditorView({
      state: EditorState.create({
        doc: "1. First\n2. Second\n3. Third",
        selection: EditorSelection.cursor("1. First\n2. Second".length),
        extensions: [
          indentUnit.of("  "),
          keymap.of([indentWithTab]),
          orderedListRenumberExtension(),
        ],
      }),
      parent,
    });

    // Indent "2. Second" -> becomes "  1. Second" and "3. Third" becomes "2. Third"
    fireEvent.keyDown(view.contentDOM, { key: "Tab", code: "Tab", keyCode: 9 });
    expect(view.state.doc.toString()).toBe("1. First\n  1. Second\n2. Third");

    // Outdent "  1. Second" -> becomes "2. Second" and "2. Third" becomes "3. Third"
    fireEvent.keyDown(view.contentDOM, { key: "Tab", code: "Tab", keyCode: 9, shiftKey: true });
    expect(view.state.doc.toString()).toBe("1. First\n2. Second\n3. Third");

    // Delete "2. Second\n" -> "3. Third" becomes "2. Third"
    view.dispatch({
      changes: { from: "1. First\n".length, to: "1. First\n2. Second\n".length, insert: "" },
      userEvent: "delete.backward",
    });
    expect(view.state.doc.toString()).toBe("1. First\n2. Third");

    // External sync with skipOrderedListRenumber does not rewrite
    view.dispatch({
      changes: { from: 0, to: view.state.doc.length, insert: "1. A\n5. B" },
      annotations: skipOrderedListRenumber.of(true),
    });
    expect(view.state.doc.toString()).toBe("1. A\n5. B");

    view.destroy();
  });
});
