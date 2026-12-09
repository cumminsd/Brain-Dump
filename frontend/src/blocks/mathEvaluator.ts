export interface MathOutputRow {
  lineNumber: number;
  label: string;
  value: string;
  isError: boolean;
  isHeader: boolean;
  headerLevel?: number;
}

export interface MathProgramResult {
  outputs: MathOutputRow[];
}

interface NumberMeta {
  prefix: string;
  useCommas: boolean;
  decimals: number;
}

interface EvalValue {
  value: number;
  meta: NumberMeta;
}

type Token =
  | { kind: "num"; value: number; meta: NumberMeta }
  | { kind: "ident"; name: string }
  | { kind: "op"; op: "+" | "-" | "*" | "/" | "%" | "^" }
  | { kind: "lparen" }
  | { kind: "rparen" }
  | { kind: "comma" };

const EMPTY_META: NumberMeta = { prefix: "", useCommas: false, decimals: 0 };

function mergeMeta(a: NumberMeta, b: NumberMeta): NumberMeta {
  return {
    prefix: a.prefix || b.prefix,
    useCommas: a.useCommas || b.useCommas,
    decimals: Math.max(a.decimals, b.decimals),
  };
}

function tokenizeExpression(expr: string): Token[] {
  const tokens: Token[] = [];
  let i = 0;

  while (i < expr.length) {
    const ch = expr[i];
    if (/\s/.test(ch)) {
      i += 1;
      continue;
    }

    if (
      (ch === "$" || ch === "€" || ch === "£" || ch === "¥") &&
      i + 1 < expr.length &&
      /[\d.]/.test(expr[i + 1])
    ) {
      const prefix = ch;
      i += 1;
      const start = i;
      while (
        i < expr.length &&
        (/[\d.]/.test(expr[i]) ||
          (expr[i] === "," && /^\d{3}(?!\d)/.test(expr.slice(i + 1))))
      ) {
        i += 1;
      }
      const raw = expr.slice(start, i);
      const clean = raw.replace(/,/g, "");
      const num = Number(clean);
      if (!Number.isFinite(num)) throw new Error(`Invalid number "${prefix}${raw}"`);
      const dot = clean.indexOf(".");
      tokens.push({
        kind: "num",
        value: num,
        meta: {
          prefix,
          useCommas: raw.includes(","),
          decimals: dot >= 0 ? clean.length - dot - 1 : 0,
        },
      });
      continue;
    }

    if (/\d/.test(ch) || (ch === "." && i + 1 < expr.length && /\d/.test(expr[i + 1]))) {
      const start = i;
      while (
        i < expr.length &&
        (/[\d.]/.test(expr[i]) ||
          (expr[i] === "," && /^\d{3}(?!\d)/.test(expr.slice(i + 1))))
      ) {
        i += 1;
      }
      const raw = expr.slice(start, i);
      const clean = raw.replace(/,/g, "");
      const num = Number(clean);
      if (!Number.isFinite(num)) throw new Error(`Invalid number "${raw}"`);
      const dot = clean.indexOf(".");
      tokens.push({
        kind: "num",
        value: num,
        meta: {
          prefix: "",
          useCommas: raw.includes(","),
          decimals: dot >= 0 ? clean.length - dot - 1 : 0,
        },
      });
      continue;
    }

    if (/[a-zA-Z_]/.test(ch)) {
      const start = i;
      while (i < expr.length && /[a-zA-Z0-9_]/.test(expr[i])) i += 1;
      tokens.push({ kind: "ident", name: expr.slice(start, i) });
      continue;
    }

    if (ch === "(") {
      tokens.push({ kind: "lparen" });
      i += 1;
      continue;
    }
    if (ch === ")") {
      tokens.push({ kind: "rparen" });
      i += 1;
      continue;
    }
    if (ch === ",") {
      tokens.push({ kind: "comma" });
      i += 1;
      continue;
    }
    if (ch === "+" || ch === "-" || ch === "*" || ch === "/" || ch === "%" || ch === "^") {
      tokens.push({ kind: "op", op: ch });
      i += 1;
      continue;
    }
    throw new Error(`Unexpected character "${ch}"`);
  }

  return tokens;
}

const CONSTANTS: Record<string, number> = {
  pi: Math.PI,
  e: Math.E,
};

