import { Annotation, EditorState, type ChangeSpec, type Text } from "@codemirror/state";

export const skipOrderedListRenumber = Annotation.define<boolean>();

const ORDERED_LIST_ITEM = /^(\s*)(\d+)\.(\s+)/;
const UNORDERED_LIST_ITEM = /^(\s*)[-*+]\s+/;
const FENCE_LINE = /^\s{0,3}(`{3,}|~{3,})/;

function indentLevel(leading: string): number {
  let spaces = 0;
  let tabs = 0;
  for (const ch of leading) {
    if (ch === "\t") tabs += 1;
    else if (ch === " ") spaces += 1;
  }
  return tabs + Math.floor(spaces / 2);
}

/**
 * Computes minimal CodeMirror ChangeSpecs to keep ordered list numbers sequential
 * across top-level and nested sub-lists, skipping fenced code blocks.
 */
export function computeOrderedListRenumberChanges(doc: Text): ChangeSpec[] {
  const changes: ChangeSpec[] = [];
  const stack: Array<{ level: number; nextNum: number }> = [];
  let inFence = false;
  let fenceChar = "";
  let fenceLen = 0;

  for (let n = 1; n <= doc.lines; n += 1) {
    const line = doc.line(n);
    const text = line.text;

    const fenceOpen = FENCE_LINE.exec(text);
    if (fenceOpen) {
      if (!inFence) {
        inFence = true;
        fenceChar = fenceOpen[1][0];
        fenceLen = fenceOpen[1].length;
        stack.length = 0;
        continue;
      }
      const trimmed = text.trim();
      if (trimmed[0] === fenceChar && trimmed.length >= fenceLen && /^[`~]+$/.test(trimmed)) {
        inFence = false;
      }
      continue;
    }
    if (inFence) continue;

    const ol = ORDERED_LIST_ITEM.exec(text);
    if (ol) {
      const level = indentLevel(ol[1]);
      while (stack.length > 0 && stack[stack.length - 1].level > level) {
        stack.pop();
      }
      let expected = 1;
      if (stack.length > 0 && stack[stack.length - 1].level === level) {
        expected = stack[stack.length - 1].nextNum;
        stack[stack.length - 1].nextNum += 1;
      } else {
        stack.push({ level, nextNum: 2 });
      }
      const expectedStr = String(expected);
      if (ol[2] !== expectedStr) {
        const numFrom = line.from + ol[1].length;
        changes.push({ from: numFrom, to: numFrom + ol[2].length, insert: expectedStr });
      }
      continue;
    }

    const ul = UNORDERED_LIST_ITEM.exec(text);
    if (ul) {
      const level = indentLevel(ul[1]);
      while (stack.length > 0 && stack[stack.length - 1].level >= level) {
        stack.pop();
      }
      continue;
    }

    stack.length = 0;
  }

  return changes;
}

/** Automatically renumbers ordered lists and sub-lists on user edits, indents, and deletions. */
export function orderedListRenumberExtension() {
  return EditorState.transactionFilter.of((tr) => {
    if (
      !tr.docChanged ||
      tr.annotation(skipOrderedListRenumber) ||
      tr.isUserEvent("undo") ||
      tr.isUserEvent("redo")
    ) {
      return tr;
    }
    const renumberChanges = computeOrderedListRenumberChanges(tr.state.doc);
    if (renumberChanges.length === 0) return tr;
    const extra = tr.state.changes(renumberChanges);
    const combined = tr.changes.compose(extra);
    const selection = tr.selection
      ? tr.selection.map(extra, 1)
      : tr.startState.selection.map(combined, 1);
    return {
      changes: combined,
      selection,
      scrollIntoView: tr.scrollIntoView,
    };
  });
}
