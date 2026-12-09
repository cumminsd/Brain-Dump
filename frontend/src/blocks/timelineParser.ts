export type TimelineOrientation = "vertical" | "horizontal";

export interface TimelineEntry {
  date: string;
  title: string;
  details: string;
  children: TimelineEntry[];
}

export interface ParsedTimeline {
  title: string;
  orientation: TimelineOrientation;
  items: TimelineEntry[];
}

function parseEntryLine(bulletStripped: string): TimelineEntry {
  if (bulletStripped.includes("|")) {
    const [datePart = "", entryTitle = "", ...rest] = bulletStripped.split("|");
    return {
      date: datePart.trim(),
      title: entryTitle.trim(),
      details: rest.join("|").trim(),
      children: [],
    };
  }

  const colonIdx = bulletStripped.indexOf(":");
  if (colonIdx > 0) {
    return {
      date: bulletStripped.slice(0, colonIdx).trim(),
      title: bulletStripped.slice(colonIdx + 1).trim(),
      details: "",
      children: [],
    };
  }

  return {
    date: "",
    title: bulletStripped,
    details: "",
    children: [],
  };
}

/** Parses `timeline` fenced blocks supporting vertical/horizontal orientation and nested sub-milestones. */
export function parseTimelineBlock(source: string): ParsedTimeline {
  const lines = source.replace(/\r\n/g, "\n").split("\n");
  let title = "";
  let orientation: TimelineOrientation = "vertical";
  const items: TimelineEntry[] = [];
  let activeHeadingEntry: TimelineEntry | null = null;
  let detailLines: string[] = [];

  const flushHeadingEntry = () => {
    if (activeHeadingEntry) {
      activeHeadingEntry.details = detailLines.join("\n").trim();
      items.push(activeHeadingEntry);
      activeHeadingEntry = null;
      detailLines = [];
    }
  };

  for (const rawLine of lines) {
    const trimmed = rawLine.trim();
    if (trimmed.startsWith("//")) continue;

    if (items.length === 0 && !activeHeadingEntry) {
      const titleMatch = /^title:\s*(.+)$/i.exec(trimmed);
      if (titleMatch && !title) {
        title = titleMatch[1].trim();
        continue;
      }
      const orientMatch = /^(?:orientation|layout):\s*(horizontal|vertical)$/i.exec(trimmed);
      if (orientMatch) {
        orientation = orientMatch[1].toLowerCase() as TimelineOrientation;
        continue;
      }
    }

    const headingMatch = /^#{1,6}\s+(.+?)(?:\s*(?:—|--|:|\|)\s*(.+))?$/.exec(trimmed);
    if (headingMatch) {
      flushHeadingEntry();
      activeHeadingEntry = {
        date: headingMatch[1].trim(),
        title: (headingMatch[2] ?? "").trim(),
        details: "",
        children: [],
      };
      continue;
    }

    if (activeHeadingEntry) {
      if (trimmed || detailLines.length > 0) {
        detailLines.push(rawLine.trimEnd());
      }
      continue;
    }

    if (!trimmed) continue;

    const indentedBullet = /^\s+[-*+]\s+(.*)$/.exec(rawLine);
    if (indentedBullet && items.length > 0) {
      items[items.length - 1].children.push(parseEntryLine(indentedBullet[1].trim()));
      continue;
    }

    const bulletStripped = trimmed.replace(/^[-*+]\s+/, "");
    items.push(parseEntryLine(bulletStripped));
  }

  flushHeadingEntry();
  return { title, orientation, items };
}