const FUNCTIONS: Record<string, (...args: number[]) => number> = {
  sqrt: (x) => Math.sqrt(x),
  abs: (x) => Math.abs(x),
  round: (x, d = 0) => {
    const factor = 10 ** Math.max(0, Math.floor(d));
    return Math.round(x * factor) / factor;
  },
  floor: (x) => Math.floor(x),
  ceil: (x) => Math.ceil(x),
  pow: (a, b) => a ** b,
  log: (x) => Math.log10(x),
  ln: (x) => Math.log(x),
  sin: (x) => Math.sin(x),
  cos: (x) => Math.cos(x),
  tan: (x) => Math.tan(x),
  min: (...args) => Math.min(...args),
  max: (...args) => Math.max(...args),
  sum: (...args) => args.reduce((a, b) => a + b, 0),
  avg: (...args) => (args.length === 0 ? 0 : args.reduce((a, b) => a + b, 0) / args.length),
};

class ExpressionParser {
  private pos = 0;

  constructor(
    private readonly tokens: Token[],
    private readonly env: Map<string, EvalValue>,
  ) {}

  parse(): EvalValue {
    const val = this.parseAddSub();
    if (this.pos < this.tokens.length) {
      throw new Error("Unexpected trailing expression");
    }
    return val;
  }

  private peek(): Token | undefined {
    return this.tokens[this.pos];
  }

  private consume(): Token {
    const tok = this.tokens[this.pos];
    this.pos += 1;
    return tok;
  }

  private parseAddSub(): EvalValue {
    let left = this.parseMulDiv();
    while (true) {
      const tok = this.peek();
      if (tok?.kind !== "op" || (tok.op !== "+" && tok.op !== "-")) break;
      this.consume();
      const right = this.parseMulDiv();
      left = {
        value: tok.op === "+" ? left.value + right.value : left.value - right.value,
        meta: mergeMeta(left.meta, right.meta),
      };
    }
    return left;
  }

  private parseMulDiv(): EvalValue {
    let left = this.parsePower();
    while (true) {
      const tok = this.peek();
      if (tok?.kind !== "op" || (tok.op !== "*" && tok.op !== "/" && tok.op !== "%")) break;
      if (tok.op === "%") {
        // Treat postfix % (not followed by a primary expression) as percentage (/ 100)
        const next = this.tokens[this.pos + 1];
        const isBinaryModulo =
          next &&
          (next.kind === "num" ||
            next.kind === "ident" ||
            next.kind === "lparen" ||
            (next.kind === "op" && (next.op === "+" || next.op === "-")));
        if (!isBinaryModulo) break;
      }
      this.consume();
      const right = this.parsePower();
      if (tok.op === "/" && right.value === 0) throw new Error("Division by zero");
      const value =
        tok.op === "*"
          ? left.value * right.value
          : tok.op === "/"
            ? left.value / right.value
            : left.value % right.value;
      left = { value, meta: mergeMeta(left.meta, right.meta) };
    }
    return left;
  }

  private parsePower(): EvalValue {
    const base = this.parseUnary();
    const tok = this.peek();
    if (tok?.kind === "op" && tok.op === "^") {
      this.consume();
      const exp = this.parsePower();
      return { value: base.value ** exp.value, meta: base.meta };
    }
    return base;
  }

  private parseUnary(): EvalValue {
    const tok = this.peek();
    if (tok?.kind === "op" && (tok.op === "+" || tok.op === "-")) {
      this.consume();
      const inner = this.parseUnary();
      return { value: tok.op === "-" ? -inner.value : inner.value, meta: inner.meta };
    }
    return this.parsePostfix();
  }

  private parsePostfix(): EvalValue {
    let val = this.parsePrimary();
    while (true) {
      const tok = this.peek();
      if (tok?.kind === "op" && tok.op === "%") {
        const next = this.tokens[this.pos + 1];
        const isBinaryModulo =
          next &&
          (next.kind === "num" ||
            next.kind === "ident" ||
            next.kind === "lparen" ||
            (next.kind === "op" && (next.op === "+" || next.op === "-")));
        if (isBinaryModulo) break;
        this.consume();
        val = { value: val.value / 100, meta: EMPTY_META };
        continue;
      }
      break;
    }
    return val;
  }

