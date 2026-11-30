import {
  autocompletion,
  type Completion,
  type CompletionContext,
  type CompletionResult,
  type CompletionSource,
} from "@codemirror/autocomplete";
import { EditorSelection, EditorState } from "@codemirror/state";

export const EMOJI_SHORTCODES: Record<string, string> = {
  rocket: "🚀",
  check: "✅",
  white_check_mark: "✅",
  x: "❌",
  warning: "⚠️",
  brain: "🧠",
  bulb: "💡",
  fire: "🔥",
  star: "⭐",
  sparkles: "✨",
  tada: "🎉",
  thumbsup: "👍",
  thumbsdown: "👎",
  heart: "❤️",
  eyes: "👀",
  memo: "📝",
  calendar: "📅",
  pushpin: "📌",
  bug: "🐛",
  lock: "🔒",
  key: "🔑",
  bell: "🔔",
  books: "📚",
  link: "🔗",
  question: "❓",
  exclamation: "❗",
  hourglass: "⏳",
  clipboard: "📋",
  chart: "📈",
  wrench: "🔧",
  hammer: "🔨",
  gear: "⚙️",
  pray: "🙏",
  clap: "👏",
  smile: "😄",
  thinking: "🤔",
};

const emojiOptions: Completion[] = Object.entries(EMOJI_SHORTCODES).map(([name, emoji]) => ({
  label: `:${name}:`,
  detail: emoji,
  apply: emoji,
  type: "text",
}));

// A shortcode colon must not follow a word character, ':' or '/', so URLs
// (https://, localhost:8080), times (10:30) and `[key::` properties never match.
const OPEN_SHORTCODE = /(^|[^\w:/]):([a-z][\w+-]*)$/i;

/** Completion source for `:shortcode` fragments before the cursor. */
export function emojiCompletionSource(context: CompletionContext): CompletionResult | null {
  const line = context.state.doc.lineAt(context.pos);
  const before = line.text.slice(0, context.pos - line.from);
  const match = OPEN_SHORTCODE.exec(before);
  if (!match) return null;
  const typed = match[2].toLowerCase();
  const from = context.pos - typed.length - 1;
  return {
    from,
    options: emojiOptions.filter((o) => o.label.slice(1, -1).includes(typed)),
    validFor: /^:[\w+-]*$/,
  };
}

/** Typing the closing ":" of a known shortcode swaps it for the emoji. */
const autoReplaceClosedShortcode = EditorState.transactionFilter.of((tr) => {
  if (!tr.docChanged || !tr.isUserEvent("input.type")) return tr;
  let colonAt = -1;
  let changeCount = 0;
  tr.changes.iterChanges((fromA, toA, _fromB, _toB, inserted) => {
    changeCount++;
    if (fromA === toA && inserted.toString() === ":") colonAt = fromA;
  });
  if (changeCount !== 1 || colonAt < 0) return tr;

  const line = tr.startState.doc.lineAt(colonAt);
  const match = OPEN_SHORTCODE.exec(line.text.slice(0, colonAt - line.from));
  const emoji = match ? EMOJI_SHORTCODES[match[2].toLowerCase()] : undefined;
  if (!match || !emoji) return tr;

  const from = colonAt - match[2].length - 1;
  return [
    {
      changes: { from, to: colonAt, insert: emoji },
      selection: EditorSelection.cursor(from + emoji.length),
      userEvent: "input.complete",
    },
  ];
});

export function emojiCompletionExtension(extraSources: CompletionSource[] = []) {
  return [
    autocompletion({ override: [emojiCompletionSource, ...extraSources] }),
    autoReplaceClosedShortcode,
  ];
}
