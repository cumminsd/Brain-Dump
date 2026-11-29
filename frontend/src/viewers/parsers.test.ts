import { describe, expect, it } from "vitest";
import { parseWorkbook } from "./parsers/workbook";
import { MAX_PPTX_SLIDES, parsePptx } from "./parsers/pptx";
import { buildCsv, buildPptx, buildXlsx, PNG_1X1, toArrayBuffer } from "./testFixtures";

describe("parseWorkbook", () => {
  it("parses every sheet of a real .xlsx buffer in order", async () => {
    const wb = await parseWorkbook(
      await buildXlsx({ Budget: [["Item", "Cost"], ["Pens", "3"]], Notes: [["Hello"]] }),
    );
    expect(wb.map((s) => s.name)).toEqual(["Budget", "Notes"]);
    expect(wb[0].rows).toEqual([["Item", "Cost"], ["Pens", "3"]]);
    expect(wb[1].rows).toEqual([["Hello"]]);
  });
  it("parses a .csv buffer into a single sheet", async () => {
    const wb = await parseWorkbook(buildCsv("a,b\n1,2\n"));
    expect(wb).toHaveLength(1);
    expect(wb[0].rows).toEqual([["a", "b"], ["1", "2"]]);
  });
  it("handles quoted CSV fields, escaped quotes, CRLF, BOM and blank lines", async () => {
    const wb = await parseWorkbook(buildCsv('\uFEFFname,note\r\n"Smith, J","say ""hi"""\r\n\r\nx,y'));
    expect(wb[0].rows).toEqual([["name", "note"], ["Smith, J", 'say "hi"'], ["x", "y"]]);
  });
  it("throws a clear error on an empty buffer", async () => {
    await expect(parseWorkbook(new ArrayBuffer(0))).rejects.toThrow(/workbook/i);
  });
  it("rejects binary garbage that is neither xlsx nor CSV text", async () => {
    await expect(parseWorkbook(toArrayBuffer(Uint8Array.from([0xff, 0xfe, 0xfd, 0x80])))).rejects.toThrow(/workbook/i);
  });
  it("rejects legacy .xls with an actionable message", async () => {
    const ole = Uint8Array.from([0xd0, 0xcf, 0x11, 0xe0, 0, 0, 0, 0]);
    await expect(parseWorkbook(toArrayBuffer(ole))).rejects.toThrow(/\.xls.*not supported/i);
  });
  it("rejects a corrupt zip that claims to be xlsx", async () => {
    await expect(parseWorkbook(toArrayBuffer(Uint8Array.from([0x50, 0x4b, 1, 2, 3])))).rejects.toThrow(/workbook/i);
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
  it("rejects decks with more than the maximum slide count (zip-bomb guard)", async () => {
    const deck = await buildPptx(Array.from({ length: MAX_PPTX_SLIDES + 1 }, () => ({ paragraphs: ["x"] })));
    await expect(parsePptx(deck)).rejects.toThrow(/too many slides/i);
  });
  it("rejects decks whose cumulative uncompressed size exceeds the byte budget", async () => {
    const big = new Uint8Array(1024 * 1024).fill(65);
    const deck = await buildPptx([{ paragraphs: ["a"], image: big }, { paragraphs: ["b"], image: big }]);
    await expect(parsePptx(deck, { maxUncompressedBytes: 1024 * 1024 })).rejects.toThrow(/too large/i);
  });
});
