import { CalloutBlock } from "./CalloutBlock";
import { CsvBlock } from "./CsvBlock";
import { D2Block } from "./D2Block";
import { EmbeddedMarkdownBlock } from "./EmbeddedMarkdownBlock";
import { GraphvizBlock } from "./GraphvizBlock";
import { JsonBlock } from "./JsonBlock";
import { LatexBlock } from "./LatexBlock";
import { MathBlock } from "./MathBlock";
import { MermaidBlock } from "./MermaidBlock";
import { QueryBlock, type QueryDataProvider } from "./QueryBlock";
import { SourceCodeBlock } from "./SourceCodeBlock";
import { TimelineBlock } from "./TimelineBlock";
import { VegaBlock } from "./VegaBlock";
import type { SyntaxHighlighterPort } from "./highlighter";
import type { MermaidAdapter } from "./mermaidAdapter";
import type { CodeBlockRenderer, CodeBlockRendererProps } from "./types";

/** Reduces a fence info string ("```JSON title=x") to its bare lower-case language. */
export function normalizeLanguage(info: string): string {
  const [language = ""] = info.trim().replace(/^`+/, "").trim().split(/\s+/);
  return language.toLowerCase();
}

/** Maps fenced-block languages to renderers; unknown languages use the fallback renderer. */
export class CodeBlockRegistry {
  private readonly renderers = new Map<string, CodeBlockRenderer>();

  constructor(private readonly fallback: CodeBlockRenderer) {}

  /** Registers a renderer and returns a function that removes it again. */
  registerCodeBlockRenderer(language: string, renderer: CodeBlockRenderer): () => void {
    const name = normalizeLanguage(language);
    if (name === "") throw new Error("A fenced block renderer requires a non-empty language name");
    this.renderers.set(name, renderer);
    return () => {
      if (this.renderers.get(name) === renderer) this.renderers.delete(name);
    };
  }

  hasRenderer(language: string): boolean {
    return this.renderers.has(normalizeLanguage(language));
  }

  resolveRenderer(language: string): CodeBlockRenderer {
    return this.renderers.get(normalizeLanguage(language)) ?? this.fallback;
  }

  getRegisteredLanguages(): string[] {
    return [...this.renderers.keys()];
  }
}

export interface DefaultRegistryOptions {
  mermaidAdapter?: MermaidAdapter;
  highlighter?: SyntaxHighlighterPort;
  queryProvider?: QueryDataProvider;
}

/** Builds a registry with the built-in mermaid, json/jsonc, markdown/md and source renderers. */
export function createDefaultCodeBlockRegistry(
  options: DefaultRegistryOptions = {},
): CodeBlockRegistry {
  const { mermaidAdapter, highlighter, queryProvider } = options;
  const Source: CodeBlockRenderer = (props) => (
    <SourceCodeBlock {...props} highlighter={highlighter} />
  );
  const Mermaid: CodeBlockRenderer = (props) => (
    <MermaidBlock {...props} adapter={mermaidAdapter} />
  );
  const Query: CodeBlockRenderer = (props) => (
    <QueryBlock {...props} provider={queryProvider} />
  );

  const registry = new CodeBlockRegistry(Source);
  registry.registerCodeBlockRenderer("mermaid", Mermaid);
  registry.registerCodeBlockRenderer("json", JsonBlock);
  registry.registerCodeBlockRenderer("jsonc", JsonBlock);
  registry.registerCodeBlockRenderer("markdown", EmbeddedMarkdownBlock);
  registry.registerCodeBlockRenderer("md", EmbeddedMarkdownBlock);
  registry.registerCodeBlockRenderer("math", MathBlock);
  registry.registerCodeBlockRenderer("csv", CsvBlock);
  registry.registerCodeBlockRenderer("tsv", CsvBlock);
  registry.registerCodeBlockRenderer("latex", LatexBlock);
  registry.registerCodeBlockRenderer("tex", LatexBlock);
  registry.registerCodeBlockRenderer("vega-lite", VegaBlock);
  registry.registerCodeBlockRenderer("vega", VegaBlock);
  registry.registerCodeBlockRenderer("chart", VegaBlock);
  registry.registerCodeBlockRenderer("query", Query);
  registry.registerCodeBlockRenderer("tasks", Query);
  registry.registerCodeBlockRenderer("dot", GraphvizBlock);
  registry.registerCodeBlockRenderer("graphviz", GraphvizBlock);
  registry.registerCodeBlockRenderer("d2", D2Block);
  registry.registerCodeBlockRenderer("callout", CalloutBlock);
  registry.registerCodeBlockRenderer("admonition", CalloutBlock);
  registry.registerCodeBlockRenderer("timeline", TimelineBlock);
  return registry;
}

export interface FencedCodeBlockProps extends Omit<CodeBlockRendererProps, "language"> {
  registry: CodeBlockRegistry;
  /** Raw fence info string; normalized before lookup. */
  language: string;
}

/** Renders one fenced block through the registry. */
export function FencedCodeBlock({ registry, language, ...rest }: FencedCodeBlockProps) {
  const Renderer = registry.resolveRenderer(language);
  return <Renderer {...rest} language={normalizeLanguage(language)} />;
}
