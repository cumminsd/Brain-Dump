import { Prec, type ChangeSpec, type EditorState } from "@codemirror/state";
import {
  Decoration,
  EditorView,
  ViewPlugin,
  keymap,
  type Command,
  type DecorationSet,
  type ViewUpdate,
} from "@codemirror/view";
import {
  activeLineNumbers,
  fencedLineNumbers,
  isFenceLine,
  maskInlineCode,
} from "./markdownScan";

export const HIGHLIGHT_COLORS = ["yellow", "green", "red", "blue", "purple"] as const;
export type HighlightColor = (typeof HIGHLIGHT_COLORS)[number];

export const HIGHLIGHT_BACKGROUNDS: Record<HighlightColor, string> = {
  yellow: "#fff3a3",
  green: "#b8f0c4",
  red: "#ffc2c2",
  blue: "#bcdcff",
  purple: "#dcc6ff",
};

export interface HighlightSpan {
  /** Start of the opening marker (`==` or `=={color}`). */
  from: number;
  /** End of the closing `==`. */
  to: number;
  /** Start of the highlighted text. */
  contentFrom: number;
  /** End of the highlighted text. */
  contentTo: number;
  color: HighlightColor;
  /** False for Obsidian-style `==text==` (color defaulted to yellow). */
  explicitColor: boolean;
  text: string;
}

const HIGHLIGHT_PATTERN = new RegExp(
  `==(?:\\{(${HIGHLIGHT_COLORS.join("|")})\\})?(?!\\s)(.+?)(?<!\\s)==`,
  "g",
);

function parseLineHighlights(lineText: string, lineFrom: number): HighlightSpan[] {
  const spans: HighlightSpan[] = [];
  for (const m of maskInlineCode(lineText).matchAll(HIGHLIGHT_PATTERN)) {
    const color = (m[1] as HighlightColor | undefined) ?? "yellow";
    const from = lineFrom + m.index;
    const to = from + m[0].length;
    spans.push({
      from,
      to,
      contentFrom: to - 2 - m[2].length,
      contentTo: to - 2,
      color,
      explicitColor: m[1] !== undefined,
      text: m[2],
    });
  }
  return spans;
}

/** Parse all highlights in a Markdown string, skipping inline and fenced code. */
export function parseHighlightsInText(doc: string): HighlightSpan[] {
  const spans: HighlightSpan[] = [];
  let offset = 0;
  let inFence = false;
  for (const lineText of doc.split("\n")) {
    if (isFenceLine(lineText)) {
      inFence = !inFence;
    } else if (!inFence) {
      spans.push(...parseLineHighlights(lineText, offset));
    }
    offset += lineText.length + 1;
  }
  return spans;
}

function overlaps(span: HighlightSpan, from: number, to: number): boolean {
  return span.from <= to && from <= span.to;
}

/** Highlights on the selection's line that overlap `[from, to]`. */
export function highlightsAtSelection(
  state: EditorState,
  from: number,
  to: number,
): HighlightSpan[] {
  const first = state.doc.lineAt(from);
  const last = state.doc.lineAt(to);
  if (first.number !== last.number) return [];
  if (fencedLineNumbers(state.doc).has(first.number)) return [];
  return parseLineHighlights(first.text, first.from).filter((s) => overlaps(s, from, to));
}

function openMarker(color: HighlightColor): string {
  return `=={${color}}`;
}

/** Edits that color `[from, to]`: recolor overlapping highlights or wrap plain text. */
function planApply(
  spans: HighlightSpan[],
  from: number,
  to: number,
  color: HighlightColor,
): { from: number; to: number; insert: string }[] {
  const hit = spans.filter((s) => overlaps(s, from, to));
  if (hit.length > 0) {
    return hit.map((s) => ({ from: s.from, to: s.contentFrom, insert: openMarker(color) }));
  }
  if (from === to) return [];
  return [
    { from, to: from, insert: openMarker(color) },
    { from: to, to, insert: "==" },
  ];
}

function planRemove(
  spans: HighlightSpan[],
  from: number,
  to: number,
): { from: number; to: number; insert: string }[] {
  return spans
    .filter((s) => overlaps(s, from, to))
    .flatMap((s) => [
      { from: s.from, to: s.contentFrom, insert: "" },
      { from: s.contentTo, to: s.to, insert: "" },
    ]);
}

function applyEdits(doc: string, edits: { from: number; to: number; insert: string }[]): string {
  return [...edits]
    .sort((a, b) => b.from - a.from)
    .reduce((acc, e) => acc.slice(0, e.from) + e.insert + acc.slice(e.to), doc);
}

