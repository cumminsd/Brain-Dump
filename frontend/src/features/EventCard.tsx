import { ThemeIcon } from "../theme";
import { formatDisplayTimestamp, formatShortTime } from "./dateHelpers";
import type { DailyEventEntry, LinkedEventEntry } from "./types";

export interface EventCardProps {
  event: DailyEventEntry | LinkedEventEntry;
  showDate?: boolean;
  testId?: string;
  isCompleted: (todoId: string, initialCompleted: boolean) => boolean;
  onToggleTodo: (todoId: string, completed: boolean) => void | Promise<void>;
  onOpenEvent: (eventPath: string) => void;
}

/**
 * Shared event card used by both DailyNoteView and NoteEventsFooter so
 * event rendering stays identical across both views.
 */
export function EventCard({
  event,
  showDate = false,
  testId = "daily-event-card",
  isCompleted,
  onToggleTodo,
  onOpenEvent,
}: EventCardProps) {
  return (
    <article className="bd-daily-card" data-testid={testId}>
      <div className="bd-daily-card-header">
        <button
          type="button"
          className="bd-btn-link"
          style={{ fontSize: "15px" }}
          onClick={() => onOpenEvent(event.path)}
        >
          <strong>{event.title}</strong>
        </button>
        <button
          type="button"
          className="bd-btn"
          aria-label="Open Event Tab"
          title="Open Event Tab"
          style={{
            display: "inline-flex",
            alignItems: "center",
            justifyContent: "center",
            padding: "4px 6px",
          }}
          onClick={() => onOpenEvent(event.path)}
        >
          <ThemeIcon name="undock" size={14} />
        </button>
      </div>

      <div className="bd-feature-controls">
        <span className="bd-pill" style={{ fontSize: "13px" }}>
          {showDate ? formatDisplayTimestamp(event.createdAt) : formatShortTime(event.createdAt)}
        </span>
      </div>

      <div
        className="bd-event-card-body"
        style={{
          lineHeight: 1.5,
          maxHeight: "calc(var(--bd-event-card-max-lines, 20) * 1.5em)",
          overflowY: "auto",
          display: "flex",
          flexDirection: "column",
          gap: "8px",
        }}
      >
        {event.body ? <p style={{ whiteSpace: "pre-wrap", margin: 0 }}>{event.body}</p> : null}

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
                      void onToggleTodo(todo.id, e.target.checked);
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
    </article>
  );
}
