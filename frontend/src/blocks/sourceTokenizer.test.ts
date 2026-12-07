import { describe, expect, it } from "vitest";
import { tokenizeSourceSync } from "./sourceTokenizer";

describe("tokenizeSourceSync", () => {
  it("tokenizes keywords, strings, numbers, comments, and identifiers for slash-comment languages", () => {
    const code = 'const count = 42.5; // total items\nreturn "ok";';
    const lines = tokenizeSourceSync(code, "TypeScript");

    expect(lines).toHaveLength(2);
    expect(lines[0]).toEqual([
      { content: "const", type: "keyword" },
      { content: " ", type: "plain" },
      { content: "count", type: "plain" },
      { content: " = ", type: "plain" },
      { content: "42.5", type: "number" },
      { content: "; ", type: "plain" },
      { content: "// total items", type: "comment" },
    ]);
    expect(lines[1]).toEqual([
      { content: "return", type: "keyword" },
      { content: " ", type: "plain" },
      { content: '"ok"', type: "string" },
      { content: ";", type: "plain" },
    ]);
  });

  it("uses hash comments for Python, Bash, YAML, and other hash-comment languages", () => {
    const code = "def greet(): # say hi\n    return 'hello'";
    const lines = tokenizeSourceSync(code, "PYTHON");

    expect(lines[0]).toContainEqual({ content: "def", type: "keyword" });
    expect(lines[0]).toContainEqual({ content: "# say hi", type: "comment" });
    expect(lines[1]).toContainEqual({ content: "'hello'", type: "string" });
  });

  it("does not treat # as a comment in slash-comment languages", () => {
    const lines = tokenizeSourceSync('const x = "#tag"; // c', "js");
    expect(lines[0]).toContainEqual({ content: '"#tag"', type: "string" });
    expect(lines[0]).toContainEqual({ content: "// c", type: "comment" });
  });

  it("handles CRLF line endings and backtick template strings", () => {
    const code = "let s = `hi \\`there\\``;\r\nlet n = 7;";
    const lines = tokenizeSourceSync(code, "js");
    expect(lines).toHaveLength(2);
    expect(lines[0]).toContainEqual({ content: "`hi \\`there\\``", type: "string" });
    expect(lines[1]).toContainEqual({ content: "7", type: "number" });
  });
});
