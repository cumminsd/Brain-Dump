import { useMemo, useState } from "react";
import type { Sheet } from "../types";

export interface SheetViewProps {
  sheets: Sheet[];
  activeSheet: string;
  search: string;
  onSelectSheet(name: string): void;
  onSearchChange(text: string): void;
}

/** Rows mounted at once; keeps a 10k-row sheet from creating hundreds of thousands of DOM nodes. */
export const SHEET_PAGE_SIZE = 200;

export function SheetView({ sheets, activeSheet, search, onSelectSheet, onSearchChange }: SheetViewProps) {
  const sheet = sheets.find((s) => s.name === activeSheet) ?? sheets[0];
  const [header = [], ...body] = sheet.rows;
  const needle = search.trim().toLowerCase();
  const visible = useMemo(
    () => (needle ? body.filter((row) => row.some((c) => c.toLowerCase().includes(needle))) : body),
    [body, needle],
  );

  // The page resets whenever the sheet or the filter changes (no effect needed).
  const pageKey = `${sheet.name}\u0000${needle}`;
  const [pageState, setPageState] = useState({ key: pageKey, page: 0 });
  const pageCount = Math.max(1, Math.ceil(visible.length / SHEET_PAGE_SIZE));
  const page = Math.min(pageState.key === pageKey ? pageState.page : 0, pageCount - 1);
  const goToPage = (next: number) => setPageState({ key: pageKey, page: next });
  const start = page * SHEET_PAGE_SIZE;
  const pageRows = visible.slice(start, start + SHEET_PAGE_SIZE);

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
            {pageRows.map((row, r) => (
              <tr key={start + r}>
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
      {pageCount > 1 && (
        <div className="bd-sheet-pager">
          <button type="button" aria-label="Previous page" disabled={page === 0} onClick={() => goToPage(page - 1)}>
            ‹ Prev
          </button>
          <span>
            Rows {start + 1}–{start + pageRows.length} of {visible.length}
          </span>
          <button
            type="button"
            aria-label="Next page"
            disabled={page >= pageCount - 1}
            onClick={() => goToPage(page + 1)}
          >
            Next ›
          </button>
        </div>
      )}
    </div>
  );
}
