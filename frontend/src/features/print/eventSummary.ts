import { updateFenceState, type FenceState } from "../../editor/eventsFooterParser";
import { formatDisplayTimestamp, formatEventDisplayName } from "../dateHelpers";
import { getEventCategoryMeta } from "../eventCategories";
import type { PrintDocumentTarget } from "./types";

/** Removes a leading YAML frontmatter block (`---\n...\n---`) if present. */
export function stripFrontmatter(markdown: string): string {
  const normalized = markdown.replace(/\r\n/g, "\n");
  if (!normalized.startsWith("---\n")) {
    return markdown;
  }
  const endIdx = normalized.indexOf("\n---\n", 4);
  if (endIdx !== -1) {
    return normalized.slice(endIdx + 5).replace(/^\n+/, "");
  }
  if (normalized.endsWith("\n---")) {
    return "";
  }
  return markdown;
}

function includePrecedingDivider(lines: string[], startLineIdx: number): number {
  for (let j = startLineIdx - 1; j >= 0; j -= 1) {
    const trimmed = lines[j].trim();
    if (trimmed === "") continue;
    if (trimmed === "---") return j;
    break;
  }
  return startLineIdx;
}

/**
 * Removes the auto-managed Events footer from a Note, whether delimited by
 * `<!-- braindump:events:start -->` / `<!-- braindump:events:end -->` or a
 * trailing `## Events` section (with optional `---` divider).
 */
export function stripEventsFooter(markdown: string): string {
  const lines = markdown.split(/\r?\n/);
  const fence: FenceState = { inFence: false, fenceChar: "", fenceLen: 0 };
  let markerStart = -1;
  let headingStart = -1;

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i];
    if (updateFenceState(line, fence) || fence.inFence) continue;
    const trimmed = line.trim();
    if (markerStart < 0 && trimmed === "<!-- braindump:events:start -->") {
      markerStart = i;
    } else if (markerStart >= 0 && trimmed === "<!-- braindump:events:end -->") {
      const cutFrom = includePrecedingDivider(lines, markerStart);
      const remaining = [...lines.slice(0, cutFrom), ...lines.slice(i + 1)];
      return remaining.join("\n").trimEnd();
    } else if (markerStart < 0 && headingStart < 0 && trimmed === "## Events") {
      headingStart = i;
    }
  }

  if (headingStart < 0) {
    return markdown;
  }

  const cutFrom = includePrecedingDivider(lines, headingStart);
  let cutTo = lines.length;
  const tailFence: FenceState = { inFence: false, fenceChar: "", fenceLen: 0 };
  for (let j = headingStart + 1; j < lines.length; j += 1) {
    const line = lines[j];
    if (updateFenceState(line, tailFence) || tailFence.inFence) continue;
    if (/^##\s+/.test(line.trim())) {
      cutTo = j;
      break;
    }
  }

  const remaining = [...lines.slice(0, cutFrom), ...lines.slice(cutTo)];
  return remaining.join("\n").trimEnd();
}

export const SUMMARY_PREVIEW_MAX_LINES = 20;
export const SUMMARY_PREVIEW_MAX_CHARS = 4000;

/**
 * Truncates an event body to the summary preview limit (20 lines / 4000 chars)
 * while preserving Markdown formatting for PrintableMarkdown.
 */
export function truncateEventSummaryBody(
  body: string,
  maxLines = SUMMARY_PREVIEW_MAX_LINES,
  maxChars = SUMMARY_PREVIEW_MAX_CHARS,
): { markdown: string; truncated: boolean } {
  const cleaned = stripFrontmatter(body).trim();
  if (!cleaned) {
    return { markdown: "", truncated: false };
  }

  let end = Math.min(cleaned.length, maxChars);
  let lineCount = 0;
  for (let i = 0; i < end; i += 1) {
    if (cleaned.charCodeAt(i) === 10) {
      lineCount += 1;
      if (lineCount >= maxLines) {
        end = i;
        break;
      }
    }
  }

  const truncated = end < cleaned.length;
  return {
    markdown: truncated ? cleaned.slice(0, end).trimEnd() : cleaned,
    truncated,
  };
}

export interface EventExcerpt {
  lines: string[];
  truncated: boolean;
}

export interface EventExcerptOptions {
  maxLines?: number;
  maxChars?: number;
}

/**
 * Extracts a compact, non-empty line excerpt from an event body.
 */
export function buildEventExcerpt(
  body: string,
  options: EventExcerptOptions = {},
): EventExcerpt {
  const maxLines = options.maxLines ?? 4;
  const maxChars = options.maxChars ?? 280;
  const cleaned = stripFrontmatter(body).trim();
  if (!cleaned) {
    return { lines: [], truncated: false };
  }

  const rawLines = cleaned
    .split(/\r?\n/)
    .map((line) => line.trimEnd())
    .filter((line) => line.trim() !== "");

  const out: string[] = [];
  let charCount = 0;
  let truncated = false;

  for (let i = 0; i < rawLines.length; i++) {
    if (out.length >= maxLines) {
      truncated = true;
      break;
    }
    const line = rawLines[i];
    const remaining = maxChars - charCount;
    if (remaining <= 0) {
      truncated = true;
      break;
    }
    if (line.length > remaining) {
      out.push(`${line.slice(0, Math.max(0, remaining - 1)).trimEnd()}…`);
      truncated = true;
      break;
    }
    out.push(line);
    charCount += line.length + 1;
  }

  return { lines: out, truncated };
}

function sanitizeFilename(raw: string): string {
  return raw
    .replace(/[/\\*?"<>|]/g, "-")
    .replace(/\s+/g, " ")
    .trim();
}

function extractFirstHeading(markdown: string): string {
  const body = stripFrontmatter(markdown);
  for (const line of body.split(/\r?\n/)) {
    const match = /^#\s+(.+)$/.exec(line.trim());
    if (match) return match[1].trim();
  }
  return "";
}

/**
 * Formats the default PDF filename for the OS Print dialog:
 * - Note: `<Note name>`
 * - Event: `yyyy-mm-dd hh:mm - <Event category> - <Title>`
 * - Daily Note: `yyyy-mm-dd - Daily Note`
 */
export function formatPrintFilename(target: PrintDocumentTarget): string {
  if (target.kind === "note") {
    const name = target.title.replace(/\.md$/i, "").trim() || "Note";
    return sanitizeFilename(name);
  }

  if (target.kind === "daily") {
    return sanitizeFilename(`${target.date} - Daily Note`);
  }

  const timestamp = target.createdAt
    ? formatDisplayTimestamp(target.createdAt, "24h")
    : formatEventDisplayName(target.path, "24h");
  const category = getEventCategoryMeta(target.category).label;
  const heading = extractFirstHeading(target.markdown);
  const fallbackTitle = target.title.replace(/\.md$/i, "").trim();
  const title =
    heading ||
    (fallbackTitle && fallbackTitle !== timestamp ? fallbackTitle : "");

  const parts = [timestamp, category];
  if (title) parts.push(title);
  return sanitizeFilename(parts.join(" - "));
}
