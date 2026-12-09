export type QueryFrom = "notes" | "todos" | "events" | "all";
export type QueryTodoStatus = "open" | "completed" | "all";

export interface ParsedQuerySpec {
  from: QueryFrom;
  status: QueryTodoStatus;
  category?: string;
  priority?: string;
  folder?: string;
  search?: string;
  limit: number;
  title?: string;
}

const DEFAULT_LIMIT = 25;

/** Parses a `query` or `tasks` fenced code block body into structured filter options. */
export function parseQueryBlockSpec(code: string, language: string): ParsedQuerySpec {
  const defaultFrom: QueryFrom = language === "tasks" ? "todos" : "all";
  const defaultStatus: QueryTodoStatus = defaultFrom === "todos" ? "open" : "all";

  const spec: ParsedQuerySpec = {
    from: defaultFrom,
    status: defaultStatus,
    limit: DEFAULT_LIMIT,
  };

  for (const rawLine of code.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || line.startsWith("#") || line.startsWith("//")) continue;

    const colonIdx = line.indexOf(":");
    if (colonIdx <= 0) continue;

    const key = line.slice(0, colonIdx).trim().toLowerCase();
    const val = line.slice(colonIdx + 1).trim();
    if (!val) continue;

    switch (key) {
      case "from": {
        const lower = val.toLowerCase();
        if (lower === "notes" || lower === "todos" || lower === "events" || lower === "all") {
          spec.from = lower;
          if (lower === "todos" && !code.toLowerCase().includes("status:")) {
            spec.status = "open";
          }
        }
        break;
      }
      case "status": {
        const lower = val.toLowerCase();
        if (lower === "open" || lower === "completed" || lower === "all") {
          spec.status = lower;
        }
        break;
      }
      case "category":
        spec.category = val;
        break;
      case "priority":
        spec.priority = val;
        break;
      case "folder":
        spec.folder = val;
        break;
      case "search":
        spec.search = val;
        break;
      case "title":
        spec.title = val;
        break;
      case "limit": {
        const parsed = Number.parseInt(val, 10);
        if (Number.isFinite(parsed) && parsed > 0) {
          spec.limit = Math.min(200, parsed);
        }
        break;
      }
      default:
        break;
    }
  }

  return spec;
}