/** Wrap or recolor `[from, to]` as `=={color}text==`. Returns the new document. */
export function applyHighlightColor(
  doc: string,
  from: number,
  to: number,
  color: HighlightColor,
): string {
  return applyEdits(doc, planApply(parseHighlightsInText(doc), from, to, color));
}

/** Strip the markers of every highlight overlapping `[from, to]`. */
export function removeHighlight(doc: string, from: number, to: number): string {
  return applyEdits(doc, planRemove(parseHighlightsInText(doc), from, to));
}

function dispatchEdits(
  view: EditorView,
  edits: { from: number; to: number; insert: string }[],
): boolean {
  if (edits.length === 0) return false;
  const changes: ChangeSpec[] = edits;
  const spec = view.state.changes(changes);
  const { from, to } = view.state.selection.main;
  view.dispatch({
    changes: spec,
    // Keep the selection on the text, inside the markers.
    selection: { anchor: spec.mapPos(from, 1), head: spec.mapPos(to, -1) },
    userEvent: "input.highlight",
  });
  return true;
}

/** Wrap the selection, or recolor the highlight under it. */
export function setHighlightColorCommand(color: HighlightColor): Command {
  return (view) => {
    const { from, to } = view.state.selection.main;
    return dispatchEdits(view, planApply(highlightsAtSelection(view.state, from, to), from, to, color));
  };
}

/** Remove the highlight under the selection. */
export const removeHighlightCommand: Command = (view) => {
  const { from, to } = view.state.selection.main;
  return dispatchEdits(view, planRemove(highlightsAtSelection(view.state, from, to), from, to));
};

/** Mod-Shift-h: remove the highlight under the selection, else wrap it in yellow. */
export const toggleHighlightCommand: Command = (view) =>
  removeHighlightCommand(view) || setHighlightColorCommand("yellow")(view);

function buildDecorations(view: EditorView): DecorationSet {
  const { state, viewport } = view;
  const active = activeLineNumbers(state);
  const fenced = fencedLineNumbers(state.doc);
  const first = state.doc.lineAt(viewport.from).number;
  const last = state.doc.lineAt(viewport.to).number;
  const ranges = [];
  for (let n = first; n <= last; n++) {
    if (fenced.has(n)) continue;
    const line = state.doc.line(n);
    const isActive = active.has(n);
    for (const span of parseLineHighlights(line.text, line.from)) {
      const markerDeco = isActive ? Decoration.mark({ class: "cm-bd-marker" }) : Decoration.replace({});
      ranges.push(markerDeco.range(span.from, span.contentFrom));
      ranges.push(
        Decoration.mark({
          class: `cm-bd-highlight cm-bd-highlight-${span.color}`,
          attributes: { "data-highlight-color": span.color },
        }).range(span.contentFrom, span.contentTo),
      );
      ranges.push(markerDeco.range(span.contentTo, span.to));
    }
  }
  return Decoration.set(ranges, true);
}

const highlightPlugin = ViewPlugin.fromClass(
  class {
    decorations: DecorationSet;
    constructor(view: EditorView) {
      this.decorations = buildDecorations(view);
    }
    update(update: ViewUpdate) {
      if (update.docChanged || update.selectionSet || update.viewportChanged) {
        this.decorations = buildDecorations(update.view);
      }
    }
  },
  { decorations: (v) => v.decorations },
);

const highlightTheme = EditorView.baseTheme({
  ".cm-bd-highlight, .cm-bd-highlight *": { color: "#1a1d23 !important" },
  ".cm-bd-highlight": { borderRadius: "2px", padding: "0 2px" },
  ".cm-bd-highlight-yellow": { backgroundColor: HIGHLIGHT_BACKGROUNDS.yellow },
  ".cm-bd-highlight-green": { backgroundColor: HIGHLIGHT_BACKGROUNDS.green },
  ".cm-bd-highlight-red": { backgroundColor: HIGHLIGHT_BACKGROUNDS.red },
  ".cm-bd-highlight-blue": { backgroundColor: HIGHLIGHT_BACKGROUNDS.blue },
  ".cm-bd-highlight-purple": { backgroundColor: HIGHLIGHT_BACKGROUNDS.purple },
  ".cm-bd-marker": { opacity: "0.5" },
});

export function highlightExtension() {
  return [
    highlightPlugin,
    highlightTheme,
    Prec.high(keymap.of([{ key: "Mod-Shift-h", run: toggleHighlightCommand }])),
  ];
}
