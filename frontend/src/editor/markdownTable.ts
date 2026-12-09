import {
  EditorSelection,
  EditorState,
  Prec,
  RangeSetBuilder,
  StateField,
  type Range,
  type Text,
} from "@codemirror/state";
import {
  Decoration,
  EditorView,
  GutterMarker,
  WidgetType,
  gutterLineClass,
  keymap,
  type DecorationSet,
} from "@codemirror/view";
import { evaluateTableFormulas } from "./tableFormulas";

type ColumnAlign = "left" | "center" | "right" | undefined;

interface ParsedTable {
  from: number;
  to: number;
  headers: string[];
  alignments: ColumnAlign[];
  rows: string[][];
}

const DELIMITER_ROW = /^\s*\|?\s*:?-{3,}:?\s*(?:\|\s*:?-{3,}:?\s*)*\|?\s*$/;

function splitTableRow(line: string): string[] {
  let trimmed = line.trim();
  if (trimmed.startsWith("|")) trimmed = trimmed.slice(1);
  if (trimmed.endsWith("|") && !trimmed.endsWith("\\|")) trimmed = trimmed.slice(0, -1);

  const cells: string[] = [];
  let current = "";
  for (let i = 0; i < trimmed.length; i += 1) {
    if (trimmed[i] === "\\" && trimmed[i + 1] === "|") {
      current += "|";
      i += 1;
      continue;
    }
    if (trimmed[i] === "|") {
      cells.push(current.trim());
      current = "";
      continue;
    }
    current += trimmed[i];
  }
  cells.push(current.trim());
  return cells;
}

function parseAlignments(delimiterLine: string): ColumnAlign[] {
  return splitTableRow(delimiterLine).map((cell) => {
    const t = cell.trim();
    const left = t.startsWith(":");
    const right = t.endsWith(":");
    if (left && right) return "center";
    if (right) return "right";
    if (left) return "left";
    return undefined;
  });
}

function scanMarkdownTables(doc: Text): ParsedTable[] {
  const tables: ParsedTable[] = [];
  let inFence = false;
  let fenceChar = "";
  let fenceLen = 0;

  let n = 1;
  while (n <= doc.lines) {
    const line = doc.line(n);
    const fenceOpen = /^\s{0,3}(`{3,}|~{3,})/.exec(line.text);
    if (fenceOpen) {
      if (!inFence) {
        inFence = true;
        fenceChar = fenceOpen[1][0];
        fenceLen = fenceOpen[1].length;
      } else {
        const t = line.text.trim();
        if (t[0] === fenceChar && t.length >= fenceLen && /^[`~]+$/.test(t)) {
          inFence = false;
        }
      }
      n += 1;
      continue;
    }
    if (inFence || n + 1 > doc.lines || !line.text.includes("|")) {
      n += 1;
      continue;
    }

    const nextLine = doc.line(n + 1);
    if (!DELIMITER_ROW.test(nextLine.text)) {
      n += 1;
      continue;
    }

    const headers = splitTableRow(line.text);
    const alignments = parseAlignments(nextLine.text);
    if (headers.length === 0 || headers.length !== alignments.length) {
      n += 1;
      continue;
    }

    const rows: string[][] = [];
    let endLine = nextLine;
    let k = n + 2;
    while (k <= doc.lines) {
      const bodyLine = doc.line(k);
      if (!bodyLine.text.includes("|") || bodyLine.text.trim() === "") break;
      rows.push(splitTableRow(bodyLine.text));
      endLine = bodyLine;
      k += 1;
    }

    tables.push({
      from: line.from,
      to: endLine.to,
      headers,
      alignments,
      rows,
    });
    n = k;
  }

  return tables;
}

class TableWidget extends WidgetType {
  constructor(private readonly table: ParsedTable) {
    super();
  }

