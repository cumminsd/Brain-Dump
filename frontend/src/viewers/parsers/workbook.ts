import * as XLSX from "xlsx";
import type { Sheet } from "../types";

/** Parses .xlsx/.xls/.csv bytes into plain string grids, one per sheet. */
export function parseWorkbook(data: ArrayBuffer): Sheet[] {
  if (data.byteLength === 0) throw new Error("Could not read workbook: file is empty");
  let workbook: XLSX.WorkBook;
  try {
    workbook = XLSX.read(data, { type: "array" });
  } catch (err) {
    throw new Error(`Could not read workbook: ${(err as Error).message}`);
  }
  if (workbook.SheetNames.length === 0) throw new Error("Could not read workbook: no sheets found");
  return workbook.SheetNames.map((name) => ({
    name,
    rows: XLSX.utils
      .sheet_to_json<unknown[]>(workbook.Sheets[name], { header: 1, raw: false, defval: "", blankrows: false })
      .map((row) => row.map((cell) => String(cell))),
  }));
}
