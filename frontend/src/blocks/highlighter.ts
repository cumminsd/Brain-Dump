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

const SHIKI_THEME: BundledTheme = "github-dark";

type ShikiHighlighter = HighlighterGeneric<BundledLanguage, BundledTheme>;

const loadShiki = async (theme: BundledTheme): Promise<ShikiHighlighter> => {
  const [{ createHighlighter }, { createJavaScriptRegexEngine }] = await Promise.all([
    import("shiki"),
    import("shiki/engine/javascript"),
  ]);
  // The pure-JS engine avoids shipping and initializing the Oniguruma WASM binary.
  return createHighlighter({ themes: [theme], langs: [], engine: createJavaScriptRegexEngine() });
};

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
      const { bundledLanguages } = await import("shiki");
      if (!(language in bundledLanguages)) return [];
      const lang = language as BundledLanguage;
      const shiki = await ensureHighlighter();
      await shiki.loadLanguage(lang);
      return shiki.codeToTokensBase(code, { lang, theme }).map((line) =>
        line.map((t) => ({ content: t.content, color: t.color, type: "shiki" })),
      );
    },
  };
}

let sharedHighlighter: SyntaxHighlighterPort | undefined;

/** Lazily created process-wide default so every block shares one Shiki instance. */
export function getDefaultHighlighter(): SyntaxHighlighterPort {
  sharedHighlighter ??= createShikiHighlighterAdapter();
  return sharedHighlighter;
}
