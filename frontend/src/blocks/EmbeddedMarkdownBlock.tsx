import { useMemo, useState } from "react";
import { renderMiniMarkdown } from "./miniMarkdown";
import type { CodeBlockRendererProps } from "./types";

export function EmbeddedMarkdownBlock({
  code,
  onEditSource,
  onOpenExternalUrl,
  onOpenWikiLink,
}: CodeBlockRendererProps) {
  const [showRaw, setShowRaw] = useState(false);
  const rendered = useMemo(
    () => renderMiniMarkdown(code, { onOpenExternalUrl, onOpenWikiLink }),
    [code, onOpenExternalUrl, onOpenWikiLink],
  );

  return (
    <figure className="bd-block bd-markdown-block" data-testid="embedded-markdown-card">
      <figcaption className="bd-block-header">
        <span className="bd-block-label">markdown</span>
        <span className="bd-block-actions">
          <button type="button" aria-pressed={!showRaw} onClick={() => setShowRaw(false)}>
            Rendered
          </button>
          <button type="button" aria-pressed={showRaw} onClick={() => setShowRaw(true)}>
            Raw Source
          </button>
          {onEditSource && (
            <button type="button" onClick={onEditSource}>
              Edit Source
            </button>
          )}
        </span>
      </figcaption>
      {showRaw ? (
        <pre className="bd-code" data-testid="embedded-markdown-raw">
          {code}
        </pre>
      ) : (
        <div className="bd-markdown-body">{rendered}</div>
      )}
    </figure>
  );
}
