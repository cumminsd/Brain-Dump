import { useEffect, useMemo, useState } from "react";
import { parseTimestampMs } from "./dateHelpers";
import { EventCard } from "./EventCard";
import { useOptimisticTodoToggle } from "./useOptimisticTodoToggle";
import type { NoteEventsFooterProps } from "./types";

export function NoteEventsFooter({
  events,
  onOpenEvent,
  onToggleTodo,
  isLiveUpdating = true,
  isLoadingEvents = false,
}: NoteEventsFooterProps) {
  const { isCompleted, toggleError, handleToggle } = useOptimisticTodoToggle(onToggleTodo);

  // Hybrid Note ## Events footer must strictly sort newest at top.
  const sortedEvents = useMemo(() => {
    return [...events].sort(
      (a, b) => parseTimestampMs(b.createdAt) - parseTimestampMs(a.createdAt),
    );
  }, [events]);

  const INITIAL_RENDER_COUNT = 12;
  const RENDER_CHUNK_SIZE = 16;
  const [renderedCount, setRenderedCount] = useState(INITIAL_RENDER_COUNT);

  useEffect(() => {
    if (renderedCount >= sortedEvents.length) return;
    const raf = window.requestAnimationFrame(() => {
      setRenderedCount((prev) => Math.min(sortedEvents.length, prev + RENDER_CHUNK_SIZE));
    });
    return () => window.cancelAnimationFrame(raf);
  }, [renderedCount, sortedEvents.length]);

  const showLoadingBadge = isLoadingEvents || renderedCount < sortedEvents.length;

  return (
    <section
      className="bd-note-events-footer"
      aria-label="Linked Events Footer"
      style={{ marginTop: "32px" }}
    >
      <div className="bd-daily-card-header">
        <h2
          style={{
            margin: 0,
            fontSize: "1.35em",
            fontWeight: 600,
            lineHeight: 1.3,
            color: "var(--bd-text, #dcdfe4)",
          }}
        >
          Events
        </h2>
        {showLoadingBadge ? (
          <span
            className="bd-live-badge"
            role="status"
            style={{ fontWeight: 700, color: "var(--bd-pill-text, #e5c07b)" }}
          >
            Loading events...
          </span>
        ) : isLiveUpdating ? (
          <span className="bd-live-badge">● Live Updating</span>
        ) : null}
      </div>

      {toggleError ? (
        <div role="alert" className="bd-alert-error">
          Failed to update todo: {toggleError}
        </div>
      ) : null}

      {sortedEvents.length === 0 ? (
        <p style={{ color: "var(--bd-text-faint, #7f848e)", fontSize: "12px" }}>No linked events yet.</p>
      ) : (
        sortedEvents.slice(0, renderedCount).map((event) => (
          <EventCard
            key={event.id}
            event={event}
            showDate={true}
            testId="note-footer-event"
            isCompleted={isCompleted}
            onToggleTodo={handleToggle}
            onOpenEvent={onOpenEvent}
          />
        ))
      )}
    </section>
  );
}
