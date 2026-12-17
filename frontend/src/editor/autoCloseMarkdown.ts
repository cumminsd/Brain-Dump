import { EditorSelection, EditorState } from "@codemirror/state";
import { keymap } from "@codemirror/view";

function isInsideOpenFence(state: EditorState, lineNumber: number): boolean {
  let open = false;
  for (let n = 1; n < lineNumber; n += 1) {
    if (/^\s*```/.test(state.doc.line(n).text)) {
      open = !open;
    }
  }
  return open;
}

const WRAP_PAIRS: Record<string, [string, string]> = {
  "*": ["*", "*"],
  "_": ["_", "_"],
  "`": ["`", "`"],
  "~": ["~", "~"],
  "=": ["=", "="],
  "[": ["[", "]"],
};

const autoCloseInputFilter = EditorState.transactionFilter.of((tr) => {
  if (!tr.docChanged || !tr.isUserEvent("input.type")) return tr;

  const allChanges: { from: number; to: number; text: string }[] = [];
  tr.changes.iterChanges((fromA, toA, _fromB, _toB, inserted) => {
    allChanges.push({ from: fromA, to: toA, text: inserted.toString() });
  });
  if (allChanges.length === 0) return tr;

  const doc = tr.startState.doc;

  // Selection wrapping (single or multi-select): typing a delimiter over non-empty single-line selections wraps each.
  const firstInserted = allChanges[0].text;
  if (
    firstInserted in WRAP_PAIRS &&
    allChanges.every((c) => c.to > c.from && c.text === firstInserted)
  ) {
    const [open, close] = WRAP_PAIRS[firstInserted];
    const wrapEdits: { from: number; to: number; insert: string }[] = [];
    for (const c of allChanges) {
      const selected = doc.sliceString(c.from, c.to);
      if (!selected || selected.includes("\n")) return tr;
      wrapEdits.push({ from: c.from, to: c.to, insert: `${open}${selected}${close}` });
    }
    const spec = tr.startState.changes(wrapEdits);
    const nextRanges = tr.startState.selection.ranges.map((r) =>
      EditorSelection.range(spec.mapPos(r.from, -1), spec.mapPos(r.to, 1)),
    );
    return [
      {
        changes: spec,
        selection: EditorSelection.create(nextRanges, tr.startState.selection.mainIndex),
        userEvent: "input.type",
      },
    ];
  }

  if (allChanges.length !== 1) return tr;
  const { from: changeFrom, to: changeTo, text: insertedText } = allChanges[0];

  if (changeTo !== changeFrom) return tr;
  const insertPos = changeFrom;
  const nextChar = doc.sliceString(insertPos, insertPos + 1);
  const prevChar = insertPos > 0 ? doc.sliceString(insertPos - 1, insertPos) : "";
  const prev2 = insertPos > 1 ? doc.sliceString(insertPos - 2, insertPos - 1) : "";

  if (insertedText === "[") {
    if (/\w/.test(nextChar)) return tr;
    return [
      {
        changes: { from: insertPos, to: insertPos, insert: "[]" },
        selection: EditorSelection.cursor(insertPos + 1),
        userEvent: "input.type",
      },
    ];
  }

  if (insertedText === "]" && nextChar === "]") {
    return [
      {
        selection: EditorSelection.cursor(insertPos + 1),
        userEvent: "input.type",
      },
    ];
  }

  // Markdown link parentheses: `[label](` -> `[label]()` (excluding wikilinks `[[...]]`)
  if (insertedText === "(" && prevChar === "]") {
    const line = doc.lineAt(insertPos);
    const before = line.text.slice(0, insertPos - line.from);
    if (!before.endsWith("]]") && /\[[^\]\n]+\]$/.test(before) && nextChar !== ")") {
      return [
        {
          changes: { from: insertPos, to: insertPos, insert: "()" },
          selection: EditorSelection.cursor(insertPos + 1),
          userEvent: "input.type",
        },
      ];
    }
  }

  if (insertedText === ")" && nextChar === ")") {
    return [
      {
        selection: EditorSelection.cursor(insertPos + 1),
        userEvent: "input.type",
      },
    ];
  }

  if (insertedText === "*") {
    // Extending *, ** -> ***, or starting a new *...* span
    const line = doc.lineAt(insertPos);
    const before = line.text.slice(0, insertPos - line.from);
    const after = line.text.slice(insertPos - line.from);
    const starsBefore = /\*+$/.exec(before)?.[0].length ?? 0;
    const starsAfter = /^\*+/.exec(after)?.[0].length ?? 0;

    if (starsBefore > 0 && starsBefore === starsAfter && starsBefore < 3) {
      return [
        {
          changes: { from: insertPos, to: insertPos, insert: "**" },
          selection: EditorSelection.cursor(insertPos + 1),
          userEvent: "input.type",
        },
      ];
    }
    if (nextChar === "*") {
      return [
        {
          selection: EditorSelection.cursor(insertPos + 1),
          userEvent: "input.type",
        },
      ];
    }
    if (/\w/.test(nextChar) || starsBefore >= 3) return tr;
    return [
      {
        changes: { from: insertPos, to: insertPos, insert: "**" },
        selection: EditorSelection.cursor(insertPos + 1),
        userEvent: "input.type",
      },
    ];
  }

  if (insertedText === "_") {
    if (nextChar === "_") {
      return [
        {
          selection: EditorSelection.cursor(insertPos + 1),
          userEvent: "input.type",
        },
      ];
    }
    // Avoid auto-closing inside snake_case identifiers
    if ((/\w/.test(prevChar) && prevChar !== "_") || /\w/.test(nextChar)) return tr;
    return [
      {
        changes: { from: insertPos, to: insertPos, insert: "__" },
        selection: EditorSelection.cursor(insertPos + 1),
        userEvent: "input.type",
      },
    ];
  }

  if (insertedText === " " && ((prevChar === "*" && nextChar === "*") || (prevChar === "_" && nextChar === "_"))) {
    if (prev2 !== prevChar) {
      return [
        {
          changes: { from: insertPos, to: insertPos + 1, insert: " " },
          selection: EditorSelection.cursor(insertPos + 1),
          userEvent: "input.type",
        },
      ];
    }
  }

  // Normalize `-[] ` or `[] ` at start of line into `- [ ] `
  if (insertedText === " ") {
    const line = doc.lineAt(insertPos);
    const before = line.text.slice(0, insertPos - line.from);
    const after = line.text.slice(insertPos - line.from);
    const todoTypo = /^(\s*)(?:-?\[\])$/.exec(before);
    if (todoTypo && after === "" && !isInsideOpenFence(tr.startState, line.number)) {
      const replacement = `${todoTypo[1]}- [ ] `;
      return [
        {
          changes: { from: line.from, to: insertPos, insert: replacement },
          selection: EditorSelection.cursor(line.from + replacement.length),
          userEvent: "input.type",
        },
      ];
    }
  }

  if (insertedText === "~") {
    if (prevChar === "~" && prev2 !== "~" && nextChar !== "~") {
      return [
        {
          changes: { from: insertPos, to: insertPos, insert: "~~~" },
          selection: EditorSelection.cursor(insertPos + 1),
          userEvent: "input.type",
        },
      ];
    }
    if (nextChar === "~") {
      return [
        {
          selection: EditorSelection.cursor(insertPos + 1),
          userEvent: "input.type",
        },
      ];
    }
    return tr;
  }

  if (insertedText === "=") {
    if (prevChar === "=" && prev2 !== "=" && nextChar !== "=") {
      return [
        {
          changes: { from: insertPos, to: insertPos, insert: "===" },
          selection: EditorSelection.cursor(insertPos + 1),
          userEvent: "input.type",
        },
      ];
    }
    if (nextChar === "=") {
      return [
        {
          selection: EditorSelection.cursor(insertPos + 1),
          userEvent: "input.type",
        },
      ];
    }
    return tr;
  }

  if (insertedText === "`") {
    const line = doc.lineAt(insertPos);
    const before = line.text.slice(0, insertPos - line.from);
    const after = line.text.slice(insertPos - line.from);
    const fenceMatch = /^(\s*)``$/.exec(before);
    if (fenceMatch && after.trim() === "" && !isInsideOpenFence(tr.startState, line.number)) {
      const indent = fenceMatch[1];
      const insert = `\`\n${indent}\n${indent}\`\`\``;
      return [
        {
          changes: { from: insertPos, to: insertPos, insert },
          selection: EditorSelection.cursor(insertPos + 1),
          userEvent: "input.type",
        },
      ];
    }
    if (nextChar === "`") {
      return [
        {
          selection: EditorSelection.cursor(insertPos + 1),
          userEvent: "input.type",
        },
      ];
    }
    if (!/\w/.test(nextChar) && !isInsideOpenFence(tr.startState, line.number)) {
      return [
        {
          changes: { from: insertPos, to: insertPos, insert: "``" },
          selection: EditorSelection.cursor(insertPos + 1),
          userEvent: "input.type",
        },
      ];
    }
    return tr;
  }

  return tr;
});

const autoCloseBackspaceKeymap = keymap.of([
  {
    key: "Tab",
    run: (view) => {
      const sel = view.state.selection.main;
      if (!sel.empty) return false;
      const nextTwo = view.state.doc.sliceString(sel.head, sel.head + 2);
      if (nextTwo === "]]") {
        view.dispatch({
          selection: EditorSelection.cursor(sel.head + 2),
          scrollIntoView: true,
        });
        return true;
      }
      return false;
    },
  },
  {
    key: "Backspace",
    run: (view) => {
      const sel = view.state.selection.main;
      if (!sel.empty || sel.from === 0) return false;
      const before = view.state.doc.sliceString(sel.from - 1, sel.from);
      const after = view.state.doc.sliceString(sel.from, sel.from + 1);
      if (
        (before === "[" && after === "]") ||
        (before === "(" && after === ")") ||
        (before === "*" && after === "*") ||
        (before === "_" && after === "_") ||
        (before === "`" && after === "`")
      ) {
        view.dispatch({
          changes: { from: sel.from - 1, to: sel.from + 1, insert: "" },
          selection: EditorSelection.cursor(sel.from - 1),
          userEvent: "delete.backward",
        });
        return true;
      }
      if (sel.from >= 2) {
        const pairBefore = view.state.doc.sliceString(sel.from - 2, sel.from);
        const pairAfter = view.state.doc.sliceString(sel.from, sel.from + 2);
        if ((pairBefore === "~~" && pairAfter === "~~") || (pairBefore === "==" && pairAfter === "==")) {
          view.dispatch({
            changes: { from: sel.from - 1, to: sel.from + 2, insert: "" },
            selection: EditorSelection.cursor(sel.from - 1),
            userEvent: "delete.backward",
          });
          return true;
        }
      }
      return false;
    },
  },
]);

/** Auto-closes Markdown delimiters (`*`, `_`, `` ` ``, `~~`, `==`, `[`, `()`, ```), wraps selections, and normalizes `-[] ` todos. */
export function autoCloseMarkdownExtension() {
  return [autoCloseInputFilter, autoCloseBackspaceKeymap];
}
