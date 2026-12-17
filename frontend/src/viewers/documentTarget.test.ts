import { describe, expect, it } from "vitest";
import { detectDocumentKind, fileNameOf, parseDocumentTarget } from "./documentTarget";

describe("detectDocumentKind", () => {
  it.each([
    ["assets/images/a.png", "image"],
    ["assets/images/a.JPG", "image"],
    ["a.jpeg", "image"],
    ["a.gif", "image"],
    ["a.webp", "image"],
    ["a.svg", "image"],
    ["assets/pdfs/Spec.pdf", "pdf"],
    ["assets/word/Doc.docx", "docx"],
    ["assets/excel/Book.xlsx", "sheet"],
    ["assets/excel/Old.xls", "sheet"],
    ["assets/excel/data.csv", "sheet"],
    ["assets/powerpoint/Deck.pptx", "pptx"],
    ["assets/html/report.html", "html"],
    ["assets/html/page.HTM", "html"],
    ["notes/readme.md", "unsupported"],
    ["noextension", "unsupported"],
  ])("%s -> %s", (path, kind) => {
    expect(detectDocumentKind(path)).toBe(kind);
  });
});

describe("parseDocumentTarget", () => {
  it("parses a bare path", () => {
    expect(parseDocumentTarget("assets/pdfs/Spec.pdf")).toEqual({ relPath: "assets/pdfs/Spec.pdf" });
  });
  it("parses #page=N", () => {
    expect(parseDocumentTarget("assets/pdfs/Spec.pdf#page=3")).toEqual({
      relPath: "assets/pdfs/Spec.pdf",
      page: 3,
    });
  });
  it("parses width hint", () => {
    expect(parseDocumentTarget("assets/images/diagram.png|480")).toEqual({
      relPath: "assets/images/diagram.png",
      width: 480,
    });
  });
  it("parses page and width together", () => {
    expect(parseDocumentTarget("a.pdf#page=2|300")).toEqual({ relPath: "a.pdf", page: 2, width: 300 });
  });
  it("ignores invalid page and width", () => {
    expect(parseDocumentTarget("a.pdf#page=0|abc")).toEqual({ relPath: "a.pdf" });
  });
});

describe("fileNameOf", () => {
  it("returns the last segment", () => {
    expect(fileNameOf("assets/pdfs/Spec.pdf")).toBe("Spec.pdf");
    expect(fileNameOf("Spec.pdf")).toBe("Spec.pdf");
  });
});
