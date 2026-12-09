export interface ParsedDelimitedTable {
  headers: string[];
  rows: string[][];
}

/** Parses RFC 4180 CSV or TSV text into normalized header and body row arrays. */
export function parseDelimitedTable(
  input: string,
  delimiter: "," | "\t" = ",",
): ParsedDelimitedTable {
  const trimmed = input.replace(/\r\n/g, "\n").trim();
  if (!trimmed) {
    return { headers: [], rows: [] };
  }

  const records: string[][] = [];
  let row: string[] = [];
  let cell = "";
  let inQuotes = false;

  for (let i = 0; i < trimmed.length; i += 1) {
    const ch = trimmed[i];
    if (inQuotes) {
      if (ch === '"') {
        if (trimmed[i + 1] === '"') {
          cell += '"';
          i += 1;
        } else {
          inQuotes = false;
        }
      } else {
        cell += ch;
      }
      continue;
    }

    if (ch === '"' && cell.length === 0) {
      inQuotes = true;
    } else if (ch === delimiter) {
      row.push(cell.trim());
      cell = "";
    } else if (ch === "\n") {
      row.push(cell.trim());
      if (row.some((c) => c.length > 0)) {
        records.push(row);
      }
      row = [];
      cell = "";
    } else {
      cell += ch;
    }
  }

  row.push(cell.trim());
  if (row.some((c) => c.length > 0)) {
    records.push(row);
  }

  if (records.length === 0) {
    return { headers: [], rows: [] };
  }

  const colCount = records.reduce((max, r) => Math.max(max, r.length), 0);
  const pad = (r: string[]) => {
    if (r.length >= colCount) return r;
    return [...r, ...Array<string>(colCount - r.length).fill("")];
  };

  return {
    headers: pad(records[0]),
    rows: records.slice(1).map(pad),
  };
}
