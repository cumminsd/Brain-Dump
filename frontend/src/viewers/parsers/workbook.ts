import type { Sheet } from "../types";

const ZIP_SIGNATURE = [0x50, 0x4b]; // "PK" — .xlsx is a zip container
const OLE_SIGNATURE = [0xd0, 0xcf, 0x11, 0xe0]; // legacy binary .xls

function startsWith(bytes: Uint8Array, signature: number[]): boolean {
  return signature.every((b, i) => bytes[i] === b);
}

/** RFC 4180 CSV parser: quoted fields, escaped quotes, CRLF/LF, blank lines skipped. */
export function parseCsv(text: string): string[][] {
  const rows: string[][] = [];
  let row: string[] = [];
  let field = "";
  let quoted = false;
  const endRow = () => {
    row.push(field);
    field = "";
    if (row.some((cell) => cell !== "")) rows.push(row);
    row = [];
  };
  const source = text.charCodeAt(0) === 0xfeff ? text.slice(1) : text; // strip BOM
  for (let i = 0; i < source.length; i++) {
    const ch = source[i];
    if (quoted) {
      if (ch === '"' && source[i + 1] === '"') {
        field += '"';
        i++;
      } else if (ch === '"') {
        quoted = false;
      } else {
        field += ch;
      }
    } else if (ch === '"') {
      quoted = true;
    } else if (ch === ",") {
      row.push(field);
      field = "";
    } else if (ch === "\n" || ch === "\r") {
      if (ch === "\r" && source[i + 1] === "\n") i++;
      endRow();
    } else {
      field += ch;
    }
  }
  if (field !== "" || row.length > 0) endRow();
  return rows;
}

async function parseXlsx(data: ArrayBuffer): Promise<Sheet[]> {
  const { Workbook } = await import("exceljs");
  const workbook = new Workbook();
  await workbook.xlsx.load(data);
  return workbook.worksheets.map((worksheet) => {
    const rows: string[][] = [];
    worksheet.eachRow({ includeEmpty: false }, (row) => {
      const cells: string[] = [];
      for (let c = 1; c <= row.cellCount; c++) cells.push(row.getCell(c).text);
      if (cells.some((cell) => cell !== "")) rows.push(cells);
    });
    return { name: worksheet.name, rows };
  });
}

/** Parses .xlsx and .csv bytes into plain string grids, one per sheet. Legacy .xls is rejected. */
export async function parseWorkbook(data: ArrayBuffer): Promise<Sheet[]> {
  if (data.byteLength === 0) throw new Error("Could not read workbook: file is empty");
  const bytes = new Uint8Array(data);
  if (startsWith(bytes, OLE_SIGNATURE)) {
    throw new Error("Could not read workbook: legacy .xls files are not supported; re-save as .xlsx");
  }
  if (startsWith(bytes, ZIP_SIGNATURE)) {
    let sheets: Sheet[];
    try {
      sheets = await parseXlsx(data);
    } catch (err) {
      throw new Error(`Could not read workbook: ${(err as Error).message}`);
    }
    if (sheets.length === 0) throw new Error("Could not read workbook: no sheets found");
    return sheets;
  }
  let text: string;
  try {
    text = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  } catch {
    throw new Error("Could not read workbook: not a spreadsheet or CSV file");
  }
  return [{ name: "Sheet1", rows: parseCsv(text) }];
}
