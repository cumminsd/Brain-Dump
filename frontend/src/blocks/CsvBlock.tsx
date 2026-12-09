import { useMemo } from "react";
import { parseDelimitedTable } from "./csvParser";
import type { CodeBlockRendererProps } from "./types";

export function CsvBlock({ code, language, onEditSource }: CodeBlockRendererProps) {
  const delimiter = language === "tsv" ? "\t" : ",";
  const table = useMemo(() => parseDelimitedTable(code, delimiter), [code, delimiter]);

  return (
    <div
      className="bd-block bd-csv-block"
      data-testid="csv-block"
      onClick={onEditSource}
      title={onEditSource ? "Click to edit" : undefined}
      style={onEditSource ? { cursor: "pointer" } : undefined}
    >
      {table.headers.length === 0 ? (
        <div className="bd-csv-empty">No CSV rows to display.</div>
      ) : (
        <div className="bd-csv-scroll">
          <table className="bd-csv-table">
            <thead>
              <tr>
                {table.headers.map((header, idx) => (
                  <th key={`${idx}-${header}`}>{header}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {table.rows.map((row, rIdx) => (
                <tr key={rIdx}>
                  {row.map((cell, cIdx) => (
                    <td key={cIdx}>{cell}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
