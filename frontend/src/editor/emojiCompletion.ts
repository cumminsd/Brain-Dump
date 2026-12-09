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
  heavy_check_mark: "✔️",
  ballot_box_with_check: "☑️",
  x: "❌",
  warning: "⚠️",
  no_entry: "⛔",
  brain: "🧠",
  bulb: "💡",
  fire: "🔥",
  star: "⭐",
  sparkles: "✨",
  tada: "🎉",
  "100": "💯",
  thumbsup: "👍",
  thumbsdown: "👎",
  ok_hand: "👌",
  wave: "👋",
  muscle: "💪",
  raised_hands: "🙌",
  heart: "❤️",
  eyes: "👀",
  memo: "📝",
  pencil: "✏️",
  calendar: "📅",
  clock: "🕒",
  pushpin: "📌",
  bookmark: "🔖",
  bug: "🐛",
  lock: "🔒",
  unlock: "🔓",
  key: "🔑",
  bell: "🔔",
  books: "📚",
  link: "🔗",
  mag: "🔍",
  question: "❓",
  exclamation: "❗",
  info: "ℹ️",
  hourglass: "⏳",
  clipboard: "📋",
  chart: "📈",
  wrench: "🔧",
  hammer: "🔨",
  gear: "⚙️",
  pray: "🙏",
  clap: "👏",
  smile: "😄",
  laughing: "😆",
  joy: "😂",
  wink: "😉",
  sunglasses: "😎",
  partying_face: "🥳",
  sob: "😭",
  thinking: "🤔",
  tent: "⛺",
  house: "🏠",
  folder: "📁",
  page_facing_up: "📄",
  zap: "⚡",
  sunny: "☀️",
  cloud: "☁️",
  umbrella: "☂️",
  coffee: "☕",
  pizza: "🍕",
  trophy: "🏆",
  medal: "🏅",
  dart: "🎯",
  recycle: "♻️",
  arrow_right: "➡️",
  arrow_left: "⬅️",
  arrow_up: "⬆️",
  arrow_down: "⬇️",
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

export function emojiCompletionExtension(
  extraSources: CompletionSource[] = [],
  config: Partial<NonNullable<Parameters<typeof autocompletion>[0]>> = {},
) {
  return [
    autocompletion({ ...config, override: [emojiCompletionSource, ...extraSources] }),
    autoReplaceClosedShortcode,
  ];
}
