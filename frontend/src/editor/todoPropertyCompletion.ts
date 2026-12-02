import type { Completion, CompletionContext, CompletionResult } from "@codemirror/autocomplete";
import type { EditorView } from "@codemirror/view";

export interface TodoPropertyCompletionOptions {
  getCategories?: () => string[];
  getNow?: () => Date;
}

const TODO_LINE_RE = /^\s*(?:>\s*)?[-*+] \[[ xX]\]/;
const PROPERTY_VALUE_RE = /\[([A-Za-z][\w-]*):: ?([^\]\n]*)$/;
const PROPERTY_START_RE = /(?:^|[^[])\[([A-Za-z][\w-]*)?$/;

function localIsoDate(d: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

function addDays(d: Date, days: number): Date {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() + days);
}

/**
 * Creates a CodeMirror 6 completion source for inline todo `[key:: value]` properties
 * on `- [ ]` / `- [x]` task lines.
 */
export function createTodoPropertyCompletionSource(options: TodoPropertyCompletionOptions = {}) {
  return (context: CompletionContext): CompletionResult | null => {
    const line = context.state.doc.lineAt(context.pos);
    if (!TODO_LINE_RE.test(line.text)) {
      return null;
    }

    const beforeCursor = line.text.slice(0, context.pos - line.from);
    const hasClosingBracket = context.state.doc.sliceString(context.pos, context.pos + 1) === "]";
    const suffix = hasClosingBracket ? "" : "]";
    const now = (options.getNow ?? (() => new Date()))();
    const today = localIsoDate(now);
    const tomorrow = localIsoDate(addDays(now, 1));
    const categories = Array.from(
      new Set((options.getCategories?.() ?? []).map((c) => c.trim()).filter(Boolean)),
    ).sort((a, b) => a.localeCompare(b));

    // 1. Completing property value after `[key:: `
    const valueMatch = PROPERTY_VALUE_RE.exec(beforeCursor);
    if (valueMatch) {
      const key = valueMatch[1].toLowerCase();
      const rawPrefix = valueMatch[2];
      const prefix = rawPrefix.trim().toLowerCase();
      const valueFrom = context.pos - rawPrefix.length;

      if (key === "category") {
        const opts: Completion[] = categories
          .filter((c) => c.toLowerCase().includes(prefix))
          .map((c) => ({
            label: c,
            apply: `${c}${suffix}`,
          }));
        if (opts.length === 0) return null;
        return { from: valueFrom, options: opts, validFor: /^[^\]\n]*$/ };
      }

      if (key === "priority") {
        const opts: Completion[] = ["High", "Medium", "Low"]
          .filter((p) => p.toLowerCase().includes(prefix))
          .map((p) => ({
            label: p,
            apply: `${p}${suffix}`,
          }));
        if (opts.length === 0) return null;
        return { from: valueFrom, options: opts, validFor: /^[^\]\n]*$/ };
      }

      if (key === "due") {
        const nextWeek = localIsoDate(addDays(now, 7));
        const opts: Completion[] = [
          { label: `${today} (Today)`, apply: `${today}${suffix}` },
          { label: `${tomorrow} (Tomorrow)`, apply: `${tomorrow}${suffix}` },
          { label: `${nextWeek} (+7 days)`, apply: `${nextWeek}${suffix}` },
        ].filter((o) => o.label.toLowerCase().includes(prefix));
        if (opts.length === 0) return null;
        return { from: valueFrom, options: opts, validFor: /^[^\]\n]*$/ };
      }

      return null;
    }

    // 2. Completing `[category:: ...]`, `[due:: ...]`, `[priority:: ...]` after `[` (not `[[`)
    const startMatch = PROPERTY_START_RE.exec(beforeCursor);
    if (!startMatch) {
      return null;
    }
    const bracketOffsetInBefore = beforeCursor.lastIndexOf("[");
    if (bracketOffsetInBefore < 0) {
      return null;
    }
    const bracketFrom = line.from + bracketOffsetInBefore;
    const keyQuery = (startMatch[1] ?? "").toLowerCase();
    const opts: Completion[] = [];

    if ("category".startsWith(keyQuery)) {
      for (const cat of categories) {
        opts.push({
          label: `[category:: ${cat}]`,
          apply: `[category:: ${cat}${suffix}`,
        });
      }
      opts.push({
        label: "[category:: ]",
        detail: "Custom category",
        apply: (view: EditorView, _completion: Completion, from: number, to: number) => {
          const insert = `[category:: ${suffix}`;
          const cursorPos = from + "[category:: ".length;
          view.dispatch({
            changes: { from, to, insert },
            selection: { anchor: cursorPos },
          });
        },
      });
    }

    if ("due".startsWith(keyQuery)) {
      opts.push(
        { label: `[due:: ${today}] (Today)`, apply: `[due:: ${today}${suffix}` },
        { label: `[due:: ${tomorrow}] (Tomorrow)`, apply: `[due:: ${tomorrow}${suffix}` },
      );
    }

    if ("priority".startsWith(keyQuery)) {
      opts.push(
        { label: "[priority:: High]", apply: `[priority:: High${suffix}` },
        { label: "[priority:: Medium]", apply: `[priority:: Medium${suffix}` },
        { label: "[priority:: Low]", apply: `[priority:: Low${suffix}` },
      );
    }

    if (opts.length === 0) {
      return null;
    }
    return {
      from: bracketFrom,
      options: opts,
      validFor: /^\[[A-Za-z0-9_-]*$/,
    };
  };
}
