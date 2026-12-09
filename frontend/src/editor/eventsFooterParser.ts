import { StateField, type EditorState } from "@codemirror/state";
import { formatEventDisplayName, parseTimestampMs } from "../features/dateHelpers";
import type { LinkedEventEntry } from "../features/types";

export interface FenceState {
  inFence: boolean;
  fenceChar: string;
  fenceLen: number;
}

/** Updates fenced-code-block state for a single line; returns true if the line is a fence delimiter. */
export function updateFenceState(text: string, state: FenceState): boolean {
  const fenceOpen = /^\s{0,3}(`{3,}|~{3,})(.*)$/.exec(text);
  if (!fenceOpen) {
    return false;
  }
  const ch = fenceOpen[1][0];
  const len = fenceOpen[1].length;
  if (!state.inFence && !(ch === "`" && fenceOpen[2].includes("`"))) {
    state.inFence = true;
    state.fenceChar = ch;
    state.fenceLen = len;
    return true;
  }
  if (
    state.inFence &&
    ch === state.fenceChar &&
    len >= state.fenceLen &&
    text.trim().split("").every((c) => c === state.fenceChar)
  ) {
    state.inFence = false;
    return true;
  }
  return false;
}

/** Locates the protected `<!-- braindump:events:start -->` or `## Events` footer span in a CodeMirror document. */
export function findProtectedEventsFooterSpan(doc: EditorState["doc"]): { from: number; to: number } | null {
  const fence: FenceState = { inFence: false, fenceChar: "", fenceLen: 0 };
  let markerStartLine = -1;
  let headingStartLine = -1;

  for (let n = 1; n <= doc.lines; n += 1) {
    const text = doc.line(n).text;
    if (updateFenceState(text, fence) || fence.inFence) continue;
    const trimmed = text.trim();
    if (markerStartLine < 0 && trimmed === "<!-- braindump:events:start -->") {
      markerStartLine = n;
    } else if (markerStartLine >= 0 && trimmed === "<!-- braindump:events:end -->") {
      return { from: doc.line(markerStartLine).from, to: doc.line(n).to };
    } else if (markerStartLine < 0 && headingStartLine < 0 && trimmed === "## Events") {
      headingStartLine = n;
    }
  }

  if (headingStartLine < 0) {
    return null;
  }

  let startLine = headingStartLine;
  for (let j = headingStartLine - 1; j >= 1; j -= 1) {
    const t = doc.line(j).text.trim();
    if (t === "") continue;
    if (t === "---") {
      startLine = j;
    }
    break;
  }

  let endLine = doc.lines;
  const tailFence: FenceState = { inFence: false, fenceChar: "", fenceLen: 0 };
  for (let j = headingStartLine + 1; j <= doc.lines; j += 1) {
    const text = doc.line(j).text;
    if (updateFenceState(text, tailFence) || tailFence.inFence) continue;
    if (/^##\s+/.test(text.trim())) {
      endLine = j - 1;
      break;
    }
  }

  return { from: doc.line(startLine).from, to: doc.line(endLine).to };
}

/** Cached CodeMirror StateField holding the protected Events footer span for the current document. */
export const protectedEventsFooterSpanField = StateField.define<ReturnType<typeof findProtectedEventsFooterSpan>>({
  create(state) {
    return findProtectedEventsFooterSpan(state.doc);
  },
  update(span, tr) {
    return tr.docChanged ? findProtectedEventsFooterSpan(tr.state.doc) : span;
  },
});

/** Parses `- [[events/...|...]]` lines inside the protected Events footer into `LinkedEventEntry` items. */
export function parseFooterLinkedEvents(rawFooter: string): LinkedEventEntry[] {
  const entries: LinkedEventEntry[] = [];
  for (const line of rawFooter.split(/\r?\n/)) {
    const match = /^\s*[-*]\s+\[\[([^\]|]+)(?:\|([^\]]+))?\]\]/.exec(line);
    if (!match) continue;
    const rawTarget = match[1].trim();
    const path = rawTarget.endsWith(".md") ? rawTarget : `${rawTarget}.md`;
    const alias = match[2]?.trim() ?? "";
    const tsMatch = /events\/(\d{4}-\d{2}-\d{2})T(\d{2})-(\d{2})(?:-(\d{2}))?/.exec(path);
    const createdAt = tsMatch ? `${tsMatch[1]}T${tsMatch[2]}:${tsMatch[3]}:${tsMatch[4] ?? "00"}` : "";
    const dashIndex = alias.indexOf(" — ");
    const title = dashIndex >= 0 ? alias.slice(dashIndex + 3).trim() : alias || formatEventDisplayName(path);
    entries.push({
      id: path,
      path,
      title,
      createdAt,
    });
  }
  return entries;
}

/** Sorts linked events by `createdAt` timestamp according to the configured direction. */
export function sortLinkedEvents(
  events: LinkedEventEntry[],
  order: "newest" | "oldest" = "newest",
): LinkedEventEntry[] {
  return events
    .map((event) => ({ event, ts: parseTimestampMs(event.createdAt) }))
    .sort((a, b) => (order === "oldest" ? a.ts - b.ts : b.ts - a.ts))
    .map((item) => item.event);
}

/** Sorts linked events strictly newest-first by `createdAt` timestamp. */
export function sortLinkedEventsNewestFirst(events: LinkedEventEntry[]): LinkedEventEntry[] {
  return sortLinkedEvents(events, "newest");
}

/** Returns the character offset where YAML frontmatter ends (0 if none). */
export function getFrontmatterBodyStart(rawText: string): number {
  const fmMatch = rawText.match(/^---\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)/);
  return fmMatch ? fmMatch[0].length : 0;
}