  eq(other: TableWidget): boolean {
    return (
      this.table.from === other.table.from &&
      this.table.to === other.table.to &&
      this.table.headers.length === other.table.headers.length &&
      this.table.rows.length === other.table.rows.length &&
      this.table.headers.every((h, i) => h === other.table.headers[i]) &&
      this.table.rows.every((r, ri) => r.every((c, ci) => c === other.table.rows[ri][ci]))
    );
  }

  toDOM(): HTMLElement {
    const wrapper = document.createElement("div");
    wrapper.className = "cm-bd-table-wrap";

    const tableEl = document.createElement("table");
    tableEl.className = "cm-bd-table";

    const thead = document.createElement("thead");
    const headRow = document.createElement("tr");
    this.table.headers.forEach((cell, idx) => {
      const th = document.createElement("th");
      th.textContent = cell;
      const align = this.table.alignments[idx];
      if (align) th.style.textAlign = align;
      headRow.appendChild(th);
    });
    thead.appendChild(headRow);
    tableEl.appendChild(thead);

    if (this.table.rows.length > 0) {
      const evaluatedRows = evaluateTableFormulas(this.table.rows, this.table.headers.length);
      const tbody = document.createElement("tbody");
      for (const row of evaluatedRows) {
        const tr = document.createElement("tr");
        this.table.headers.forEach((_, idx) => {
          const td = document.createElement("td");
          const cell = row[idx] ?? { text: "" };
          td.textContent = cell.text;
          if (cell.formula) {
            td.className = "cm-bd-table-formula";
            td.title = `= ${cell.formula}`;
          }
          const align = this.table.alignments[idx];
          if (align) td.style.textAlign = align;
          tr.appendChild(td);
        });
        tbody.appendChild(tr);
      }
      tableEl.appendChild(tbody);
    }

    wrapper.appendChild(tableEl);
    return wrapper;
  }

  get estimatedHeight(): number {
    return (this.table.rows.length + 1) * 32 + 12;
  }

  ignoreEvent(): boolean {
    return false;
  }
}

function padTableCell(text: string, width: number, align: ColumnAlign): string {
  if (text.length >= width) return text;
  if (align === "right") return text.padStart(width, " ");
  if (align === "center") {
    const total = width - text.length;
    const left = Math.floor(total / 2);
    return " ".repeat(left) + text + " ".repeat(total - left);
  }
  return text.padEnd(width, " ");
}

function formatDelimiterCell(width: number, align: ColumnAlign): string {
  if (align === "center") return `:${"-".repeat(Math.max(1, width - 2))}:`;
  if (align === "right") return `${"-".repeat(Math.max(2, width - 1))}:`;
  if (align === "left") return `:${"-".repeat(Math.max(2, width - 1))}`;
  return "-".repeat(Math.max(3, width));
}

/**
 * Formats a Markdown table so every column is padded to uniform width and
 * vertical `|` bars align across header, delimiter, and body rows.
 */
export function formatMarkdownTable(lines: string[]): string[] {
  if (lines.length < 2) return lines;
  const parsedRows = lines.map(splitTableRow);
  const alignments = parseAlignments(lines[1]);
  const colCount = Math.max(alignments.length, ...parsedRows.map((r) => r.length));
  const widths = new Array<number>(colCount).fill(3);

  for (let r = 0; r < parsedRows.length; r += 1) {
    if (r === 1) continue;
    for (let c = 0; c < colCount; c += 1) {
      const len = (parsedRows[r][c] ?? "").length;
      if (len > widths[c]) widths[c] = len;
    }
  }

  return lines.map((_, r) => {
    if (r === 1) {
      const sep = widths.map((w, c) => formatDelimiterCell(w, alignments[c])).join(" | ");
      return `| ${sep} |`;
    }
    const row = parsedRows[r];
    const cells = widths.map((w, c) => padTableCell(row[c] ?? "", w, alignments[c])).join(" | ");
    return `| ${cells} |`;
  });
}

