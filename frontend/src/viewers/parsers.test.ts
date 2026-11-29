import { describe, expect, it } from "vitest";
import { parseWorkbook } from "./parsers/workbook";
import { parsePptx } from "./parsers/pptx";
import { buildCsv, buildPptx, buildXlsx, PNG_1X1 } from "./testFixtures";

describe("parseWorkbook", () => {
  it("parses every sheet of a real .xlsx buffer in order", () => {
    const wb = parseWorkbook(
      buildXlsx({ Budget: [["Item", "Cost"], ["Pens", "3"]], Notes: [["Hello"]] }),
    );
    expect(wb.map((s) => s.name)).toEqual(["Budget", "Notes"]);
    expect(wb[0].rows).toEqual([["Item", "Cost"], ["Pens", "3"]]);
    expect(wb[1].rows).toEqual([["Hello"]]);
  });
  it("parses a .csv buffer into a single sheet", () => {
    const wb = parseWorkbook(buildCsv("a,b\n1,2\n"));
    expect(wb).toHaveLength(1);
    expect(wb[0].rows).toEqual([["a", "b"], ["1", "2"]]);
  });
  it("throws a clear error on garbage input that is not a workbook", () => {
    expect(() => parseWorkbook(new ArrayBuffer(0))).toThrow(/workbook/i);
  });
});

describe("parsePptx", () => {
  it("returns slides in numeric order with paragraph text", async () => {
    const slides = await parsePptx(
      await buildPptx(Array.from({ length: 11 }, (_, i) => ({ paragraphs: [`Title ${i + 1}`, "body"] }))),
    );
    expect(slides).toHaveLength(11);
    expect(slides[1].paragraphs).toEqual(["Title 2", "body"]);
    expect(slides[9].paragraphs[0]).toBe("Title 10");
    expect(slides[10].paragraphs[0]).toBe("Title 11");
  });
  it("resolves embedded media images to data URLs", async () => {
    const slides = await parsePptx(await buildPptx([{ paragraphs: ["x"], image: PNG_1X1 }, { paragraphs: ["y"] }]));
    expect(slides[0].images).toHaveLength(1);
    expect(slides[0].images[0]).toMatch(/^data:image\/png;base64,/);
    expect(slides[1].images).toEqual([]);
  });
  it("throws a clear error when the archive has no slides", async () => {
    await expect(parsePptx(await buildPptx([]))).rejects.toThrow(/slides/i);
  });
});
