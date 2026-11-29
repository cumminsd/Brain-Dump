import "./blocks.css";

export {
  CodeBlockRegistry,
  FencedCodeBlock,
  createDefaultCodeBlockRegistry,
  normalizeLanguage,
  type DefaultRegistryOptions,
  type FencedCodeBlockProps,
} from "./registry";
export type { CodeBlockRenderer, CodeBlockRendererProps } from "./types";
export { SourceCodeBlock, type SourceCodeBlockProps } from "./SourceCodeBlock";
export {
  createShikiHighlighterAdapter,
  type SyntaxHighlighterPort,
  type SyntaxToken,
} from "./highlighter";
export { tokenizeSourceSync } from "./sourceTokenizer";
export { MermaidBlock, type MermaidBlockProps } from "./MermaidBlock";
export {
  createMermaidAdapter,
  sanitizeSvg,
  type MermaidAdapter,
  type MermaidRenderResult,
} from "./mermaidAdapter";
export { JsonBlock } from "./JsonBlock";
export {
  parseJsonWithDiagnostics,
  type JsonDiagnostic,
  type JsonParseResult,
} from "./jsonParser";
export { EmbeddedMarkdownBlock } from "./EmbeddedMarkdownBlock";
export {
  WebBookmarkCard,
  type BookmarkMetadata,
  type WebBookmarkCardProps,
} from "./WebBookmarkCard";
export { isSafeExternalUrl } from "./urlSafety";
