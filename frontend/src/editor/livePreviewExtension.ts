import { Decoration, EditorView, ViewPlugin, type DecorationSet, type ViewUpdate } from "@codemirror/view";
import type { Range } from "@codemirror/state";
import { inactiveViewportLines, maskInlineCode } from "./markdownScan";

const HEADING = /^(#{1,6})[ \t]+/;
const BOLD = /(\*\*|__)(?!\s)(.+?)(?<!\s)\1/g;
const ITALIC = /(?<![\w*_\uE000])([*_])(?![\s*_])([^*_\n]+?)(?<![\s*_])\1(?![\w*_])/g;
const INLINE_CODE = /(`+)(?!`)([\s\S]*?[^`])\1(?!`)/g;

const hidden = Decoration.replace({});

/** Hide the delimiters of `[from, to)` and style the content between them. */
function wrapped(
  out: Range<Decoration>[],
  from: number,
  to: number,
  markerLength: number,
  className: string,
): void {
  out.push(hidden.range(from, from + markerLength));
  out.push(Decoration.mark({ class: className }).range(from + markerLength, to - markerLength));
  out.push(hidden.range(to - markerLength, to));
}

function decorateLine(text: string, lineFrom: number, out: Range<Decoration>[]): void {
  const heading = HEADING.exec(text);
  if (heading) {
    out.push(Decoration.line({ class: `cm-bd-h${heading[1].length}` }).range(lineFrom));
    out.push(hidden.range(lineFrom, lineFrom + heading[0].length));
  }

  for (const m of text.matchAll(INLINE_CODE)) {
    wrapped(out, lineFrom + m.index, lineFrom + m.index + m[0].length, m[1].length, "cm-bd-inline-code");
  }

  // Bold first; its markers are masked so italic never consumes them.
  let masked = maskInlineCode(text);
  for (const m of masked.matchAll(BOLD)) {
    wrapped(out, lineFrom + m.index, lineFrom + m.index + m[0].length, 2, "cm-bd-bold");
  }
  masked = masked.replace(BOLD, (m) => "\uE000\uE000" + m.slice(2, -2) + "\uE000\uE000");
  for (const m of masked.matchAll(ITALIC)) {
    wrapped(out, lineFrom + m.index, lineFrom + m.index + m[0].length, 1, "cm-bd-italic");
  }
}

function buildDecorations(view: EditorView): DecorationSet {
  const out: Range<Decoration>[] = [];
  for (const line of inactiveViewportLines(view)) {
    decorateLine(line.text, line.from, out);
  }
  return Decoration.set(out, true);
}

const livePreviewPlugin = ViewPlugin.fromClass(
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

const livePreviewTheme = EditorView.baseTheme({
  ".cm-bd-h1": { fontSize: "1.8em", fontWeight: "700" },
  ".cm-bd-h2": { fontSize: "1.5em", fontWeight: "700" },
  ".cm-bd-h3": { fontSize: "1.25em", fontWeight: "600" },
  ".cm-bd-h4, .cm-bd-h5, .cm-bd-h6": { fontSize: "1.1em", fontWeight: "600" },
  ".cm-bd-bold": { fontWeight: "700" },
  ".cm-bd-italic": { fontStyle: "italic" },
  ".cm-bd-inline-code": {
    fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
    backgroundColor: "rgba(127, 127, 127, 0.18)",
    borderRadius: "3px",
    padding: "0 3px",
  },
});

/**
 * Lossless Live Preview: the buffer stays plain Markdown. Lines the selection
 * does not touch (and that are not in a fenced code block) hide their markers
 * and show styled text; moving the cursor onto a line reveals the raw syntax.
 */
export function livePreviewExtension() {
  return [livePreviewPlugin, livePreviewTheme];
}
