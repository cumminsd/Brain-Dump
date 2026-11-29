export interface JsonDiagnostic {
  message: string;
  /** 1-based line. */
  line: number;
  /** 1-based column. */
  column: number;
  /** 0-based character offset into the source. */
  offset: number;
}

export type JsonParseResult =
  | { valid: true; value: unknown }
  | { valid: false; error: JsonDiagnostic };

export interface JsonParseOptions {
  /** Accept // and /* comments and trailing commas (JSONC). */
  jsonc?: boolean;
}

class JsonSyntaxError extends Error {
  constructor(
    message: string,
    readonly offset: number,
  ) {
    super(message);
  }
}

const NUMBER_RE = /-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?/y;
const LITERALS: Record<string, unknown> = { true: true, false: false, null: null };

class Parser {
  private pos = 0;

  constructor(
    private readonly src: string,
    private readonly jsonc: boolean,
  ) {}

  parseDocument(): unknown {
    const value = this.parseValue();
    this.skipTrivia();
    if (this.pos < this.src.length) this.fail(`Unexpected token '${this.src[this.pos]}' after JSON value`);
    return value;
  }

  private fail(message: string, at = this.pos): never {
    throw new JsonSyntaxError(message, at);
  }

  private skipTrivia(): void {
    const s = this.src;
    for (;;) {
      while (this.pos < s.length && " \t\n\r".includes(s[this.pos])) this.pos++;
      if (!this.jsonc || s[this.pos] !== "/") return;
      if (s[this.pos + 1] === "/") {
        while (this.pos < s.length && s[this.pos] !== "\n") this.pos++;
      } else if (s[this.pos + 1] === "*") {
        const end = s.indexOf("*/", this.pos + 2);
        if (end < 0) this.fail("Unterminated comment");
        this.pos = end + 2;
      } else {
        return;
      }
    }
  }

  private parseValue(): unknown {
    this.skipTrivia();
    const ch = this.src[this.pos];
    if (ch === undefined) this.fail("Unexpected end of JSON input");
    if (ch === "{") return this.parseObject();
    if (ch === "[") return this.parseArray();
    if (ch === '"') return this.parseString();
    if (ch === "-" || (ch >= "0" && ch <= "9")) return this.parseNumber();
    for (const word of Object.keys(LITERALS)) {
      if (this.src.startsWith(word, this.pos)) {
        this.pos += word.length;
        return LITERALS[word];
      }
    }
    return this.fail(`Unexpected token '${ch}'`);
  }

  private parseNumber(): number {
    NUMBER_RE.lastIndex = this.pos;
    const match = NUMBER_RE.exec(this.src);
    if (!match) this.fail("Invalid number");
    this.pos += match[0].length;
    return Number(match[0]);
  }

  private parseString(): string {
    const start = this.pos;
    let i = start + 1;
    for (; i < this.src.length; i++) {
      const ch = this.src[i];
      if (ch === '"') break;
      if (ch === "\\") i++;
      else if (ch < " ") this.fail("Unescaped control character in string", i);
    }
    if (i >= this.src.length) this.fail("Unterminated string", start);
    const literal = this.src.slice(start, i + 1);
    try {
      const value = JSON.parse(literal) as string;
      this.pos = i + 1;
      return value;
    } catch {
      return this.fail("Invalid escape sequence in string", start);
    }
  }

  private parseArray(): unknown[] {
    const items: unknown[] = [];
    this.pos++; // [
    this.skipTrivia();
    if (this.src[this.pos] === "]") {
      this.pos++;
      return items;
    }
    for (;;) {
      items.push(this.parseValue());
      this.skipTrivia();
      const ch = this.src[this.pos];
      if (ch === "]") {
        this.pos++;
        return items;
      }
      if (ch !== ",") this.fail(ch === undefined ? "Unexpected end of JSON input" : `Expected ',' or ']' but found '${ch}'`);
      this.pos++;
      if (this.jsonc) {
        this.skipTrivia();
        if (this.src[this.pos] === "]") {
          this.pos++;
          return items;
        }
      }
    }
  }

  private parseObject(): Record<string, unknown> {
    // Null prototype: a "__proto__" key is plain data, never a prototype change.
    const obj: Record<string, unknown> = Object.create(null);
    this.pos++; // {
    this.skipTrivia();
    if (this.src[this.pos] === "}") {
      this.pos++;
      return obj;
    }
    for (;;) {
      this.skipTrivia();
      if (this.src[this.pos] !== '"') {
        this.fail(this.pos >= this.src.length ? "Unexpected end of JSON input" : "Expected property name in double quotes");
      }
      const key = this.parseString();
      this.skipTrivia();
      if (this.src[this.pos] !== ":") this.fail("Expected ':' after property name");
      this.pos++;
      obj[key] = this.parseValue();
      this.skipTrivia();
      const ch = this.src[this.pos];
      if (ch === "}") {
        this.pos++;
        return obj;
      }
      if (ch !== ",") this.fail(ch === undefined ? "Unexpected end of JSON input" : `Expected ',' or '}' but found '${ch}'`);
      this.pos++;
      if (this.jsonc) {
        this.skipTrivia();
        if (this.src[this.pos] === "}") {
          this.pos++;
          return obj;
        }
      }
    }
  }
}

function locate(src: string, offset: number): { line: number; column: number } {
  let line = 1;
  let lineStart = 0;
  for (let i = src.indexOf("\n"); i >= 0 && i < offset; i = src.indexOf("\n", i + 1)) {
    line++;
    lineStart = i + 1;
  }
  return { line, column: offset - lineStart + 1 };
}

/** Parses JSON (or JSONC) and reports exact line/column/offset on failure. */
export function parseJsonWithDiagnostics(
  source: string,
  options: JsonParseOptions = {},
): JsonParseResult {
  try {
    return { valid: true, value: new Parser(source, options.jsonc ?? false).parseDocument() };
  } catch (err) {
    if (!(err instanceof JsonSyntaxError)) throw err;
    return { valid: false, error: { message: err.message, offset: err.offset, ...locate(source, err.offset) } };
  }
}
