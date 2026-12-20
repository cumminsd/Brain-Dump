import { type FormEvent, useCallback, useEffect, useRef, useState } from "react";
import { formatFileDisplayName, normalizeDisplayPath, type TimeFormat } from "../../features/dateHelpers";
import { ThemeIcon } from "../../theme";

export interface LeftPanelSearchHit {
  path: string;
  title: string;
  lineNumber: number;
  snippet: string;
  matchType?: string;
  similarity?: number;
}

export interface SearchPanelProps {
  onSearch?: (query: string) => Promise<LeftPanelSearchHit[]>;
  onOpenUri?: (uri: string, title?: string) => void;
  timeFormat?: TimeFormat;
  semanticIndexState?: "disabled" | "indexing" | "indexed" | "error";
  semanticIndexProgress?: { completed: number; total: number } | null;
}

export function SearchPanel({
  onSearch,
  onOpenUri,
  timeFormat,
  semanticIndexState,
  semanticIndexProgress,
}: SearchPanelProps) {
  const [searchQuery, setSearchQuery] = useState("");
  const [searchHits, setSearchHits] = useState<LeftPanelSearchHit[]>([]);
  const [isSearching, setIsSearching] = useState(false);
  const [hasSearched, setHasSearched] = useState(false);
  const searchSeqRef = useRef(0);
  const searchDebounceRef = useRef<number | null>(null);

  const runSearch = useCallback(
    async (rawQuery: string) => {
      if (!onSearch) return;
      const q = rawQuery.trim();
      const seq = ++searchSeqRef.current;
      if (!q) {
        setSearchHits([]);
        setIsSearching(false);
        setHasSearched(false);
        return;
      }
      setIsSearching(true);
      try {
        const hits = await onSearch(q);
        if (searchSeqRef.current === seq) {
          setSearchHits(hits);
          setHasSearched(true);
        }
      } finally {
        if (searchSeqRef.current === seq) {
          setIsSearching(false);
        }
      }
    },
    [onSearch],
  );

  useEffect(() => {
    if (searchDebounceRef.current !== null) {
      window.clearTimeout(searchDebounceRef.current);
      searchDebounceRef.current = null;
    }
    if (!onSearch) {
      return;
    }
    if (!searchQuery.trim()) {
      searchSeqRef.current++;
      setSearchHits([]);
      setIsSearching(false);
      setHasSearched(false);
      return;
    }
    searchDebounceRef.current = window.setTimeout(() => {
      searchDebounceRef.current = null;
      void runSearch(searchQuery);
    }, 300);
    return () => {
      if (searchDebounceRef.current !== null) {
        window.clearTimeout(searchDebounceRef.current);
        searchDebounceRef.current = null;
      }
    };
  }, [onSearch, runSearch, searchQuery]);

  const handleSearchSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (searchDebounceRef.current !== null) {
      window.clearTimeout(searchDebounceRef.current);
      searchDebounceRef.current = null;
    }
    await runSearch(searchQuery);
  };

  const statusMessage = isSearching
    ? "Searching..."
    : hasSearched && searchHits.length === 0
      ? "No results found."
      : "";

  return (
    <div style={{ display: "flex", flexDirection: "column", height: "100%", minHeight: 0 }}>
      <div data-testid="search-panel-header" style={{ flexShrink: 0, paddingRight: "16px" }}>
        <form onSubmit={handleSearchSubmit} style={{ display: "flex", gap: "4px", marginBottom: "8px" }}>
        <input
          aria-label="Search notes"
          type="text"
          placeholder="Search notes..."
          value={searchQuery}
          onChange={(e) => setSearchQuery(e.target.value)}
          style={{
            flex: 1,
            minWidth: 0,
            background: "var(--bd-bg-app, #181a1f)",
            color: "var(--bd-text, #dcdfe4)",
            border: "1px solid var(--bd-border-strong, #3e4451)",
            borderRadius: "4px",
            padding: "4px 6px",
            fontSize: "12px",
          }}
        />
      </form>
      {semanticIndexState === "indexing" && (
        <div
          data-testid="search-semantic-indexing"
          style={{
            fontSize: "11px",
            color: "var(--bd-warning-text, #e5c07b)",
            background: "var(--bd-warning-bg, #2c251d)",
            border: "1px solid var(--bd-warning-border, #5c4729)",
            borderRadius: "4px",
            padding: "6px 8px",
            marginBottom: "8px",
            display: "flex",
            flexDirection: "column",
            gap: "5px",
          }}
        >
          <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: "6px" }}>
            <span style={{ display: "inline-flex", alignItems: "center", gap: "5px" }}>
              <ThemeIcon name="search" size={12} />
              <span>
                {semanticIndexProgress && semanticIndexProgress.total > 0
                  ? `Indexing semantic search... (${semanticIndexProgress.completed} / ${semanticIndexProgress.total})`
                  : "Indexing semantic search..."}
              </span>
            </span>
            {semanticIndexProgress && semanticIndexProgress.total > 0 ? (
              <span style={{ fontVariantNumeric: "tabular-nums", fontWeight: 600 }}>
                {Math.min(
                  100,
                  Math.floor((semanticIndexProgress.completed / semanticIndexProgress.total) * 100),
                )}
                %
              </span>
            ) : null}
          </div>
          {semanticIndexProgress && semanticIndexProgress.total > 0 ? (
            <div
              role="progressbar"
              aria-label="Semantic indexing progress"
              aria-valuemin={0}
              aria-valuemax={semanticIndexProgress.total}
              aria-valuenow={semanticIndexProgress.completed}
              style={{
                width: "100%",
                height: "5px",
                borderRadius: "999px",
                background: "var(--bd-bg-control, #2c313c)",
                overflow: "hidden",
              }}
            >
              <div
                style={{
                  width: `${Math.min(
                    100,
                    Math.floor((semanticIndexProgress.completed / semanticIndexProgress.total) * 100),
                  )}%`,
                  height: "100%",
                  background: "var(--bd-warning-text, #e5c07b)",
                  transition: "width 150ms ease",
                }}
              />
            </div>
          ) : null}
        </div>
      )}
      <div
        data-testid="search-status-slot"
        style={{
          minHeight: "22px",
          lineHeight: "14px",
          padding: "4px 2px",
          fontSize: "11px",
          color: "var(--bd-text-muted, #7f848e)",
          boxSizing: "border-box",
        }}
      >
        {statusMessage}
      </div>
      </div>
      <div
        data-testid="search-results-scroll"
        style={{
          flex: 1,
          minHeight: 0,
          overflowY: "auto",
          paddingRight: "16px",
          paddingBottom: "10px",
        }}
      >
      <ul style={{ listStyle: "none", padding: 0, margin: 0 }}>
        {searchHits.map((hit) => {
          const normalizedPath = normalizeDisplayPath(hit.path);
          const isEventHit = normalizedPath.startsWith("events/");
          const displayLabel = isEventHit
            ? formatFileDisplayName(normalizedPath, {
                title: hit.title,
                includeSubject: true,
                timeFormat,
              })
            : hit.path;
          const openTitle = isEventHit
            ? formatFileDisplayName(normalizedPath, { timeFormat })
            : hit.title;
          return (
            <li key={`${hit.path}:${hit.lineNumber}`} style={{ marginBottom: "4px" }}>
              <button
                type="button"
                onClick={() => onOpenUri?.(normalizedPath, openTitle)}
                style={{
                  width: "100%",
                  textAlign: "left",
                  background: "transparent",
                  border: "none",
                  color: "var(--bd-text, #dcdfe4)",
                  padding: "4px 6px",
                  cursor: "pointer",
                }}
              >
                <div style={{ fontWeight: 600 }}>{displayLabel}</div>
                {(hit.matchType || typeof hit.similarity === "number") && (
                  <div style={{ fontSize: "10px", color: "var(--bd-link-color, #61afef)", marginTop: "2px" }}>
                    {hit.matchType === "exact"
                      ? "Exact match"
                      : hit.matchType === "hybrid"
                        ? `Keyword + Semantic${typeof hit.similarity === "number" && hit.similarity > 0 ? ` (${Math.round(hit.similarity * 100)}%)` : ""}`
                        : hit.matchType === "semantic"
                          ? `Semantic match${typeof hit.similarity === "number" && hit.similarity > 0 ? ` (${Math.round(hit.similarity * 100)}%)` : ""}`
                          : hit.matchType === "virtual"
                            ? "Virtual"
                            : "Keyword match"}
                  </div>
                )}
                <div style={{ fontSize: "11px", color: "var(--bd-text-muted, #7f848e)" }}>
                  {hit.snippet.replaceAll("<mark>", "").replaceAll("</mark>", "")}
                </div>
              </button>
            </li>
          );
        })}
      </ul>
      </div>
    </div>
  );
}
