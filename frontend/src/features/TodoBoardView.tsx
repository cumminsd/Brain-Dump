import { useMemo, useState } from "react";
import { useOptimisticTodoToggle } from "./useOptimisticTodoToggle";
import type { TodoBoardViewProps, TodoGroupBy, TodoItem, TodoStatusFilter } from "./types";

interface TodoGroup {
  key: string;
  label: string;
  items: TodoItem[];
}

function getGroupKeyAndLabel(todo: TodoItem, groupBy: TodoGroupBy): { key: string; label: string } {
  switch (groupBy) {
    case "category": {
      const cat = todo.category?.trim() || "Uncategorized";
      return { key: cat, label: cat };
    }
    case "priority": {
      const pri = todo.priority?.trim() || "No Priority";
      return { key: pri, label: pri };
    }
    case "due": {
      const due = todo.due?.trim() || "No Due Date";
      return { key: due, label: due };
    }
    case "source": {
      return { key: todo.sourcePath, label: todo.sourceLabel || todo.sourcePath };
    }
  }
}

function matchesSearch(todo: TodoItem, query: string): boolean {
  if (!query) {
    return true;
  }
  const q = query.toLowerCase();
  if (todo.text.toLowerCase().includes(q)) return true;
  if (todo.category?.toLowerCase().includes(q)) return true;
  if (todo.sourceLabel.toLowerCase().includes(q)) return true;
  if (todo.sourcePath.toLowerCase().includes(q)) return true;
  if (todo.linkedNoteLabel?.toLowerCase().includes(q)) return true;
  return false;
}

export function TodoBoardView({
  todos,
  onToggleTodo,
  onOpenSource,
  initialGroupBy = "category",
  initialFilter = "open",
  initialSearch = "",
  title = "Categorized Todos",
  resolvePropertyRenderer,
}: TodoBoardViewProps) {
  const [groupBy, setGroupBy] = useState<TodoGroupBy>(initialGroupBy);
  const [filter, setFilter] = useState<TodoStatusFilter>(initialFilter);
  const [search, setSearch] = useState<string>(initialSearch);

  const { isCompleted, toggleError, handleToggle } = useOptimisticTodoToggle(onToggleTodo);

  const groups = useMemo<TodoGroup[]>(() => {
    const query = search.trim();
    const filtered = todos.filter((todo) => {
      const completed = isCompleted(todo.id, todo.completed);
      if (filter === "open" && completed) return false;
      if (filter === "completed" && !completed) return false;
      return matchesSearch(todo, query);
    });

    const map = new Map<string, TodoGroup>();
    for (const todo of filtered) {
      const { key, label } = getGroupKeyAndLabel(todo, groupBy);
      const existing = map.get(key);
      if (existing) {
        existing.items.push(todo);
      } else {
        map.set(key, { key, label, items: [todo] });
      }
    }

    const priorityRank = (label: string): number => {
      switch (label.toLowerCase()) {
        case "high":
          return 0;
        case "medium":
          return 1;
        case "low":
          return 2;
        case "no priority":
          return 4;
        default:
          return 3;
      }
    };

    return Array.from(map.values()).sort((a, b) => {
      if (groupBy === "priority") {
        const diff = priorityRank(a.label) - priorityRank(b.label);
        if (diff !== 0) return diff;
      }
      return a.label.localeCompare(b.label);
    });
  }, [todos, filter, search, groupBy, isCompleted]);

  return (
    <section
      className="bd-feature-panel"
      aria-label={title}
      style={{ height: "100%", minHeight: 0, overflow: "hidden", padding: "4px 0 0 0", background: "transparent" }}
    >
      <header className="bd-feature-toolbar" style={{ flexShrink: 0, paddingRight: "10px" }}>
        <strong>{title}</strong>
        <div className="bd-feature-controls">
          <input
            type="search"
            className="bd-input"
            placeholder="Search todos..."
            aria-label="Search todos"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
          <select
            className="bd-select"
            aria-label="Group todos by"
            value={groupBy}
            onChange={(e) => setGroupBy(e.target.value as TodoGroupBy)}
          >
            <option value="category">Group by: category</option>
            <option value="priority">Group by: priority</option>
            <option value="due">Group by: due</option>
            <option value="source">Group by: source</option>
          </select>
          <select
            className="bd-select"
            aria-label="Filter todos"
            value={filter}
            onChange={(e) => setFilter(e.target.value as TodoStatusFilter)}
          >
            <option value="open">Open Only</option>
            <option value="completed">Completed Only</option>
            <option value="all">All Todos</option>
          </select>
        </div>
      </header>

      <div
        style={{
          flex: 1,
          minHeight: 0,
          overflowY: "auto",
          paddingRight: "16px",
          paddingBottom: "10px",
          display: "flex",
          flexDirection: "column",
          gap: "12px",
        }}
      >
        {toggleError ? (
          <div role="alert" className="bd-alert-error">
            Failed to update todo: {toggleError}
          </div>
        ) : null}

        {groups.length === 0 ? (
          <p style={{ color: "var(--bd-text-faint, #7f848e)" }}>No todos match the current filter.</p>
        ) : (
          groups.map((group) => (
            <div
              key={group.key}
              className="bd-todo-group"
              data-testid={`todo-group-${group.key}`}
            >
              <div className="bd-todo-group-header">
                {group.label} ({group.items.length})
              </div>
              {group.items.map((todo) => {
                const completed = isCompleted(todo.id, todo.completed);
                return (
                  <div
                    key={todo.id}
                    className={`bd-todo-row${completed ? " bd-todo-row--completed" : ""}`}
                  >
                    <div className="bd-todo-main">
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
                      {todo.priority ? (
                        <span className="bd-pill bd-pill-priority">
                          priority: {todo.priority}
                        </span>
                      ) : null}
                      {todo.due ? <span className="bd-pill">due: {todo.due}</span> : null}
                      {todo.properties
                        ? Object.entries(todo.properties)
                            .filter(([k]) => !["category", "priority", "due"].includes(k.toLowerCase()))
                            .map(([key, value]) => {
                              const customRenderer = resolvePropertyRenderer?.(key);
                              return (
                                <span key={key} className="bd-pill">
                                  {customRenderer
                                    ? customRenderer({ todoId: todo.id, key, value })
                                    : `${key}: ${value}`}
                                </span>
                              );
                            })
                        : null}
                    </div>
                    <button
                      type="button"
                      className="bd-btn-link"
                      style={{ paddingLeft: "20px", fontSize: "11px" }}
                      onClick={() => onOpenSource(todo.sourcePath)}
                    >
                      {todo.sourceLabel}
                      {todo.linkedNoteLabel ? ` • ${todo.linkedNoteLabel}` : ""}
                    </button>
                  </div>
                );
              })}
            </div>
          ))
        )}
      </div>
    </section>
  );
}
