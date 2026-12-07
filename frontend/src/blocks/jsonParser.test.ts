import { describe, expect, it } from "vitest";
import { parseJsonWithDiagnostics } from "./jsonParser";

describe("parseJsonWithDiagnostics", () => {
  it("parses valid JSON primitives, arrays, and nested objects", () => {
    const input = '{\n  "name": "Brain\\nDump",\n  "count": -42.5e1,\n  "flags": [true, false, null]\n}';
    const result = parseJsonWithDiagnostics(input);
    expect(result.valid).toBe(true);
    if (!result.valid) return;
    expect(result.value).toEqual({
      name: "Brain\nDump",
      count: -425,
      flags: [true, false, null],
    });
  });

  it("treats __proto__ keys as plain data on null-prototype objects", () => {
    const result = parseJsonWithDiagnostics('{"__proto__": {"admin": true}, "ok": 1}');
    expect(result.valid).toBe(true);
    if (!result.valid) return;
    const obj = result.value as Record<string, unknown>;
    expect(Object.getPrototypeOf(obj)).toBeNull();
    expect(obj["__proto__"]).toEqual({ admin: true });
    expect(obj.ok).toBe(1);
  });

  it("reports exact line, column, and offset on syntax errors", () => {
    const input = '{\n  "a": 1,\n  "b": [1, ]\n}';
    const result = parseJsonWithDiagnostics(input);
    expect(result.valid).toBe(false);
    if (result.valid) return;
    expect(result.error).toEqual({
      message: "Unexpected token ']'",
      line: 3,
      column: 12,
      offset: input.indexOf("]"),
    });
  });

  it("rejects empty input, trailing tokens, and malformed strings", () => {
    expect(parseJsonWithDiagnostics("   ")).toEqual({
      valid: false,
      error: { message: "Unexpected end of JSON input", line: 1, column: 4, offset: 3 },
    });
    expect(parseJsonWithDiagnostics('{"a":1} extra')).toEqual({
      valid: false,
      error: { message: "Unexpected token 'e' after JSON value", line: 1, column: 9, offset: 8 },
    });
    expect(parseJsonWithDiagnostics('"unterminated')).toEqual({
      valid: false,
      error: { message: "Unterminated string", line: 1, column: 1, offset: 0 },
    });
    expect(parseJsonWithDiagnostics('"bad\\qescape"')).toEqual({
      valid: false,
      error: { message: "Invalid escape sequence in string", line: 1, column: 1, offset: 0 },
    });
    expect(parseJsonWithDiagnostics('"line\nbreak"')).toEqual({
      valid: false,
      error: { message: "Unescaped control character in string", line: 1, column: 6, offset: 5 },
    });
  });

  it("rejects missing colons, unquoted keys, and missing commas", () => {
    expect(parseJsonWithDiagnostics("{a: 1}")).toMatchObject({
      valid: false,
      error: { message: "Expected property name in double quotes", line: 1, column: 2 },
    });
    expect(parseJsonWithDiagnostics('{"a" 1}')).toMatchObject({
      valid: false,
      error: { message: "Expected ':' after property name", line: 1, column: 6 },
    });
    expect(parseJsonWithDiagnostics('{"a": 1 "b": 2}')).toMatchObject({
      valid: false,
      error: { message: "Expected ',' or '}' but found '\"'", line: 1, column: 9 },
    });
    expect(parseJsonWithDiagnostics("[1 2]")).toMatchObject({
      valid: false,
      error: { message: "Expected ',' or ']' but found '2'", line: 1, column: 4 },
    });
  });

  it("supports comments and trailing commas when jsonc is enabled", () => {
    const jsonc = `{
      // line comment
      "a": [1, 2, /* block comment */],
      "b": "ok", // trailing comma
    }`;
    expect(parseJsonWithDiagnostics(jsonc, { jsonc: false }).valid).toBe(false);
    expect(parseJsonWithDiagnostics(jsonc, { jsonc: true })).toEqual({
      valid: true,
      value: { a: [1, 2], b: "ok" },
    });
  });

  it("reports unterminated block comments in jsonc mode", () => {
    const result = parseJsonWithDiagnostics("{\n  /* unclosed", { jsonc: true });
    expect(result).toEqual({
      valid: false,
      error: { message: "Unterminated comment", line: 2, column: 3, offset: 4 },
    });
  });
});
