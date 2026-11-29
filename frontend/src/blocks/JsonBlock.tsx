import { useMemo, useState } from "react";
import { parseJsonWithDiagnostics } from "./jsonParser";
import type { CodeBlockRendererProps } from "./types";
import { useCopy } from "./useCopy";

function isContainer(value: unknown): value is object {
  return typeof value === "object" && value !== null;
}

function Scalar({ value }: { value: unknown }) {
  const type = value === null ? "null" : typeof value;
  return (
    <span className={`bd-json-${type}`}>{JSON.stringify(value)}</span>
  );
}

/** Nodes deeper than this start collapsed so huge documents do not mount every node up front. */
const AUTO_EXPAND_DEPTH = 2;

function JsonNode({ name, value, depth }: { name: string; value: unknown; depth: number }) {
  const [expanded, setExpanded] = useState(depth < AUTO_EXPAND_DEPTH);

  if (!isContainer(value)) {
    return (
      <li className="bd-json-row">
        <span className="bd-json-key">{name}</span>: <Scalar value={value} />
      </li>
    );
  }

  const isArray = Array.isArray(value);
  const entries = Object.entries(value);
  return (
    <li className="bd-json-row">
      <button
        type="button"
        className="bd-json-toggle"
        aria-label={`Toggle ${name}`}
        aria-expanded={expanded}
        onClick={() => setExpanded((e) => !e)}
      >
        {expanded ? "▾" : "▸"}
      </button>{" "}
      <span className="bd-json-key">{name}</span>:{" "}
      <span className="bd-muted">{isArray ? `[${entries.length}]` : `{${entries.length}}`}</span>
      {expanded && (
        <ul className="bd-json-children">
          {entries.map(([key, child]) => (
            <JsonNode key={key} name={key} value={child} depth={depth + 1} />
          ))}
        </ul>
      )}
    </li>
  );
}

export function JsonBlock({ code, language, onCopy, onEditSource }: CodeBlockRendererProps) {
  const result = useMemo(
    () => parseJsonWithDiagnostics(code, { jsonc: language === "jsonc" }),
    [code, language],
  );
  const pretty = useMemo(
    () => (result.valid ? JSON.stringify(result.value, null, 2) : code),
    [result, code],
  );
  const { copied, copy } = useCopy(onCopy);

  return (
    <figure className="bd-block bd-json-block" data-testid="json-block">
      <figcaption className="bd-block-header">
        <span className="bd-block-label">{language}</span>
        <span
          className={result.valid ? "bd-badge bd-badge-ok" : "bd-badge bd-badge-error"}
          data-testid="json-status-badge"
        >
          {result.valid
            ? "Valid JSON"
            : `Invalid JSON · Line ${result.error.line}, Offset ${result.error.offset}`}
        </span>
        <span className="bd-block-actions">
          <button type="button" onClick={() => void copy(pretty)}>
            {copied ? "Copied" : "Copy JSON"}
          </button>
          {onEditSource && (
            <button type="button" onClick={onEditSource}>
              Edit Source
            </button>
          )}
        </span>
      </figcaption>

      {!result.valid && (
        <div role="alert" className="bd-error" data-testid="json-error-details">
          Line {result.error.line}, Column {result.error.column} (Offset {result.error.offset}):{" "}
          {result.error.message}
        </div>
      )}
      <div className="bd-json-panes">
        {result.valid && (
          <ul className="bd-json-tree" data-testid="json-tree-view">
            <JsonNode name="root" value={result.value} depth={0} />
          </ul>
        )}
        <pre className="bd-code" data-testid="json-pretty-view">
          {pretty}
        </pre>
      </div>
    </figure>
  );
}
