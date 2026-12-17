import { EditorSelection, EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { describe, expect, it } from "vitest";
import {
  applyHighlightColor,
  highlightExtension,
  parseHighlightsInText,
  removeHighlight,
  removeHighlightCommand,
  setHighlightColorCommand,
  toggleHighlightCommand,
} from "./highlightExtension";

describe("highlightExtension — Colored & Obsidian Highlights", () => {
  it("parses all 5 named highlight colors and defaults plain ==text== to yellow while skipping code", () => {
    const doc = [
      "Start =={yellow}warn== and =={green}ok== plus =={red}blocker==",
      "Also =={blue}ref==, =={purple}idea==, and ==obsidian default==.",
      "Inline `=={red}not a highlight==` should be ignored.",
      "```md",
      "=={green}inside fenced block==",
      "```",
    ].join("\n");

    const spans = parseHighlightsInText(doc);
    expect(spans.map((s) => ({ color: s.color, text: s.text }))).toEqual([
      { color: "yellow", text: "warn" },
      { color: "green", text: "ok" },
      { color: "red", text: "blocker" },
      { color: "blue", text: "ref" },
      { color: "purple", text: "idea" },
      { color: "yellow", text: "obsidian default" },
    ]);
  });

  it("applyHighlightColor wraps plain text with lossless =={color}text== without HTML tags", () => {
    const doc = "Agreed on Go CDK blob storage today.";
    const from = doc.indexOf("Go CDK blob storage");
    const to = from + "Go CDK blob storage".length;

    const updated = applyHighlightColor(doc, from, to, "green");
    expect(updated).toBe("Agreed on =={green}Go CDK blob storage== today.");
    expect(updated).not.toContain("<mark");
    expect(updated).not.toContain("<span");
  });

  it("applyHighlightColor re-colors existing =={color}text== or ==text== without double-wrapping", () => {
    const doc1 = "Status: =={yellow}Pending review==.";
    // Selection covering full highlight
    const fullFrom = doc1.indexOf("=={yellow}");
    const fullTo = fullFrom + "=={yellow}Pending review==".length;
    expect(applyHighlightColor(doc1, fullFrom, fullTo, "purple")).toBe(
      "Status: =={purple}Pending review==.",
    );

    // Cursor inside existing Obsidian-style ==text==
    const doc2 = "Status: ==Pending review==.";
    const cursorInside = doc2.indexOf("Pending") + 3;
    expect(applyHighlightColor(doc2, cursorInside, cursorInside, "red")).toBe(
      "Status: =={red}Pending review==.",
    );
  });

  it("removeHighlight cleanly strips =={color}text== and ==text== wrappers", () => {
    const doc = "Keep =={blue}reference note== and ==legacy highlight== clean.";
    const firstPos = doc.indexOf("reference");
    const afterFirst = removeHighlight(doc, firstPos, firstPos);
    expect(afterFirst).toBe("Keep reference note and ==legacy highlight== clean.");

    const secondPos = afterFirst.indexOf("legacy");
    const afterSecond = removeHighlight(afterFirst, secondPos, secondPos + 6);
    expect(afterSecond).toBe("Keep reference note and legacy highlight clean.");
  });

  it("decorates highlights in CodeMirror 6 and supports Mod-Shift-h toggle command", () => {
    const parent = document.createElement("div");
    parent.style.color = "rgb(220, 223, 228)";
    const initialDoc = "Review =={green}approved spec== and plain target";
    const plainFrom = initialDoc.indexOf("plain target");
    const plainTo = plainFrom + "plain target".length;

    const view = new EditorView({
      state: EditorState.create({
        doc: initialDoc,
        selection: EditorSelection.range(plainFrom, plainTo),
        extensions: [highlightExtension()],
      }),
      parent,
    });

    const greenEl = parent.querySelector('[data-highlight-color="green"]');
    expect(greenEl).not.toBeNull();
    expect(greenEl?.textContent).toContain("approved spec");
    expect(getComputedStyle(greenEl as Element).color).toBe("rgb(26, 29, 35)");

    // Trigger toggleHighlightCommand (bound to Mod-Shift-h) on "plain target"
    const handled = toggleHighlightCommand(view);
    expect(handled).toBe(true);
    expect(view.state.doc.toString()).toBe(
      "Review =={green}approved spec== and =={yellow}plain target==",
    );

    // Triggering again while cursor/selection is inside removes the highlight
    const toggledOff = toggleHighlightCommand(view);
    expect(toggledOff).toBe(true);
    expect(view.state.doc.toString()).toBe(initialDoc);

    view.destroy();
  });

  it("forces dark readable text color on highlighted spans even inside light-colored theme elements", () => {
    const parent = document.createElement("div");
    document.body.appendChild(parent);
    const view = new EditorView({
      state: EditorState.create({
        doc: "==highlighted heading==",
        extensions: [
          EditorView.theme({
            ".cm-line": { color: "#ffffff" },
          }),
          highlightExtension(),
        ],
      }),
      parent,
    });

    const el = parent.querySelector(".cm-bd-highlight") as HTMLElement | null;
    expect(el).not.toBeNull();
    const styleTexts = Array.from(document.querySelectorAll("style"))
      .map((s) => s.textContent ?? "")
      .join("\n");
    expect(styleTexts).toMatch(/\.cm-bd-highlight[^}]*#1a1d23\s*!important/);

    view.destroy();
  });

  it("applies, recolors, and removes highlights across all ranges in a multi-selection", () => {
    const doc = "alpha beta gamma";
    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.create([
          EditorSelection.range(0, 5), // alpha
          EditorSelection.range(11, 16), // gamma
        ]),
        extensions: [EditorState.allowMultipleSelections.of(true), highlightExtension()],
      }),
    });

    expect(setHighlightColorCommand("yellow")(view)).toBe(true);
    expect(view.state.doc.toString()).toBe("=={yellow}alpha== beta =={yellow}gamma==");
    expect(view.state.selection.ranges).toHaveLength(2);

    expect(setHighlightColorCommand("blue")(view)).toBe(true);
    expect(view.state.doc.toString()).toBe("=={blue}alpha== beta =={blue}gamma==");

    expect(removeHighlightCommand(view)).toBe(true);
    expect(view.state.doc.toString()).toBe("alpha beta gamma");

    view.destroy();
  });

  it("parses, decorates, recolors, and removes multi-line highlights", () => {
    const doc = "Before ==line one\nline two== after";
    const spans = parseHighlightsInText(doc);
    expect(spans).toHaveLength(1);
    expect(spans[0].text).toBe("line one\nline two");
    expect(spans[0].color).toBe("yellow");

    const parent = document.createElement("div");
    document.body.appendChild(parent);
    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.range(doc.indexOf("line one"), doc.indexOf("line two") + 4),
        extensions: [highlightExtension()],
      }),
      parent,
    });

    expect(parent.querySelectorAll(".cm-bd-highlight").length).toBeGreaterThan(0);
    expect(setHighlightColorCommand("blue")(view)).toBe(true);
    expect(view.state.doc.toString()).toBe("Before =={blue}line one\nline two== after");

    expect(removeHighlightCommand(view)).toBe(true);
    expect(view.state.doc.toString()).toBe("Before line one\nline two after");

    view.destroy();
  });
});
