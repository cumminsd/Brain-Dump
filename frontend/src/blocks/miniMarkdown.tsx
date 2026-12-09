import type { ReactNode } from "react";
import { isSafeExternalUrl } from "./urlSafety";

export interface MiniMarkdownHandlers {
  onOpenExternalUrl?: (url: string) => void;
  onOpenWikiLink?: (target: string) => void;
}

// Groups: 1 code span | 2-3 colored highlight | 4 plain highlight | 5-6 wikilink | 7-8 link | 9 bold | 10 strike | 11 italic
const INLINE_RE =
  /`([^`]+)`|==\{(yellow|green|red|blue|purple)\}(.+?)==|==(.+?)==|\[\[([^\]|]+)(?:\|([^\]]+))?\]\]|\[([^\]]+)\]\(([^)\s]+)\)|\*\*(.+?)\*\*|~~(.+?)~~|\*([^*]+?)\*/g;

function renderInline(text: string, handlers: MiniMarkdownHandlers): ReactNode[] {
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
      const target = m[5].trim();
      out.push(
        <button
          key={k}
          type="button"
          className="bd-wikilink"
          onClick={() => handlers.onOpenWikiLink?.(target)}
        >
          {m[6]?.trim() || target}
        </button>,
      );
    } else if (m[7] !== undefined) {
      const url = m[8];
      out.push(
        isSafeExternalUrl(url) ? (
          <a
            key={k}
            href={url}
            target="_blank"
            rel="noopener noreferrer"
            onClick={(e) => {
              e.preventDefault();
              handlers.onOpenExternalUrl?.(url);
            }}
          >
            {m[7]}
          </a>
        ) : (
          // Unsafe schemes (javascript:, data:, ...) render as inert text.
          <span key={k}>{m[7]}</span>
        ),
      );
    } else if (m[9] !== undefined) {
      out.push(<strong key={k}>{m[9]}</strong>);
    } else if (m[10] !== undefined) {
      out.push(<del key={k}>{m[10]}</del>);
    } else {
      out.push(<em key={k}>{m[11]}</em>);
    }
    cursor = m.index + m[0].length;
  }
  if (cursor < text.length) out.push(text.slice(cursor));
  return out;
}

const HEADING_RE = /^(#{1,6})\s+(.*)$/;
const BULLET_RE = /^\s*[-*+]\s+(.*)$/;
const ORDERED_RE = /^\s*\d+[.)]\s+(.*)$/;
const QUOTE_RE = /^\s*>\s?(.*)$/;
const TASK_RE = /^\[([ xX])\]\s+(.*)$/;
const FENCE_RE = /^\s*```/;

/** Renders the small Markdown subset supported inside embedded callout blocks. */
export function renderMiniMarkdown(source: string, handlers: MiniMarkdownHandlers): ReactNode[] {
  const lines = source.split(/\r?\n/);
  const blocks: ReactNode[] = [];
  let i = 0;

  const isBlockStart = (line: string) =>
    HEADING_RE.test(line) ||
    BULLET_RE.test(line) ||
    ORDERED_RE.test(line) ||
    QUOTE_RE.test(line) ||
    FENCE_RE.test(line);

  while (i < lines.length) {
    const line = lines[i];
    const key = blocks.length;

    if (line.trim() === "") {
      i++;
    } else if (FENCE_RE.test(line)) {
      const body: string[] = [];
      i++;
      while (i < lines.length && !FENCE_RE.test(lines[i])) body.push(lines[i++]);
      i++; // closing fence
      blocks.push(
        <pre key={key} className="bd-code">
          <code>{body.join("\n")}</code>
        </pre>,
      );
    } else if (HEADING_RE.test(line)) {
      const [, hashes, text] = HEADING_RE.exec(line)!;
      const Tag = `h${hashes.length}` as "h1";
      blocks.push(<Tag key={key}>{renderInline(text, handlers)}</Tag>);
      i++;
    } else if (QUOTE_RE.test(line)) {
      const quoteLines: string[] = [];
      while (i < lines.length && QUOTE_RE.test(lines[i])) {
        quoteLines.push(QUOTE_RE.exec(lines[i++])![1]);
      }
      blocks.push(
        <blockquote key={key} className="bd-mini-quote">
          {renderInline(quoteLines.join(" "), handlers)}
        </blockquote>,
      );
    } else if (BULLET_RE.test(line) || ORDERED_RE.test(line)) {
      const ordered = ORDERED_RE.test(line);
      const itemRe = ordered ? ORDERED_RE : BULLET_RE;
      const items: ReactNode[] = [];
      let hasTasks = false;
      while (i < lines.length && itemRe.test(lines[i])) {
        const rawItem = itemRe.exec(lines[i])![1];
        const taskMatch = !ordered ? TASK_RE.exec(rawItem) : null;
        if (taskMatch) {
          hasTasks = true;
          const checked = taskMatch[1].toLowerCase() === "x";
          items.push(
            <li key={items.length} className="bd-mini-task">
              <input type="checkbox" readOnly checked={checked} />
              <span>{renderInline(taskMatch[2], handlers)}</span>
            </li>,
          );
        } else {
          items.push(<li key={items.length}>{renderInline(rawItem, handlers)}</li>);
        }
        i++;
      }
      blocks.push(
        ordered ? (
          <ol key={key}>{items}</ol>
        ) : (
          <ul key={key} className={hasTasks ? "bd-mini-task-list" : undefined}>
            {items}
          </ul>
        ),
      );
    } else {
      const para: string[] = [];
      while (i < lines.length && lines[i].trim() !== "" && !isBlockStart(lines[i])) para.push(lines[i++]);
      blocks.push(<p key={key}>{renderInline(para.join(" "), handlers)}</p>);
    }
  }
  return blocks;
}
