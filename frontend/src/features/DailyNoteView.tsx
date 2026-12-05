import { useMemo } from "react";
import { ThemeIcon } from "../theme";
import {
  getLocalTodayIsoDate,
  parseTimestampMs,
  shiftIsoDate,
} from "./dateHelpers";
import { EventCard } from "./EventCard";
import { useOptimisticTodoToggle } from "./useOptimisticTodoToggle";
import type { DailyNoteViewProps } from "./types";

export function DailyNoteView({
  date,
  events,
  onNavigateDate,
  onOpenEvent,
  onToggleTodo,
  todayDate,
}: DailyNoteViewProps) {
  const { isCompleted, toggleError, handleToggle } = useOptimisticTodoToggle(onToggleTodo);

  // Virtual Daily Notes must strictly sort oldest at top -> newest at bottom.
  const sortedEvents = useMemo(() => {
    return [...events].sort(
      (a, b) => parseTimestampMs(a.createdAt) - parseTimestampMs(b.createdAt),
    );
  }, [events]);

  const resolvedToday = todayDate ?? getLocalTodayIsoDate();

  return (
    <section className="bd-feature-panel" aria-label={`Daily Note ${date}`}>
      <header className="bd-feature-toolbar">
        <div className="bd-feature-controls">
          <h1
            style={{
              margin: 0,
              fontSize: "calc(var(--bd-font-size-document, 15px) * 1.8)",
              fontWeight: 700,
              lineHeight: 1.3,
            }}
          >
            {date}
          </h1>
          <span className="bd-pill">Read-Only</span>
        </div>
        <div className="bd-feature-controls">
          <button
            type="button"
            className="bd-btn"
            aria-label="Previous Day"
            title="Previous Day"
            style={{ display: "inline-flex", alignItems: "center", padding: "4px 6px" }}
            onClick={() => onNavigateDate(shiftIsoDate(date, -1))}
          >
            <ThemeIcon name="chevronLeft" size={14} />
          </button>
          <button
            type="button"
            className="bd-btn"
            aria-label="Today"
            title="Today"
            style={{ display: "inline-flex", alignItems: "center", padding: "4px 6px" }}
            onClick={() => onNavigateDate(resolvedToday)}
          >
            <ThemeIcon name="calendar" size={14} />
          </button>
          <button
            type="button"
            className="bd-btn"
            aria-label="Next Day"
            title="Next Day"
            style={{ display: "inline-flex", alignItems: "center", padding: "4px 6px" }}
            onClick={() => onNavigateDate(shiftIsoDate(date, 1))}
          >
            <ThemeIcon name="chevronRight" size={14} />
          </button>
        </div>
      </header>

      {toggleError ? (
        <div role="alert" className="bd-alert-error">
          Failed to update todo: {toggleError}
        </div>
      ) : null}

      {sortedEvents.length === 0 ? (
        <p style={{ color: "var(--bd-text-faint, #7f848e)" }}>No events recorded for {date}.</p>
      ) : (
        sortedEvents.map((event) => (
          <EventCard
            key={event.id}
            event={event}
            showDate={false}
            testId="daily-event-card"
            isCompleted={isCompleted}
            onToggleTodo={handleToggle}
            onOpenEvent={onOpenEvent}
          />
        ))
      )}
    </section>
  );
}
