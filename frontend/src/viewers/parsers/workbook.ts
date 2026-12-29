import JSZip from "jszip";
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

function parseXml(xml: string): Document {
  const doc = new DOMParser().parseFromString(xml, "application/xml");
  if (doc.querySelector("parsererror")) {
    throw new Error("Invalid XML in workbook");
  }
  return doc;
}

function colRefToIndex(ref: string): number {
  const letters = ref.replace(/[^A-Za-z]/g, "").toUpperCase();
  let col = 0;
  for (let i = 0; i < letters.length; i++) {
    col = col * 26 + (letters.charCodeAt(i) - 64);
  }
  return Math.max(0, col - 1);
}

function parseSharedStrings(xml: string | undefined): string[] {
  if (!xml) return [];
  const doc = parseXml(xml);
  return Array.from(doc.getElementsByTagName("si")).map((si) =>
    Array.from(si.getElementsByTagName("t"))
      .map((t) => t.textContent ?? "")
      .join(""),
  );
}

function parseSheetRows(xml: string, sharedStrings: string[]): string[][] {
  const doc = parseXml(xml);
  const rows: string[][] = [];
  for (const rowEl of Array.from(doc.getElementsByTagName("row"))) {
    const cells: string[] = [];
    let nextFallbackCol = 0;
    for (const cellEl of Array.from(rowEl.getElementsByTagName("c"))) {
      const ref = cellEl.getAttribute("r");
      const colIdx = ref ? colRefToIndex(ref) : nextFallbackCol;
      nextFallbackCol = colIdx + 1;
      while (cells.length < colIdx) cells.push("");

      const cellType = cellEl.getAttribute("t") ?? "";
      let value: string;
      if (cellType === "inlineStr") {
        value = Array.from(cellEl.getElementsByTagName("t"))
          .map((t) => t.textContent ?? "")
          .join("");
      } else {
        const vEl = cellEl.getElementsByTagName("v")[0];
        const raw = vEl?.textContent ?? "";
        if (cellType === "s") {
          const idx = Number.parseInt(raw, 10);
          value = Number.isFinite(idx) ? (sharedStrings[idx] ?? "") : "";
        } else if (cellType === "b") {
          value = raw === "1" ? "TRUE" : raw === "0" ? "FALSE" : raw;
        } else {
          value = raw;
        }
      }
      cells[colIdx] = value;
    }
    if (cells.some((cell) => cell !== "")) {
      rows.push(cells);
    }
  }
  return rows;
}

function resolveZipTarget(target: string): string {
  const cleaned = target.replace(/^\/+/, "");
  return cleaned.startsWith("xl/") ? cleaned : `xl/${cleaned}`;
}

async function parseXlsx(data: ArrayBuffer): Promise<Sheet[]> {
  const zip = await JSZip.loadAsync(data);
  const sharedStringsXml = await zip.file("xl/sharedStrings.xml")?.async("string");
  const sharedStrings = parseSharedStrings(sharedStringsXml);

  const workbookXml = await zip.file("xl/workbook.xml")?.async("string");
  const relsXml = await zip.file("xl/_rels/workbook.xml.rels")?.async("string");

  const sheetEntries: Array<{ name: string; path: string }> = [];
  if (workbookXml) {
    const wbDoc = parseXml(workbookXml);
    const relTargets = new Map<string, string>();
    if (relsXml) {
      const relsDoc = parseXml(relsXml);
      for (const rel of Array.from(relsDoc.getElementsByTagName("Relationship"))) {
        const id = rel.getAttribute("Id");
        const target = rel.getAttribute("Target");
        if (id && target) relTargets.set(id, resolveZipTarget(target));
      }
    }
    const sheetEls = Array.from(wbDoc.getElementsByTagName("sheet"));
    sheetEls.forEach((el, idx) => {
      const name = el.getAttribute("name") || `Sheet${idx + 1}`;
      const rId =
        el.getAttribute("r:id") ??
        el.getAttributeNS("http://schemas.openxmlformats.org/officeDocument/2006/relationships", "id");
      const targetPath = (rId && relTargets.get(rId)) || `xl/worksheets/sheet${idx + 1}.xml`;
      sheetEntries.push({ name, path: targetPath });
    });
  } else {
    const sheetPaths = Object.keys(zip.files)
      .filter((p) => /^xl\/worksheets\/sheet\d+\.xml$/i.test(p))
      .sort((a, b) => {
        const na = Number.parseInt(/sheet(\d+)\.xml$/i.exec(a)?.[1] ?? "0", 10);
        const nb = Number.parseInt(/sheet(\d+)\.xml$/i.exec(b)?.[1] ?? "0", 10);
        return na - nb;
      });
    sheetPaths.forEach((p, idx) => sheetEntries.push({ name: `Sheet${idx + 1}`, path: p }));
  }

  const sheets: Sheet[] = [];
  for (const entry of sheetEntries) {
    const sheetXml = await zip.file(entry.path)?.async("string");
    if (!sheetXml) continue;
    sheets.push({ name: entry.name, rows: parseSheetRows(sheetXml, sharedStrings) });
  }
  return sheets;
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
      throw new Error(`Could not read workbook: ${(err as Error).message}`, { cause: err });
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
