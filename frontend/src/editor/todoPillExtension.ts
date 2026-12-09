import type { Range } from "@codemirror/state";
import {
  Decoration,
  EditorView,
  ViewPlugin,
  WidgetType,
  type DecorationSet,
  type ViewUpdate,
} from "@codemirror/view";
import { inactiveViewportLines } from "./markdownScan";

export interface TodoProperty {
  key: string;
  value: string;
  /** Absolute document offsets of the whole `[key:: value]` token. */
  from: number;
  to: number;
}

export interface ParsedTodoLine {
  lineNumber: number;
  checked: boolean;
  /** Absolute offsets of the `- [ ]` marker (bullet through closing bracket). */
  markerFrom: number;
  markerTo: number;
  properties: TodoProperty[];
}

export interface TodoToggleEvent {
  lineNumber: number;
  checked: boolean;
  lineText: string;
}

export interface TodoPropertyClickEvent {
  key: string;
  value: string;
  lineNumber: number;
  from: number;
  to: number;
  /** The pill element, so the host can anchor a dropdown to it. */
  element: HTMLElement;
}

export interface TodoPillOptions {
  onToggleTodo?: (event: TodoToggleEvent) => void;
  onTodoPropertyClick?: (event: TodoPropertyClickEvent) => void;
}

const TODO_LINE = /^((?:\s*>\s*)*\s*)([-*+]) \[([ xX])\]/;
const PROPERTY = /\[([A-Za-z][\w-]*):: ?([^\]\n]*)\]/g;

/** Parse a `- [ ]` / `- [x]` line; `lineFrom` is the line's absolute start offset. */
export function parseTodoLine(
  text: string,
  lineNumber = 1,
  lineFrom = 0,
): ParsedTodoLine | null {
  const m = TODO_LINE.exec(text);
  if (!m) return null;
  const properties = [...text.matchAll(PROPERTY)].map((p) => ({
    key: p[1],
    value: p[2].trim(),
    from: lineFrom + p.index,
    to: lineFrom + p.index + p[0].length,
  }));
  return {
    lineNumber,
    checked: m[3] !== " ",
    markerFrom: lineFrom + m[1].length,
    markerTo: lineFrom + m[0].length,
    properties,
  };
}

/** Flip `- [ ]` ↔ `- [x]`; any other line is returned unchanged. */
export function toggleTodoLineText(text: string): string {
  return text.replace(TODO_LINE, (_m, indent: string, bullet: string, mark: string) =>
    `${indent}${bullet} [${mark === " " ? "x" : " "}]`,
  );
}

/** Set `[key:: value]`, replacing the existing property or appending a new one. */
export function updateTodoPropertyInLine(text: string, key: string, value: string): string {
  const token = `[${key}:: ${value}]`;
  let found = false;
  const updated = text.replace(PROPERTY, (m, k: string) => {
    if (k !== key) return m;
    found = true;
    return token;
  });
  return found ? updated : `${text} ${token}`;
}

class CheckboxWidget extends WidgetType {
  constructor(
    private readonly checked: boolean,
    private readonly options: TodoPillOptions,
  ) {
    super();
  }
  eq(other: CheckboxWidget): boolean {
    return this.checked === other.checked;
  }
  toDOM(view: EditorView): HTMLElement {
    const input = document.createElement("input");
    input.type = "checkbox";
    input.className = "cm-bd-todo-checkbox";
    input.checked = this.checked;
    input.addEventListener("mousedown", (e) => e.preventDefault());
    input.addEventListener("click", () => this.toggle(view, input));
    return input;
  }
  private toggle(view: EditorView, input: HTMLElement): void {
    const line = view.state.doc.lineAt(view.posAtDOM(input));
    const parsed = parseTodoLine(line.text, line.number, line.from);
    if (!parsed) return;
    const lineText = toggleTodoLineText(line.text);
    view.dispatch({
      // Only the marker character changes; the rest of the line is untouched.
      changes: { from: parsed.markerTo - 2, to: parsed.markerTo - 1, insert: parsed.checked ? " " : "x" },
      userEvent: "input.todo",
    });
    this.options.onToggleTodo?.({
      lineNumber: line.number,
      checked: !parsed.checked,
      lineText,
    });
  }
  ignoreEvent(): boolean {
    return true;
  }
}

