import {
  Decoration,
  EditorView,
  GutterMarker,
  ViewPlugin,
  WidgetType,
  gutterLineClass,
  type DecorationSet,
  type ViewUpdate,
} from "@codemirror/view";
import {
  EditorSelection,
  EditorState,
  RangeSetBuilder,
  StateEffect,
  StateField,
  type Range,
} from "@codemirror/state";
import { getCodeBlockHelp } from "../blocks/codeBlockHelp";
import {
  getDefaultHighlighter,
  type SyntaxHighlighterPort,
  type SyntaxToken,
} from "../blocks/highlighter";
import { tokenizeSourceSync } from "../blocks/sourceTokenizer";
import { createThemeIconElement } from "../theme";
import { EMOJI_SHORTCODES } from "./emojiCompletion";
import { inactiveViewportLines, maskInlineCode } from "./markdownScan";
import { markdownTableExtension } from "./markdownTable";

const HEADING = /^(#{1,6})[ \t]+/;
const HEADING_ID = /[ \t]+\{#[a-zA-Z0-9_-]+\}[ \t]*$/;
const HORIZONTAL_RULE = /^\s{0,3}([-*_])(?:\s*\1){2,}\s*$/;
const BLOCKQUOTE = /^(\s*>+\s?)/;
const DEFINITION_ITEM = /^(\s*:[ \t]+)(?=\S)/;
const FOOTNOTE_DEF = /^(\[\^[^\]\n]+\]:)(?=[ \t]+\S)/;
const FOOTNOTE_REF = /\[\^([^\]\n]+)\](?!:)/g;
const EMOJI_TOKEN = /(^|[^\w:/]):([a-z0-9_+-]+):/gi;
const UNORDERED_LIST = /^(\s*)([-*+])(\s+)(?!\[[ xX]\])/;
const ORDERED_LIST = /^(\s*)(\d+\.)(\s+)/;
const BOLD_ITALIC = /(\*\*\*|___)(?!\s)(.+?)(?<!\s)\1/g;
const BOLD = /(\*\*|__)(?!\s)(.+?)(?<!\s)\1/g;
const ITALIC = /(?<![\w*_\uE000])([*_])(?![\s*_])([^*_\n]+?)(?<![\s*_])\1(?![\w*_])/g;
const STRIKE = /~~(?!\s)(.+?)(?<!\s)~~/g;
const SUPERSCRIPT = /(?<!\^)\^(?!\s|\^)([^^\n]+?)(?<!\s|\^)\^(?!\^)/g;
const SUBSCRIPT = /(?<![~\uE000])~(?!\s|~)([^~\n]+?)(?<!\s|~)~(?![~\uE000])/g;
const HTML_SUP = /<sup>([^<\n]+?)<\/sup>/gi;
const HTML_SUB = /<sub>([^<\n]+?)<\/sub>/gi;
const INLINE_CODE = /(`+)(?!`)([\s\S]*?[^`])\1(?!`)/g;

const hidden = Decoration.replace({});

const BULLET_GLYPHS = ["•", "◦", "▪"] as const;

class BulletWidget extends WidgetType {
  constructor(private readonly level: number) {
    super();
  }
  eq(other: BulletWidget): boolean {
    return this.level === other.level;
  }
  toDOM(): HTMLElement {
    const span = document.createElement("span");
    span.className = "cm-bd-bullet";
    span.textContent = BULLET_GLYPHS[this.level % BULLET_GLYPHS.length];
    return span;
  }
}

const bulletWidgets = BULLET_GLYPHS.map((_, idx) =>
  Decoration.replace({ widget: new BulletWidget(idx) }),
);

class EmojiWidget extends WidgetType {
  constructor(private readonly emoji: string) {
    super();
  }
  eq(other: EmojiWidget): boolean {
    return this.emoji === other.emoji;
  }
  toDOM(): HTMLElement {
    const span = document.createElement("span");
    span.className = "cm-bd-emoji";
    span.textContent = this.emoji;
    return span;
  }
}

function listIndentLevel(leading: string): number {
  let spaces = 0;
  let tabs = 0;
  for (const ch of leading) {
    if (ch === "\t") tabs += 1;
    else if (ch === " ") spaces += 1;
  }
  return tabs + Math.floor(spaces / 2);
}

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

function openCodeBlockHelpPopover(
  anchor: HTMLElement,
  lang: string,
  onOpenExternalUrl?: (url: string) => void,
): void {
  const existing = document.body.querySelector<HTMLElement>(".cm-bd-code-help-popover");
  if (existing) {
    existing.remove();
  }

  const help = getCodeBlockHelp(lang);
  const pop = document.createElement("div");
  pop.className = "cm-bd-code-help-popover";
  pop.setAttribute("role", "dialog");
  pop.setAttribute("aria-label", "Code block help");

  const header = document.createElement("div");
  header.className = "cm-bd-code-help-header";

  const title = document.createElement("span");
  title.className = "cm-bd-code-help-title";
  title.textContent = help.kind === "special" ? help.entry.title : help.title;

  const closeBtn = document.createElement("button");
  closeBtn.type = "button";
  closeBtn.className = "cm-bd-code-help-close";
  closeBtn.setAttribute("aria-label", "Close help");
  closeBtn.textContent = "×";

  header.append(title, closeBtn);
  pop.appendChild(header);

  const summary = document.createElement("p");
  summary.className = "cm-bd-code-help-summary";
  summary.textContent = help.kind === "special" ? help.entry.summary : help.summary;
  pop.appendChild(summary);

  if (help.kind === "special") {
    const pre = document.createElement("pre");
    pre.className = "cm-bd-code-help-pre";
    pre.textContent = help.entry.example;
    pop.appendChild(pre);

    const footer = document.createElement("div");
    footer.className = "cm-bd-code-help-footer";
    const others = document.createElement("span");
    others.textContent = `Blocks: ${help.allSpecialBlocks.map((b) => b.id).join(", ")}`;
    footer.appendChild(others);

    if (help.entry.docsUrl) {
      const docsUrl = help.entry.docsUrl;
      const link = document.createElement("button");
      link.type = "button";
      link.className = "cm-bd-code-help-link";
      link.textContent = "Docs ↗";
      link.style.background = "transparent";
      link.style.border = "none";
      link.style.padding = "0";
      link.style.cursor = "pointer";
      link.style.font = "inherit";
      link.onclick = (ev) => {
        ev.preventDefault();
        ev.stopPropagation();
        if (onOpenExternalUrl) {
          onOpenExternalUrl(docsUrl);
        } else if (typeof window !== "undefined") {
          window.open(docsUrl, "_blank", "noopener,noreferrer");
        }
      };
      footer.appendChild(link);
    }
    pop.appendChild(footer);
  } else {
    const pills = document.createElement("div");
    pills.className = "cm-bd-code-help-pills";
    for (const langName of help.languages) {
      const pill = document.createElement("span");
      pill.className = "cm-bd-code-help-pill";
      pill.textContent = langName;
      pills.appendChild(pill);
    }
    pop.appendChild(pills);

    const footer = document.createElement("div");
    footer.className = "cm-bd-code-help-footer";
    footer.textContent = `Special blocks: ${help.specialBlockNames.join(", ")}`;
    pop.appendChild(footer);
  }

  const rect = anchor.getBoundingClientRect();
  const maxWidth = 440;
  const vw = typeof window !== "undefined" ? window.innerWidth : 800;
  const vh = typeof window !== "undefined" ? window.innerHeight : 600;
  const left = Math.max(12, Math.min(rect.right - maxWidth, vw - maxWidth - 12));
  const top = Math.max(12, Math.min(rect.bottom + 6, vh - 260));
  pop.style.left = `${left}px`;
  pop.style.top = `${top}px`;

  const close = () => {
    pop.remove();
    document.removeEventListener("mousedown", onOutside, true);
    document.removeEventListener("keydown", onKeyDown, true);
  };
  const onOutside = (ev: MouseEvent) => {
    const target = ev.target as Node | null;
    if (target && (pop.contains(target) || anchor.contains(target))) return;
    close();
  };
  const onKeyDown = (ev: KeyboardEvent) => {
    if (ev.key === "Escape") {
      ev.preventDefault();
      close();
    }
  };
  closeBtn.onclick = (ev) => {
    ev.preventDefault();
    ev.stopPropagation();
    close();
  };

  document.body.appendChild(pop);
  document.addEventListener("mousedown", onOutside, true);
  document.addEventListener("keydown", onKeyDown, true);
}

class CodeLangBadgeWidget extends WidgetType {
  constructor(
    private readonly lang: string,
    private readonly view: EditorView,
    private readonly openLineNumber: number,
    private readonly fenceChar: string,
    private readonly fenceLen: number,
    private readonly onOpenExternalUrl?: (url: string) => void,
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

    const actions = document.createElement("span");
    actions.className = "cm-bd-code-actions";

    const helpBtn = document.createElement("button");
    helpBtn.type = "button";
    helpBtn.className = "cm-bd-code-help";
    helpBtn.title = "Code block help";
    helpBtn.setAttribute("aria-label", "Code block help");
    helpBtn.replaceChildren(createThemeIconElement("help", 13));
    helpBtn.onmousedown = (e) => {
      e.preventDefault();
      e.stopPropagation();
    };
    helpBtn.onclick = (e) => {
      e.preventDefault();
      e.stopPropagation();
      openCodeBlockHelpPopover(helpBtn, this.lang, this.onOpenExternalUrl);
    };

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

    actions.append(helpBtn, copyBtn);
    row.append(badge, actions);
    return row;
  }
  ignoreEvent(): boolean {
    return true;
  }
}

const FENCE_OPEN = /^\s{0,3}(`{3,}|~{3,})(.*)$/;

function selectionTouchesLine(view: EditorView, from: number, to: number): boolean {
  if (view.state.readOnly) return false;
  for (const r of view.state.selection.ranges) {
    if (r.from <= to && r.to >= from) return true;
  }
  return false;
}

export interface RenderedFencedBlockHandle {
  dom: HTMLElement;
  destroy?: () => void;
}

export interface LivePreviewOptions {
  shouldRenderFencedBlock?: (language: string) => boolean;
  renderFencedBlock?: (
    language: string,
    code: string,
    onEditSource: () => void,
  ) => RenderedFencedBlockHandle;
  highlighter?: SyntaxHighlighterPort;
  onOpenExternalUrl?: (url: string) => void;
}

const shikiTokensReadyEffect = StateEffect.define<void>();
type TokenResolver = (code: string, language: string) => SyntaxToken[][] | null;

function tokenStyleAttr(tok: SyntaxToken): string {
  return tok.color ? `color: ${tok.color}` : "";
}

class RenderedFencedBlockWidget extends WidgetType {
  private readonly cleanups = new WeakMap<HTMLElement, () => void>();

  constructor(
    private readonly language: string,
    private readonly code: string,
    private readonly onEditSource: () => void,
    private readonly render: NonNullable<LivePreviewOptions["renderFencedBlock"]>,
  ) {
    super();
  }

  eq(other: RenderedFencedBlockWidget): boolean {
    return this.language === other.language && this.code === other.code;
  }

  toDOM(): HTMLElement {
    const wrapper = document.createElement("div");
    wrapper.className = "cm-bd-fenced-widget";
    const handle = this.render(this.language, this.code, this.onEditSource);
    wrapper.appendChild(handle.dom);
    if (handle.destroy) {
      this.cleanups.set(wrapper, handle.destroy);
    }
    return wrapper;
  }

  destroy(dom: HTMLElement): void {
    this.cleanups.get(dom)?.();
    this.cleanups.delete(dom);
  }

  ignoreEvent(): boolean {
    return true;
  }
}

function emitSyntaxHighlightedFence(
  view: EditorView,
  openLine: { num: number; from: number; to: number; text: string },
  innerLines: Array<{ from: number; to: number; text: string }>,
  closeLine: { from: number; to: number; text: string } | null,
  fenceChar: string,
  fenceLen: number,
  fenceLang: string,
  out: Range<Decoration>[],
  resolveTokens?: TokenResolver,
  onOpenExternalUrl?: (url: string) => void,
): void {
  const { from, to } = view.viewport;
  if (openLine.to >= from && openLine.from <= to) {
    out.push(Decoration.line({ class: "cm-bd-codeblock-open" }).range(openLine.from));
    if (!selectionTouchesLine(view, openLine.from, openLine.to)) {
      out.push(
        Decoration.replace({
          widget: new CodeLangBadgeWidget(
            fenceLang,
            view,
            openLine.num,
            fenceChar,
            fenceLen,
            onOpenExternalUrl,
          ),
        }).range(openLine.from, openLine.from + openLine.text.length),
      );
    }
  }
  const fullCode = innerLines.map((l) => l.text).join("\n");
  const shikiLines = resolveTokens ? resolveTokens(fullCode, fenceLang) : null;
  for (let i = 0; i < innerLines.length; i += 1) {
    const inner = innerLines[i];
    if (inner.to < from || inner.from > to) continue;
    out.push(Decoration.line({ class: "cm-bd-codeblock-line" }).range(inner.from));
    const shikiLine = shikiLines?.[i];
    if (shikiLine) {
      let offset = inner.from;
      for (const tok of shikiLine) {
        if (tok.content.length === 0) continue;
        const end = Math.min(offset + tok.content.length, inner.to);
        if (end > offset) {
          const style = tokenStyleAttr(tok);
          if (style) {
            out.push(Decoration.mark({ attributes: { style } }).range(offset, end));
          }
        }
        offset += tok.content.length;
      }
    } else {
      const tokens = tokenizeSourceSync(inner.text, fenceLang)[0] ?? [];
      let offset = inner.from;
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
  if (closeLine && closeLine.to >= from && closeLine.from <= to) {
    out.push(Decoration.line({ class: "cm-bd-codeblock-close" }).range(closeLine.from));
    if (!selectionTouchesLine(view, closeLine.from, closeLine.to) && closeLine.text.length > 0) {
      out.push(hidden.range(closeLine.from, closeLine.from + closeLine.text.length));
    }
  }
}

interface CachedFencedBlock {
  from: number;
  to: number;
  fenceChar: string;
  fenceLen: number;
  fenceLang: string;
  openLine: { num: number; from: number; to: number; text: string };
  innerLines: Array<{ from: number; to: number; text: string }>;
  closeLine: { from: number; to: number; text: string } | null;
}

function scanFencedCodeBlocks(doc: EditorState["doc"]): CachedFencedBlock[] {
  const blocks: CachedFencedBlock[] = [];
  let inFence = false;
  let fenceChar = "";
  let fenceLen = 0;
  let fenceLang = "";
  let openLine: { num: number; from: number; to: number; text: string } | null = null;
  let innerLines: Array<{ from: number; to: number; text: string }> = [];

  for (let n = 1; n <= doc.lines; n += 1) {
    const line = doc.line(n);
    const text = line.text;

    if (!inFence) {
      const m = FENCE_OPEN.exec(text);
      if (m && !(m[1][0] === "`" && m[2].includes("`"))) {
        inFence = true;
        fenceChar = m[1][0];
        fenceLen = m[1].length;
        fenceLang = m[2].trim().split(/\s+/)[0] || "plain";
        openLine = { num: n, from: line.from, to: line.to, text };
        innerLines = [];
      }
      continue;
    }

    const trimmed = text.trim();
    const isClose =
      trimmed.length >= fenceLen &&
      trimmed.split("").every((c) => c === fenceChar);
    if (isClose && openLine) {
      const closeLine = { from: line.from, to: line.to, text };
      blocks.push({
        from: openLine.from,
        to: closeLine.to,
        fenceChar,
        fenceLen,
        fenceLang,
        openLine,
        innerLines,
        closeLine,
      });
      inFence = false;
      fenceChar = "";
      fenceLen = 0;
      fenceLang = "";
      openLine = null;
      innerLines = [];
      continue;
    }

    innerLines.push({ from: line.from, to: line.to, text });
  }

  if (inFence && openLine) {
    const lastTo = innerLines.length > 0 ? innerLines[innerLines.length - 1].to : openLine.to;
    blocks.push({
      from: openLine.from,
      to: lastTo,
      fenceChar,
      fenceLen,
      fenceLang,
      openLine,
      innerLines,
      closeLine: null,
    });
  }

  return blocks;
}

const fencedCodeBlocksField = StateField.define<CachedFencedBlock[]>({
  create(state) {
    return scanFencedCodeBlocks(state.doc);
  },
  update(blocks, tr) {
    return tr.docChanged ? scanFencedCodeBlocks(tr.state.doc) : blocks;
  },
});

function decorateFencedCodeBlocks(
  view: EditorView,
  out: Range<Decoration>[],
  options?: LivePreviewOptions,
  resolveTokens?: TokenResolver,
): void {
  const { from, to } = view.viewport;
  const blocks = view.state.field(fencedCodeBlocksField);

  for (const block of blocks) {
    if (block.from > to) break;
    if (block.to < from) continue;

    if (block.closeLine) {
      const shouldRender =
        Boolean(options?.renderFencedBlock) &&
        Boolean(options?.shouldRenderFencedBlock?.(block.fenceLang)) &&
        !selectionTouchesLine(view, block.openLine.from, block.closeLine.to);

      if (shouldRender && options?.renderFencedBlock) {
        out.push(Decoration.line({ class: "cm-bd-codeblock-widget-host" }).range(block.openLine.from));
        if (block.openLine.text.length > 0) {
          out.push(hidden.range(block.openLine.from, block.openLine.to));
        }
        const code = block.innerLines.map((l) => l.text).join("\n");
        const editTarget = block.openLine;
        out.push(
          Decoration.widget({
            widget: new RenderedFencedBlockWidget(
              block.fenceLang,
              code,
              () => {
                view.dispatch({ selection: { anchor: editTarget.from + editTarget.text.length } });
                view.focus();
              },
              options.renderFencedBlock,
            ),
            side: 1,
          }).range(block.openLine.to),
        );
        for (const inner of block.innerLines) {
          out.push(Decoration.line({ class: "cm-bd-codeblock-hidden" }).range(inner.from));
        }
        out.push(Decoration.line({ class: "cm-bd-codeblock-hidden" }).range(block.closeLine.from));
        continue;
      }
    }

    emitSyntaxHighlightedFence(
      view,
      block.openLine,
      block.innerLines,
      block.closeLine,
      block.fenceChar,
      block.fenceLen,
      block.fenceLang,
      out,
      resolveTokens,
      options?.onOpenExternalUrl,
    );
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

/** Hide asymmetric delimiters of `[from, to)` and style the content between them. */
function wrappedAsym(
  out: Range<Decoration>[],
  from: number,
  to: number,
  openLen: number,
  closeLen: number,
  className: string,
): void {
  out.push(hidden.range(from, from + openLen));
  out.push(Decoration.mark({ class: className }).range(from + openLen, to - closeLen));
  out.push(hidden.range(to - closeLen, to));
}

/** Hide the delimiters of `[from, to)` and style the content between them. */
function wrapped(
  out: Range<Decoration>[],
  from: number,
  to: number,
  markerLength: number,
  className: string,
): void {
  wrappedAsym(out, from, to, markerLength, markerLength, className);
}

function firstVisibleLineNumber(doc: EditorState["doc"]): number {
  if (doc.lines === 0) return 1;
  if (doc.line(1).text.trim() === "---") {
    for (let n = 2; n <= doc.lines; n += 1) {
      const t = doc.line(n).text.trim();
      if (t === "---" || t === "...") {
        return Math.min(n + 1, doc.lines);
      }
    }
  }
  return 1;
}

function isListLine(text: string): boolean {
  return UNORDERED_LIST.test(text) || ORDERED_LIST.test(text);
}

function listBoundaryClass(doc: EditorState["doc"], lineNum: number, topLineNum: number): string {
  const isFirst = lineNum > topLineNum && !isListLine(doc.line(lineNum - 1).text);
  const isLast = lineNum === doc.lines || !isListLine(doc.line(lineNum + 1).text);
  return `${isFirst ? " cm-bd-list-first" : ""}${isLast ? " cm-bd-list-last" : ""}`;
}

function decorateLine(
  text: string,
  lineFrom: number,
  isActive: boolean,
  out: Range<Decoration>[],
  isTopLine = false,
  listBoundary = "",
): void {
  const bq = BLOCKQUOTE.exec(text);
  if (bq) {
    out.push(Decoration.line({ class: "cm-bd-blockquote" }).range(lineFrom));
    if (!isActive) {
      out.push(hidden.range(lineFrom, lineFrom + bq[1].length));
    }
  }
  const innerOffset = bq ? bq[1].length : 0;
  const innerFrom = lineFrom + innerOffset;
  const innerText = bq ? text.slice(innerOffset) : text;

  const heading = HEADING.exec(innerText);
  if (heading) {
    const cls = isTopLine ? `cm-bd-h${heading[1].length} cm-bd-no-top-pad` : `cm-bd-h${heading[1].length}`;
    out.push(Decoration.line({ class: cls }).range(lineFrom));
    if (!isActive) {
      out.push(hidden.range(innerFrom, innerFrom + heading[0].length));
      const hid = HEADING_ID.exec(innerText);
      if (hid && hid.index >= heading[0].length) {
        out.push(hidden.range(innerFrom + hid.index, lineFrom + text.length));
      }
    }
  }
  const ul = UNORDERED_LIST.exec(innerText);
  const ol = ul ? null : ORDERED_LIST.exec(innerText);
  if (ul) {
    const level = listIndentLevel(ul[1]);
    out.push(
      Decoration.line({
        class: `cm-bd-list-item${listBoundary}`,
        attributes: { style: `padding-left: ${18 + level * 22}px` },
      }).range(lineFrom),
    );
    if (!isActive) {
      if (ul[1].length > 0) {
        out.push(hidden.range(innerFrom, innerFrom + ul[1].length));
      }
      const markerStart = innerFrom + ul[1].length;
      out.push(
        bulletWidgets[level % BULLET_GLYPHS.length].range(markerStart, markerStart + ul[2].length),
      );
    }
  } else if (ol) {
    const level = listIndentLevel(ol[1]);
    out.push(
      Decoration.line({
        class: `cm-bd-list-item${listBoundary}`,
        attributes: { style: `padding-left: ${18 + level * 22}px` },
      }).range(lineFrom),
    );
    if (!isActive) {
      if (ol[1].length > 0) {
        out.push(hidden.range(innerFrom, innerFrom + ol[1].length));
      }
      const numStart = innerFrom + ol[1].length;
      out.push(
        Decoration.mark({ class: "cm-bd-list-num" }).range(numStart, numStart + ol[2].length),
      );
    }
  }
  if (isActive) {
    return;
  }

  if (HORIZONTAL_RULE.test(text)) {
    out.push(horizontalRule.range(lineFrom, lineFrom + text.length));
    return;
  }

  const fnDef = FOOTNOTE_DEF.exec(text);
  if (fnDef) {
    out.push(Decoration.line({ class: "cm-bd-footnote-line" }).range(lineFrom));
    out.push(
      Decoration.mark({ class: "cm-bd-footnote-def" }).range(lineFrom, lineFrom + fnDef[1].length),
    );
  } else {
    const defItem = DEFINITION_ITEM.exec(text);
    if (defItem) {
      out.push(Decoration.line({ class: "cm-bd-def-item" }).range(lineFrom));
      out.push(hidden.range(lineFrom, lineFrom + defItem[1].length));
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
  masked = masked.replace(STRIKE, (m) => "\uE000\uE000" + m.slice(2, -2) + "\uE000\uE000");

  for (const m of masked.matchAll(SUPERSCRIPT)) {
    wrapped(out, lineFrom + m.index, lineFrom + m.index + m[0].length, 1, "cm-bd-sup");
  }
  for (const m of masked.matchAll(SUBSCRIPT)) {
    wrapped(out, lineFrom + m.index, lineFrom + m.index + m[0].length, 1, "cm-bd-sub");
  }
  for (const m of masked.matchAll(HTML_SUP)) {
    wrappedAsym(out, lineFrom + m.index, lineFrom + m.index + m[0].length, 5, 6, "cm-bd-sup");
  }
  for (const m of masked.matchAll(HTML_SUB)) {
    wrappedAsym(out, lineFrom + m.index, lineFrom + m.index + m[0].length, 5, 6, "cm-bd-sub");
  }
  for (const m of masked.matchAll(FOOTNOTE_REF)) {
    wrappedAsym(out, lineFrom + m.index, lineFrom + m.index + m[0].length, 2, 1, "cm-bd-footnote-ref");
  }
  for (const m of masked.matchAll(EMOJI_TOKEN)) {
    const emoji = EMOJI_SHORTCODES[m[2].toLowerCase()];
    if (!emoji) continue;
    const colonFrom = lineFrom + m.index + m[1].length;
    const colonTo = colonFrom + m[2].length + 2;
    out.push(Decoration.replace({ widget: new EmojiWidget(emoji) }).range(colonFrom, colonTo));
  }
}

function buildDecorations(
  view: EditorView,
  options?: LivePreviewOptions,
  resolveTokens?: TokenResolver,
): DecorationSet {
  const out: Range<Decoration>[] = [];
  const doc = view.state.doc;
  const topLineNum = firstVisibleLineNumber(doc);
  const topLineFrom = doc.line(topLineNum).from;
  const inactiveSet = new Set<number>();
  for (const line of inactiveViewportLines(view)) {
    inactiveSet.add(line.from);
    decorateLine(
      line.text,
      line.from,
      false,
      out,
      line.from === topLineFrom,
      isListLine(line.text) ? listBoundaryClass(doc, line.number, topLineNum) : "",
    );
  }
  // Keep heading size/weight on active cursor lines too (while leaving `# ` visible).
  const { from, to } = view.viewport;
  let pos = from;
  while (pos <= to) {
    const line = doc.lineAt(pos);
    if (!inactiveSet.has(line.from)) {
      decorateLine(
        line.text,
        line.from,
        true,
        out,
        line.from === topLineFrom,
        isListLine(line.text) ? listBoundaryClass(doc, line.number, topLineNum) : "",
      );
    }
    if (line.to >= view.state.doc.length) break;
    pos = line.to + 1;
  }
  decorateFencedCodeBlocks(view, out, options, resolveTokens);
  return Decoration.set(out, true);
}

function createLivePreviewPlugin(options?: LivePreviewOptions) {
  const highlighter = options?.highlighter ?? getDefaultHighlighter();
  return ViewPlugin.fromClass(
    class {
      decorations: DecorationSet;
      private readonly tokenCache = new Map<string, SyntaxToken[][]>();
      private readonly pending = new Set<string>();
      private destroyed = false;

      constructor(view: EditorView) {
        this.decorations = buildDecorations(view, options, this.makeResolver(view));
      }

      update(update: ViewUpdate) {
        const tokensReady = update.transactions.some((tr) =>
          tr.effects.some((e) => e.is(shikiTokensReadyEffect)),
        );
        if (update.docChanged || update.selectionSet || update.viewportChanged || tokensReady) {
          this.decorations = buildDecorations(update.view, options, this.makeResolver(update.view));
        }
      }

      destroy() {
        this.destroyed = true;
        this.tokenCache.clear();
        this.pending.clear();
      }

      private makeResolver(view: EditorView): TokenResolver {
        return (code: string, language: string) => {
          if (!language || language === "plain" || code.length === 0) return null;
          const key = `${language}\0${code}`;
          const cached = this.tokenCache.get(key);
          if (cached) return cached;
          if (!this.pending.has(key)) {
            this.pending.add(key);
            void highlighter.highlightTokens(code, language).then(
              (lines) => {
                this.pending.delete(key);
                if (this.destroyed) return;
                if (this.tokenCache.size >= 200) {
                  this.tokenCache.clear();
                }
                this.tokenCache.set(key, lines);
                if (lines.length > 0) {
                  view.dispatch({ effects: shikiTokensReadyEffect.of() });
                }
              },
              () => {
                this.pending.delete(key);
              },
            );
          }
          return null;
        };
      }
    },
    { decorations: (v) => v.decorations },
  );
}

const livePreviewTheme = EditorView.theme({
  ".cm-line.cm-bd-h1": { fontSize: "1.8em", fontWeight: "700", lineHeight: "1.3", paddingTop: "36px" },
  ".cm-line.cm-bd-h2": { fontSize: "1.5em", fontWeight: "700", lineHeight: "1.3", paddingTop: "30px" },
  ".cm-line.cm-bd-h3": { fontSize: "1.25em", fontWeight: "600", lineHeight: "1.35", paddingTop: "24px" },
  ".cm-line.cm-bd-h4, .cm-line.cm-bd-h5, .cm-line.cm-bd-h6": {
    fontSize: "1.1em",
    fontWeight: "600",
    paddingTop: "18px",
  },
  ".cm-line.cm-bd-no-top-pad": {
    paddingTop: "0",
  },
  ".cm-lineNumbers .cm-gutterElement.cm-bd-gutter-h1": { paddingTop: "36px" },
  ".cm-lineNumbers .cm-gutterElement.cm-bd-gutter-h2": { paddingTop: "30px" },
  ".cm-lineNumbers .cm-gutterElement.cm-bd-gutter-h3": { paddingTop: "24px" },
  ".cm-lineNumbers .cm-gutterElement.cm-bd-gutter-h4, .cm-lineNumbers .cm-gutterElement.cm-bd-gutter-h5, .cm-lineNumbers .cm-gutterElement.cm-bd-gutter-h6":
    { paddingTop: "18px" },
  ".cm-bd-bold-italic": { fontWeight: "700", fontStyle: "italic" },
  ".cm-bd-bold": { fontWeight: "700" },
  ".cm-bd-italic": { fontStyle: "italic" },
  ".cm-bd-strike": { textDecoration: "line-through", opacity: "0.75" },
  ".cm-bd-sup": { fontSize: "0.75em", verticalAlign: "super", lineHeight: "0" },
  ".cm-bd-sub": { fontSize: "0.75em", verticalAlign: "sub", lineHeight: "0" },
  ".cm-bd-footnote-ref": {
    fontSize: "0.75em",
    verticalAlign: "super",
    lineHeight: "0",
    color: "var(--bd-link-color, #61afef)",
    fontWeight: "600",
  },
  ".cm-bd-footnote-def": {
    color: "var(--bd-link-color, #61afef)",
    fontWeight: "600",
    fontSize: "0.9em",
  },
  ".cm-line.cm-bd-def-item": {
    paddingLeft: "20px",
    borderLeft: "2px solid var(--bd-border-strong, #3e4451)",
    marginLeft: "4px",
  },
  ".cm-line.cm-bd-blockquote": {
    borderLeft: "3px solid var(--bd-link-color, #61afef)",
    paddingLeft: "12px",
    color: "var(--bd-text-muted, #9da5b4)",
    fontStyle: "italic",
  },
  ".cm-bd-bullet": { color: "var(--bd-link-color, #61afef)", fontWeight: "700" },
  ".cm-bd-list-num": { color: "var(--bd-link-color, #61afef)", fontWeight: "600" },
  ".cm-line.cm-bd-list-first": { paddingTop: "10px" },
  ".cm-line.cm-bd-list-last": { paddingBottom: "10px" },
  ".cm-bd-inline-code": {
    fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
    backgroundColor: "rgba(127, 127, 127, 0.18)",
    borderRadius: "3px",
    padding: "0 3px",
  },
  ".cm-bd-hr": {
    border: "none",
    borderTop: "1px solid var(--bd-border-strong, #3e4451)",
    margin: "3px 0",
  },
  ".cm-line.cm-bd-codeblock-open": {
    backgroundColor: "var(--bd-bg-code, #111317)",
    borderTop: "1px solid var(--bd-border, #282c34)",
    borderLeft: "1px solid var(--bd-border, #282c34)",
    borderRight: "1px solid var(--bd-border, #282c34)",
    borderTopLeftRadius: "6px",
    borderTopRightRadius: "6px",
    padding: "4px 10px 2px 10px",
    fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
    fontSize: "12px",
  },
  ".cm-line.cm-bd-codeblock-line": {
    backgroundColor: "var(--bd-bg-code, #111317)",
    borderLeft: "1px solid var(--bd-border, #282c34)",
    borderRight: "1px solid var(--bd-border, #282c34)",
    padding: "1px 10px",
    fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
    fontSize: "var(--bd-font-size-code, 13px)",
  },
  ".cm-line.cm-bd-codeblock-close": {
    backgroundColor: "var(--bd-bg-code, #111317)",
    borderBottom: "1px solid var(--bd-border, #282c34)",
    borderLeft: "1px solid var(--bd-border, #282c34)",
    borderRight: "1px solid var(--bd-border, #282c34)",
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
    color: "var(--bd-link-color, #61afef)",
    backgroundColor: "var(--bd-bg-elevated, #1e2127)",
    padding: "1px 6px",
    borderRadius: "3px",
    fontWeight: "600",
  },
  ".cm-bd-code-actions": {
    display: "inline-flex",
    alignItems: "center",
    gap: "4px",
  },
  ".cm-bd-code-copy, .cm-bd-code-help": {
    display: "inline-flex",
    alignItems: "center",
    gap: "4px",
    backgroundColor: "transparent",
    border: "1px solid var(--bd-border-strong, #3e4451)",
    borderRadius: "3px",
    color: "var(--bd-text-muted, #9da5b4)",
    fontSize: "11px",
    padding: "1px 6px",
    cursor: "pointer",
  },
  ".cm-bd-token-keyword": { color: "var(--bd-token-keyword, #c678dd)", fontWeight: "600" },
  ".cm-bd-token-string": { color: "var(--bd-token-string, #98c379)" },
  ".cm-bd-token-comment": { color: "var(--bd-token-comment, #5c6370)", fontStyle: "italic" },
  ".cm-bd-token-number": { color: "var(--bd-token-number, #d19a66)" },
  ".cm-line.cm-bd-codeblock-hidden": { display: "none" },
  ".cm-lineNumbers .cm-gutterElement.cm-bd-gutter-hidden": { display: "none" },
  ".cm-line.cm-bd-codeblock-widget-host": { padding: "0", margin: "0", lineHeight: "normal" },
  ".cm-bd-fenced-widget": { margin: "2px 0" },
});

/**
 * Returns true if the selection `[from, to]` overlaps any fenced code block.
 */
const MARKDOWN_FENCE_LANGS = new Set(["callout", "admonition", "markdown", "md", "timeline"]);

export function isSelectionInFencedCodeBlock(
  doc: EditorState["doc"],
  from: number,
  to: number,
  options?: { allowMarkdownFences?: boolean },
): boolean {
  let inFence = false;
  let fenceChar = "";
  let fenceLen = 0;
  let fenceLang = "";
  let openFrom = 0;

  for (let n = 1; n <= doc.lines; n += 1) {
    const line = doc.line(n);
    if (!inFence && line.from > to) break;
    const text = line.text;
    if (!inFence) {
      const m = FENCE_OPEN.exec(text);
      if (m && !(m[1][0] === "`" && m[2].includes("`"))) {
        inFence = true;
        fenceChar = m[1][0];
        fenceLen = m[1].length;
        fenceLang = m[2].trim().split(/\s+/)[0]?.toLowerCase() ?? "";
        openFrom = line.from;
      }
      continue;
    }
    const trimmed = text.trim();
    if (trimmed.length >= fenceLen && trimmed.split("").every((c) => c === fenceChar)) {
      if (from <= line.to && to >= openFrom) {
        if (options?.allowMarkdownFences && MARKDOWN_FENCE_LANGS.has(fenceLang)) {
          return false;
        }
        return true;
      }
      inFence = false;
    }
  }
  if (inFence && to >= openFrom) {
    if (options?.allowMarkdownFences && MARKDOWN_FENCE_LANGS.has(fenceLang)) {
      return false;
    }
    return true;
  }
  return false;
}

class HeadingGutterMarker extends GutterMarker {
  constructor(level: number) {
    super();
    this.elementClass = `cm-bd-gutter-h${level}`;
  }
}

const HEADING_GUTTER_MARKERS = [1, 2, 3, 4, 5, 6].map((lvl) => new HeadingGutterMarker(lvl));

class HiddenBlockGutterMarker extends GutterMarker {
  elementClass = "cm-bd-gutter-hidden";
}

const hiddenBlockGutterMarker = new HiddenBlockGutterMarker();

const headingGutterLineClass = gutterLineClass.compute(["doc"], (state) => {
  const builder = new RangeSetBuilder<GutterMarker>();
  const topLine = firstVisibleLineNumber(state.doc);
  let inFence = false;
  let fenceChar = "";
  let fenceLen = 0;
  for (let n = 1; n <= state.doc.lines; n += 1) {
    const line = state.doc.line(n);
    const fenceOpen = /^\s{0,3}(`{3,}|~{3,})/.exec(line.text);
    if (fenceOpen) {
      if (!inFence) {
        inFence = true;
        fenceChar = fenceOpen[1][0];
        fenceLen = fenceOpen[1].length;
      } else if (
        line.text.trim()[0] === fenceChar &&
        line.text.trim().length >= fenceLen &&
        /^[`~]+$/.test(line.text.trim())
      ) {
        inFence = false;
      }
      continue;
    }
    if (inFence || n === topLine) continue;
    const h = HEADING.exec(line.text);
    if (h) {
      builder.add(line.from, line.from, HEADING_GUTTER_MARKERS[h[1].length - 1]);
    }
  }
  return builder.finish();
});

