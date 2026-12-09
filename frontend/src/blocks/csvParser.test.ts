import { describe, expect, it } from "vitest";
import { parseDelimitedTable } from "./csvParser";

describe("parseDelimitedTable", () => {
  it("parses CSV headers, quoted fields with commas/escaped quotes, and pads ragged rows", () => {
    const csv = [
      'Name,Role,"Notes, Extra"',
      'Alice,Engineer,"Lead ""core"" team"',
      "Bob,Designer",
      "",
    ].join("\n");

    expect(parseDelimitedTable(csv, ",")).toEqual({
      headers: ["Name", "Role", "Notes, Extra"],
      rows: [
        ["Alice", "Engineer", 'Lead "core" team'],
        ["Bob", "Designer", ""],
      ],
    });
  });

  it("parses TSV when tab delimiter is specified", () => {
    const tsv = ["Item\tQty\tPrice", "Widget\t3\t$12.00", "Gadget\t1\t$9.50"].join("\n");

    expect(parseDelimitedTable(tsv, "\t")).toEqual({
      headers: ["Item", "Qty", "Price"],
      rows: [
        ["Widget", "3", "$12.00"],
        ["Gadget", "1", "$9.50"],
      ],
    });
  });

  it("returns empty headers and rows for blank input", () => {
    expect(parseDelimitedTable("   \n  ", ",")).toEqual({ headers: [], rows: [] });
  });
});