class PillWidget extends WidgetType {
  constructor(
    private readonly property: TodoProperty,
    private readonly options: TodoPillOptions,
  ) {
    super();
  }
  eq(other: PillWidget): boolean {
    return this.property.key === other.property.key && this.property.value === other.property.value;
  }
  toDOM(view: EditorView): HTMLElement {
    const { key, value } = this.property;
    const pill = document.createElement("span");
    pill.className = `cm-bd-todo-pill cm-bd-todo-pill-${key.toLowerCase()}`;
    pill.dataset.propKey = key;
    pill.dataset.propValue = value;
    pill.textContent = key === "category" ? value : `${key}: ${value}`;
    pill.addEventListener("mousedown", (e) => e.preventDefault());
    pill.addEventListener("click", () => {
      const line = view.state.doc.lineAt(view.posAtDOM(pill));
      const current = parseTodoLine(line.text, line.number, line.from)?.properties.find(
        (p) => p.key === key,
      );
      this.options.onTodoPropertyClick?.({
        key,
        value,
        lineNumber: line.number,
        from: current?.from ?? this.property.from,
        to: current?.to ?? this.property.to,
        element: pill,
      });
    });
    return pill;
  }
  ignoreEvent(): boolean {
    return true;
  }
}

function buildDecorations(view: EditorView, options: TodoPillOptions): DecorationSet {
  const out: Range<Decoration>[] = [];
  for (const line of inactiveViewportLines(view)) {
    const todo = parseTodoLine(line.text, line.number, line.from);
    if (!todo) continue;
    out.push(
      Decoration.replace({ widget: new CheckboxWidget(todo.checked, options) }).range(
        todo.markerFrom,
        todo.markerTo,
      ),
    );
    if (todo.checked) {
      out.push(Decoration.line({ class: "cm-bd-todo-done" }).range(line.from));
    }
    for (const property of todo.properties) {
      out.push(
        Decoration.replace({ widget: new PillWidget(property, options) }).range(
          property.from,
          property.to,
        ),
      );
    }
  }
  return Decoration.set(out, true);
}

const todoTheme = EditorView.baseTheme({
  ".cm-bd-todo-checkbox": { margin: "0 6px 0 0", cursor: "pointer", verticalAlign: "middle" },
  ".cm-bd-todo-done": { opacity: "0.6", textDecoration: "line-through" },
  ".cm-bd-todo-pill": {
    display: "inline-block",
    margin: "0 2px",
    padding: "0 8px",
    borderRadius: "10px",
    fontSize: "0.8em",
    cursor: "pointer",
    backgroundColor: "rgba(127, 127, 127, 0.2)",
  },
  ".cm-bd-todo-pill-category": { backgroundColor: "rgba(124, 77, 255, 0.2)" },
  ".cm-bd-todo-pill-due": { backgroundColor: "rgba(255, 152, 0, 0.25)" },
  ".cm-bd-todo-pill-priority": { backgroundColor: "rgba(244, 67, 54, 0.2)" },
});

/** Interactive checkbox + `[key:: value]` pills on inactive todo lines. */
export function todoPillExtension(options: TodoPillOptions = {}) {
  const plugin = ViewPlugin.fromClass(
    class {
      decorations: DecorationSet;
      constructor(view: EditorView) {
        this.decorations = buildDecorations(view, options);
      }
      update(update: ViewUpdate) {
        if (update.docChanged || update.selectionSet || update.viewportChanged) {
          this.decorations = buildDecorations(update.view, options);
        }
      }
    },
    { decorations: (v) => v.decorations },
  );
  return [plugin, todoTheme];
}
