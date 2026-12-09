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

const autoCloseInputFilter = EditorState.transactionFilter.of((tr) => {
  if (!tr.docChanged || !tr.isUserEvent("input.type")) return tr;

  let insertPos = -1;
  let insertedText = "";
  let changeCount = 0;
  tr.changes.iterChanges((fromA, toA, _fromB, _toB, inserted) => {
    changeCount += 1;
    if (fromA === toA) {
      insertPos = fromA;
      insertedText = inserted.toString();
    }
  });
  if (changeCount !== 1 || insertPos < 0) return tr;

  const doc = tr.startState.doc;
  const nextChar = doc.sliceString(insertPos, insertPos + 1);
  const prevChar = insertPos > 0 ? doc.sliceString(insertPos - 1, insertPos) : "";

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

  if (insertedText === " " && prevChar === "*" && nextChar === "*") {
    const prev2 = insertPos > 1 ? doc.sliceString(insertPos - 2, insertPos - 1) : "";
    if (prev2 !== "*") {
      return [
        {
          changes: { from: insertPos, to: insertPos + 1, insert: " " },
          selection: EditorSelection.cursor(insertPos + 1),
          userEvent: "input.type",
        },
      ];
    }
  }

  if (insertedText === "~") {
    const prev2 = insertPos > 1 ? doc.sliceString(insertPos - 2, insertPos - 1) : "";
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

  if (insertedText === "`") {
    const line = doc.lineAt(insertPos);
    const before = line.text.slice(0, insertPos - line.from);
    const after = line.text.slice(insertPos - line.from);
    const fenceMatch = /^(\s*)``$/.exec(before);
    if (!fenceMatch || after.trim() !== "") return tr;
    if (isInsideOpenFence(tr.startState, line.number)) return tr;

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

  return tr;
});

const autoCloseBackspaceKeymap = keymap.of([
  {
    key: "Backspace",
    run: (view) => {
      const sel = view.state.selection.main;
      if (!sel.empty || sel.from === 0) return false;
      const before = view.state.doc.sliceString(sel.from - 1, sel.from);
      const after = view.state.doc.sliceString(sel.from, sel.from + 1);
      if ((before === "[" && after === "]") || (before === "*" && after === "*")) {
        view.dispatch({
          changes: { from: sel.from - 1, to: sel.from + 1, insert: "" },
          selection: EditorSelection.cursor(sel.from - 1),
          userEvent: "delete.backward",
        });
        return true;
      }
      if (
        sel.from >= 2 &&
        view.state.doc.sliceString(sel.from - 2, sel.from) === "~~" &&
        view.state.doc.sliceString(sel.from, sel.from + 2) === "~~"
      ) {
        view.dispatch({
          changes: { from: sel.from - 1, to: sel.from + 2, insert: "" },
          selection: EditorSelection.cursor(sel.from - 1),
          userEvent: "delete.backward",
        });
        return true;
      }
      return false;
    },
  },
]);

/** Auto-closes `[` -> `[]`, `[[` -> `[[]]`, and triple backticks `` ``` `` -> `` ```\n\n``` ``. */
export function autoCloseMarkdownExtension() {
  return [autoCloseInputFilter, autoCloseBackspaceKeymap];
}
