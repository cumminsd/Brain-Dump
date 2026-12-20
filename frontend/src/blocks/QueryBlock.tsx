import { useEffect, useState } from "react";
import type { CodeBlockRendererProps } from "./types";

export interface QueryBlockSpec {
  from: "notes" | "todos" | "events" | "all";
  status: "open" | "completed" | "all";
  category?: string;
  priority?: string;
  folder?: string;
  search?: string;
  limit: number;
  title?: string;
}

export interface QueryTodoItem {
  id: string;
  text: string;
  completed: boolean;
  category?: string;
  priority?: string;
  due?: string;
  sourcePath: string;
  sourceLabel: string;
}

export interface QueryNoteResult {
  path: string;
  title: string;
  snippet?: string;
  matchType?: string;
}

export interface QueryBlockResult {
  spec: QueryBlockSpec;
  todos: QueryTodoItem[];
  notes: QueryNoteResult[];
}

export interface QueryDataProvider {
  executeQuery: (code: string, language: string) => Promise<QueryBlockResult>;
  toggleTodo?: (todoId: string, completed: boolean) => Promise<void>;
  openUri?: (uri: string, title?: string) => void;
  subscribeRefresh?: (onRefresh: () => void) => () => void;
}

export interface QueryBlockProps extends CodeBlockRendererProps {
  provider?: QueryDataProvider;
}

export function QueryBlock({ code, language, onEditSource, provider }: QueryBlockProps) {
  const defaultFrom: QueryBlockSpec["from"] = language === "tasks" ? "todos" : "all";
  const [spec, setSpec] = useState<QueryBlockSpec>({
    from: defaultFrom,
    status: defaultFrom === "todos" ? "open" : "all",
    limit: 25,
  });
  const [todos, setTodos] = useState<QueryTodoItem[]>([]);
  const [notes, setNotes] = useState<QueryNoteResult[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [toggleError, setToggleError] = useState<string | null>(null);
  const [refreshTick, setRefreshTick] = useState(0);

  useEffect(() => {
    if (!provider?.subscribeRefresh) return undefined;
    return provider.subscribeRefresh(() => {
      setRefreshTick((t) => t + 1);
    });
  }, [provider]);

  useEffect(() => {
    if (!provider?.executeQuery) {
      setError("Live query provider is not connected.");
      return undefined;
    }

    let cancelled = false;
    setLoading(true);
    setError(null);

    void provider
      .executeQuery(code, language)
      .then((res) => {
        if (cancelled) return;
        setSpec(res.spec);
        setTodos(res.todos ?? []);
        setNotes(res.notes ?? []);
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : "Query failed.");
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [code, language, provider, refreshTick]);

  const handleToggle = (item: QueryTodoItem) => {
    const next = !item.completed;
    setToggleError(null);
    setTodos((prev) =>
      prev.map((t) => (t.id === item.id ? { ...t, completed: next } : t)),
    );
    void provider?.toggleTodo?.(item.id, next)?.catch((err: unknown) => {
      setTodos((prev) =>
        prev.map((t) => (t.id === item.id ? { ...t, completed: item.completed } : t)),
      );
      setToggleError(err instanceof Error ? err.message : String(err));
    });
  };

  const heading =
    spec.title ??
    (spec.from === "todos" ? "Tasks" : spec.from === "events" ? "Events" : "Notes");

  return (
    <div
      className="bd-block bd-query-block"
      data-testid="query-block"
      onClick={onEditSource}
      title={onEditSource ? "Click to edit query" : undefined}
      style={onEditSource ? { cursor: "pointer" } : undefined}
    >
      <div className="bd-query-header">
        <span className="bd-query-title">{heading}</span>
        <span className="bd-query-count">
          {loading ? "Loading…" : `${spec.from === "todos" ? todos.length : notes.length}`}
        </span>
      </div>

      {toggleError && (
        <div role="alert" className="bd-query-error">
          {toggleError}
        </div>
      )}

      {error ? (
        <div className="bd-query-error">{error}</div>
      ) : spec.from === "todos" ? (
        todos.length === 0 && !loading ? (
          <div className="bd-query-empty">No matching tasks.</div>
        ) : (
          <ul className="bd-query-list">
            {todos.map((item) => (
              <li key={item.id} className="bd-query-todo-row">
                <label
                  className="bd-query-todo-label"
                  onClick={(e) => e.stopPropagation()}
                >
                  <input
                    type="checkbox"
                    checked={item.completed}
                    onChange={() => handleToggle(item)}
                  />
                  <span className={item.completed ? "bd-query-done" : undefined}>
                    {item.text}
                  </span>
                </label>
                <span className="bd-query-meta">
                  {item.category && <span className="bd-query-pill">{item.category}</span>}
                  {item.due && <span className="bd-query-pill">{item.due}</span>}
                  <button
                    type="button"
                    className="bd-query-link"
                    onClick={(e) => {
                      e.stopPropagation();
                      provider?.openUri?.(item.sourcePath, item.sourceLabel);
                    }}
                  >
                    {item.sourceLabel}
                  </button>
                </span>
              </li>
            ))}
          </ul>
        )
      ) : notes.length === 0 && !loading ? (
        <div className="bd-query-empty">No matching {spec.from}.</div>
      ) : (
        <ul className="bd-query-list">
          {notes.map((note) => (
            <li key={note.path} className="bd-query-note-row">
              <button
                type="button"
                className="bd-query-link"
                onClick={(e) => {
                  e.stopPropagation();
                  provider?.openUri?.(note.path, note.title);
                }}
              >
                {note.title}
              </button>
              <span className="bd-query-path">{note.path}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
