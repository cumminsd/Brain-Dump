import type { RefObject } from "react";

export interface DocumentFindBarProps {
  findInputRef: RefObject<HTMLInputElement | null>;
  findQuery: string;
  replaceQuery: string;
  replaceOpen: boolean;
  caseSensitive: boolean;
  totalMatches: number;
  clampedMatchIdx: number;
  noteMatchCount: number;
  readOnly: boolean;
  onFindQueryChange: (value: string) => void;
  onReplaceQueryChange: (value: string) => void;
  onToggleReplace: () => void;
  onToggleCaseSensitive: () => void;
  onStepMatch: (delta: number) => void;
  onReplaceCurrent: () => void;
  onReplaceAll: () => void;
  onClose: () => void;
}

export function DocumentFindBar({
  findInputRef,
  findQuery,
  replaceQuery,
  replaceOpen,
  caseSensitive,
  totalMatches,
  clampedMatchIdx,
  noteMatchCount,
  readOnly,
  onFindQueryChange,
  onReplaceQueryChange,
  onToggleReplace,
  onToggleCaseSensitive,
  onStepMatch,
  onReplaceCurrent,
  onReplaceAll,
  onClose,
}: DocumentFindBarProps) {
  return (
    <div
      className="bd-doc-find-bar"
      role="region"
      aria-label="Find and Replace"
      style={{
        display: "flex",
        flexDirection: "column",
        gap: "6px",
        padding: "6px 12px",
        background: "var(--bd-bg-elevated, #21252b)",
        borderBottom: "1px solid var(--bd-border, #282c34)",
        fontSize: "12px",
      }}
    >
      <div style={{ display: "flex", alignItems: "center", gap: "6px", flexWrap: "wrap" }}>
        <button
          type="button"
          className="bd-btn"
          aria-label="Toggle Replace"
          aria-expanded={replaceOpen}
          onClick={onToggleReplace}
          title="Toggle Replace"
        >
          {replaceOpen ? "▾" : "▸"}
        </button>
        <input
          ref={findInputRef}
          type="text"
          className="bd-input"
          aria-label="Find in document"
          placeholder="Find in note & events..."
          value={findQuery}
          onChange={(e) => onFindQueryChange(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              e.preventDefault();
              onClose();
            } else if (e.key === "Enter") {
              e.preventDefault();
              onStepMatch(e.shiftKey ? -1 : 1);
            }
          }}
          style={{ minWidth: "180px", flex: "1 1 180px", maxWidth: "300px" }}
        />
        <button
          type="button"
          className="bd-btn"
          aria-label="Match Case"
          aria-pressed={caseSensitive}
          onClick={onToggleCaseSensitive}
          style={
            caseSensitive
              ? {
                  borderColor: "var(--bd-link-color, #61afef)",
                  color: "var(--bd-link-color, #61afef)",
                }
              : undefined
          }
          title="Match Case"
        >
          Aa
        </button>
        <span
          data-testid="doc-find-count"
          style={{
            minWidth: "48px",
            color: "var(--bd-text-muted, #9da5b4)",
            fontVariantNumeric: "tabular-nums",
          }}
        >
          {totalMatches > 0 ? `${clampedMatchIdx + 1} / ${totalMatches}` : "0 / 0"}
        </span>
        <button
          type="button"
          className="bd-btn"
          aria-label="Previous match"
          disabled={totalMatches === 0}
          onClick={() => onStepMatch(-1)}
        >
          ↑
        </button>
        <button
          type="button"
          className="bd-btn"
          aria-label="Next match"
          disabled={totalMatches === 0}
          onClick={() => onStepMatch(1)}
        >
          ↓
        </button>
        <button
          type="button"
          className="bd-btn"
          aria-label="Close Find"
          onClick={onClose}
          title="Close (Esc)"
        >
          ✕
        </button>
      </div>
      {replaceOpen && !readOnly && (
        <div style={{ display: "flex", alignItems: "center", gap: "6px", flexWrap: "wrap", paddingLeft: "28px" }}>
          <input
            type="text"
            className="bd-input"
            aria-label="Replace with"
            placeholder="Replace in note..."
            value={replaceQuery}
            onChange={(e) => onReplaceQueryChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                e.preventDefault();
                onClose();
              } else if (e.key === "Enter") {
                e.preventDefault();
                onReplaceCurrent();
              }
            }}
            style={{ minWidth: "180px", flex: "1 1 180px", maxWidth: "300px" }}
          />
          <button
            type="button"
            className="bd-btn"
            disabled={noteMatchCount === 0 || clampedMatchIdx >= noteMatchCount}
            onClick={onReplaceCurrent}
          >
            Replace
          </button>
          <button
            type="button"
            className="bd-btn"
            disabled={noteMatchCount === 0}
            onClick={onReplaceAll}
          >
            Replace All
          </button>
        </div>
      )}
    </div>
  );
}
