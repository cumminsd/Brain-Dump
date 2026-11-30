import type { SyntaxToken } from "./highlighter";

const KEYWORDS = new Set(
  (
    "package import export from func function fn def class struct interface enum type const let var " +
    "return if else elif for while do switch case default break continue go defer select chan map " +
    "range new delete try catch finally throw throws async await yield in of is as not and or " +
    "public private protected static final void null nil true false None True False self this " +
    "impl trait use mod pub match where let mut extends implements " +
    "SELECT FROM WHERE JOIN LEFT RIGHT INNER OUTER ON GROUP BY ORDER BY HAVING LIMIT INSERT INTO UPDATE DELETE CREATE TABLE ALTER DROP " +
    "then fi elif done esac local export source echo exit"
  ).split(/\s+/),
);

const HASH_COMMENT_LANGUAGES = new Set([
  "python", "py", "sh", "bash", "shell", "zsh", "yaml", "yml", "ruby", "rb",
  "toml", "perl", "r", "dockerfile", "docker", "makefile", "hcl", "terraform",
  "tf", "nix", "elixir", "ex", "powershell", "ps1", "pwsh", "ini", "conf",
]);

const SLASH_COMMENT = String.raw`\/\/.*$`;
const HASH_COMMENT = String.raw`#.*$`;
const STRING = String.raw`"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|` + "`(?:[^`\\\\]|\\\\.)*`";
const NUMBER = String.raw`\b\d+(?:\.\d+)?\b`;
const WORD = String.raw`[A-Za-z_]\w*`;

function buildTokenPattern(language: string): RegExp {
  const comment = HASH_COMMENT_LANGUAGES.has(language) ? HASH_COMMENT : SLASH_COMMENT;
  return new RegExp(`(${comment})|(${STRING})|(${NUMBER})|(${WORD})`, "g");
}

function tokenizeLine(line: string, pattern: RegExp): SyntaxToken[] {
  const tokens: SyntaxToken[] = [];
  let cursor = 0;
  const push = (content: string, type: string) => {
    if (content) tokens.push({ content, type });
  };

  pattern.lastIndex = 0;
  for (const match of line.matchAll(pattern)) {
    push(line.slice(cursor, match.index), "plain");
    const [text, comment, str, num] = match;
    if (comment) push(text, "comment");
    else if (str) push(text, "string");
    else if (num) push(text, "number");
    else push(text, KEYWORDS.has(text) ? "keyword" : "plain");
    cursor = match.index + text.length;
  }
  push(line.slice(cursor), "plain");
  return tokens;
}

/**
 * Synchronous, dependency-free tokenizer used for the instant first paint
 * (and as the permanent fallback when Shiki cannot highlight a language).
 * Single-line scanning only; multi-line constructs are left to Shiki.
 */
export function tokenizeSourceSync(code: string, language: string): SyntaxToken[][] {
  const pattern = buildTokenPattern(language.toLowerCase());
  return code.split(/\r?\n/).map((line) => tokenizeLine(line, pattern));
}
