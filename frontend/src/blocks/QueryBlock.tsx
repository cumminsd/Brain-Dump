import { useEffect, useMemo, useState } from "react";
import { parseQueryBlockSpec } from "./queryParser";
import type { CodeBlockRendererProps } from "./types";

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

export interface QueryFileItem {
  path: string;
  name: string;
  title?: string;
  isDir?: boolean;
}

export interface QueryNoteResult {
  path: string;
  title: string;
  snippet?: string;
  matchType?: string;
}

export interface QueryDataProvider {
  listFiles?: () => Promise<QueryFileItem[]>;
  listTodos?: (filterMode: string) => Promise<QueryTodoItem[]>;
  searchNotes?: (query: string) => Promise<QueryNoteResult[]>;
  readNote?: (relPath: string) => Promise<{ content: string }>;
  resolveWikiLink?: (target: string) => Promise<string>;
  toggleTodo?: (todoId: string, completed: boolean) => Promise<void>;
  openUri?: (uri: string, title?: string) => void;
}

export interface QueryBlockProps extends CodeBlockRendererProps {
  provider?: QueryDataProvider;
}

function noteTitleFromPath(path: string, title?: string): string {
  if (title && title.trim()) return title.trim();
  const base = path.split("/").pop() ?? path;
  return base.replace(/\.md$/i, "");
}

function extractWikiTargets(markdown: string): string[] {
  const targets: string[] = [];
  const seen = new Set<string>();
  const re = /\[\[([^\]|#]+)(?:#[^\]|]+)?(?:\|[^\]]+)?\]\]/g;
  for (const match of markdown.matchAll(re)) {
    const raw = (match[1] ?? "").trim();
    if (!raw || raw.startsWith("events/") || raw.startsWith("assets/")) continue;
    if (!seen.has(raw)) {
      seen.add(raw);
      targets.push(raw);
    }
  }
  return targets;
}

export function QueryBlock({ code, language, onEditSource, provider }: QueryBlockProps) {
  const spec = useMemo(() => parseQueryBlockSpec(code, language), [code, language]);
  const [todos, setTodos] = useState<QueryTodoItem[]>([]);
  const [notes, setNotes] = useState<QueryNoteResult[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [toggleError, setToggleError] = useState<string | null>(null);

  useEffect(() => {
    if (!provider) {
      setError("Live query provider is not connected.");
      return undefined;
    }

    let cancelled = false;
    setLoading(true);
    setError(null);

    const run = async () => {
      if (spec.from === "todos") {
        if (!provider.listTodos) {
          if (!cancelled) setError("Todo querying is not available.");
          return;
        }
        const rawTodos = await provider.listTodos(spec.status);
        const filtered = rawTodos
          .filter((item) => {
            if (spec.status === "open" && item.completed) return false;
            if (spec.status === "completed" && !item.completed) return false;
            if (
              spec.category &&
              (item.category ?? "").toLowerCase() !== spec.category.toLowerCase()
            ) {
              return false;
            }
            if (
              spec.priority &&
              (item.priority ?? "").toLowerCase() !== spec.priority.toLowerCase()
            ) {
              return false;
            }
            if (
              spec.folder &&
              !item.sourcePath.toLowerCase().startsWith(spec.folder.toLowerCase())
            ) {
              return false;
            }
            if (spec.search) {
              const needle = spec.search.toLowerCase();
              const hay = `${item.text} ${item.sourceLabel} ${item.sourcePath}`.toLowerCase();
              if (!hay.includes(needle)) return false;
            }
            return true;
          })
          .slice(0, spec.limit);

        if (!cancelled) {
          setTodos(filtered);
          setNotes([]);
        }
        return;
      }

      let results: QueryNoteResult[] = [];
      if (spec.search && provider.searchNotes) {
        const hits = await provider.searchNotes(spec.search);
        const seenPaths = new Set<string>();
        for (const h of hits) {
          if (h.matchType === "semantic") continue;
          if (seenPaths.has(h.path)) continue;
          seenPaths.add(h.path);
          results.push({
            path: h.path,
            title: noteTitleFromPath(h.path, h.title),
            snippet: h.snippet,
            matchType: h.matchType,
          });
        }
        if (spec.from === "all" && provider.readNote) {
          const eventHits = results.filter((r) => r.path.toLowerCase().startsWith("events/"));
          if (eventHits.length > 0) {
            const files = provider.listFiles ? await provider.listFiles() : [];
            const fileByPath = new Map<string, QueryFileItem>();
            const fileByStem = new Map<string, QueryFileItem>();
            for (const f of files) {
              if (f.isDir || !f.path.toLowerCase().endsWith(".md")) continue;
              fileByPath.set(f.path.toLowerCase(), f);
              const stem = (f.path.split("/").pop() ?? f.path).replace(/\.md$/i, "").toLowerCase();
              if (!fileByStem.has(stem)) fileByStem.set(stem, f);
            }
            const readEventContents = await Promise.all(
              eventHits.slice(0, 25).map((ev) =>
                provider.readNote!(ev.path).catch(() => null),
              ),
            );
            for (const doc of readEventContents) {
              if (!doc?.content) continue;
              for (const target of extractWikiTargets(doc.content)) {
                let resolvedPath: string | undefined;
                const norm = target.toLowerCase().endsWith(".md")
                  ? target.toLowerCase()
                  : `${target.toLowerCase()}.md`;
                const direct = fileByPath.get(norm);
                if (direct) {
                  resolvedPath = direct.path;
                } else {
                  const stem = target.split("/").pop()?.replace(/\.md$/i, "").toLowerCase() ?? "";
                  const byStem = fileByStem.get(stem);
                  if (byStem) {
                    resolvedPath = byStem.path;
                  } else if (provider.resolveWikiLink) {
                    resolvedPath = await provider.resolveWikiLink(target).catch(() => undefined);
                  }
                }
                if (
                  resolvedPath &&
                  !resolvedPath.toLowerCase().startsWith("events/") &&
                  !seenPaths.has(resolvedPath)
                ) {
                  seenPaths.add(resolvedPath);
                  const matchedFile = fileByPath.get(resolvedPath.toLowerCase());
                  results.push({
                    path: resolvedPath,
                    title: noteTitleFromPath(resolvedPath, matchedFile?.title),
                  });
                }
              }
            }
          }
        }
      } else if (provider.listFiles) {
        const files = await provider.listFiles();
        results = files
          .filter((f) => !f.isDir && f.path.toLowerCase().endsWith(".md"))
          .map((f) => ({
            path: f.path,
            title: noteTitleFromPath(f.path, f.title),
          }));
      }

      const filteredNotes = results
        .filter((item) => {
          const isEvent = item.path.toLowerCase().startsWith("events/");
          if (spec.from === "events" && !isEvent) return false;
          if ((spec.from === "notes" || spec.from === "all") && isEvent) return false;
          if (spec.folder && !item.path.toLowerCase().startsWith(spec.folder.toLowerCase())) {
            return false;
          }
          if (spec.search && !provider.searchNotes) {
            const needle = spec.search.toLowerCase();
            if (!`${item.title} ${item.path}`.toLowerCase().includes(needle)) return false;
          }
          return true;
        })
        .slice(0, spec.limit);

      if (!cancelled) {
        setNotes(filteredNotes);
        setTodos([]);
      }
    };

    void run()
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
  }, [provider, spec]);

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
