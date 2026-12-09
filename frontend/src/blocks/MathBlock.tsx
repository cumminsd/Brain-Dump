import { useMemo } from "react";
import { evaluateMathProgram } from "./mathEvaluator";
import type { CodeBlockRendererProps } from "./types";

export function MathBlock({ code, onEditSource }: CodeBlockRendererProps) {
  const result = useMemo(() => evaluateMathProgram(code), [code]);

  return (
    <div
      className="bd-block bd-math-block"
      data-testid="math-block"
      onClick={onEditSource}
      title={onEditSource ? "Click to edit" : undefined}
      style={onEditSource ? { cursor: "pointer" } : undefined}
    >
      {result.outputs.length === 0 ? (
        <div className="bd-math-empty">Add =&gt; at the end of a line to display its output.</div>
      ) : (
        <div className="bd-math-outputs">
          {result.outputs.map((row) =>
            row.isHeader ? (
              <div
                key={`${row.lineNumber}-${row.label}`}
                className={`bd-math-header bd-math-header-${row.headerLevel ?? 1}`}
              >
                {row.label}
              </div>
            ) : (
              <div
                key={`${row.lineNumber}-${row.label}`}
                className={`bd-math-row${row.isError ? " bd-math-error" : ""}`}
              >
                <span className="bd-math-label">{row.label}</span>
                <span className="bd-math-value">{row.value}</span>
              </div>
            ),
          )}
        </div>
      )}
    </div>
  );
}
