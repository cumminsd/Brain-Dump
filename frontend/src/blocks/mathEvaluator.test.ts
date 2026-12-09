import { describe, expect, it } from "vitest";
import { evaluateMathProgram } from "./mathEvaluator";

describe("evaluateMathProgram", () => {
  it("evaluates sequential variable assignments and emits only trailing => outputs", () => {
    const code = [
      "// Project estimate",
      "rate = 150",
      "hours = 8",
      "subtotal = rate * hours",
      "tax = subtotal * 8%",
      "total = subtotal + tax =>",
      "subtotal * 2 =>",
    ].join("\n");

    const res = evaluateMathProgram(code);
    expect(res.outputs).toEqual([
      { lineNumber: 6, label: "total", value: "1296", isError: false, isHeader: false },
      { lineNumber: 7, label: "subtotal * 2", value: "2400", isError: false, isHeader: false },
    ]);
  });

  it("renders # Heading and ## Subheading without => in-place as sections while keeping // comments hidden", () => {
    const code = [
      "# Monthly Estimate",
      "// internal note (not rendered)",
      "x = 10",
      "first = x =>",
      "## Details",
      "total = x * 2 =>",
    ].join("\n");

    const res = evaluateMathProgram(code);
    expect(res.outputs).toEqual([
      { lineNumber: 1, label: "Monthly Estimate", value: "", isError: false, isHeader: true, headerLevel: 1 },
      { lineNumber: 4, label: "first", value: "10", isError: false, isHeader: false },
      { lineNumber: 5, label: "Details", value: "", isError: false, isHeader: true, headerLevel: 2 },
      { lineNumber: 6, label: "total", value: "20", isError: false, isHeader: false },
    ]);
  });

  it("supports functions, constants, exponentiation, currency formatting, and comments", () => {
    const code = [
      "// Geometry & finance",
      "r = 3",
      "area = round(pi * r ^ 2, 2) =>",
      "price = $1,200.50",
      "fee = $49.50",
      "grand = price + fee =>",
      "avgScore = avg(10, 20, 30) =>",
    ].join("\n");

    const res = evaluateMathProgram(code);
    expect(res.outputs).toEqual([
      { lineNumber: 3, label: "area", value: "28.27", isError: false, isHeader: false },
      { lineNumber: 6, label: "grand", value: "$1,250.00", isError: false, isHeader: false },
      { lineNumber: 7, label: "avgScore", value: "20", isError: false, isHeader: false },
    ]);
  });

  it("reports line-level errors for unknown variables or invalid syntax", () => {
    const code = ["x = 10", "y = missingVar + 1 =>"].join("\n");
    const res = evaluateMathProgram(code);
    expect(res.outputs).toHaveLength(1);
    expect(res.outputs[0].isError).toBe(true);
    expect(res.outputs[0].value).toContain("missingVar");
  });

  it("supports unit arithmetic and unit conversions via mathjs", () => {
    const code = [
      "speed = 100 miles / hour",
      "dist = speed * 2 hours =>",
      "5 km + 300 m =>",
      "100 miles to km =>",
    ].join("\n");

    const res = evaluateMathProgram(code);
    expect(res.outputs).toHaveLength(3);
    expect(res.outputs[0]).toMatchObject({ label: "dist", isError: false, isHeader: false });
    expect(res.outputs[0].value).toMatch(/^200\s+mile/i);
    expect(res.outputs[1].value).toMatch(/^5\.3\s+km$/i);
    expect(res.outputs[2].value).toMatch(/^160\.934\d*\s+km$/i);
  });
});
