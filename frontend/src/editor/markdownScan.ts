import type { EditorState, Text } from "@codemirror/state";
import type { EditorView } from "@codemirror/view";

const FENCE_PATTERN = /^\s{0,3}(```|~~~)/;

export function isFenceLine(text: string): boolean {
  return FENCE_PATTERN.test(text);
}

const fenceCache = new WeakMap<Text, Set<number>>();

/**
 * 1-based line numbers that are fence delimiters or sit inside a fenced code
 * block. Docs are immutable, so the result is cached per `Text` instance.
 */
export function fencedLineNumbers(doc: Text): Set<number> {
  const cached = fenceCache.get(doc);
  if (cached) return cached;
  const fenced = new Set<number>();
  let open = false;
  for (let n = 1; n <= doc.lines; n++) {
    const text = doc.line(n).text;
    if (isFenceLine(text)) {
      fenced.add(n);
      open = !open;
    } else if (open) {
      fenced.add(n);
    }
  }
  fenceCache.set(doc, fenced);
  return fenced;
}

/** 1-based line numbers touched by any selection range. */
export function activeLineNumbers(state: EditorState): Set<number> {
  if (state.readOnly) return new Set<number>();
  const active = new Set<number>();
  for (const range of state.selection.ranges) {
    const first = state.doc.lineAt(range.from).number;
    const last = state.doc.lineAt(range.to).number;
    for (let n = first; n <= last; n++) active.add(n);
  }
  return active;
}

export interface PreviewLine {
  number: number;
  from: number;
  text: string;
}

/**
 * Lines inside the viewport that are candidates for hiding raw Markdown:
 * not touched by the selection and not part of a fenced code block.
 */
export function inactiveViewportLines(view: EditorView): PreviewLine[] {
  const { state, viewport } = view;
  const active = activeLineNumbers(state);
  const fenced = fencedLineNumbers(state.doc);
  const first = state.doc.lineAt(viewport.from).number;
  const last = state.doc.lineAt(viewport.to).number;
  const lines: PreviewLine[] = [];
  for (let n = first; n <= last; n++) {
    if (active.has(n) || fenced.has(n)) continue;
    const line = state.doc.line(n);
    lines.push({ number: n, from: line.from, text: line.text });
  }
  return lines;
}

/**
 * Replace every inline-code span (backtick-delimited, including the
 * delimiters) with private-use placeholder characters of equal length so offsets are preserved
 * while other inline syntax inside code is never matched.
 */
export function maskInlineCode(text: string): string {
  return text.replace(/(`+)(?!`)([\s\S]*?[^`])\1(?!`)/g, (m) => "\uE000".repeat(m.length));
}
