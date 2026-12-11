import { useMemo } from "react";
import { ThemeIcon } from "../../theme";
import { formatDisplayTimestamp, formatShortTime, parseTimestampMs } from "../dateHelpers";
import { getEventCategoryMeta } from "../eventCategories";
import { MarkdownPreviewProvider, useMarkdownPreviewContext } from "../MarkdownPreviewContext";
import type { DailyEventEntry, EventSortOrder, LinkedEventEntry } from "../types";
import { truncateEventSummaryBody } from "./eventSummary";
import { PrintableMarkdown } from "./PrintableMarkdown";
import type { DailyPrintMode, NotePrintMode, PrintDocumentTarget } from "./types";

export interface PrintDocumentViewProps {
  target: PrintDocumentTarget;
  noteMode: NotePrintMode;
  dailyMode: DailyPrintMode;
}

type PrintableEvent = DailyEventEntry | LinkedEventEntry;

function sortEvents(events: PrintableEvent[], sortOrder: EventSortOrder): PrintableEvent[] {
  return [...events].sort((a, b) => {
    const diff = parseTimestampMs(a.createdAt) - parseTimestampMs(b.createdAt);
    return sortOrder === "newest" ? -diff : diff;
  });
}

function CategoryBadge({ category }: { category?: string }) {
  const meta = getEventCategoryMeta(category);
  if (!category && !meta.label) return null;
  return <span className="bd-print-category-badge">{meta.label}</span>;
}

function PrintEventCard({
  event,
  showDate,
  summary,
}: {
  event: PrintableEvent;
  showDate: boolean;
  summary: boolean;
}) {
  const ctx = useMarkdownPreviewContext();
  const categoryMeta = getEventCategoryMeta(event.category);
  const body = event.body ?? "";
  const summaryBody = useMemo(
    () => (summary ? truncateEventSummaryBody(body) : { markdown: body, truncated: false }),
    [body, summary],
  );
  const todos = event.todos ?? [];

  return (
    <article
      className={`bd-print-event-card ${summary ? "bd-print-event-summary" : "bd-print-event-full"}`}
      data-testid={summary ? "print-event-summary" : "print-event-full"}
    >
      <header className="bd-print-event-card-header">
        <ThemeIcon name={categoryMeta.icon} size={14} />
        <strong className="bd-print-event-title">{event.title}</strong>
        <span className="bd-print-event-time">
          {showDate
            ? formatDisplayTimestamp(event.createdAt, ctx.timeFormat)
            : formatShortTime(event.createdAt, ctx.timeFormat)}
        </span>
        <CategoryBadge category={event.category} />
      </header>

      <div className="bd-print-event-body">
        {summaryBody.markdown.trim() ? (
          <>
            <PrintableMarkdown markdown={summaryBody.markdown} stripManagedFooter={false} />
            {summaryBody.truncated && <p className="bd-print-truncated-hint">…</p>}
          </>
        ) : (
          <p className="bd-print-empty-hint">No additional notes.</p>
        )}

        {todos.length > 0 && (
          <ul className="bd-print-list bd-print-summary-todos">
            {todos.map((t) => (
              <li key={t.id} className="bd-print-task-item">
                <input type="checkbox" checked={t.completed} readOnly aria-label={t.text} />
                <span className={t.completed ? "bd-print-task-done" : undefined}>{t.text}</span>
              </li>
            ))}
          </ul>
        )}
      </div>
    </article>
  );
}

export function PrintDocumentView({ target, noteMode, dailyMode }: PrintDocumentViewProps) {
  const parentCtx = useMarkdownPreviewContext();
  const lightCtx = useMemo(
    () => ({ ...parentCtx, themeMode: "light" as const }),
    [parentCtx],
  );

  return (
    <MarkdownPreviewProvider value={lightCtx}>
      <div className="bd-print-surface" data-theme="light">
        {target.kind === "note" && (
          <>
            <PrintableMarkdown markdown={target.markdown} stripManagedFooter={true} />
            {noteMode !== "note-only" && target.linkedEvents.length > 0 && (
              <section className="bd-print-events-section" data-testid="print-events-section">
                <h2 className="bd-print-events-heading">Events</h2>
                {sortEvents(target.linkedEvents, target.sortOrder).map((ev) => (
                  <PrintEventCard
                    key={ev.id}
                    event={ev}
                    showDate={true}
                    summary={noteMode === "note-event-summaries"}
                  />
                ))}
              </section>
            )}
          </>
        )}

        {target.kind === "event" && (
          <>
            <header className="bd-print-event-header-bar" data-testid="print-event-header">
              <span className="bd-print-event-time">
                {formatDisplayTimestamp(target.createdAt, parentCtx.timeFormat)}
              </span>
              <CategoryBadge category={target.category} />
            </header>
            <PrintableMarkdown markdown={target.markdown} stripManagedFooter={false} />
          </>
        )}

        {target.kind === "daily" && (
          <>
            <h1 className="bd-print-daily-title">{target.date}</h1>
            {target.events.length === 0 ? (
              <p className="bd-print-empty-hint">No events recorded for {target.date}.</p>
            ) : (
              <section className="bd-print-events-section" data-testid="print-events-section">
                {sortEvents(target.events, target.sortOrder).map((ev) => (
                  <PrintEventCard
                    key={ev.id}
                    event={ev}
                    showDate={false}
                    summary={dailyMode === "event-summaries"}
                  />
                ))}
              </section>
            )}
          </>
        )}
      </div>
    </MarkdownPreviewProvider>
  );
}
