import { useMemo } from "react";
import {
  formatShortTime,
  getLocalTodayIsoDate,
  parseTimestampMs,
  shiftIsoDate,
} from "./dateHelpers";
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
          <strong>daily://{date}</strong>
          <span className="bd-pill">Read-Only</span>
        </div>
        <div className="bd-feature-controls">
          <button
            type="button"
            className="bd-btn"
            onClick={() => onNavigateDate(shiftIsoDate(date, -1))}
          >
            &lt; Prev
          </button>
          <button
            type="button"
            className="bd-btn"
            onClick={() => onNavigateDate(resolvedToday)}
          >
            Today
          </button>
          <button
            type="button"
            className="bd-btn"
            onClick={() => onNavigateDate(shiftIsoDate(date, 1))}
          >
            Next &gt;
          </button>
        </div>
      </header>

      {toggleError ? (
        <div role="alert" className="bd-alert-error">
          Failed to update todo: {toggleError}
        </div>
      ) : null}

      {sortedEvents.length === 0 ? (
        <p style={{ color: "#7f848e" }}>No events recorded for {date}.</p>
      ) : (
        sortedEvents.map((event) => (
          <article
            key={event.id}
            className="bd-daily-card"
            data-testid="daily-event-card"
          >
            <div className="bd-daily-card-header">
              <div className="bd-feature-controls">
                <span className="bd-pill">{formatShortTime(event.createdAt)}</span>
                <strong>{event.title}</strong>
              </div>
              <button
                type="button"
                className="bd-btn"
                onClick={() => onOpenEvent(event.path)}
              >
                Open Event Tab
              </button>
            </div>

            {event.body ? <p style={{ whiteSpace: "pre-wrap" }}>{event.body}</p> : null}

            {event.links && event.links.length > 0 ? (
              <div className="bd-feature-controls">
                {event.links.map((link) => (
                  <span key={link} className="bd-pill">
                    {link}
                  </span>
                ))}
              </div>
            ) : null}

            {event.todos && event.todos.length > 0 ? (
              <div className="bd-todo-group">
                {event.todos.map((todo) => {
                  const completed = isCompleted(todo.id, todo.completed);
                  return (
                    <label
                      key={todo.id}
                      className={`bd-todo-main${completed ? " bd-todo-row--completed" : ""}`}
                    >
                      <input
                        type="checkbox"
                        checked={completed}
                        aria-label={`Toggle todo ${todo.text}`}
                        onChange={(e) => {
                          void handleToggle(todo.id, e.target.checked);
                        }}
                      />
                      <span className="bd-todo-text">{todo.text}</span>
                      {todo.category ? (
                        <span className="bd-pill bd-pill-category">{todo.category}</span>
                      ) : null}
                      {todo.due ? <span className="bd-pill">due: {todo.due}</span> : null}
                    </label>
                  );
                })}
              </div>
            ) : null}
          </article>
        ))
      )}
    </section>
  );
}
