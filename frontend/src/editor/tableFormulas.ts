export interface EvaluatedTableCell {
  text: string;
  formula?: string;
}

interface ParsedFormula {
  fn: "sum" | "count" | "avg" | "min" | "max";
  direction: "above" | "left";
}

interface ParsedNumber {
  value: number;
  prefix: string;
  suffix: string;
  useCommas: boolean;
  decimals: number;
}

const FORMULA_RE = /^\$(sum|count|avg|min|max)(?:\((left)\))?$/i;
const NUMBER_RE = /^(-)?([$€£¥])?(\d[\d,]*(?:\.\d+)?|\.\d+)(%)?$/;

function parseFormula(raw: string): ParsedFormula | null {
  const m = FORMULA_RE.exec(raw.trim());
  if (!m) return null;
  return {
    fn: m[1].toLowerCase() as ParsedFormula["fn"],
    direction: m[2] ? "left" : "above",
  };
}

function parseFormattedNumber(raw: string): ParsedNumber | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  const m = NUMBER_RE.exec(trimmed);
  if (!m) return null;
  const [, sign = "", prefix = "", numStr, suffix = ""] = m;
  const normalized = numStr.replace(/,/g, "");
  const parsed = Number(normalized);
  if (!Number.isFinite(parsed)) return null;
  const dotIdx = normalized.indexOf(".");
  const decimals = dotIdx >= 0 ? normalized.length - dotIdx - 1 : 0;
  return {
    value: sign === "-" ? -parsed : parsed,
    prefix,
    suffix,
    useCommas: numStr.includes(","),
    decimals,
  };
}

function formatNumberWithStyle(
  value: number,
  sample: ParsedNumber[],
  allowExtraDecimals = false,
): string {
  const prefix = sample.find((s) => s.prefix)?.prefix ?? "";
  const suffix = sample.find((s) => s.suffix)?.suffix ?? "";
  const useCommas = sample.some((s) => s.useCommas);
  const maxDecimals = sample.reduce((acc, s) => Math.max(acc, s.decimals), 0);

  const negative = value < 0;
  const abs = Math.abs(value);
  let fixed: string;
  if (maxDecimals > 0) {
    fixed = abs.toFixed(maxDecimals);
  } else if (allowExtraDecimals && !Number.isInteger(abs)) {
    fixed = String(Math.round(abs * 100) / 100);
  } else {
    fixed = String(Math.round(abs * 1e10) / 1e10);
  }

  const [intPart, decPart] = fixed.split(".");
  const formattedInt = useCommas
    ? intPart.replace(/\B(?=(\d{3})+(?!\d))/g, ",")
    : intPart;
  const numOut = decPart !== undefined ? `${formattedInt}.${decPart}` : formattedInt;
  return `${negative ? "-" : ""}${prefix}${numOut}${suffix}`;
}

function computeAggregate(
  fn: ParsedFormula["fn"],
  rawCells: string[],
): string {
  if (fn === "count") {
    const count = rawCells.filter((c) => c.trim() !== "").length;
    return String(count);
  }
  const nums = rawCells
    .map(parseFormattedNumber)
    .filter((n): n is ParsedNumber => n !== null);
  if (nums.length === 0) return "0";

  if (fn === "sum") {
    const total = nums.reduce((acc, n) => acc + n.value, 0);
    return formatNumberWithStyle(total, nums);
  }
  if (fn === "avg") {
    const total = nums.reduce((acc, n) => acc + n.value, 0);
    return formatNumberWithStyle(total / nums.length, nums, true);
  }
  if (fn === "min") {
    const minVal = Math.min(...nums.map((n) => n.value));
    return formatNumberWithStyle(minVal, nums);
  }
  const maxVal = Math.max(...nums.map((n) => n.value));
  return formatNumberWithStyle(maxVal, nums);
}

/**
 * Evaluates lightweight Excel-style formulas ($sum, $count, $avg, $min, $max, and
 * horizontal *(left) variants) across table body rows while preserving input formatting.
 */
export function evaluateTableFormulas(
  rows: readonly (readonly string[])[],
  colCount: number,
): EvaluatedTableCell[][] {
  const formulas = rows.map((row) =>
    Array.from({ length: colCount }, (_, c) => parseFormula(row[c] ?? "")),
  );
  const resolved = rows.map((row) =>
    Array.from({ length: colCount }, (_, c) => (row[c] ?? "").trim()),
  );

  // Pass 1: horizontal *(left) formulas
  for (let r = 0; r < rows.length; r += 1) {
    for (let c = 0; c < colCount; c += 1) {
      const f = formulas[r][c];
      if (!f || f.direction !== "left") continue;
      const leftCells = resolved[r].slice(0, c);
      resolved[r][c] = computeAggregate(f.fn, leftCells);
    }
  }

  // Pass 2: vertical column-above formulas
  for (let c = 0; c < colCount; c += 1) {
    for (let r = 0; r < rows.length; r += 1) {
      const f = formulas[r][c];
      if (!f || f.direction !== "above") continue;

      if (f.fn === "sum" && r > 0 && formulas[r - 1][c]?.fn === "sum" && formulas[r - 1][c]?.direction === "above") {
        // Grand total: $sum immediately after another $sum sums all earlier $sum subtotals.
        const subtotalCells: string[] = [];
        for (let k = 0; k < r; k += 1) {
          const kf = formulas[k][c];
          if (kf?.fn === "sum" && kf.direction === "above") {
            subtotalCells.push(resolved[k][c]);
          }
        }
        resolved[r][c] = computeAggregate("sum", subtotalCells);
        continue;
      }

      // Section scope: start right after the previous vertical $sum in this column.
      let startRow = 0;
      for (let k = r - 1; k >= 0; k -= 1) {
        const kf = formulas[k][c];
        if (kf?.fn === "sum" && kf.direction === "above") {
          startRow = k + 1;
          break;
        }
      }

      const targetCells: string[] = [];
      for (let k = startRow; k < r; k += 1) {
        const kf = formulas[k][c];
        if (kf && kf.direction === "above") continue;
        targetCells.push(resolved[k][c]);
      }
      resolved[r][c] = computeAggregate(f.fn, targetCells);
    }
  }

  return resolved.map((row, r) =>
    row.map((text, c) => {
      const raw = (rows[r][c] ?? "").trim();
      return formulas[r][c] ? { text, formula: raw } : { text };
    }),
  );
}