/**
 * Lossless Live Preview: the buffer stays plain Markdown. Lines the selection
 * does not touch (and that are not in a fenced code block) hide their markers
 * and show styled text; moving the cursor onto a line reveals the raw syntax.
 */
export function livePreviewExtension(options?: LivePreviewOptions) {
  const exts = [
    fencedCodeBlocksField,
    markdownTableExtension(),
    createLivePreviewPlugin(options),
    headingGutterLineClass,
    livePreviewTheme,
  ];
  if (options?.shouldRenderFencedBlock && options?.renderFencedBlock) {
    const shouldRender = options.shouldRenderFencedBlock;
    exts.push(
      gutterLineClass.compute(["doc", "selection"], (state) => {
        const builder = new RangeSetBuilder<GutterMarker>();
        for (const b of state.field(fencedCodeBlocksField)) {
          if (!b.closeLine || !shouldRender(b.fenceLang)) continue;
          const touches = state.selection.ranges.some(
            (r) => r.from <= b.closeLine!.to && r.to >= b.openLine.from,
          );
          if (touches) continue;
          for (const inner of b.innerLines) {
            builder.add(inner.from, inner.from, hiddenBlockGutterMarker);
          }
          builder.add(b.closeLine.from, b.closeLine.from, hiddenBlockGutterMarker);
        }
        return builder.finish();
      }),
      EditorState.transactionFilter.of((tr) => {
        if (!tr.selection || tr.docChanged || tr.isUserEvent("select.pointer")) {
          return tr;
        }
        const oldHead = tr.startState.selection.main.head;
        const newHead = tr.selection.main.head;
        for (const b of tr.startState.field(fencedCodeBlocksField)) {
          if (!b.closeLine || !shouldRender(b.fenceLang)) continue;
          if (newHead >= b.from && newHead <= b.to) {
            if (oldHead < b.from) {
              return [tr, { selection: EditorSelection.cursor(b.from) }];
            }
            if (oldHead > b.to) {
              return [tr, { selection: EditorSelection.cursor(b.closeLine.from) }];
            }
          }
        }
        return tr;
      }),
    );
  }
  return exts;
}
