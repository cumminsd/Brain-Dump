import { createContext, useContext } from "react";
import type { CodeBlockRegistry } from "../blocks/registry";
import type { TimeFormat } from "./dateHelpers";
import type { EmbedDescriptor } from "../editor/wikiLinkExtension";

export interface MarkdownPreviewContextValue {
  onOpenOrCreateWikiLink?: (target: string, options: { newTab: true }) => void;
  onOpenExternalUrl?: (url: string) => void;
  renderEmbedWidget?: (embed: EmbedDescriptor) => HTMLElement;
  themeMode?: "dark" | "light";
  timeFormat?: TimeFormat;
  codeBlockRegistry?: CodeBlockRegistry;
  availableWikiTargets?: Array<string | { path: string; aliases?: string[] }>;
  availableTodoCategories?: string[];
}

const MarkdownPreviewContext = createContext<MarkdownPreviewContextValue>({});

export const MarkdownPreviewProvider = MarkdownPreviewContext.Provider;

export function useMarkdownPreviewContext(): MarkdownPreviewContextValue {
  return useContext(MarkdownPreviewContext);
}
