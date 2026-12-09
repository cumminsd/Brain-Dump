import { useMemo, type MouseEvent } from "react";
import { ThemeIcon, type AppIconName } from "../theme";
import { renderMiniMarkdown } from "./miniMarkdown";
import type { CodeBlockRendererProps } from "./types";

export type CalloutType =
  | "note"
  | "info"
  | "tip"
  | "warning"
  | "caution"
  | "important"
  | "decision";

const CALLOUT_LABELS: Record<CalloutType, string> = {
  note: "Note",
  info: "Info",
  tip: "Tip",
  warning: "Warning",
  caution: "Caution",
  important: "Important",
  decision: "Decision",
};

const CALLOUT_ICONS: Record<CalloutType, AppIconName> = {
  note: "fileNote",
  info: "help",
  tip: "ai",
  warning: "warning",
  caution: "error",
  important: "pin",
  decision: "check",
};

function normalizeCalloutType(raw: string): CalloutType {
  const lower = raw.trim().toLowerCase();
  if (lower in CALLOUT_LABELS) {
    return lower as CalloutType;
  }
  return "note";
}

export interface ParsedCallout {
  type: CalloutType;
  title: string;
  body: string;
}

export function parseCalloutBlock(code: string): ParsedCallout {
  const lines = code.replace(/\r\n/g, "\n").split("\n");
  let type: CalloutType = "note";
  let title = "";
  let bodyStart = 0;

  const firstTrimmed = (lines[0] ?? "").trim();
  const obsidianMatch = /^\[!([a-zA-Z]+)\](?:\s+(.*))?$/.exec(firstTrimmed);
  if (obsidianMatch) {
    type = normalizeCalloutType(obsidianMatch[1]);
    title = (obsidianMatch[2] ?? "").trim();
    bodyStart = 1;
  } else {
    while (bodyStart < lines.length) {
      const line = lines[bodyStart].trim();
      if (line === "") {
        bodyStart += 1;
        continue;
      }
      const typeMatch = /^type:\s*([a-zA-Z]+)$/i.exec(line);
      if (typeMatch) {
        type = normalizeCalloutType(typeMatch[1]);
        bodyStart += 1;
        continue;
      }
      const titleMatch = /^title:\s*(.+)$/i.exec(line);
      if (titleMatch) {
        title = titleMatch[1].trim();
        bodyStart += 1;
        continue;
      }
      break;
    }
  }

  return {
    type,
    title: title || CALLOUT_LABELS[type],
    body: lines.slice(bodyStart).join("\n").trim(),
  };
}

export function CalloutBlock({
  code,
  onEditSource,
  onOpenExternalUrl,
  onOpenWikiLink,
}: CodeBlockRendererProps) {
  const parsed = useMemo(() => parseCalloutBlock(code), [code]);
  const renderedBody = useMemo(
    () =>
      parsed.body
        ? renderMiniMarkdown(parsed.body, { onOpenExternalUrl, onOpenWikiLink })
        : null,
    [onOpenExternalUrl, onOpenWikiLink, parsed.body],
  );

  const handleClick = (e: MouseEvent<HTMLDivElement>) => {
    if ((e.target as HTMLElement | null)?.closest("button, a")) return;
    onEditSource?.();
  };

  return (
    <aside
      className={`bd-block bd-callout-block bd-callout-${parsed.type}`}
      data-testid="callout-block"
      data-callout-type={parsed.type}
      onClick={handleClick}
      title={onEditSource ? "Click to edit" : undefined}
      style={onEditSource ? { cursor: "pointer" } : undefined}
    >
      <div className="bd-callout-header">
        <ThemeIcon name={CALLOUT_ICONS[parsed.type]} size={15} />
        <span className="bd-callout-title">{parsed.title}</span>
      </div>
      {renderedBody && <div className="bd-callout-body">{renderedBody}</div>}
    </aside>
  );
}
