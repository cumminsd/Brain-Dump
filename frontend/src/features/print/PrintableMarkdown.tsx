import katex from "katex";
import { Fragment, useEffect, useMemo, useRef, type ReactNode } from "react";
import { createDefaultCodeBlockRegistry, normalizeLanguage } from "../../blocks/registry";
import { isSafeExternalUrl } from "../../blocks/urlSafety";
import type { EmbedDescriptor } from "../../editor/wikiLinkExtension";
import { useMarkdownPreviewContext } from "../MarkdownPreviewContext";
import { stripEventsFooter, stripFrontmatter } from "./eventSummary";

export interface PrintableMarkdownProps {
  markdown: string;
  stripManagedFooter?: boolean;
}

const HEADING_RE = /^(#{1,6})\s+(.*)$/;
const HR_RE = /^\s*(?:---+|\*\*\*+|___+)\s*$/;
const FENCE_OPEN_RE = /^\s*(`{3,}|~{3,})(.*)$/;
const BULLET_RE = /^(\s*)[-*+]\s+(.*)$/;
const ORDERED_RE = /^(\s*)\d+[.)]\s+(.*)$/;
const QUOTE_RE = /^\s*>\s?(.*)$/;
const TASK_RE = /^\[([ xX])\]\s+(.*)$/;
const TABLE_SEP_RE = /^\s*\|?(?:\s*:?-+:?\s*\|)+\s*(?::?-+:?\s*\|?)?\s*$/;
const STANDALONE_EMBED_RE = /^\s*!\[\[([^\]|]+)(?:\|([^\]]+))?\]\]\s*$/;
const STANDALONE_MD_IMG_RE = /^\s*!\[([^\]]*)\]\(([^)\s]+)\)\s*$/;

// Groups:
// 1: `code` | 2-3: =={color}text== | 4: ==text== | 5-6: ![[target|alt]] |
// 7-8: [[target|alias]] | 9-10: [label](url) | 11: $math$ |
// 12-13: [key:: value] | 14: **bold** | 15: ~~strike~~ | 16: *italic*
const INLINE_RE =
  /`([^`]+)`|==\{(yellow|green|red|blue|purple)\}(.+?)==|==(.+?)==|!\[\[([^\]|]+)(?:\|([^\]]+))?\]\]|\[\[([^\]|]+)(?:\|([^\]]+))?\]\]|\[([^\]]+)\]\(([^)\s]+)\)|\$([^$\n]+?)\$|\[([A-Za-z0-9_-]+)::\s*([^\]]+)\]|(?:\*\*|__)([^*_]+?)(?:\*\*|__)|~~(.+?)~~|\*([^*\n]+?)\*/g;

function EmbedNode({
  target,
  alt,
  renderEmbedWidget,
}: {
  target: string;
  alt?: string;
  renderEmbedWidget?: (embed: EmbedDescriptor) => HTMLElement;
}) {
  const hostRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;
    host.innerHTML = "";
    if (renderEmbedWidget) {
      const isExternal = /^https?:\/\//i.test(target);
      const width = alt && /^\d+$/.test(alt) ? Number(alt) : undefined;
      const el = renderEmbedWidget({
        kind: isExternal ? "web-bookmark" : "internal-asset",
        target,
        title: width === undefined ? alt : undefined,
        width,
      });
      host.appendChild(el);
    }
  }, [target, alt, renderEmbedWidget]);

  if (!renderEmbedWidget) {
    return <span className="bd-print-embed-fallback">{alt || target}</span>;
  }

  return <div ref={hostRef} className="bd-print-embed" />;
}

