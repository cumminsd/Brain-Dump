import type { ComponentType } from "react";

/** Props every fenced block renderer receives. Optional callbacks are injected by the host. */
export interface CodeBlockRendererProps {
  code: string;
  /** Normalized language (lower-case, no info-string metadata). */
  language: string;
  hideHeader?: boolean;
  onEditSource?: () => void;
  onCopy?: (text: string) => void | Promise<void>;
  onOpenExternalUrl?: (url: string) => void;
  onOpenWikiLink?: (target: string) => void;
}

export type CodeBlockRenderer = ComponentType<CodeBlockRendererProps>;
