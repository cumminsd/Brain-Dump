import type { EditorState } from "@codemirror/state";
import { formatEventDisplayName, parseTimestampMs } from "../features/dateHelpers";
import type { LinkedEventEntry } from "../features/types";

/** Locates the protected `<!-- braindump:events:start -->` or `## Events` footer span in a CodeMirror document. */
export function findProtectedEventsFooterSpan(doc: EditorState["doc"]): { from: number; to: number } | null {
  let inFence = false;
  let fenceChar = "";
  let fenceLen = 0;
  let markerStartLine = -1;
  let headingStartLine = -1;

  for (let n = 1; n <= doc.lines; n += 1) {
    const text = doc.line(n).text;
    const fenceOpen = /^\s{0,3}(`{3,}|~{3,})(.*)$/.exec(text);
    if (fenceOpen) {
      const ch = fenceOpen[1][0];
      const len = fenceOpen[1].length;
      if (!inFence && !(ch === "`" && fenceOpen[2].includes("`"))) {
        inFence = true;
        fenceChar = ch;
        fenceLen = len;
        continue;
      }
      if (inFence && ch === fenceChar && len >= fenceLen && text.trim().split("").every((c) => c === fenceChar)) {
        inFence = false;
        continue;
      }
    }
    if (inFence) continue;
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
  let inTailFence = false;
  let tailChar = "";
  let tailLen = 0;
  for (let j = headingStartLine + 1; j <= doc.lines; j += 1) {
    const text = doc.line(j).text;
    const fenceOpen = /^\s{0,3}(`{3,}|~{3,})(.*)$/.exec(text);
    if (fenceOpen) {
      const ch = fenceOpen[1][0];
      const len = fenceOpen[1].length;
      if (!inTailFence && !(ch === "`" && fenceOpen[2].includes("`"))) {
        inTailFence = true;
        tailChar = ch;
        tailLen = len;
        continue;
      }
      if (inTailFence && ch === tailChar && len >= tailLen && text.trim().split("").every((c) => c === tailChar)) {
        inTailFence = false;
        continue;
      }
    }
    if (inTailFence) continue;
    if (/^##\s+/.test(text.trim())) {
      endLine = j - 1;
      break;
    }
  }

  return { from: doc.line(startLine).from, to: doc.line(endLine).to };
}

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

/** Sorts linked events strictly newest-first by `createdAt` timestamp. */
export function sortLinkedEventsNewestFirst(events: LinkedEventEntry[]): LinkedEventEntry[] {
  return events
    .map((event) => ({ event, ts: parseTimestampMs(event.createdAt) }))
    .sort((a, b) => b.ts - a.ts)
    .map((item) => item.event);
}

/** Returns the character offset where YAML frontmatter ends (0 if none). */
export function getFrontmatterBodyStart(rawText: string): number {
  const fmMatch = rawText.match(/^---\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)/);
  return fmMatch ? fmMatch[0].length : 0;
}
