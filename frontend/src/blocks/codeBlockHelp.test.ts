import { describe, expect, it } from "vitest";
import { getCodeBlockHelp, SUPPORTED_CODE_LANGUAGES } from "./codeBlockHelp";

describe("getCodeBlockHelp", () => {
  it("returns example snippets for special rendered blocks", () => {
    const mathHelp = getCodeBlockHelp("math");
    expect(mathHelp.kind).toBe("special");
    if (mathHelp.kind === "special") {
      expect(mathHelp.entry.title).toMatch(/Math/i);
      expect(mathHelp.entry.example).toContain("=>");
    }

    const queryHelp = getCodeBlockHelp("tasks");
    expect(queryHelp.kind).toBe("special");
    if (queryHelp.kind === "special") {
      expect(queryHelp.entry.example).toContain("status:");
    }

    const vegaHelp = getCodeBlockHelp("vega-lite");
    expect(vegaHelp.kind).toBe("special");
    if (vegaHelp.kind === "special") {
      expect(vegaHelp.entry.docsUrl).toContain("vega.github.io");
    }
  });

  it("returns the supported languages list for programming/code blocks", () => {
    const goHelp = getCodeBlockHelp("go");
    expect(goHelp.kind).toBe("code");
    if (goHelp.kind === "code") {
      expect(goHelp.languages).toEqual(SUPPORTED_CODE_LANGUAGES);
      expect(goHelp.languages).toContain("go");
      expect(goHelp.languages).toContain("javascript");
      expect(goHelp.languages).toContain("typescript");
      expect(goHelp.languages).toContain("sql");
    }
  });
});
