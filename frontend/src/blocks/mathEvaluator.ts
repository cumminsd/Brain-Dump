import { all, create, isUnit } from "mathjs";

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

const math = create(all);

function flattenNumbers(args: unknown[]): number[] {
  const out: number[] = [];
  for (const arg of args) {
    if (Array.isArray(arg)) {
      out.push(...flattenNumbers(arg));
    } else if (typeof arg === "number" && Number.isFinite(arg)) {
      out.push(arg);
    } else {
      throw new Error("Expected numeric argument");
    }
  }
  return out;
}

function createBaseScope(): Record<string, unknown> {
  return {
    ln: (x: number) => Math.log(x),
    avg: (...args: unknown[]) => {
      const nums = flattenNumbers(args);
      if (nums.length === 0) throw new Error("avg() requires at least 1 argument");
      return nums.reduce((a, b) => a + b, 0) / nums.length;
    },
    sum: (...args: unknown[]) => flattenNumbers(args).reduce((a, b) => a + b, 0),
    count: (...args: unknown[]) => flattenNumbers(args).length,
  };
}

function preprocessExpression(
  expr: string,
  currencyVars: Set<string>,
): { prepared: string; isCurrency: boolean } {
  let isCurrency = /\$\d/.test(expr);
  if (!isCurrency) {
    for (const varName of currencyVars) {
      const idRe = new RegExp(`\\b${varName}\\b`);
      if (idRe.test(expr)) {
        isCurrency = true;
        break;
      }
    }
  }

  // Strip $ and thousands commas from currency literals like $1,200.50 -> 1200.50
  let prepared = expr.replace(/\$(\d[\d,]*(?:\.\d+)?)/g, (_m, num: string) =>
    num.replace(/,/g, ""),
  );

  // Convert percentage literals like 8% or 22.5% -> (8 * 0.01)
  prepared = prepared.replace(
    /(\d+(?:\.\d+)?)%(?=$|[\s+\-*/^),])/g,
    (_m, num: string) => `(${num} * 0.01)`,
  );

  return { prepared, isCurrency };
}

function formatResult(val: unknown, isCurrency: boolean): string {
  if (typeof val === "number") {
    if (!Number.isFinite(val)) return String(val);
    if (isCurrency) {
      const sign = val < 0 ? "-" : "";
      const abs = Math.abs(val);
      return `${sign}$${abs.toLocaleString("en-US", {
        minimumFractionDigits: 2,
        maximumFractionDigits: 2,
      })}`;
    }
    if (Number.isInteger(val)) return String(val);
    return String(Number(val.toPrecision(12)));
  }

  if (isUnit(val)) {
    return val.format({ precision: 10 });
  }

  return math.format(val, { precision: 12 });
}

export function evaluateMathProgram(code: string): MathProgramResult {
  const scope = createBaseScope();
  const currencyVars = new Set<string>();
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
      const { prepared, isCurrency } = preprocessExpression(exprText, currencyVars);
      const val: unknown = math.evaluate(prepared, scope);
      if (assignMatch) {
        scope[assignMatch[1]] = val;
        if (isCurrency && typeof val === "number") {
          currencyVars.add(assignMatch[1]);
        } else {
          currencyVars.delete(assignMatch[1]);
        }
      }
      if (emitOutput) {
        outputs.push({
          lineNumber: i + 1,
          label,
          value: formatResult(val, isCurrency),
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
