import type { BundledLanguage, BundledTheme, HighlighterGeneric } from "shiki";

export interface SyntaxToken {
  content: string;
  /** "keyword" | "string" | "comment" | "number" | "plain" for sync tokens, "shiki" for Shiki output. */
  type: string;
  color?: string;
}

/** Port for an asynchronous (lazy) syntax highlighter. */
export interface SyntaxHighlighterPort {
  /** Resolves to one token array per line; an empty result means "language not supported". */
  highlightTokens(code: string, language: string): Promise<SyntaxToken[][]>;
}

const SHIKI_THEME: BundledTheme = "dark-plus";

type ShikiHighlighter = HighlighterGeneric<BundledLanguage, BundledTheme>;

const loadShiki = async (theme: BundledTheme): Promise<ShikiHighlighter> => {
  const [{ createHighlighter }, { createJavaScriptRegexEngine }] = await Promise.all([
    import("shiki"),
    import("shiki/engine/javascript"),
  ]);
  // The pure-JS engine avoids shipping and initializing the Oniguruma WASM binary.
  return createHighlighter({ themes: [theme], langs: [], engine: createJavaScriptRegexEngine() });
};

const LANGUAGE_ALIASES: Record<string, string> = {
  golang: "go",
  shell: "bash",
  zsh: "bash",
  sh: "bash",
  docker: "dockerfile",
  yml: "yaml",
  py: "python",
  ts: "typescript",
  js: "javascript",
  rs: "rust",
  rb: "ruby",
  cs: "csharp",
  kt: "kotlin",
  ps1: "powershell",
  pwsh: "powershell",
  tf: "hcl",
  terraform: "hcl",
  md: "markdown",
  protobuf: "proto",
};

export function normalizeShikiLanguage(language: string): string {
  const lower = language.trim().toLowerCase();
  return LANGUAGE_ALIASES[lower] ?? lower;
}

/** Shiki-backed highlighter. Shiki, its JS regex engine, and each grammar load lazily on demand. */
export function createShikiHighlighterAdapter(
  theme: BundledTheme = SHIKI_THEME,
  load: (theme: BundledTheme) => Promise<ShikiHighlighter> = loadShiki,
): SyntaxHighlighterPort {
  let highlighter: Promise<ShikiHighlighter> | undefined;

  const ensureHighlighter = () => {
    if (!highlighter) {
      const loading = load(theme);
      // A failed import must not poison the session: let the next call retry.
      loading.catch(() => {
        if (highlighter === loading) highlighter = undefined;
      });
      highlighter = loading;
    }
    return highlighter;
  };

  return {
    async highlightTokens(code, language) {
      const normalized = normalizeShikiLanguage(language);
      const { bundledLanguages } = await import("shiki");
      if (!(normalized in bundledLanguages)) return [];
      const lang = normalized as BundledLanguage;
      const shiki = await ensureHighlighter();
      await shiki.loadLanguage(lang);
      return shiki.codeToTokensBase(code, { lang, theme }).map((line) =>
        line.map((t) => ({ content: t.content, color: t.color, type: "shiki" })),
      );
    },
  };
}

const sharedHighlighters = new Map<BundledTheme, SyntaxHighlighterPort>();

/** Lazily created process-wide default so every block shares one Shiki instance per theme. */
export function getDefaultHighlighter(theme: BundledTheme = SHIKI_THEME): SyntaxHighlighterPort {
  let cached = sharedHighlighters.get(theme);
  if (!cached) {
    cached = createShikiHighlighterAdapter(theme);
    sharedHighlighters.set(theme, cached);
  }
  return cached;
}
