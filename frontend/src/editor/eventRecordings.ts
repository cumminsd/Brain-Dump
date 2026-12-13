const TRANSCRIPT_SPEAKER_LINE_RE =
  /^(\s*-\s+\*\*\[\d{2}:\d{2}\]\s+)(.+?)(:\*\*\s*.*)$/;

function stripWikiLinkBrackets(raw: string): string {
  const unquoted = raw.trim().replace(/^["']|["']$/g, "").trim();
  const wiki = /^\[\[([^\]|]+)(?:\|[^\]]+)?\]\]$/.exec(unquoted);
  return (wiki ? wiki[1] : unquoted).trim();
}

/**
 * Extracts all attached audio asset paths from an Event's YAML frontmatter
 * (supporting both scalar `audio: "[[...]]"` and YAML list `audio:\n  - "[[...]]"`).
 */
export function parseEventAudioPaths(markdown: string): string[] {
  const norm = markdown.replace(/\r\n/g, "\n");
  if (!norm.startsWith("---\n")) {
    return [];
  }
  const lines = norm.slice(4).split("\n");
  let endIdx = -1;
  for (let i = 0; i < lines.length; i++) {
    const t = lines[i].trim();
    if (t === "---" || t === "...") {
      endIdx = i;
      break;
    }
  }
  if (endIdx < 0) return [];

  const fmLines = lines.slice(0, endIdx);
  const out: string[] = [];
  const seen = new Set<string>();
  const addPath = (raw: string) => {
    const cleaned = stripWikiLinkBrackets(raw);
    if (cleaned && !seen.has(cleaned)) {
      seen.add(cleaned);
      out.push(cleaned);
    }
  };

  for (let i = 0; i < fmLines.length; i++) {
    const trimmed = fmLines[i].trim();
    if (!trimmed.startsWith("audio:")) continue;
    const rest = trimmed.slice("audio:".length).trim();
    if (rest) {
      addPath(rest);
      break;
    }
    for (let j = i + 1; j < fmLines.length; j++) {
      const sub = fmLines[j].trim();
      if (sub.startsWith("- ")) {
        addPath(sub.slice(2));
      } else if (sub === "") {
        continue;
      } else {
        break;
      }
    }
    break;
  }

  return out;
}

/** Extracts unique speaker labels in order of appearance from `## Transcript` lines. */
export function extractTranscriptSpeakers(markdown: string): string[] {
  const speakers: string[] = [];
  const seen = new Set<string>();
  for (const line of markdown.split(/\r?\n/)) {
    const m = TRANSCRIPT_SPEAKER_LINE_RE.exec(line);
    if (!m) continue;
    const speaker = m[2].trim();
    if (speaker && !seen.has(speaker)) {
      seen.add(speaker);
      speakers.push(speaker);
    }
  }
  return speakers;
}

/** Renames a speaker label across all formatted transcript lines in an Event. */
export function renameTranscriptSpeaker(
  markdown: string,
  oldName: string,
  newName: string,
): string {
  const next = newName.trim();
  if (!next || oldName === next) return markdown;
  return markdown
    .split(/\r?\n/)
    .map((line) => {
      const m = TRANSCRIPT_SPEAKER_LINE_RE.exec(line);
      if (!m || m[2].trim() !== oldName) return line;
      return `${m[1]}${next}${m[3]}`;
    })
    .join("\n");
}

function findFrontmatterEndLine(lines: string[]): number {
  if (lines[0]?.trim() !== "---") return 0;
  for (let i = 1; i < lines.length; i++) {
    const t = lines[i].trim();
    if (t === "---" || t === "...") {
      return i + 1;
    }
  }
  return 0;
}

function findHeadingSectionRange(
  lines: string[],
  startFromLine: number,
  headingText: string,
): { headingLine: number; bodyEndLine: number } | null {
  const target = headingText.trim().toLowerCase();
  let headingLine = -1;
  for (let i = startFromLine; i < lines.length; i++) {
    if (/^##\s+/.test(lines[i])) {
      const label = lines[i].replace(/^##\s+/, "").trim().toLowerCase();
      if (label === target) {
        headingLine = i;
        break;
      }
    }
  }
  if (headingLine < 0) return null;
  let bodyEndLine = lines.length;
  for (let i = headingLine + 1; i < lines.length; i++) {
    if (/^##\s+/.test(lines[i])) {
      bodyEndLine = i;
      break;
    }
  }
  return { headingLine, bodyEndLine };
}

/** Extracts the body of the `## Transcript` section from an Event note. */
export function extractEventTranscript(markdown: string): string {
  const lines = markdown.replace(/\r\n/g, "\n").split("\n");
  const fmEnd = findFrontmatterEndLine(lines);
  const range = findHeadingSectionRange(lines, fmEnd, "Transcript");
  if (!range) return "";
  return lines
    .slice(range.headingLine + 1, range.bodyEndLine)
    .join("\n")
    .trim();
}

/**
 * Inserts or updates a `## Summary` section in an Event note (placed right before
 * `## Transcript` when newly inserted).
 */
export function upsertEventSummary(markdown: string, summaryText: string): string {
  const cleanSummary = summaryText.replace(/\r\n/g, "\n").trim();
  if (!cleanSummary) return markdown;

  const lines = markdown.replace(/\r\n/g, "\n").split("\n");
  const fmEnd = findFrontmatterEndLine(lines);
  const summarySection = ["## Summary", "", ...cleanSummary.split("\n"), ""];

  const existingSummary = findHeadingSectionRange(lines, fmEnd, "Summary");
  if (existingSummary) {
    const updated = [
      ...lines.slice(0, existingSummary.headingLine),
      ...summarySection,
      ...lines.slice(existingSummary.bodyEndLine),
    ];
    return updated.join("\n").replace(/\n{3,}/g, "\n\n");
  }

  const transcript = findHeadingSectionRange(lines, fmEnd, "Transcript");
  if (transcript) {
    const updated = [
      ...lines.slice(0, transcript.headingLine),
      ...summarySection,
      ...lines.slice(transcript.headingLine),
    ];
    return updated.join("\n").replace(/\n{3,}/g, "\n\n");
  }

  const base = lines.join("\n").trimEnd();
  return `${base}\n\n${summarySection.join("\n").trimEnd()}\n`;
}
