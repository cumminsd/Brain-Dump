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

/** Shiki-backed highlighter. Shiki, its JS regex engine, and each grammar load lazily on demand. */
export function createShikiHighlighterAdapter(theme: BundledTheme = SHIKI_THEME): SyntaxHighlighterPort {
  let highlighter: Promise<HighlighterGeneric<BundledLanguage, BundledTheme>> | undefined;

  const load = () =>
    (highlighter ??= Promise.all([
      import("shiki"),
      import("shiki/engine/javascript"),
    ]).then(([{ createHighlighter }, { createJavaScriptRegexEngine }]) =>
      // The pure-JS engine avoids shipping and initializing the Oniguruma WASM binary.
      createHighlighter({
        themes: [theme],
        langs: [],
        engine: createJavaScriptRegexEngine(),
      }),
    ));

  return {
    async highlightTokens(code, language) {
      const { bundledLanguages } = await import("shiki");
      if (!(language in bundledLanguages)) return [];
      const lang = language as BundledLanguage;
      const shiki = await load();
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
