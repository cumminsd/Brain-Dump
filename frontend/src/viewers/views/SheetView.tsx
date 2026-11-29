import { useMemo } from "react";
import type { Sheet } from "../types";

export interface SheetViewProps {
  sheets: Sheet[];
  activeSheet: string;
  search: string;
  onSelectSheet(name: string): void;
  onSearchChange(text: string): void;
}

export function SheetView({ sheets, activeSheet, search, onSelectSheet, onSearchChange }: SheetViewProps) {
  const sheet = sheets.find((s) => s.name === activeSheet) ?? sheets[0];
  const [header = [], ...body] = sheet.rows;
  const needle = search.trim().toLowerCase();
  const visible = useMemo(
    () => (needle ? body.filter((row) => row.some((c) => c.toLowerCase().includes(needle))) : body),
    [body, needle],
  );

  return (
    <div className="bd-sheet">
      <div className="bd-sheet-toolbar">
        <div role="tablist" aria-label="Sheets">
          {sheets.map((s) => (
            <button
              key={s.name}
              type="button"
              role="tab"
              aria-selected={s.name === sheet.name}
              onClick={() => onSelectSheet(s.name)}
            >
              {s.name}
            </button>
          ))}
        </div>
        <input
          type="search"
          aria-label="Search cells"
          placeholder="Search cells"
          value={search}
          onChange={(e) => onSearchChange(e.target.value)}
        />
      </div>
      <div className="bd-scroll bd-sheet-grid">
        <table>
          <thead>
            <tr>
              {header.map((cell, i) => (
                <th key={i} scope="col" className={i === 0 ? "bd-frozen-col" : undefined}>
                  {cell}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {visible.map((row, r) => (
              <tr key={r}>
                {row.map((cell, c) =>
                  c === 0 ? (
                    <th key={c} scope="row" className="bd-frozen-col">
                      {cell}
                    </th>
                  ) : (
                    <td key={c}>{cell}</td>
                  ),
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
