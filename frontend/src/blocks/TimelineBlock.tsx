import { useMemo, type MouseEvent } from "react";
import { renderMiniMarkdown } from "./miniMarkdown";
import { parseTimelineBlock, type TimelineEntry } from "./timelineParser";
import type { CodeBlockRendererProps } from "./types";

function renderTimelineItem(
  item: TimelineEntry,
  idx: number,
  isSubItem: boolean,
  onOpenExternalUrl?: (url: string) => void,
  onOpenWikiLink?: (target: string) => void,
) {
  return (
    <li
      key={`${idx}-${item.date}-${item.title}`}
      className={isSubItem ? "bd-timeline-subitem" : "bd-timeline-item"}
    >
      <span
        className={isSubItem ? "bd-timeline-subdot" : "bd-timeline-dot"}
        aria-hidden="true"
      />
      <div className="bd-timeline-content">
        <div className="bd-timeline-row">
          {item.date && <span className="bd-timeline-date">{item.date}</span>}
          {item.title && <span className="bd-timeline-item-title">{item.title}</span>}
        </div>
        {item.details && (
          <div className="bd-timeline-details">
            {renderMiniMarkdown(item.details, { onOpenExternalUrl, onOpenWikiLink })}
          </div>
        )}
        {item.children.length > 0 && (
          <ol className="bd-timeline-sublist">
            {item.children.map((child, cIdx) =>
              renderTimelineItem(child, cIdx, true, onOpenExternalUrl, onOpenWikiLink),
            )}
          </ol>
        )}
      </div>
    </li>
  );
}

export function TimelineBlock({
  code,
  onEditSource,
  onOpenExternalUrl,
  onOpenWikiLink,
}: CodeBlockRendererProps) {
  const parsed = useMemo(() => parseTimelineBlock(code), [code]);

  const handleClick = (e: MouseEvent<HTMLDivElement>) => {
    if ((e.target as HTMLElement | null)?.closest("button, a")) return;
    onEditSource?.();
  };

  return (
    <div
      className="bd-block bd-timeline-block"
      data-testid="timeline-block"
      onClick={handleClick}
      title={onEditSource ? "Click to edit" : undefined}
      style={onEditSource ? { cursor: "pointer" } : undefined}
    >
      {parsed.title && (
        <div className="bd-timeline-header">
          <span className="bd-timeline-title">{parsed.title}</span>
          <span className="bd-timeline-count">{parsed.items.length}</span>
        </div>
      )}

      {parsed.items.length === 0 ? (
        <div className="bd-timeline-empty">
          No timeline entries. Add lines like: - 2026-12-01 | Milestone | Details
        </div>
      ) : (
        <ol
          className={
            parsed.orientation === "horizontal"
              ? "bd-timeline-list bd-timeline-list-horizontal"
              : "bd-timeline-list"
          }
        >
          {parsed.items.map((item, idx) =>
            renderTimelineItem(item, idx, false, onOpenExternalUrl, onOpenWikiLink),
          )}
        </ol>
      )}
    </div>
  );
}