/** Builds an aligned Markdown table skeleton with the given row and column counts. */
export function buildMarkdownTableSkeleton(rows: number, cols: number): string {
  const safeRows = Math.max(2, Math.min(50, Math.floor(rows)));
  const safeCols = Math.max(1, Math.min(20, Math.floor(cols)));
  const header = `| ${Array.from({ length: safeCols }, (_, c) => `Col ${c + 1}`).join(" | ")} |`;
  const sep = `| ${Array.from({ length: safeCols }, () => "---").join(" | ")} |`;
  const emptyRow = `| ${Array.from({ length: safeCols }, () => "").join(" | ")} |`;
  const body = Array.from({ length: safeRows - 1 }, () => emptyRow);
  return formatMarkdownTable([header, sep, ...body]).join("\n");
}

/** Formats all Markdown tables in a document string while leaving fenced code blocks untouched. */
export function formatAllMarkdownTables(markdown: string): string {
  if (!markdown.includes("|")) return markdown;
  const lines = markdown.split("\n");
  let inFence = false;
  let fenceChar = "";
  let fenceLen = 0;
  let changed = false;
  const out = [...lines];

  let i = 0;
  while (i < lines.length) {
    const fenceOpen = /^\s{0,3}(`{3,}|~{3,})/.exec(lines[i]);
    if (fenceOpen) {
      if (!inFence) {
        inFence = true;
        fenceChar = fenceOpen[1][0];
        fenceLen = fenceOpen[1].length;
      } else {
        const t = lines[i].trim();
        if (t[0] === fenceChar && t.length >= fenceLen && /^[`~]+$/.test(t)) {
          inFence = false;
        }
      }
      i += 1;
      continue;
    }
    if (
      inFence ||
      i + 1 >= lines.length ||
      !lines[i].includes("|") ||
      !DELIMITER_ROW.test(lines[i + 1])
    ) {
      i += 1;
      continue;
    }
    const headers = splitTableRow(lines[i]);
    const alignments = parseAlignments(lines[i + 1]);
    if (headers.length === 0 || headers.length !== alignments.length) {
      i += 1;
      continue;
    }
    let end = i + 2;
    while (end < lines.length && lines[end].includes("|") && lines[end].trim() !== "") {
      end += 1;
    }
    const formatted = formatMarkdownTable(lines.slice(i, end));
    for (let k = 0; k < formatted.length; k += 1) {
      if (out[i + k] !== formatted[k]) {
        out[i + k] = formatted[k];
        changed = true;
      }
    }
    i = end;
  }

  return changed ? out.join("\n") : markdown;
}

function isTableActive(state: EditorState, table: ParsedTable): boolean {
  return state.selection.ranges.some((r) => r.from <= table.to && r.to >= table.from);
}

function activeTableMask(state: EditorState, tables: ParsedTable[]): string {
  let mask = "";
  for (let i = 0; i < tables.length; i += 1) {
    mask += isTableActive(state, tables[i]) ? "1" : "0";
  }
  return mask;
}

const hiddenRange = Decoration.replace({});

function buildTableDecorations(state: EditorState, tables: ParsedTable[]): DecorationSet {
  const out: Range<Decoration>[] = [];
  for (const table of tables) {
    const startLine = state.doc.lineAt(table.from).number;
    const endLine = state.doc.lineAt(table.to).number;
    if (isTableActive(state, table)) {
      for (let n = startLine; n <= endLine; n += 1) {
        out.push(Decoration.line({ class: "cm-bd-table-editing" }).range(state.doc.line(n).from));
      }
      continue;
    }
    const firstLine = state.doc.line(startLine);
    out.push(Decoration.line({ class: "cm-bd-table-widget-host" }).range(firstLine.from));
    if (firstLine.text.length > 0) {
      out.push(hiddenRange.range(firstLine.from, firstLine.to));
    }
    out.push(
      Decoration.widget({ widget: new TableWidget(table), side: 1 }).range(firstLine.to),
    );
    for (let n = startLine + 1; n <= endLine; n += 1) {
      out.push(Decoration.line({ class: "cm-bd-table-hidden" }).range(state.doc.line(n).from));
    }
  }
  return Decoration.set(out, true);
}

