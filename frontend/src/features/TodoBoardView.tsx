import { useEffect, useId, useMemo, useState } from "react";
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

function priorityRank(label?: string): number {
  switch ((label ?? "").trim().toLowerCase()) {
    case "high":
      return 0;
    case "medium":
      return 1;
    case "low":
      return 2;
    case "":
    case "no priority":
      return 4;
    default:
      return 3;
  }
}

function compareCategoryNames(a?: string, b?: string): number {
  const ca = a?.trim() ?? "";
  const cb = b?.trim() ?? "";
  if (ca === "" && cb === "") return 0;
  if (ca === "") return 1;
  if (cb === "") return -1;
  return ca.localeCompare(cb);
}

function compareDueDates(a?: string, b?: string): number {
  const da = a?.trim() ?? "";
  const db = b?.trim() ?? "";
  if (da === "" && db === "") return 0;
  if (da === "") return 1;
  if (db === "") return -1;
  return da.localeCompare(db);
}

function matchesSearch(todo: TodoItem, query: string): boolean {
  if (!query) {
    return true;
  }
  const q = query.toLowerCase();
  if (todo.text.toLowerCase().includes(q)) return true;
  if (todo.category?.toLowerCase().includes(q)) return true;
  if (todo.priority?.toLowerCase().includes(q)) return true;
  if (todo.sourceLabel.toLowerCase().includes(q)) return true;
  if (todo.sourcePath.toLowerCase().includes(q)) return true;
  if (todo.linkedNoteLabel?.toLowerCase().includes(q)) return true;
  return false;
}

