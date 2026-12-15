import type { Range } from "@codemirror/state";
import {
  Decoration,
  EditorView,
  ViewPlugin,
  WidgetType,
  type DecorationSet,
  type ViewUpdate,
} from "@codemirror/view";
import { inactiveViewportLines, maskInlineCode } from "./markdownScan";
import { formatEventDisplayName, type TimeFormat } from "../features/dateHelpers";

export type EmbedKind = "internal-asset" | "web-bookmark";

export interface EmbedDescriptor {
  kind: EmbedKind;
  /** Mind-relative asset path, or the absolute http(s) URL. */
  target: string;
  title?: string;
  /** Pixel width from `![[image.png|420]]`. */
  width?: number;
}

export interface WikiLinkOptions {
  /** Called ONLY from a click on a rendered chip — never while typing. */
  onOpenOrCreateWikiLink?: (target: string, options: { newTab: true }) => void;
  onOpenExternalUrl?: (url: string) => void;
  /** Mounts a viewer/bookmark card in place of `![[...]]` / `![title](url)`. */
  renderEmbedWidget?: (embed: EmbedDescriptor) => HTMLElement;
  /** Controls 12h/24h formatting for event WikiLink labels. */
  getTimeFormat?: () => TimeFormat;
}

const WIKILINK = /(?<!!)\[\[([^\]|\n]+)(?:\|([^\]\n]*))?\]\]/g;
const INTERNAL_EMBED = /!\[\[([^\]|\n]+)(?:\|([^\]\n]*))?\]\]/g;
const WEB_EMBED = /!\[([^\]\n]*)\]\((https?:\/\/[^\s)]+)\)/g;
const EXTERNAL_LINK = /(?<!!)\[([^\]\n]+)\]\(([^)\n]+)\)/g;
const BARE_URL = /\bhttps?:\/\/[^\s<>\]"'`]+/g;
const UNSAFE_URL_SCHEME = /^\s*(javascript|data|vbscript):/i;

function trimTrailingUrlPunctuation(url: string): string {
  let end = url.length;
  while (end > 0) {
    const ch = url[end - 1];
    if (".,;:!?".includes(ch)) {
      end--;
      continue;
    }
    if (ch === ")") {
      const slice = url.slice(0, end);
      const opens = (slice.match(/\(/g) ?? []).length;
      const closes = (slice.match(/\)/g) ?? []).length;
      if (closes > opens) {
        end--;
        continue;
      }
    }
    break;
  }
  return url.slice(0, end);
}

function overlapsAny(start: number, end: number, spans: ReadonlyArray<[number, number]>): boolean {
  return spans.some(([s, e]) => start < e && end > s);
}

const hidden = Decoration.replace({});
const measuredEmbedHeights = new Map<string, number>();

type EmbedDomWithCleanup = HTMLElement & {
  __bdObserver?: ResizeObserver;
  __bdCleanup?: () => void;
};

