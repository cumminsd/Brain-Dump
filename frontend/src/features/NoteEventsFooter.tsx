import { useMemo } from "react";
import { formatDisplayTimestamp, parseTimestampMs } from "./dateHelpers";
import { useOptimisticTodoToggle } from "./useOptimisticTodoToggle";
import type { NoteEventsFooterProps } from "./types";

export function NoteEventsFooter({
  events,
  onOpenEvent,
  onToggleTodo,
  isLiveUpdating = true,
}: NoteEventsFooterProps) {
  const { isCompleted, toggleError, handleToggle } = useOptimisticTodoToggle(onToggleTodo);

  // Hybrid Note ## Events footer must strictly sort newest at top.
  const sortedEvents = useMemo(() => {
    return [...events].sort(
      (a, b) => parseTimestampMs(b.createdAt) - parseTimestampMs(a.createdAt),
    );
  }, [events]);

  return (
    <section className="bd-note-events-footer" aria-label="Linked Events Footer">
      <div className="bd-daily-card-header">
        <strong style={{ color: "#61afef", fontSize: "12px" }}>
          ## Events (Newest First)
        </strong>
        {isLiveUpdating ? (
          <span className="bd-live-badge">● Live Updating</span>
        ) : null}
      </div>

      {toggleError ? (
        <div role="alert" className="bd-alert-error">
          Failed to update todo: {toggleError}
        </div>
      ) : null}

      {sortedEvents.length === 0 ? (
        <p style={{ color: "#7f848e", fontSize: "12px" }}>No linked events yet.</p>
      ) : (
        sortedEvents.map((event) => (
          <div
            key={event.id}
            className="bd-daily-card"
            data-testid="note-footer-event"
          >
            <button
              type="button"
              className="bd-btn-link"
              onClick={() => onOpenEvent(event.path)}
            >
              {formatDisplayTimestamp(event.createdAt)} — {event.title}
            </button>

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
          </div>
        ))
      )}
    </section>
  );
}
