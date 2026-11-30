import { Decoration, EditorView, ViewPlugin, WidgetType, type DecorationSet, type ViewUpdate } from "@codemirror/view";
import type { Range } from "@codemirror/state";
import { tokenizeSourceSync } from "../blocks/sourceTokenizer";
import { createThemeIconElement } from "../theme";
import { inactiveViewportLines, maskInlineCode } from "./markdownScan";

const HEADING = /^(#{1,6})[ \t]+/;
const HORIZONTAL_RULE = /^\s{0,3}([-*_])(?:\s*\1){2,}\s*$/;
const BLOCKQUOTE = /^(\s*>+\s?)/;
const UNORDERED_LIST = /^(\s*)([-*+])(\s+)(?!\[[ xX]\])/;
const ORDERED_LIST = /^(\s*)(\d+\.)(\s+)/;
const BOLD_ITALIC = /(\*\*\*|___)(?!\s)(.+?)(?<!\s)\1/g;
const BOLD = /(\*\*|__)(?!\s)(.+?)(?<!\s)\1/g;
const ITALIC = /(?<![\w*_\uE000])([*_])(?![\s*_])([^*_\n]+?)(?<![\s*_])\1(?![\w*_])/g;
const STRIKE = /~~(?!\s)(.+?)(?<!\s)~~/g;
const INLINE_CODE = /(`+)(?!`)([\s\S]*?[^`])\1(?!`)/g;

const hidden = Decoration.replace({});

class BulletWidget extends WidgetType {
  toDOM(): HTMLElement {
    const span = document.createElement("span");
    span.className = "cm-bd-bullet";
    span.textContent = "•";
    return span;
  }
}

const bulletWidget = Decoration.replace({ widget: new BulletWidget() });

function extractFenceCode(
  view: EditorView,
  openLineNumber: number,
  fenceChar: string,
  fenceLen: number,
): string {
  const totalLines = view.state.doc.lines;
  const innerLines: string[] = [];
  for (let k = openLineNumber + 1; k <= totalLines; k += 1) {
    const innerText = view.state.doc.line(k).text;
    const innerTrim = innerText.trim();
    if (
      innerTrim.length >= fenceLen &&
      innerTrim.split("").every((c) => c === fenceChar)
    ) {
      break;
    }
    innerLines.push(innerText);
  }
  return innerLines.join("\n");
}

class CodeLangBadgeWidget extends WidgetType {
  constructor(
    private readonly lang: string,
    private readonly view: EditorView,
    private readonly openLineNumber: number,
    private readonly fenceChar: string,
    private readonly fenceLen: number,
  ) {
    super();
  }
  eq(other: CodeLangBadgeWidget): boolean {
    return (
      this.lang === other.lang &&
      this.openLineNumber === other.openLineNumber &&
      this.fenceChar === other.fenceChar &&
      this.fenceLen === other.fenceLen
    );
  }
  toDOM(): HTMLElement {
    const row = document.createElement("span");
    row.className = "cm-bd-code-header";

    const badge = document.createElement("span");
    badge.className = "cm-bd-code-lang";
    badge.textContent = this.lang || "code";

    const copyBtn = document.createElement("button");
    copyBtn.type = "button";
    copyBtn.className = "cm-bd-code-copy";
    copyBtn.title = "Copy code block";
    copyBtn.setAttribute("aria-label", "Copy code block");
    const setCopyIcon = (iconName: "copy" | "check") => {
      copyBtn.replaceChildren(createThemeIconElement(iconName, 13));
    };
    setCopyIcon("copy");
    copyBtn.onmousedown = (e) => {
      e.preventDefault();
      e.stopPropagation();
    };
    copyBtn.onclick = (e) => {
      e.preventDefault();
      e.stopPropagation();
      const code = extractFenceCode(
        this.view,
        this.openLineNumber,
        this.fenceChar,
        this.fenceLen,
      );
      void navigator.clipboard?.writeText(code).then(
        () => {
          if (!copyBtn.isConnected) return;
          setCopyIcon("check");
          setTimeout(() => {
            if (copyBtn.isConnected) setCopyIcon("copy");
          }, 1500);
        },
        () => {},
      );
    };

    row.appendChild(badge);
    row.appendChild(copyBtn);
    return row;
  }
  ignoreEvent(): boolean {
    return true;
  }
}

const FENCE_OPEN = /^\s{0,3}(`{3,}|~{3,})(.*)$/;

function selectionTouchesLine(view: EditorView, from: number, to: number): boolean {
  for (const r of view.state.selection.ranges) {
    if (r.from <= to && r.to >= from) return true;
  }
  return false;
}

function decorateFencedCodeBlocks(
  view: EditorView,
  out: Range<Decoration>[],
): void {
  const { from, to } = view.viewport;
  let inFence = false;
  let fenceChar = "";
  let fenceLen = 0;
  let fenceLang = "";

  const totalLines = view.state.doc.lines;
  for (let n = 1; n <= totalLines; n += 1) {
    const line = view.state.doc.line(n);
    if (line.from > to) break;
    const text = line.text;

    if (!inFence) {
      const m = FENCE_OPEN.exec(text);
      if (m && !(m[1][0] === "`" && m[2].includes("`"))) {
        inFence = true;
        fenceChar = m[1][0];
        fenceLen = m[1].length;
        fenceLang = m[2].trim().split(/\s+/)[0] || "plain";
        if (line.to >= from) {
          out.push(Decoration.line({ class: "cm-bd-codeblock-open" }).range(line.from));
          if (!selectionTouchesLine(view, line.from, line.to)) {
            out.push(
              Decoration.replace({
                widget: new CodeLangBadgeWidget(fenceLang, view, n, fenceChar, fenceLen),
              }).range(line.from, line.from + text.length),
            );
          }
        }
      }
      continue;
    }

    const trimmed = text.trim();
    const isClose =
      trimmed.length >= fenceLen &&
      trimmed.split("").every((c) => c === fenceChar);
    if (isClose) {
      if (line.to >= from) {
        out.push(Decoration.line({ class: "cm-bd-codeblock-close" }).range(line.from));
        if (!selectionTouchesLine(view, line.from, line.to) && text.length > 0) {
          out.push(hidden.range(line.from, line.from + text.length));
        }
      }
      inFence = false;
      fenceChar = "";
      fenceLen = 0;
      fenceLang = "";
      continue;
    }

    if (line.to >= from) {
      out.push(Decoration.line({ class: "cm-bd-codeblock-line" }).range(line.from));
      const tokens = tokenizeSourceSync(text, fenceLang)[0] ?? [];
      let offset = line.from;
      for (const tok of tokens) {
        if (tok.type !== "plain") {
          out.push(
            Decoration.mark({ class: `cm-bd-token-${tok.type}` }).range(
              offset,
              offset + tok.content.length,
            ),
          );
        }
        offset += tok.content.length;
      }
    }
  }
}

class HorizontalRuleWidget extends WidgetType {
  toDOM(): HTMLElement {
    const hr = document.createElement("hr");
    hr.className = "cm-bd-hr";
    return hr;
  }
}

const horizontalRule = Decoration.replace({ widget: new HorizontalRuleWidget() });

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

function decorateLine(
  text: string,
  lineFrom: number,
  isActive: boolean,
  out: Range<Decoration>[],
): void {
  const heading = HEADING.exec(text);
  if (heading) {
    out.push(Decoration.line({ class: `cm-bd-h${heading[1].length}` }).range(lineFrom));
    if (!isActive) {
      out.push(hidden.range(lineFrom, lineFrom + heading[0].length));
    }
  }
  const bq = BLOCKQUOTE.exec(text);
  if (bq) {
    out.push(Decoration.line({ class: "cm-bd-blockquote" }).range(lineFrom));
    if (!isActive) {
      out.push(hidden.range(lineFrom, lineFrom + bq[1].length));
    }
  }
  if (isActive) {
    return;
  }

  if (HORIZONTAL_RULE.test(text)) {
    out.push(horizontalRule.range(lineFrom, lineFrom + text.length));
    return;
  }

  const ul = UNORDERED_LIST.exec(text);
  if (ul) {
    const markerStart = lineFrom + ul[1].length;
    out.push(bulletWidget.range(markerStart, markerStart + ul[2].length));
  } else {
    const ol = ORDERED_LIST.exec(text);
    if (ol) {
      const numStart = lineFrom + ol[1].length;
      out.push(
        Decoration.mark({ class: "cm-bd-list-num" }).range(numStart, numStart + ol[2].length),
      );
    }
  }

  for (const m of text.matchAll(INLINE_CODE)) {
    wrapped(out, lineFrom + m.index, lineFrom + m.index + m[0].length, m[1].length, "cm-bd-inline-code");
  }

  // Bold+Italic first, then Bold, then Italic, then Strikethrough; mask consumed markers.
  let masked = maskInlineCode(text);
  for (const m of masked.matchAll(BOLD_ITALIC)) {
    wrapped(out, lineFrom + m.index, lineFrom + m.index + m[0].length, 3, "cm-bd-bold-italic");
  }
  masked = masked.replace(BOLD_ITALIC, (m) => "\uE000\uE000\uE000" + m.slice(3, -3) + "\uE000\uE000\uE000");

  for (const m of masked.matchAll(BOLD)) {
    wrapped(out, lineFrom + m.index, lineFrom + m.index + m[0].length, 2, "cm-bd-bold");
  }
  masked = masked.replace(BOLD, (m) => "\uE000\uE000" + m.slice(2, -2) + "\uE000\uE000");
  for (const m of masked.matchAll(ITALIC)) {
    wrapped(out, lineFrom + m.index, lineFrom + m.index + m[0].length, 1, "cm-bd-italic");
  }
  for (const m of masked.matchAll(STRIKE)) {
    wrapped(out, lineFrom + m.index, lineFrom + m.index + m[0].length, 2, "cm-bd-strike");
  }
}

function buildDecorations(view: EditorView): DecorationSet {
  const out: Range<Decoration>[] = [];
  const inactiveSet = new Set<number>();
  for (const line of inactiveViewportLines(view)) {
    inactiveSet.add(line.from);
    decorateLine(line.text, line.from, false, out);
  }
  // Keep heading size/weight on active cursor lines too (while leaving `# ` visible).
  const { from, to } = view.viewport;
  let pos = from;
  while (pos <= to) {
    const line = view.state.doc.lineAt(pos);
    if (!inactiveSet.has(line.from)) {
      decorateLine(line.text, line.from, true, out);
    }
    if (line.to >= view.state.doc.length) break;
    pos = line.to + 1;
  }
  decorateFencedCodeBlocks(view, out);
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

const livePreviewTheme = EditorView.theme({
  ".cm-line.cm-bd-h1": { fontSize: "1.8em", fontWeight: "700", lineHeight: "1.3" },
  ".cm-line.cm-bd-h2": { fontSize: "1.5em", fontWeight: "700", lineHeight: "1.3" },
  ".cm-line.cm-bd-h3": { fontSize: "1.25em", fontWeight: "600", lineHeight: "1.35" },
  ".cm-line.cm-bd-h4, .cm-line.cm-bd-h5, .cm-line.cm-bd-h6": {
    fontSize: "1.1em",
    fontWeight: "600",
  },
  ".cm-bd-bold-italic": { fontWeight: "700", fontStyle: "italic" },
  ".cm-bd-bold": { fontWeight: "700" },
  ".cm-bd-italic": { fontStyle: "italic" },
  ".cm-bd-strike": { textDecoration: "line-through", opacity: "0.75" },
  ".cm-line.cm-bd-blockquote": {
    borderLeft: "3px solid #61afef",
    paddingLeft: "12px",
    color: "#9da5b4",
    fontStyle: "italic",
  },
  ".cm-bd-bullet": { color: "#61afef", fontWeight: "700" },
  ".cm-bd-list-num": { color: "#61afef", fontWeight: "600" },
  ".cm-bd-inline-code": {
    fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
    backgroundColor: "rgba(127, 127, 127, 0.18)",
    borderRadius: "3px",
    padding: "0 3px",
  },
  ".cm-bd-hr": {
    border: "none",
    borderTop: "1px solid #3e4451",
    margin: "8px 0",
  },
  ".cm-line.cm-bd-codeblock-open": {
    backgroundColor: "#111317",
    borderTop: "1px solid #282c34",
    borderLeft: "1px solid #282c34",
    borderRight: "1px solid #282c34",
    borderTopLeftRadius: "6px",
    borderTopRightRadius: "6px",
    padding: "4px 10px 2px 10px",
    fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
    fontSize: "12px",
  },
  ".cm-line.cm-bd-codeblock-line": {
    backgroundColor: "#111317",
    borderLeft: "1px solid #282c34",
    borderRight: "1px solid #282c34",
    padding: "1px 10px",
    fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
    fontSize: "13px",
  },
  ".cm-line.cm-bd-codeblock-close": {
    backgroundColor: "#111317",
    borderBottom: "1px solid #282c34",
    borderLeft: "1px solid #282c34",
    borderRight: "1px solid #282c34",
    borderBottomLeftRadius: "6px",
    borderBottomRightRadius: "6px",
    padding: "0 10px 4px 10px",
    fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
    fontSize: "12px",
  },
  ".cm-bd-code-header": {
    display: "inline-flex",
    alignItems: "center",
    justifyContent: "space-between",
    width: "100%",
  },
  ".cm-bd-code-lang": {
    fontSize: "11px",
    textTransform: "uppercase",
    color: "#61afef",
    backgroundColor: "#1e2127",
    padding: "1px 6px",
    borderRadius: "3px",
    fontWeight: "600",
  },
  ".cm-bd-code-copy": {
    display: "inline-flex",
    alignItems: "center",
    gap: "4px",
    backgroundColor: "transparent",
    border: "1px solid #3e4451",
    borderRadius: "3px",
    color: "#9da5b4",
    fontSize: "11px",
    padding: "1px 6px",
    cursor: "pointer",
  },
  ".cm-bd-token-keyword": { color: "#c678dd", fontWeight: "600" },
  ".cm-bd-token-string": { color: "#98c379" },
  ".cm-bd-token-comment": { color: "#5c6370", fontStyle: "italic" },
  ".cm-bd-token-number": { color: "#d19a66" },
});

/**
 * Lossless Live Preview: the buffer stays plain Markdown. Lines the selection
 * does not touch (and that are not in a fenced code block) hide their markers
 * and show styled text; moving the cursor onto a line reveals the raw syntax.
 */
export function livePreviewExtension() {
  return [livePreviewPlugin, livePreviewTheme];
}
