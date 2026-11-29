import { useEffect, useMemo, useState } from "react";
import {
  getDefaultHighlighter,
  type SyntaxHighlighterPort,
  type SyntaxToken,
} from "./highlighter";
import { tokenizeSourceSync } from "./sourceTokenizer";
import type { CodeBlockRendererProps } from "./types";
import { useCopy } from "./useCopy";

export interface SourceCodeBlockProps extends CodeBlockRendererProps {
  showLineNumbers?: boolean;
  highlighter?: SyntaxHighlighterPort;
}

interface Highlighted {
  code: string;
  language: string;
  lines: SyntaxToken[][];
}

function TokenSpan({ token }: { token: SyntaxToken }) {
  if (token.type === "shiki") {
    return (
      <span data-highlighter="shiki" style={token.color ? { color: token.color } : undefined}>
        {token.content}
      </span>
    );
  }
  return (
    <span data-token-type={token.type} className={`bd-token bd-token-${token.type}`}>
      {token.content}
    </span>
  );
}

export function SourceCodeBlock({
  code,
  language,
  showLineNumbers = true,
  highlighter,
  onCopy,
  onEditSource,
}: SourceCodeBlockProps) {
  const port = highlighter ?? getDefaultHighlighter();
  const fallbackLines = useMemo(() => tokenizeSourceSync(code, language), [code, language]);
  const [highlighted, setHighlighted] = useState<Highlighted | null>(null);
  const { copied, copy } = useCopy(onCopy);

  useEffect(() => {
    let cancelled = false;
    // Highlighting is a progressive enhancement: on failure or an empty result
    // the synchronous tokens stay on screen.
    port.highlightTokens(code, language).then(
      (lines) => {
        if (!cancelled && lines.length > 0) setHighlighted({ code, language, lines });
      },
      () => {},
    );
    return () => {
      cancelled = true;
    };
  }, [port, code, language]);

  const upgraded =
    highlighted && highlighted.code === code && highlighted.language === language;
  const lines = upgraded ? highlighted.lines : fallbackLines;

  return (
    <figure className="bd-block bd-source-block" data-testid="source-code-block">
      <figcaption className="bd-block-header">
        <span className="bd-block-label" data-testid="source-code-language">
          {language || "text"}
        </span>
        <span className="bd-block-actions">
          <button type="button" onClick={() => void copy(code)}>
            {copied ? "Copied" : "Copy code"}
          </button>
          {onEditSource && (
            <button type="button" onClick={onEditSource}>
              Edit Source
            </button>
          )}
        </span>
      </figcaption>
      <pre className="bd-code">
        <code>
          {lines.map((line, i) => (
            <div className="bd-code-line" key={i}>
              {showLineNumbers && (
                <span className="bd-line-number" data-testid="code-line-number" aria-hidden="true">
                  {i + 1}
                </span>
              )}
              <span className="bd-line-content">
                {line.map((token, j) => (
                  <TokenSpan token={token} key={j} />
                ))}
              </span>
            </div>
          ))}
        </code>
      </pre>
    </figure>
  );
}