class EmbedWidget extends WidgetType {
  constructor(
    private readonly embed: EmbedDescriptor,
    private readonly render: (embed: EmbedDescriptor) => HTMLElement,
  ) {
    super();
  }
  private cacheKey(): string {
    return `${this.embed.kind}:${this.embed.target}:${this.embed.width ?? ""}`;
  }
  get estimatedHeight(): number {
    return measuredEmbedHeights.get(this.cacheKey()) ?? 240;
  }
  eq(other: EmbedWidget): boolean {
    const a = this.embed;
    const b = other.embed;
    return a.kind === b.kind && a.target === b.target && a.title === b.title && a.width === b.width;
  }
  toDOM(): HTMLElement {
    const wrapper = document.createElement("span") as EmbedDomWithCleanup;
    wrapper.className = "cm-bd-embed";
    wrapper.style.display = "block";
    const key = this.cacheKey();
    const cachedHeight = measuredEmbedHeights.get(key);
    if (cachedHeight && cachedHeight > 40) {
      wrapper.style.minHeight = `${cachedHeight}px`;
    }
    const content = this.render(this.embed);
    wrapper.appendChild(content);
    if (typeof ResizeObserver !== "undefined") {
      const obs = new ResizeObserver(() => {
        const h = Math.round(wrapper.getBoundingClientRect().height);
        if (h > 40) {
          if (measuredEmbedHeights.size > 500 && !measuredEmbedHeights.has(key)) {
            const firstKey = measuredEmbedHeights.keys().next().value;
            if (firstKey !== undefined) measuredEmbedHeights.delete(firstKey);
          }
          measuredEmbedHeights.set(key, h);
          if (wrapper.style.minHeight) {
            wrapper.style.minHeight = "";
          }
        }
      });
      obs.observe(wrapper);
      wrapper.__bdObserver = obs;
    }
    return wrapper;
  }
  destroy(dom: HTMLElement): void {
    const el = dom as EmbedDomWithCleanup;
    el.__bdObserver?.disconnect();
    delete el.__bdObserver;
    const child = el.firstElementChild as EmbedDomWithCleanup | null;
    child?.__bdCleanup?.();
  }
  // Embedded viewers handle their own pointer and keyboard events.
  ignoreEvent(): boolean {
    return true;
  }
}

class WikiLinkWidget extends WidgetType {
  constructor(
    private readonly target: string,
    private readonly label: string,
  ) {
    super();
  }
  eq(other: WikiLinkWidget): boolean {
    return this.target === other.target && this.label === other.label;
  }
  toDOM(): HTMLElement {
    const span = document.createElement("span");
    span.className = "cm-bd-wikilink";
    span.setAttribute("data-wikilink-target", this.target);
    span.textContent = this.label;
    return span;
  }
  ignoreEvent(): boolean {
    return false;
  }
}

function internalEmbed(target: string, alias: string | undefined): EmbedDescriptor {
  const embed: EmbedDescriptor = { kind: "internal-asset", target: target.trim() };
  const detail = alias?.trim();
  if (detail && /^\d+$/.test(detail)) embed.width = Number(detail);
  else if (detail) embed.title = detail;
  return embed;
}

function decorateLine(
  text: string,
  lineFrom: number,
  options: WikiLinkOptions,
  out: Range<Decoration>[],
): void {
  const masked = maskInlineCode(text);
  const { renderEmbedWidget } = options;
  const occupied: Array<[number, number]> = [];

  for (const m of masked.matchAll(INTERNAL_EMBED)) {
    occupied.push([m.index, m.index + m[0].length]);
    if (renderEmbedWidget) {
      const widget = new EmbedWidget(internalEmbed(m[1], m[2]), renderEmbedWidget);
      out.push(Decoration.replace({ widget }).range(lineFrom + m.index, lineFrom + m.index + m[0].length));
    }
  }
  for (const m of masked.matchAll(WEB_EMBED)) {
    occupied.push([m.index, m.index + m[0].length]);
    if (renderEmbedWidget) {
      const embed: EmbedDescriptor = { kind: "web-bookmark", target: m[2] };
      if (m[1]) embed.title = m[1];
      const widget = new EmbedWidget(embed, renderEmbedWidget);
      out.push(Decoration.replace({ widget }).range(lineFrom + m.index, lineFrom + m.index + m[0].length));
    }
  }

  for (const m of masked.matchAll(WIKILINK)) {
    occupied.push([m.index, m.index + m[0].length]);
    const from = lineFrom + m.index;
    const to = from + m[0].length;
    const target = m[1].trim();
    const alias = m[2]?.trim();
    const rawLabel = alias || target;
    const formattedLabel = formatEventDisplayName(rawLabel, options.getTimeFormat?.());
    if (formattedLabel !== rawLabel) {
      const widget = new WikiLinkWidget(target, formattedLabel);
      out.push(Decoration.replace({ widget }).range(from, to));
      continue;
    }
    let labelFrom = from + 2;
    if (alias) {
      labelFrom = from + 2 + m[1].length + 1;
    } else {
      const lastSlash = m[1].lastIndexOf("/");
      if (lastSlash >= 0 && lastSlash < m[1].trimEnd().length - 1) {
        labelFrom = from + 2 + lastSlash + 1;
      }
    }
    const labelTo = to - 2;
    out.push(hidden.range(from, labelFrom));
    out.push(
      Decoration.mark({
        class: "cm-bd-wikilink",
        attributes: { "data-wikilink-target": target },
      }).range(labelFrom, labelTo),
    );
    out.push(hidden.range(labelTo, to));
  }

  for (const m of masked.matchAll(EXTERNAL_LINK)) {
    occupied.push([m.index, m.index + m[0].length]);
    if (UNSAFE_URL_SCHEME.test(m[2])) continue;
    const from = lineFrom + m.index;
    const labelTo = from + 1 + m[1].length;
    out.push(hidden.range(from, from + 1));
    out.push(
      Decoration.mark({
        class: "cm-bd-external-link",
        attributes: { "data-external-url": m[2] },
      }).range(from + 1, labelTo),
    );
    out.push(hidden.range(labelTo, from + m[0].length));
  }

  for (const m of masked.matchAll(BARE_URL)) {
    const trimmed = trimTrailingUrlPunctuation(m[0]);
    if (!trimmed) continue;
    const start = m.index;
    const end = start + trimmed.length;
    if (overlapsAny(start, end, occupied)) continue;
    out.push(
      Decoration.mark({
        class: "cm-bd-external-link",
        attributes: { "data-external-url": trimmed },
      }).range(lineFrom + start, lineFrom + end),
    );
  }
}