  private parsePrimary(): EvalValue {
    const tok = this.peek();
    if (!tok) throw new Error("Unexpected end of expression");

    if (tok.kind === "num") {
      this.consume();
      return { value: tok.value, meta: tok.meta };
    }

    if (tok.kind === "lparen") {
      this.consume();
      const inner = this.parseAddSub();
      const close = this.peek();
      if (close?.kind !== "rparen") throw new Error("Missing closing parenthesis");
      this.consume();
      return inner;
    }

    if (tok.kind === "ident") {
      this.consume();
      const next = this.peek();
      if (next?.kind === "lparen") {
        this.consume();
        const args: EvalValue[] = [];
        if (this.peek()?.kind !== "rparen") {
          while (true) {
            args.push(this.parseAddSub());
            if (this.peek()?.kind === "comma") {
              this.consume();
              continue;
            }
            break;
          }
        }
        if (this.peek()?.kind !== "rparen") throw new Error(`Missing ")" in ${tok.name}()`);
        this.consume();
        const fn = FUNCTIONS[tok.name.toLowerCase()];
        if (!fn) throw new Error(`Unknown function "${tok.name}"`);
        const result = fn(...args.map((a) => a.value));
        if (!Number.isFinite(result)) throw new Error(`Invalid result in ${tok.name}()`);
        const meta = args.reduce((acc, a) => mergeMeta(acc, a.meta), EMPTY_META);
        return { value: result, meta };
      }

      const envVal = this.env.get(tok.name);
      if (envVal !== undefined) return envVal;
      const constant = CONSTANTS[tok.name.toLowerCase()];
      if (constant !== undefined) return { value: constant, meta: EMPTY_META };
      throw new Error(`Unknown variable "${tok.name}"`);
    }

    throw new Error("Invalid expression");
  }
}

function formatEvalValue({ value, meta }: EvalValue): string {
  const negative = value < 0;
  const abs = Math.abs(value);
  const rounded = Math.round(abs * 1e10) / 1e10;
  let numStr: string;
  if (meta.prefix && meta.decimals > 0) {
    numStr = rounded.toFixed(meta.decimals);
  } else {
    numStr = String(rounded);
  }
  const [intPart, decPart] = numStr.split(".");
  const formattedInt = meta.useCommas
    ? intPart.replace(/\B(?=(\d{3})+(?!\d))/g, ",")
    : intPart;
  const body = decPart !== undefined ? `${formattedInt}.${decPart}` : formattedInt;
  return `${negative ? "-" : ""}${meta.prefix}${body}`;
}

/**
 * Evaluates a multi-line math block sequentially with variable assignments,
 * emitting output rows only for lines that end with `=>`.
 */
export function evaluateMathProgram(code: string): MathProgramResult {
  const env = new Map<string, EvalValue>();
  const outputs: MathOutputRow[] = [];
  const lines = code.split("\n");

  for (let i = 0; i < lines.length; i += 1) {
    const raw = lines[i].trim();
    if (!raw || raw.startsWith("//")) continue;

    if (raw.startsWith("#")) {
      const headerMatch = /^(#{1,6})\s+(.+?)(?:\s*=>)?$/.exec(raw);
      if (headerMatch) {
        outputs.push({
          lineNumber: i + 1,
          label: headerMatch[2],
          value: "",
          isError: false,
          isHeader: true,
          headerLevel: headerMatch[1].length,
        });
      }
      continue;
    }

    const emitOutput = raw.endsWith("=>");
    const body = (emitOutput ? raw.slice(0, -2) : raw).trim();
    if (!body) continue;

    const assignMatch = /^([a-zA-Z_][a-zA-Z0-9_]*)\s*=\s*(.+)$/.exec(body);
    const label = assignMatch ? assignMatch[1] : body;
    const exprText = assignMatch ? assignMatch[2] : body;

    try {
      const tokens = tokenizeExpression(exprText);
      const val = new ExpressionParser(tokens, env).parse();
      if (assignMatch) {
        env.set(assignMatch[1], val);
      }
      if (emitOutput) {
        outputs.push({
          lineNumber: i + 1,
          label,
          value: formatEvalValue(val),
          isError: false,
          isHeader: false,
        });
      }
    } catch (err: unknown) {
      if (emitOutput) {
        outputs.push({
          lineNumber: i + 1,
          label,
          value: err instanceof Error ? err.message : "Evaluation error",
          isError: true,
          isHeader: false,
        });
      }
    }
  }

  return { outputs };
}