const markdownTablesCacheField = StateField.define<ParsedTable[]>({
  create(state) {
    return scanMarkdownTables(state.doc);
  },
  update(tables, tr) {
    return tr.docChanged ? scanMarkdownTables(tr.state.doc) : tables;
  },
});

export const markdownTableDecorationsField = StateField.define<DecorationSet>({
  create(state) {
    return buildTableDecorations(state, state.field(markdownTablesCacheField));
  },
  update(deco, tr) {
    const tables = tr.state.field(markdownTablesCacheField);
    if (!tr.docChanged) {
      if (!tr.selection) return deco;
      if (activeTableMask(tr.startState, tables) === activeTableMask(tr.state, tables)) {
        return deco;
      }
    }
    return buildTableDecorations(tr.state, tables);
  },
  provide: (f) => EditorView.decorations.from(f),
});

function findTableAtCursor(state: EditorState, pos: number): {
  table: ParsedTable;
  startLine: number;
  endLine: number;
  rowIdx: number;
  colIdx: number;
} | null {
  const tables = state.field(markdownTablesCacheField, false);
  if (!tables) return null;
  const table = tables.find((t) => pos >= t.from && pos <= t.to);
  if (!table) return null;
  const startLine = state.doc.lineAt(table.from).number;
  const endLine = state.doc.lineAt(table.to).number;
  const curLine = state.doc.lineAt(pos);
  const rowIdx = curLine.number - startLine;
  const before = curLine.text.slice(0, pos - curLine.from);
  let pipes = 0;
  for (let i = 0; i < before.length; i += 1) {
    if (before[i] === "\\" && before[i + 1] === "|") {
      i += 1;
      continue;
    }
    if (before[i] === "|") pipes += 1;
  }
  const colIdx = Math.max(0, Math.min(table.headers.length - 1, pipes - 1));
  return { table, startLine, endLine, rowIdx, colIdx };
}

function cellCursorOffset(formattedLine: string, colIdx: number): number {
  let pipes = 0;
  for (let i = 0; i < formattedLine.length; i += 1) {
    if (formattedLine[i] === "|") {
      if (pipes === colIdx) {
        const start = formattedLine[i + 1] === " " ? i + 2 : i + 1;
        return start;
      }
      pipes += 1;
    }
  }
  return 0;
}

function handleTableStep(view: EditorView, delta: 1 | -1): boolean {
  const sel = view.state.selection.main;
  if (!sel.empty) return false;
  const hit = findTableAtCursor(view.state, sel.head);
  if (!hit) return false;

  const rawLines: string[] = [];
  for (let n = hit.startLine; n <= hit.endLine; n += 1) {
    rawLines.push(view.state.doc.line(n).text);
  }
  const formatted = formatMarkdownTable(rawLines);
  const colCount = hit.table.headers.length;

  let nextRow = hit.rowIdx;
  let nextCol = hit.colIdx + delta;
  if (nextCol >= colCount) {
    nextCol = 0;
    nextRow = hit.rowIdx === 0 ? 2 : hit.rowIdx + 1;
  } else if (nextCol < 0) {
    nextCol = colCount - 1;
    nextRow = hit.rowIdx === 2 ? 0 : Math.max(0, hit.rowIdx - 1);
  }
  if (nextRow === 1) {
    nextRow = delta > 0 ? 2 : 0;
  }

  if (nextRow >= formatted.length) {
    const emptyCells = splitTableRow(formatted[0]).map((_, c) => {
      const colWidth = splitTableRow(formatted[1])[c]?.length ?? 3;
      return " ".repeat(Math.max(3, colWidth));
    });
    formatted.push(`| ${emptyCells.join(" | ")} |`);
    nextRow = formatted.length - 1;
    nextCol = 0;
  }

  const lineStartOffset = formatted
    .slice(0, nextRow)
    .reduce((acc, l) => acc + l.length + 1, 0);
  const cursorInLine = cellCursorOffset(formatted[nextRow], nextCol);
  const newText = formatted.join("\n");
  view.dispatch({
    changes: { from: hit.table.from, to: hit.table.to, insert: newText },
    selection: EditorSelection.cursor(hit.table.from + lineStartOffset + cursorInLine),
  });
  return true;
}