function renderInline(
  text: string,
  renderEmbedWidget?: (embed: EmbedDescriptor) => HTMLElement,
): ReactNode[] {
  const out: ReactNode[] = [];
  let cursor = 0;
  let key = 0;

  for (const m of text.matchAll(INLINE_RE)) {
    if (m.index > cursor) out.push(text.slice(cursor, m.index));
    const k = key++;

    if (m[1] !== undefined) {
      out.push(<code key={k}>{m[1]}</code>);
    } else if (m[2] !== undefined) {
      out.push(
        <mark key={k} data-highlight-color={m[2]}>
          {m[3]}
        </mark>,
      );
    } else if (m[4] !== undefined) {
      out.push(
        <mark key={k} data-highlight-color="yellow">
          {m[4]}
        </mark>,
      );
    } else if (m[5] !== undefined) {
      out.push(
        <EmbedNode
          key={k}
          target={m[5].trim()}
          alt={m[6]?.trim()}
          renderEmbedWidget={renderEmbedWidget}
        />,
      );
    } else if (m[7] !== undefined) {
      const target = m[7].trim();
      out.push(
        <span key={k} className="bd-print-wikilink">
          {m[8]?.trim() || target}
        </span>,
      );
    } else if (m[9] !== undefined) {
      const url = m[10];
      out.push(
        isSafeExternalUrl(url) ? (
          <a key={k} href={url} className="bd-print-link">
            {m[9]}
          </a>
        ) : (
          <span key={k}>{m[9]}</span>
        ),
      );
    } else if (m[11] !== undefined) {
      const html = katex.renderToString(m[11], {
        displayMode: false,
        throwOnError: false,
        strict: false,
      });
      out.push(
        <span
          key={k}
          className="bd-print-inline-math"
          dangerouslySetInnerHTML={{ __html: html }}
        />,
      );
    } else if (m[12] !== undefined) {
      out.push(
        <span key={k} className="bd-print-prop-pill" data-prop-key={m[12]}>
          <span className="bd-print-prop-key">{m[12]}</span>{" "}
          <span className="bd-print-prop-val">{m[13].trim()}</span>
        </span>,
      );
    } else if (m[14] !== undefined) {
      out.push(<strong key={k}>{m[14]}</strong>);
    } else if (m[15] !== undefined) {
      out.push(<del key={k}>{m[15]}</del>);
    } else {
      out.push(<em key={k}>{m[16]}</em>);
    }
    cursor = m.index + m[0].length;
  }

  if (cursor < text.length) out.push(text.slice(cursor));
  return out;
}

function splitTableRow(line: string): string[] {
  const trimmed = line.trim().replace(/^\|/, "").replace(/\|$/, "");
  return trimmed.split("|").map((cell) => cell.trim());
}

/**
 * Non-virtualized static Markdown renderer for Print/PDF generation.
 * Renders headings, paragraphs, lists, tasks, property pills, tables, embeds,
 * inline LaTeX, and fenced code blocks via CodeBlockRegistry.
 */
