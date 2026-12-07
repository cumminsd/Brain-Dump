import type { ReactNode } from "react";

export interface TextMatchOffset {
  from: number;
  to: number;
}

/** Finds all non-overlapping literal match offsets in text. */
export function findMatchOffsets(
  text: string,
  query: string,
  caseSensitive: boolean,
): TextMatchOffset[] {
  if (!query || !text) {
    return [];
  }
  const haystack = caseSensitive ? text : text.toLowerCase();
  const needle = caseSensitive ? query : query.toLowerCase();
  const out: TextMatchOffset[] = [];
  let idx = 0;
  while (idx <= haystack.length - needle.length) {
    const found = haystack.indexOf(needle, idx);
    if (found < 0) {
      break;
    }
    out.push({ from: found, to: found + needle.length });
    idx = found + Math.max(1, needle.length);
  }
  return out;
}

/** Renders text with <mark> highlights for all matches, highlighting activeIndex if non-null. */
export function renderHighlightedText(
  text: string,
  query: string,
  caseSensitive: boolean,
  activeIndex: number | null,
): ReactNode {
  const matches = findMatchOffsets(text, query, caseSensitive);
  if (matches.length === 0) {
    return text;
  }
  const parts: ReactNode[] = [];
  let cursor = 0;
  matches.forEach((m, i) => {
    if (m.from > cursor) {
      parts.push(text.slice(cursor, m.from));
    }
    const isActive = activeIndex === i;
    parts.push(
      <mark
        key={`${m.from}-${m.to}`}
        className={isActive ? "bd-search-match bd-search-match-active" : "bd-search-match"}
      >
        {text.slice(m.from, m.to)}
      </mark>,
    );
    cursor = m.to;
  });
  if (cursor < text.length) {
    parts.push(text.slice(cursor));
  }
  return parts;
}
