import { describe, expect, it } from "vitest";
import { createPdfJsEngine } from "./pdfEngine";

describe("createPdfJsEngine", () => {
  it("returns an engine with an open method", () => {
    const engine = createPdfJsEngine();
    expect(typeof engine.open).toBe("function");
  });

  it("rejects invalid PDF bytes", async () => {
    const engine = createPdfJsEngine();
    const invalid = new TextEncoder().encode("not a pdf").buffer;
    await expect(engine.open(invalid)).rejects.toThrow();
  });
});