function buildDecorations(view: EditorView, options: WikiLinkOptions): DecorationSet {
  const out: Range<Decoration>[] = [];
  for (const line of inactiveViewportLines(view)) {
    decorateLine(line.text, line.from, options, out);
  }
  return Decoration.set(out, true);
}

function chipFor(event: Event): { wikilink?: string; url?: string } {
  const el = event.target instanceof Element ? event.target : null;
  return {
    wikilink: el?.closest<HTMLElement>(".cm-bd-wikilink")?.dataset.wikilinkTarget,
    url: el?.closest<HTMLElement>(".cm-bd-external-link")?.dataset.externalUrl,
  };
}

const wikiLinkTheme = EditorView.baseTheme({
  ".cm-bd-wikilink": {
    color: "#2f6fdd",
    backgroundColor: "rgba(47, 111, 221, 0.12)",
    borderRadius: "10px",
    padding: "0 6px",
    cursor: "pointer",
  },
  ".cm-bd-external-link": {
    color: "#2f6fdd",
    textDecoration: "underline",
    cursor: "pointer",
  },
  ".cm-bd-external-link::after": { content: "' ↗'", fontSize: "0.8em" },
  ".cm-bd-embed": { display: "block", margin: "4px 0" },
});

/** WikiLink chips, external links and embed slots on lines the cursor is not on. */
export function wikiLinkExtension(options: WikiLinkOptions = {}) {
  const plugin = ViewPlugin.fromClass(
    class {
      decorations: DecorationSet;
      constructor(view: EditorView) {
        this.decorations = buildDecorations(view, options);
      }
      update(update: ViewUpdate) {
        if (update.docChanged || update.selectionSet || update.viewportChanged) {
          this.decorations = buildDecorations(update.view, options);
        }
      }
    },
    { decorations: (v) => v.decorations },
  );

  const handlers = EditorView.domEventHandlers({
    // Keep the cursor off the line so the chip survives until `click` fires.
    mousedown(event) {
      const { wikilink, url } = chipFor(event);
      if (wikilink === undefined && url === undefined) return false;
      event.preventDefault();
      return true;
    },
    click(event) {
      const { wikilink, url } = chipFor(event);
      if (wikilink !== undefined) {
        options.onOpenOrCreateWikiLink?.(wikilink, { newTab: true });
        return true;
      }
      if (url !== undefined) {
        options.onOpenExternalUrl?.(url);
        return true;
      }
      return false;
    },
  });

  return [plugin, handlers, wikiLinkTheme];
}