function handleTableEnter(view: EditorView): boolean {
  const sel = view.state.selection.main;
  if (!sel.empty) return false;
  const hit = findTableAtCursor(view.state, sel.head);
  if (!hit) return false;

  const rawLines: string[] = [];
  for (let n = hit.startLine; n <= hit.endLine; n += 1) {
    rawLines.push(view.state.doc.line(n).text);
  }
  const formatted = formatMarkdownTable(rawLines);
  const emptyCells = splitTableRow(formatted[0]).map((_, c) => {
    const colWidth = splitTableRow(formatted[1])[c]?.length ?? 3;
    return " ".repeat(Math.max(3, colWidth));
  });
  const emptyRow = `| ${emptyCells.join(" | ")} |`;
  const insertAtRow = hit.rowIdx === 0 ? 2 : hit.rowIdx + 1;
  formatted.splice(insertAtRow, 0, emptyRow);

  const lineStartOffset = formatted
    .slice(0, insertAtRow)
    .reduce((acc, l) => acc + l.length + 1, 0);
  const cursorInLine = cellCursorOffset(formatted[insertAtRow], 0);
  view.dispatch({
    changes: { from: hit.table.from, to: hit.table.to, insert: formatted.join("\n") },
    selection: EditorSelection.cursor(hit.table.from + lineStartOffset + cursorInLine),
  });
  return true;
}

function cellContentStart(line: string, colIdx: number): number {
  let pipes = 0;
  for (let i = 0; i < line.length; i += 1) {
    if (line[i] === "\\" && line[i + 1] === "|") {
      i += 1;
      continue;
    }
    if (line[i] === "|") {
      if (pipes === colIdx) {
        let j = i + 1;
        while (j < line.length && line[j] === " ") j += 1;
        return j;
      }
      pipes += 1;
    }
  }
  return 0;
}

const tableEnterFormatFilter = EditorState.transactionFilter.of((tr) => {
  if (tr.docChanged || !tr.selection || tr.isUserEvent("undo") || tr.isUserEvent("redo")) {
    return tr;
  }
  const tables = tr.startState.field(markdownTablesCacheField, false);
  if (!tables || tables.length === 0) return tr;
  const oldHead = tr.startState.selection.main.head;
  const newSel = tr.selection.main;
  const table = tables.find(
    (t) => newSel.head >= t.from && newSel.head <= t.to && !(oldHead >= t.from && oldHead <= t.to),
  );
  if (!table) return tr;

  const isKeySelect = tr.isUserEvent("select") && !tr.isUserEvent("select.pointer");
  const enteredFromAbove = isKeySelect && oldHead < table.from;
  const enteredFromBelow = isKeySelect && oldHead > table.to;

  const startLine = tr.startState.doc.lineAt(table.from).number;
  const endLine = tr.startState.doc.lineAt(table.to).number;
  const rawLines: string[] = [];
  for (let n = startLine; n <= endLine; n += 1) {
    rawLines.push(tr.startState.doc.line(n).text);
  }
  const formatted = formatMarkdownTable(rawLines);
  const newText = formatted.join("\n");
  const changed = newText !== rawLines.join("\n");
  if (!changed && !enteredFromAbove && !enteredFromBelow) return tr;

  let mappedCursor = table.from;
  if (enteredFromBelow) {
    const lastLineOffset = formatted
      .slice(0, -1)
      .reduce((acc, l) => acc + l.length + 1, 0);
    mappedCursor = table.from + lastLineOffset;
  } else if (!enteredFromAbove) {
    const hit = findTableAtCursor(tr.startState, newSel.head);
    if (hit) {
      const rawLine = rawLines[hit.rowIdx] ?? "";
      const curLine = tr.startState.doc.lineAt(newSel.head);
      const rawColInLine = newSel.head - curLine.from;
      const rawCellStart = cellContentStart(rawLine, hit.colIdx);
      const inCellOffset = Math.max(0, rawColInLine - rawCellStart);
      const fmtLine = formatted[hit.rowIdx] ?? "";
      const fmtCellStart = cellContentStart(fmtLine, hit.colIdx);
      const lineStartOffset = formatted
        .slice(0, hit.rowIdx)
        .reduce((acc, l) => acc + l.length + 1, 0);
      mappedCursor =
        table.from +
        lineStartOffset +
        Math.min(fmtLine.length, fmtCellStart + inCellOffset);
    }
  }

  if (!changed) {
    return [tr, { selection: EditorSelection.cursor(mappedCursor) }];
  }

  return {
    changes: { from: table.from, to: table.to, insert: newText },
    selection: EditorSelection.cursor(mappedCursor),
    scrollIntoView: tr.scrollIntoView,
  };
});