export function PrintableMarkdown({
  markdown,
  stripManagedFooter = true,
}: PrintableMarkdownProps) {
  const ctx = useMarkdownPreviewContext();
  const fallbackRegistry = useMemo(() => createDefaultCodeBlockRegistry(), []);
  const registry = ctx.codeBlockRegistry ?? fallbackRegistry;

  const cleanedSource = useMemo(() => {
    const noFm = stripFrontmatter(markdown);
    return stripManagedFooter ? stripEventsFooter(noFm) : noFm;
  }, [markdown, stripManagedFooter]);

  const blocks = useMemo(() => {
    const lines = cleanedSource.split(/\r?\n/);
    const out: ReactNode[] = [];
    let i = 0;

    const isBlockBoundary = (line: string) =>
      line.trim() === "" ||
      HEADING_RE.test(line) ||
      HR_RE.test(line) ||
      FENCE_OPEN_RE.test(line) ||
      BULLET_RE.test(line) ||
      ORDERED_RE.test(line) ||
      QUOTE_RE.test(line) ||
      STANDALONE_EMBED_RE.test(line) ||
      STANDALONE_MD_IMG_RE.test(line);

    while (i < lines.length) {
      const line = lines[i];
      if (line.trim() === "") {
        i++;
        continue;
      }

      // 1. Fenced code block
      const fenceMatch = FENCE_OPEN_RE.exec(line);
      if (fenceMatch) {
        const fenceChar = fenceMatch[1][0];
        const fenceLen = fenceMatch[1].length;
        const lang = normalizeLanguage(fenceMatch[2]);
        const bodyLines: string[] = [];
        i++;
        while (i < lines.length) {
          const closing = lines[i].trim();
          if (
            closing.startsWith(fenceChar.repeat(fenceLen)) &&
            closing.replace(new RegExp(`\\${fenceChar}`, "g"), "") === ""
          ) {
            i++;
            break;
          }
          bodyLines.push(lines[i]);
          i++;
        }
        const Renderer = registry.resolveRenderer(lang);
        out.push(
          <div key={out.length} className="bd-print-code-block">
            <Renderer
              code={bodyLines.join("\n")}
              language={lang}
              onOpenExternalUrl={ctx.onOpenExternalUrl}
              onOpenWikiLink={(target) => ctx.onOpenOrCreateWikiLink?.(target, { newTab: true })}
            />
          </div>,
        );
        continue;
      }

      // 2. Display math block ($$ ... $$)
      if (line.trim().startsWith("$$")) {
        const mathLines: string[] = [];
        const single = line.trim();
        if (single.length > 4 && single.endsWith("$$")) {
          mathLines.push(single.slice(2, -2).trim());
          i++;
        } else {
          const firstRest = single.slice(2).trim();
          if (firstRest) mathLines.push(firstRest);
          i++;
          while (i < lines.length) {
            if (lines[i].trim().endsWith("$$")) {
              const tail = lines[i].trim().slice(0, -2).trim();
              if (tail) mathLines.push(tail);
              i++;
              break;
            }
            mathLines.push(lines[i]);
            i++;
          }
        }
        const Renderer = registry.resolveRenderer("latex");
        out.push(
          <div key={out.length} className="bd-print-code-block">
            <Renderer code={mathLines.join("\n")} language="latex" />
          </div>,
        );
        continue;
      }

      // 3. Horizontal rule
      if (HR_RE.test(line)) {
        out.push(<hr key={out.length} className="bd-print-hr" />);
        i++;
        continue;
      }

      // 4. Heading
      const headingMatch = HEADING_RE.exec(line);
      if (headingMatch) {
        const level = headingMatch[1].length;
        const content = renderInline(headingMatch[2], ctx.renderEmbedWidget);
        const key = out.length;
        if (level === 1) out.push(<h1 key={key}>{content}</h1>);
        else if (level === 2) out.push(<h2 key={key}>{content}</h2>);
        else if (level === 3) out.push(<h3 key={key}>{content}</h3>);
        else if (level === 4) out.push(<h4 key={key}>{content}</h4>);
        else if (level === 5) out.push(<h5 key={key}>{content}</h5>);
        else out.push(<h6 key={key}>{content}</h6>);
        i++;
        continue;
      }

      // 5. Standalone embed
      const embedMatch = STANDALONE_EMBED_RE.exec(line);
      if (embedMatch) {
        out.push(
          <div key={out.length} className="bd-print-embed-block">
            <EmbedNode
              target={embedMatch[1].trim()}
              alt={embedMatch[2]?.trim()}
              renderEmbedWidget={ctx.renderEmbedWidget}
            />
          </div>,
        );
        i++;
        continue;
      }

      const mdImgMatch = STANDALONE_MD_IMG_RE.exec(line);
      if (mdImgMatch) {
        const alt = mdImgMatch[1];
        const src = mdImgMatch[2];
        out.push(
          <div key={out.length} className="bd-print-embed-block">
            {isSafeExternalUrl(src) ? (
              <img src={src} alt={alt} className="bd-print-img" />
            ) : (
              <EmbedNode target={src} alt={alt} renderEmbedWidget={ctx.renderEmbedWidget} />
            )}
          </div>,
        );
        i++;
        continue;
      }

      // 6. GFM Table
      if (
        line.includes("|") &&
        i + 1 < lines.length &&
        TABLE_SEP_RE.test(lines[i + 1])
      ) {
        const headers = splitTableRow(line);
        i += 2;
        const rows: string[][] = [];
        while (i < lines.length && lines[i].trim() !== "" && lines[i].includes("|")) {
          rows.push(splitTableRow(lines[i]));
          i++;
        }
        out.push(
          <table key={out.length} className="bd-print-table">
            <thead>
              <tr>
                {headers.map((h, idx) => (
                  <th key={idx}>{renderInline(h, ctx.renderEmbedWidget)}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((row, rIdx) => (
                <tr key={rIdx}>
                  {headers.map((_, cIdx) => (
                    <td key={cIdx}>
                      {renderInline(row[cIdx] ?? "", ctx.renderEmbedWidget)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>,
        );
        continue;
      }

      // 7. Blockquote
      if (QUOTE_RE.test(line)) {
        const qLines: string[] = [];
        while (i < lines.length) {
          const m = QUOTE_RE.exec(lines[i]);
          if (!m) break;
          qLines.push(m[1]);
          i++;
        }
        out.push(
          <blockquote key={out.length} className="bd-print-blockquote">
            <PrintableMarkdown markdown={qLines.join("\n")} stripManagedFooter={false} />
          </blockquote>,
        );
        continue;
      }

      // 8. Bullet / Task list
      if (BULLET_RE.test(line)) {
        const items: ReactNode[] = [];
        while (i < lines.length) {
          const m = BULLET_RE.exec(lines[i]);
          if (!m) break;
          const text = m[2];
          const task = TASK_RE.exec(text);
          if (task) {
            const checked = task[1].toLowerCase() === "x";
            items.push(
              <li key={items.length} className="bd-print-task-item">
                <input type="checkbox" checked={checked} readOnly aria-label={task[2]} />
                <span className={checked ? "bd-print-task-done" : undefined}>
                  {renderInline(task[2], ctx.renderEmbedWidget)}
                </span>
              </li>,
            );
          } else {
            items.push(<li key={items.length}>{renderInline(text, ctx.renderEmbedWidget)}</li>);
          }
          i++;
        }
        out.push(
          <ul key={out.length} className="bd-print-list">
            {items}
          </ul>,
        );
        continue;
      }

      // 9. Ordered list
      if (ORDERED_RE.test(line)) {
        const items: ReactNode[] = [];
        while (i < lines.length) {
          const m = ORDERED_RE.exec(lines[i]);
          if (!m) break;
          items.push(<li key={items.length}>{renderInline(m[2], ctx.renderEmbedWidget)}</li>);
          i++;
        }
        out.push(
          <ol key={out.length} className="bd-print-list">
            {items}
          </ol>,
        );
        continue;
      }

      // 10. Paragraph
      const paraLines: string[] = [];
      while (i < lines.length && !isBlockBoundary(lines[i])) {
        if (
          lines[i].includes("|") &&
          i + 1 < lines.length &&
          TABLE_SEP_RE.test(lines[i + 1])
        ) {
          break;
        }
        paraLines.push(lines[i]);
        i++;
      }
      out.push(
        <p key={out.length} className="bd-print-paragraph">
          {paraLines.map((paraLine, idx) => (
            <Fragment key={idx}>
              {idx > 0 && <br />}
              {renderInline(paraLine, ctx.renderEmbedWidget)}
            </Fragment>
          ))}
        </p>,
      );
    }

    return out;
  }, [cleanedSource, ctx.onOpenExternalUrl, ctx.onOpenOrCreateWikiLink, ctx.renderEmbedWidget, registry]);

  return <div className="bd-print-markdown">{blocks}</div>;
}