export function TodoBoardView({
  todos,
  onToggleTodo,
  onUpdateTodo,
  onCreateTodo,
  availableCategories = [],
  onViewChange,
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

  useEffect(() => {
    setGroupBy(initialGroupBy);
  }, [initialGroupBy]);

  useEffect(() => {
    setFilter(initialFilter);
  }, [initialFilter]);

  useEffect(() => {
    setSearch(initialSearch);
  }, [initialSearch]);

  const [editingTodoId, setEditingTodoId] = useState<string | null>(null);
  const [editPriority, setEditPriority] = useState("");
  const [editCategory, setEditCategory] = useState("");
  const [editDue, setEditDue] = useState("");
  const [editBusy, setEditBusy] = useState(false);

  const [creatingOpen, setCreatingOpen] = useState(false);
  const [newText, setNewText] = useState("");
  const [newPriority, setNewPriority] = useState("");
  const [newCategory, setNewCategory] = useState("");
  const [newDue, setNewDue] = useState("");
  const [createBusy, setCreateBusy] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);

  const categoryDatalistId = useId();

  const categorySuggestions = useMemo(() => {
    const set = new Set<string>(availableCategories);
    for (const t of todos) {
      if (t.category?.trim()) set.add(t.category.trim());
    }
    return Array.from(set).sort((a, b) => a.localeCompare(b));
  }, [availableCategories, todos]);

  const { isCompleted, toggleError, handleToggle } = useOptimisticTodoToggle(onToggleTodo);

  const updateView = (next: Partial<{ groupBy: TodoGroupBy; filter: TodoStatusFilter; search: string }>) => {
    const nextGroupBy = next.groupBy ?? groupBy;
    const nextFilter = next.filter ?? filter;
    const nextSearch = next.search ?? search;
    if (next.groupBy !== undefined) setGroupBy(nextGroupBy);
    if (next.filter !== undefined) setFilter(nextFilter);
    if (next.search !== undefined) setSearch(nextSearch);
    onViewChange?.({ groupBy: nextGroupBy, filter: nextFilter, search: nextSearch });
  };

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

    const sortedGroups = Array.from(map.values()).sort((a, b) => {
      if (groupBy === "category") {
        if (a.key === "Uncategorized" && b.key !== "Uncategorized") return 1;
        if (b.key === "Uncategorized" && a.key !== "Uncategorized") return -1;
      } else if (groupBy === "priority") {
        const diff = priorityRank(a.label) - priorityRank(b.label);
        if (diff !== 0) return diff;
      } else if (groupBy === "due") {
        if (a.key === "No Due Date" && b.key !== "No Due Date") return 1;
        if (b.key === "No Due Date" && a.key !== "No Due Date") return -1;
      }
      return a.label.localeCompare(b.label);
    });

    for (const group of sortedGroups) {
      group.items.sort((a, b) => {
        if (groupBy === "category") {
          const priDiff = priorityRank(a.priority) - priorityRank(b.priority);
          if (priDiff !== 0) return priDiff;
          const dueDiff = compareDueDates(a.due, b.due);
          if (dueDiff !== 0) return dueDiff;
        } else if (groupBy === "priority") {
          const catDiff = compareCategoryNames(a.category, b.category);
          if (catDiff !== 0) return catDiff;
          const dueDiff = compareDueDates(a.due, b.due);
          if (dueDiff !== 0) return dueDiff;
        } else {
          const priDiff = priorityRank(a.priority) - priorityRank(b.priority);
          if (priDiff !== 0) return priDiff;
        }
        return a.text.localeCompare(b.text);
      });
    }

    return sortedGroups;
  }, [todos, filter, search, groupBy, isCompleted]);

  return (
    <section
      className="bd-feature-panel"
      aria-label={title}
      style={{ height: "100%", minHeight: 0, overflow: "hidden", padding: "4px 0 0 0", background: "transparent" }}
    >
      <datalist id={categoryDatalistId}>
        {categorySuggestions.map((cat) => (
          <option key={cat} value={cat} />
        ))}
      </datalist>

      <header className="bd-feature-toolbar" style={{ flexShrink: 0, paddingRight: "10px" }}>
        <strong>{title}</strong>
        <div className="bd-feature-controls">
          <input
            type="search"
            className="bd-input"
            placeholder="Search todos..."
            aria-label="Search todos"
            value={search}
            onChange={(e) => updateView({ search: e.target.value })}
          />
          <select
            className="bd-select"
            aria-label="Group todos by"
            value={groupBy}
            onChange={(e) => updateView({ groupBy: e.target.value as TodoGroupBy })}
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
            onChange={(e) => updateView({ filter: e.target.value as TodoStatusFilter })}
          >
            <option value="open">Open Only</option>
            <option value="completed">Completed Only</option>
            <option value="all">All Todos</option>
          </select>
          {onCreateTodo && (
            <button
              type="button"
              className="bd-btn"
              onClick={() => {
                setCreatingOpen((prev) => !prev);
                setActionError(null);
              }}
            >
              {creatingOpen ? "Close" : "+ New Todo"}
            </button>
          )}
        </div>
      </header>

      {onCreateTodo && creatingOpen && (
        <form
          onSubmit={(ev) => {
            ev.preventDefault();
            const trimmed = newText.trim();
            if (!trimmed || createBusy) return;
            setCreateBusy(true);
            setActionError(null);
            void Promise.resolve(
              onCreateTodo({
                text: trimmed,
                category: newCategory.trim(),
                priority: newPriority.trim(),
                due: newDue.trim(),
              }),
            )
              .then(() => {
                setNewText("");
                setNewCategory("");
                setNewPriority("");
                setNewDue("");
                setCreatingOpen(false);
              })
              .catch((err) => {
                setActionError(err instanceof Error ? err.message : String(err));
              })
              .finally(() => {
                setCreateBusy(false);
              });
          }}
          style={{
            display: "flex",
            flexDirection: "column",
            gap: "6px",
            margin: "4px 16px 8px 0",
            padding: "8px 10px",
            borderRadius: "6px",
            border: "1px solid var(--bd-border-strong, #3e4451)",
            background: "var(--bd-bg-panel, #21252b)",
          }}
        >
          <input
            type="text"
            className="bd-input"
            aria-label="New todo text"
            placeholder="What needs to be done?"
            value={newText}
            onChange={(e) => setNewText(e.target.value)}
            autoFocus
          />
          <div style={{ display: "flex", flexWrap: "wrap", gap: "6px", alignItems: "center" }}>
            <select
              className="bd-select"
              aria-label="New todo priority"
              value={newPriority}
              onChange={(e) => setNewPriority(e.target.value)}
            >
              <option value="">No Priority</option>
              <option value="high">High</option>
              <option value="medium">Medium</option>
              <option value="low">Low</option>
            </select>
            <input
              type="text"
              className="bd-input"
              aria-label="New todo category"
              placeholder="Category..."
              list={categoryDatalistId}
              value={newCategory}
              onChange={(e) => setNewCategory(e.target.value)}
              style={{ flex: 1, minWidth: "90px" }}
            />
            <input
              type="date"
              className="bd-input"
              aria-label="New todo due date"
              value={newDue}
              onChange={(e) => setNewDue(e.target.value)}
            />
            <button
              type="submit"
              className="bd-btn"
              disabled={createBusy || !newText.trim()}
            >
              {createBusy ? "Adding..." : "Add Todo"}
            </button>
          </div>
        </form>
      )}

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
        {(toggleError || actionError) ? (
          <div role="alert" className="bd-alert-error">
            Failed to update todo: {actionError ?? toggleError}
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
                const isEditing = editingTodoId === todo.id;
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
                        <span
                          className="bd-pill bd-pill-priority"
                          style={
                            todo.priority.trim().toLowerCase() === "high"
                              ? {
                                  background: "var(--bd-danger-bg, #3b1f24)",
                                  color: "var(--bd-danger-text, #f4b6bc)",
                                  border: "1px solid var(--bd-danger-border, #e06c75)",
                                }
                              : undefined
                          }
                        >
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
                      {onUpdateTodo && (
                        <button
                          type="button"
                          className="bd-btn-link"
                          aria-label={`Edit todo ${todo.text}`}
                          style={{ marginLeft: "auto", fontSize: "11px" }}
                          onClick={() => {
                            if (isEditing) {
                              setEditingTodoId(null);
                            } else {
                              setEditingTodoId(todo.id);
                              const normPri = (todo.priority ?? "").trim().toLowerCase();
                              setEditPriority(normPri);
                              setEditCategory(todo.category ?? "");
                              setEditDue(todo.due ?? "");
                              setActionError(null);
                            }
                          }}
                        >
                          {isEditing ? "Cancel" : "Edit"}
                        </button>
                      )}
                    </div>

                    {isEditing && onUpdateTodo && (
                      <div
                        style={{
                          display: "flex",
                          flexWrap: "wrap",
                          gap: "6px",
                          alignItems: "center",
                          paddingLeft: "20px",
                          paddingTop: "4px",
                        }}
                      >
                        <select
                          className="bd-select"
                          aria-label="Todo priority"
                          value={editPriority}
                          onChange={(e) => setEditPriority(e.target.value)}
                        >
                          <option value="">No Priority</option>
                          <option value="high">High</option>
                          <option value="medium">Medium</option>
                          <option value="low">Low</option>
                          {editPriority &&
                          !["high", "medium", "low"].includes(editPriority) ? (
                            <option value={editPriority}>{editPriority}</option>
                          ) : null}
                        </select>
                        <input
                          type="text"
                          className="bd-input"
                          aria-label="Todo category"
                          placeholder="Category..."
                          list={categoryDatalistId}
                          value={editCategory}
                          onChange={(e) => setEditCategory(e.target.value)}
                          style={{ width: "110px" }}
                        />
                        <input
                          type="date"
                          className="bd-input"
                          aria-label="Todo due date"
                          value={editDue}
                          onChange={(e) => setEditDue(e.target.value)}
                        />
                        <button
                          type="button"
                          className="bd-btn"
                          disabled={editBusy}
                          onClick={() => {
                            setEditBusy(true);
                            setActionError(null);
                            void Promise.resolve(
                              onUpdateTodo(todo.id, {
                                priority: editPriority,
                                category: editCategory,
                                due: editDue,
                              }),
                            )
                              .then(() => {
                                setEditingTodoId(null);
                              })
                              .catch((err) => {
                                setActionError(err instanceof Error ? err.message : String(err));
                              })
                              .finally(() => {
                                setEditBusy(false);
                              });
                          }}
                        >
                          {editBusy ? "Saving..." : "Save"}
                        </button>
                      </div>
                    )}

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