const tableEditingKeymap = Prec.high(
  keymap.of([
    { key: "Tab", run: (view) => handleTableStep(view, 1) },
    { key: "Shift-Tab", run: (view) => handleTableStep(view, -1) },
    { key: "Enter", run: (view) => handleTableEnter(view) },
  ]),
);

const markdownTableTheme = EditorView.baseTheme({
  ".cm-lineNumbers .cm-gutterElement.cm-bd-gutter-hidden": {
    display: "none",
  },
  ".cm-line.cm-bd-table-hidden": {
    display: "none",
  },
  ".cm-line.cm-bd-table-widget-host": {
    padding: "0",
    margin: "0",
    lineHeight: "normal",
  },
  ".cm-line.cm-bd-table-editing": {
    fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
  },
  ".cm-bd-table-wrap": {
    margin: "6px 0",
    overflowX: "auto",
  },
  ".cm-bd-table": {
    borderCollapse: "collapse",
    width: "auto",
    minWidth: "40%",
    fontSize: "0.95em",
  },
  ".cm-bd-table th, .cm-bd-table td": {
    border: "1px solid var(--bd-border-strong, #3e4451)",
    padding: "5px 10px",
    textAlign: "left",
  },
  ".cm-bd-table th": {
    backgroundColor: "var(--bd-bg-elevated, rgba(127, 127, 127, 0.12))",
    fontWeight: "600",
  },
  ".cm-bd-table td.cm-bd-table-formula": {
    fontWeight: "600",
  },
});

class HiddenTableGutterMarker extends GutterMarker {
  elementClass = "cm-bd-gutter-hidden";
}

const hiddenTableGutterMarker = new HiddenTableGutterMarker();

const tableGutterLineClass = gutterLineClass.compute(["doc", "selection"], (state) => {
  const builder = new RangeSetBuilder<GutterMarker>();
  const tables = state.field(markdownTablesCacheField, false);
  if (!tables) return builder.finish();
  for (const table of tables) {
    if (isTableActive(state, table)) continue;
    const startLine = state.doc.lineAt(table.from).number;
    const endLine = state.doc.lineAt(table.to).number;
    for (let n = startLine + 1; n <= endLine; n += 1) {
      const from = state.doc.line(n).from;
      builder.add(from, from, hiddenTableGutterMarker);
    }
  }
  return builder.finish();
});

/** Renders Markdown pipe tables as HTML tables when the cursor is outside them. */
export function markdownTableExtension() {
  return [
    markdownTablesCacheField,
    markdownTableDecorationsField,
    tableGutterLineClass,
    tableEnterFormatFilter,
    tableEditingKeymap,
    markdownTableTheme,
  ];
}
