import { defaultKeymap, history, historyKeymap } from "@codemirror/commands";
import type { CompletionContext, CompletionResult } from "@codemirror/autocomplete";
import { markdown, markdownLanguage } from "@codemirror/lang-markdown";
import { HighlightStyle, syntaxHighlighting } from "@codemirror/language";
import { Annotation, Compartment, EditorSelection, EditorState, Prec, StateField, Text } from "@codemirror/state";
import { Decoration, type DecorationSet, EditorView, WidgetType, dropCursor, keymap, lineNumbers } from "@codemirror/view";
import { tags } from "@lezer/highlight";
import { forwardRef, useCallback, useEffect, useImperativeHandle, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { ThemeIcon } from "../theme";
import { getDefaultHighlighter } from "../blocks/highlighter";
import {
  CodeBlockRegistry,
  createDefaultCodeBlockRegistry,
  FencedCodeBlock,
  normalizeLanguage,
} from "../blocks/registry";
import {
  clipboardHandlerExtension,
  type AssetImportMode,
  type ImportedAsset,
} from "./clipboardHandler";
import { emojiCompletionExtension } from "./emojiCompletion";
import { createTodoPropertyCompletionSource } from "./todoPropertyCompletion";
import { HighlightToolbar } from "./HighlightToolbar";
import {
  highlightExtension,
  highlightsAtSelection,
  removeHighlightCommand,
  setHighlightColorCommand,
  type HighlightColor,
} from "./highlightExtension";
import { isSelectionInFencedCodeBlock, livePreviewExtension } from "./livePreviewExtension";
import {
  todoPillExtension,
  type TodoPropertyClickEvent,
  type TodoToggleEvent,
} from "./todoPillExtension";
import { wikiLinkExtension, type EmbedDescriptor } from "./wikiLinkExtension";
import { formatEventDisplayName, type TimeFormat } from "../features/dateHelpers";
import { NoteEventsFooter } from "../features/NoteEventsFooter";
import type { DailyEventEntry, LinkedEventEntry } from "../features/types";

export interface MarkdownLiveEditorHandle {
  getView: () => EditorView | null;
}

export interface MarkdownLiveEditorProps {
  /** Plain Markdown. External changes replace the buffer; they do not fire `onChange`. */
  value: string;
  onChange?: (value: string) => void;
  onOpenOrCreateWikiLink?: (target: string, options: { newTab: true }) => void;
  onOpenExternalUrl?: (url: string) => void;
  onToggleTodo?: (event: TodoToggleEvent) => void;
  onToggleEventTodo?: (todoId: string, completed: boolean) => Promise<void> | void;
  onTodoPropertyClick?: (event: TodoPropertyClickEvent) => void;
  loadEventCard?: (eventPath: string) => Promise<DailyEventEntry | null>;
  /**
   * Mounts embeds (`![[asset]]`, `![title](url)`). Whether this, or
   * `onImportClipboardAsset` / `resolveUrlTitle`, is provided is read once at mount.
   */
  renderEmbedWidget?: (embed: EmbedDescriptor) => HTMLElement;
  onImportClipboardAsset?: (file: File, mode: AssetImportMode) => Promise<ImportedAsset>;
  fileImportMode?: AssetImportMode;
  resolveUrlTitle?: (url: string) => Promise<string | null | undefined>;
  onClipboardError?: (error: unknown) => void;
  showLineNumbers?: boolean;
  timeFormat?: TimeFormat;
  sourceMode?: boolean;
  onOpenProperties?: () => void;
  isEvent?: boolean;
  initialScrollTop?: number;
  onScrollChange?: (scrollTop: number) => void;
  themeMode?: "dark" | "light";
  availableWikiTargets?: Array<string | { path: string; aliases?: string[] }>;
  availableTodoCategories?: string[];
  codeBlockRegistry?: CodeBlockRegistry;
  slashCommands?: Array<{
    id: string;
    label: string;
    description?: string;
    insertText: string;
    onExecute?: () => void;
  }>;
}

const SYSTEM_UI_FONT_FAMILY = '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif';
const MONOSPACE_FONT_FAMILY = "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace";

function getEditorTheme(isLight: boolean, isSource: boolean) {
  if (isLight) {
    return isSource ? editorLightSourceTheme : editorLightTheme;
  }
  return isSource ? editorDarkSourceTheme : editorDarkTheme;
}

function buildEditorTheme(isDark: boolean, isSource = false) {
  const fontFamily = isSource ? MONOSPACE_FONT_FAMILY : SYSTEM_UI_FONT_FAMILY;
  return EditorView.theme(
    {
      "&": {
        color: "var(--bd-text, #dcdfe4)",
        backgroundColor: "transparent",
        flex: "1",
        display: "flex",
        flexDirection: "column",
        height: "100%",
        minHeight: "100%",
      },
      ".cm-scroller": {
        flex: "1",
        overflowY: "auto",
        overflowAnchor: "none",
        overscrollBehavior: "contain",
        fontFamily,
      },
      ".cm-content": {
        caretColor: "var(--bd-link-color, #61afef)",
        fontFamily,
        fontSize: isSource ? "var(--bd-font-size-code, 13px)" : "var(--bd-font-size-document, 15px)",
        minHeight: "100%",
        paddingRight: "16px",
      },
      ".cm-cursor, .cm-dropCursor": {
        borderLeftColor: "var(--bd-link-color, #61afef)",
        borderLeftWidth: "2px",
      },
      ".cm-content ::selection": {
        backgroundColor: "rgba(97, 175, 239, 0.35)",
      },
      ".cm-gutters": {
        backgroundColor: "var(--bd-bg-app, #181a1f)",
        color: "var(--bd-text-faint, #5c6370)",
        borderRight: "1px solid var(--bd-border, #282c34)",
      },
      ".cm-lineNumbers .cm-gutterElement": {
        display: "flex",
        alignItems: "center",
        justifyContent: "flex-end",
      },
      ".cm-activeLineGutter": {
        backgroundColor: "var(--bd-bg-elevated, #21252b)",
        color: "var(--bd-text-muted, #abb2bf)",
      },
      ".cm-tooltip.cm-tooltip-autocomplete": {
        backgroundColor: "var(--bd-bg-elevated, #21252b)",
        border: "1px solid var(--bd-border-strong, #3e4451)",
        color: "var(--bd-text, #dcdfe4)",
        fontSize: "var(--bd-font-size-system, 13px)",
      },
      ".cm-tooltip-autocomplete ul li[aria-selected]": {
        backgroundColor: "rgba(97, 175, 239, 0.3)",
        color: isDark ? "#ffffff" : "#111827",
      },
    },
    { dark: isDark },
  );
}

function buildSourceModeExtensions(isLight: boolean) {
  const highlightStyle = HighlightStyle.define([
    { tag: tags.heading, color: isLight ? "#0550ae" : "#61afef", fontWeight: "700" },
    { tag: tags.strong, color: isLight ? "#953800" : "#d19a66", fontWeight: "700" },
    { tag: tags.emphasis, color: isLight ? "#6639ba" : "#c678dd", fontStyle: "italic" },
    { tag: [tags.link, tags.url], color: isLight ? "#0969da" : "#56b6c2", textDecoration: "underline" },
    { tag: tags.monospace, color: isLight ? "#116329" : "#98c379" },
    { tag: tags.quote, color: isLight ? "#57606a" : "#7f848e", fontStyle: "italic" },
    { tag: [tags.processingInstruction, tags.meta, tags.punctuation], color: isLight ? "#6e7781" : "#5c6370" },
  ]);
  return [markdown({ base: markdownLanguage }), syntaxHighlighting(highlightStyle)];
}

const editorDarkTheme = buildEditorTheme(true, false);
const editorLightTheme = buildEditorTheme(false, false);
const editorDarkSourceTheme = buildEditorTheme(true, true);
const editorLightSourceTheme = buildEditorTheme(false, true);

const externalValue = Annotation.define<boolean>();

function findProtectedEventsFooterSpan(doc: EditorState["doc"]): { from: number; to: number } | null {
  let inFence = false;
  let fenceChar = "";
  let fenceLen = 0;
  let markerStartLine = -1;
  let headingStartLine = -1;

  for (let n = 1; n <= doc.lines; n += 1) {
    const text = doc.line(n).text;
    const fenceOpen = /^\s{0,3}(`{3,}|~{3,})(.*)$/.exec(text);
    if (fenceOpen) {
      const ch = fenceOpen[1][0];
      const len = fenceOpen[1].length;
      if (!inFence && !(ch === "`" && fenceOpen[2].includes("`"))) {
        inFence = true;
        fenceChar = ch;
        fenceLen = len;
        continue;
      }
      if (inFence && ch === fenceChar && len >= fenceLen && text.trim().split("").every((c) => c === fenceChar)) {
        inFence = false;
        continue;
      }
    }
    if (inFence) continue;
    const trimmed = text.trim();
    if (markerStartLine < 0 && trimmed === "<!-- braindump:events:start -->") {
      markerStartLine = n;
    } else if (markerStartLine >= 0 && trimmed === "<!-- braindump:events:end -->") {
      return { from: doc.line(markerStartLine).from, to: doc.line(n).to };
    } else if (markerStartLine < 0 && headingStartLine < 0 && trimmed === "## Events") {
      headingStartLine = n;
    }
  }

  if (headingStartLine < 0) {
    return null;
  }

  let startLine = headingStartLine;
  for (let j = headingStartLine - 1; j >= 1; j -= 1) {
    const t = doc.line(j).text.trim();
    if (t === "") continue;
    if (t === "---") {
      startLine = j;
    }
    break;
  }

  let endLine = doc.lines;
  let inTailFence = false;
  let tailChar = "";
  let tailLen = 0;
  for (let j = headingStartLine + 1; j <= doc.lines; j += 1) {
    const text = doc.line(j).text;
    const fenceOpen = /^\s{0,3}(`{3,}|~{3,})(.*)$/.exec(text);
    if (fenceOpen) {
      const ch = fenceOpen[1][0];
      const len = fenceOpen[1].length;
      if (!inTailFence && !(ch === "`" && fenceOpen[2].includes("`"))) {
        inTailFence = true;
        tailChar = ch;
        tailLen = len;
        continue;
      }
      if (inTailFence && ch === tailChar && len >= tailLen && text.trim().split("").every((c) => c === tailChar)) {
        inTailFence = false;
        continue;
      }
    }
    if (inTailFence) continue;
    if (/^\s*#{1,6}[ \t]/.test(text)) {
      endLine = j - 1;
      break;
    }
  }

  return { from: doc.line(startLine).from, to: doc.line(endLine).to };
}

function parseFooterLinkedEvents(rawFooter: string): LinkedEventEntry[] {
  const entries: LinkedEventEntry[] = [];
  for (const line of rawFooter.split(/\r?\n/)) {
    const match = /^\s*[-*]\s+\[\[([^\]|]+)(?:\|([^\]]+))?\]\]/.exec(line);
    if (!match) continue;
    const rawTarget = match[1].trim();
    const path = rawTarget.endsWith(".md") ? rawTarget : `${rawTarget}.md`;
    const alias = match[2]?.trim() ?? "";
    const tsMatch = /events\/(\d{4}-\d{2}-\d{2})T(\d{2})-(\d{2})(?:-(\d{2}))?/.exec(path);
    const createdAt = tsMatch ? `${tsMatch[1]}T${tsMatch[2]}:${tsMatch[3]}:${tsMatch[4] ?? "00"}` : "";
    const dashIndex = alias.indexOf(" — ");
    const title = dashIndex >= 0 ? alias.slice(dashIndex + 3).trim() : alias || formatEventDisplayName(path);
    entries.push({
      id: path,
      path,
      title,
      createdAt,
    });
  }
  return entries;
}

interface NoteEventsFooterCallbacks {
  loadEventCard?: (eventPath: string) => Promise<DailyEventEntry | null>;
  getCachedCard?: (eventPath: string) => DailyEventEntry | undefined;
  isPrefetching?: () => boolean;
  onOpenEvent: (eventPath: string) => void;
  onToggleTodo?: (todoId: string, completed: boolean) => Promise<void> | void;
  subscribeRefresh?: (cb: () => void) => () => void;
  onLoadingChange?: (loading: boolean) => void;
}

function NoteEventsFooterHost({
  initialEvents,
  getCallbacks,
}: {
  initialEvents: LinkedEventEntry[];
  getCallbacks: () => NoteEventsFooterCallbacks;
}) {
  const [events, setEvents] = useState<LinkedEventEntry[]>(initialEvents);
  const [loadingEvents, setLoadingEvents] = useState(false);
  const [refreshTick, setRefreshTick] = useState(0);
  const getCallbacksRef = useRef(getCallbacks);
  getCallbacksRef.current = getCallbacks;
  const mergedCacheRef = useRef(
    new Map<string, { base: LinkedEventEntry; cached: DailyEventEntry; merged: LinkedEventEntry }>(),
  );

  const handleOpenEvent = useCallback((eventPath: string) => {
    getCallbacksRef.current().onOpenEvent(eventPath);
  }, []);

  const handleToggleTodo = useCallback((todoId: string, completed: boolean) => {
    return getCallbacksRef.current().onToggleTodo?.(todoId, completed);
  }, []);

  useEffect(() => {
    getCallbacks().onLoadingChange?.(loadingEvents);
  }, [getCallbacks, loadingEvents]);

  useEffect(() => {
    return () => {
      getCallbacks().onLoadingChange?.(false);
    };
  }, [getCallbacks]);

  useEffect(() => {
    const sub = getCallbacks().subscribeRefresh;
    if (!sub) return;
    return sub(() => setRefreshTick((t) => t + 1));
  }, [getCallbacks]);

  useEffect(() => {
    const callbacks = getCallbacks();
    if (callbacks.getCachedCard) {
      const mergeCached = () =>
        initialEvents.map((ev) => {
          const cached = callbacks.getCachedCard?.(ev.path);
          if (!cached) return ev;
          const prev = mergedCacheRef.current.get(ev.path);
          if (prev && prev.base === ev && prev.cached === cached) {
            return prev.merged;
          }
          const merged = { ...ev, ...cached, id: ev.id, path: ev.path };
          mergedCacheRef.current.set(ev.path, { base: ev, cached, merged });
          return merged;
        });
      setEvents(mergeCached());
      setLoadingEvents(Boolean(callbacks.isPrefetching?.()));
      return;
    }

    const load = callbacks.loadEventCard;
    if (!load || initialEvents.length === 0) {
      setEvents(initialEvents);
      setLoadingEvents(false);
      return;
    }
    let cancelled = false;
    setLoadingEvents(true);
    setEvents(initialEvents);

    const runBatches = async () => {
      const BATCH_SIZE = 6;
      const accumulated = [...initialEvents];
      try {
        for (let i = 0; i < initialEvents.length; i += BATCH_SIZE) {
          if (cancelled) return;
          const slice = initialEvents.slice(i, i + BATCH_SIZE);
          const resolved = await Promise.all(
            slice.map(async (ev) => {
              try {
                const enriched = await load(ev.path);
                return enriched ? { ...ev, ...enriched, id: ev.id, path: ev.path } : ev;
              } catch {
                return ev;
              }
            }),
          );
          if (cancelled) return;
          for (let j = 0; j < resolved.length; j++) {
            accumulated[i + j] = resolved[j];
          }
          setEvents([...accumulated]);
        }
      } finally {
        if (!cancelled) {
          setLoadingEvents(false);
        }
      }
    };

    void runBatches();
    return () => {
      cancelled = true;
    };
  }, [initialEvents, getCallbacks, refreshTick]);

  return (
    <NoteEventsFooter
      events={events}
      onOpenEvent={handleOpenEvent}
      onToggleTodo={handleToggleTodo}
      isLoadingEvents={loadingEvents}
    />
  );
}

const footerWidgetRoots = new WeakMap<HTMLElement, ReturnType<typeof createRoot>>();

type FooterDomCache = Map<string, { dom: HTMLElement; root: ReturnType<typeof createRoot> }>;

class NoteEventsFooterWidget extends WidgetType {
  constructor(
    readonly rawFooter: string,
    readonly getCallbacks: () => NoteEventsFooterCallbacks,
    readonly domCache?: FooterDomCache,
  ) {
    super();
  }

  override get estimatedHeight(): number {
    const count = parseFooterLinkedEvents(this.rawFooter).length;
    return Math.max(80, count * 140);
  }

  override eq(other: WidgetType): boolean {
    return other instanceof NoteEventsFooterWidget && other.rawFooter === this.rawFooter;
  }

  override toDOM(): HTMLElement {
    const cached = this.domCache?.get(this.rawFooter);
    if (cached) {
      return cached.dom;
    }
    const dom = document.createElement("div");
    dom.className = "cm-note-events-footer-widget";
    dom.contentEditable = "false";
    dom.style.contain = "layout style";
    const root = createRoot(dom);
    const initialEvents = parseFooterLinkedEvents(this.rawFooter);
    root.render(<NoteEventsFooterHost initialEvents={initialEvents} getCallbacks={this.getCallbacks} />);
    if (this.domCache) {
      for (const [key, entry] of this.domCache.entries()) {
        if (key !== this.rawFooter) {
          this.domCache.delete(key);
          queueMicrotask(() => entry.root.unmount());
        }
      }
      this.domCache.set(this.rawFooter, { dom, root });
    } else {
      footerWidgetRoots.set(dom, root);
    }
    return dom;
  }

  override destroy(dom: HTMLElement): void {
    if (this.domCache) {
      return;
    }
    const root = footerWidgetRoots.get(dom);
    if (root) {
      footerWidgetRoots.delete(dom);
      queueMicrotask(() => root.unmount());
    }
  }

  override ignoreEvent(): boolean {
    return true;
  }
}

function createNoteEventsFooterField(
  getCallbacks: () => NoteEventsFooterCallbacks,
  domCache?: FooterDomCache,
) {
  const buildDecos = (doc: EditorState["doc"]): DecorationSet => {
    const span = findProtectedEventsFooterSpan(doc);
    if (!span) return Decoration.none;
    const rawFooter = doc.sliceString(span.from, span.to);
    const widget = new NoteEventsFooterWidget(rawFooter, getCallbacks, domCache);
    return Decoration.set([Decoration.replace({ widget, block: true }).range(span.from, span.to)]);
  };
  return StateField.define<DecorationSet>({
    create(state) {
      return buildDecos(state.doc);
    },
    update(deco, tr) {
      if (!tr.docChanged) return deco;
      return buildDecos(tr.state.doc);
    },
    provide: (f) => EditorView.decorations.from(f),
  });
}

function findFrontmatterEndOffset(state: EditorState): number {
  if (state.doc.length < 7) return 0;
  const head = state.doc.sliceString(0, Math.min(state.doc.length, 4096));
  const match = head.match(/^---\r?\n[\s\S]*?\r?\n---/);
  return match ? match[0].length : 0;
}

const hiddenFrontmatterField = StateField.define<DecorationSet>({
  create(state) {
    const end = findFrontmatterEndOffset(state);
    return end > 0 ? Decoration.set([Decoration.replace({ block: true }).range(0, end)]) : Decoration.none;
  },
  update(deco, tr) {
    if (!tr.docChanged) return deco;
    const end = findFrontmatterEndOffset(tr.state);
    return end > 0 ? Decoration.set([Decoration.replace({ block: true }).range(0, end)]) : Decoration.none;
  },
  provide: (f) => EditorView.decorations.from(f),
});

interface SelectionInfo {
  hasSelection: boolean;
  activeColor: HighlightColor | null;
}

function readSelection(state: EditorState): SelectionInfo {
  const { from, to, empty } = state.selection.main;
  if (isSelectionInFencedCodeBlock(state.doc, from, to)) {
    return { hasSelection: false, activeColor: null };
  }
  const highlight = highlightsAtSelection(state, from, to)[0];
  return { hasSelection: !empty || highlight !== undefined, activeColor: highlight?.color ?? null };
}

/**
 * CodeMirror 6 lossless Live Preview Markdown editor. Callback props are read
 * through a ref so changing them never rebuilds the editor.
 */
const fallbackCodeBlockRegistry = createDefaultCodeBlockRegistry();

export const MarkdownLiveEditor = forwardRef<MarkdownLiveEditorHandle, MarkdownLiveEditorProps>(
  function MarkdownLiveEditor(props, ref) {
    const containerRef = useRef<HTMLDivElement>(null);
    const viewRef = useRef<EditorView | null>(null);
    const initialScrollTopRef = useRef(props.initialScrollTop ?? 0);
    const restoringScrollRef = useRef((props.initialScrollTop ?? 0) > 0);
    const userScrolledRef = useRef(false);
    const lastScrollAtRef = useRef(0);
    const onScrollChangeRef = useRef(props.onScrollChange);
    onScrollChangeRef.current = props.onScrollChange;
    const [eventsLoading, setEventsLoading] = useState(false);
    const lineNumbersCompartmentRef = useRef(new Compartment());
    const frontmatterCompartmentRef = useRef(new Compartment());
    const themeCompartmentRef = useRef(new Compartment());
    const livePreviewCompartmentRef = useRef(new Compartment());
    const wikiLinkCompartmentRef = useRef(new Compartment());
    const highlightCompartmentRef = useRef(new Compartment());
    const todoPillCompartmentRef = useRef(new Compartment());
    const sourceModeCompartmentRef = useRef(new Compartment());
    const noteEventsCompartmentRef = useRef(new Compartment());
    const footerRefreshListenersRef = useRef(new Set<() => void>());
    const footerDomCacheRef = useRef<FooterDomCache>(new Map());
    const prefetchedCardsRef = useRef<Record<string, DailyEventEntry>>({});
    const prefetchInFlightRef = useRef(false);
    const propsRef = useRef(props);
    // Last text the editor itself reported; lets the value effect skip re-serializing on echo.
    const lastEmittedRef = useRef<string | null>(null);
    const [internalSourceMode, setInternalSourceMode] = useState(false);
    const isSourceMode = props.sourceMode ?? internalSourceMode;
    const [selection, setSelection] = useState<SelectionInfo>({
      hasSelection: false,
      activeColor: null,
    });

    // Assigned during render so event handlers never see stale callbacks.
    propsRef.current = props;

    useImperativeHandle(ref, () => ({ getView: () => viewRef.current }), []);

    useEffect(() => {
      const parent = containerRef.current;
      if (!parent) return undefined;
      const initial = propsRef.current;
      const latest = () => propsRef.current;
      const view = new EditorView({
        parent,
        state: EditorState.create({
          doc: initial.value,
          extensions: [
            history(),
            Prec.high(
              keymap.of([
                {
                  key: "Enter",
                  run: (edView) => {
                    const sel = edView.state.selection.main;
                    if (!sel.empty) return false;
                    const line = edView.state.doc.lineAt(sel.head);
                    const match = /^(\s*(?:>\s*)+)(.*)$/.exec(line.text);
                    if (!match) return false;
                    const rawPrefix = match[1];
                    const rest = match[2];
                    if (rest.trim().length === 0) {
                      edView.dispatch({
                        changes: { from: line.from, to: line.to, insert: "" },
                        selection: { anchor: line.from },
                      });
                      return true;
                    }
                    const prefix = rawPrefix.endsWith(" ") ? rawPrefix : `${rawPrefix} `;
                    const insert = `\n${prefix}`;
                    edView.dispatch({
                      changes: { from: sel.head, to: sel.head, insert },
                      selection: { anchor: sel.head + insert.length },
                    });
                    return true;
                  },
                },
              ]),
            ),
            keymap.of([...defaultKeymap, ...historyKeymap]),
            dropCursor(),
            EditorView.lineWrapping,
            themeCompartmentRef.current.of(
              getEditorTheme(initial.themeMode === "light", Boolean(initial.sourceMode)),
            ),
            lineNumbersCompartmentRef.current.of(initial.showLineNumbers ? lineNumbers() : []),
            frontmatterCompartmentRef.current.of(initial.sourceMode ? [] : hiddenFrontmatterField),
            sourceModeCompartmentRef.current.of(
              initial.sourceMode ? buildSourceModeExtensions(initial.themeMode === "light") : [],
            ),
            highlightCompartmentRef.current.of(initial.sourceMode ? [] : highlightExtension()),
            livePreviewCompartmentRef.current.of(
              initial.sourceMode
                ? []
                : livePreviewExtension({
                    highlighter: getDefaultHighlighter(
                      initial.themeMode === "light" ? "light-plus" : "dark-plus",
                    ),
                    shouldRenderFencedBlock: (lang) =>
                      (latest().codeBlockRegistry ?? fallbackCodeBlockRegistry).hasRenderer(lang),
                    renderFencedBlock: (lang, code, onEditSource) => {
                      const dom = document.createElement("div");
                      const root = createRoot(dom);
                      const reg = latest().codeBlockRegistry ?? fallbackCodeBlockRegistry;
                      const norm = normalizeLanguage(lang);
                      root.render(
                        <FencedCodeBlock
                          registry={reg}
                          language={lang}
                          code={code}
                          hideHeader={norm === "mermaid"}
                          onEditSource={onEditSource}
                        />,
                      );
                      return {
                        dom,
                        destroy: () => queueMicrotask(() => root.unmount()),
                      };
                    },
                  }),
            ),
            wikiLinkCompartmentRef.current.of(
              initial.sourceMode
                ? []
                : wikiLinkExtension({
                    onOpenOrCreateWikiLink: (target, opts) =>
                      latest().onOpenOrCreateWikiLink?.(target, opts),
                    onOpenExternalUrl: (url) => latest().onOpenExternalUrl?.(url),
                    renderEmbedWidget: initial.renderEmbedWidget
                      ? (embed) => latest().renderEmbedWidget!(embed)
                      : undefined,
                    getTimeFormat: () => latest().timeFormat ?? "24h",
                  }),
            ),
            todoPillCompartmentRef.current.of(
              initial.sourceMode
                ? []
                : todoPillExtension({
                    onToggleTodo: (e) => latest().onToggleTodo?.(e),
                    onTodoPropertyClick: (e) => latest().onTodoPropertyClick?.(e),
                  }),
            ),
            noteEventsCompartmentRef.current.of(
              !initial.sourceMode && !initial.isEvent
                ? createNoteEventsFooterField(
                    () => ({
                      loadEventCard: latest().loadEventCard,
                      getCachedCard: (eventPath) => prefetchedCardsRef.current[eventPath],
                      isPrefetching: () => prefetchInFlightRef.current,
                      onOpenEvent: (eventPath) =>
                        latest().onOpenOrCreateWikiLink?.(eventPath, { newTab: true }),
                      onToggleTodo: (todoId, completed) =>
                        latest().onToggleEventTodo?.(todoId, completed),
                      subscribeRefresh: (cb) => {
                        footerRefreshListenersRef.current.add(cb);
                        return () => {
                          footerRefreshListenersRef.current.delete(cb);
                        };
                      },
                      onLoadingChange: setEventsLoading,
                    }),
                    footerDomCacheRef.current,
                  )
                : [],
            ),
            EditorState.changeFilter.of((tr) => {
              if (latest().isEvent || tr.annotation(externalValue)) {
                return true;
              }
              const span = findProtectedEventsFooterSpan(tr.startState.doc);
              if (!span) {
                return true;
              }
              let touchesFooter = false;
              tr.changes.iterChangedRanges((fromA, toA) => {
                if (fromA === toA) {
                  if (fromA >= span.from && fromA <= span.to) {
                    touchesFooter = true;
                  }
                } else if (fromA <= span.to && toA >= span.from) {
                  touchesFooter = true;
                }
              });
              return !touchesFooter;
            }),
            emojiCompletionExtension([
              (context: CompletionContext): CompletionResult | null => {
                const match = context.matchBefore(/\[\[[^\]\n]*/);
                if (!match) return null;
                const query = match.text.slice(2).toLowerCase();
                const targets = latest().availableWikiTargets ?? [];
                if (targets.length === 0) return null;
                const hasClosing =
                  context.state.doc.sliceString(context.pos, context.pos + 2) === "]]";
                const options: Array<{ label: string; apply: string }> = [];
                for (const raw of targets) {
                  const path = typeof raw === "string" ? raw : raw.path;
                  const aliases = typeof raw === "string" ? [] : raw.aliases ?? [];
                  const matchesPath = path.toLowerCase().includes(query);
                  const matchedAlias = aliases.find((a) => a.toLowerCase().includes(query));
                  if (!matchesPath && !matchedAlias) continue;
                  const insertTarget = aliases.length > 0 ? `${path}|${aliases[0]}` : path;
                  options.push({
                    label: aliases.length > 0 ? `${aliases[0]} (${path})` : path,
                    apply: hasClosing ? insertTarget : `${insertTarget}]]`,
                  });
                  if (options.length >= 12) break;
                }
                return {
                  from: match.from + 2,
                  options,
                  validFor: /^[^\]\n]*$/,
                };
              },
              (context: CompletionContext): CompletionResult | null => {
                const match = context.matchBefore(/\/[a-z0-9_-]*/i);
                if (!match) return null;
                const builtInCmds = [
                  {
                    id: "todo",
                    label: "New Todo",
                    description: "Insert a todo checkbox (- [ ])",
                    insertText: "- [ ] ",
                  },
                ];
                const cmds = [...builtInCmds, ...(latest().slashCommands ?? [])];
                const query = match.text.slice(1).toLowerCase();
                const options = cmds
                  .filter(
                    (c) =>
                      c.label.toLowerCase().includes(query) || c.id.toLowerCase().includes(query),
                  )
                  .map((c) => ({
                    label: `/${c.id}`,
                    detail: c.description ?? c.label,
                    apply: (view: EditorView, _completion: unknown, from: number, to: number) => {
                      view.dispatch({ changes: { from, to, insert: c.insertText } });
                      if ("onExecute" in c && typeof c.onExecute === "function") {
                        c.onExecute();
                      }
                    },
                  }));
                if (options.length === 0) return null;
                return { from: match.from, options };
              },
              createTodoPropertyCompletionSource({
                getCategories: () => latest().availableTodoCategories ?? [],
              }),
            ]),
            clipboardHandlerExtension({
              onImportClipboardAsset: initial.onImportClipboardAsset
                ? (file, mode) => latest().onImportClipboardAsset!(file, mode)
                : undefined,
              fileImportMode: initial.fileImportMode,
              resolveUrlTitle: initial.resolveUrlTitle
                ? (url) => latest().resolveUrlTitle!(url)
                : undefined,
              onClipboardError: initial.onClipboardError
                ? (error) => latest().onClipboardError!(error)
                : undefined,
            }),
            EditorView.updateListener.of((update) => {
              if (update.docChanged && !update.transactions.some((t) => t.annotation(externalValue))) {
                const text = update.state.doc.toString();
                lastEmittedRef.current = text;
                latest().onChange?.(text);
              }
              if (update.docChanged || update.selectionSet) {
                const next = readSelection(update.state);
                // Keep the previous object when nothing changed so typing does not re-render.
                setSelection((prev) =>
                  prev.hasSelection === next.hasSelection && prev.activeColor === next.activeColor ? prev : next,
                );
              }
            }),
          ],
        }),
      });
      viewRef.current = view;
      const onNativeFilesDropped = (ev: Event) => {
        const detail = (ev as CustomEvent<{ x: number; y: number; links: string[] }>).detail;
        if (!detail?.links?.length) return;
        const hasPoint = Number.isFinite(detail.x) && Number.isFinite(detail.y);
        const contentBottom = view.contentDOM.getBoundingClientRect().bottom;
        const pos =
          hasPoint && contentBottom > 0 && detail.y > contentBottom
            ? view.state.doc.length
            : (hasPoint ? view.posAtCoords({ x: detail.x, y: detail.y }) : null) ??
              view.state.selection.main.head;
        const insert = detail.links.join("\n");
        view.dispatch({
          changes: { from: pos, to: pos, insert },
          selection: EditorSelection.cursor(pos + insert.length),
          userEvent: "input.paste",
        });
        view.focus();
      };
      parent.addEventListener("braindump:files-dropped", onNativeFilesDropped);
      return () => {
        parent.removeEventListener("braindump:files-dropped", onNativeFilesDropped);
        view.destroy();
        for (const entry of footerDomCacheRef.current.values()) {
          queueMicrotask(() => entry.root.unmount());
        }
        footerDomCacheRef.current.clear();
        viewRef.current = null;
      };
    }, []);

    useEffect(() => {
      const view = viewRef.current;
      if (!view || props.value === lastEmittedRef.current) return;
      if (props.value === view.state.doc.toString()) return;
      lastEmittedRef.current = null;
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: props.value },
        annotations: externalValue.of(true),
      });
    }, [props.value]);

    useEffect(() => {
      const view = viewRef.current;
      if (!view) return;
      view.dispatch({
        effects: lineNumbersCompartmentRef.current.reconfigure(
          props.showLineNumbers ? lineNumbers() : [],
        ),
      });
    }, [props.showLineNumbers]);

    useEffect(() => {
      const view = viewRef.current;
      if (!view) return;
      const isLight = props.themeMode === "light";
      const isSource = Boolean(isSourceMode);
      view.dispatch({
        effects: [
          themeCompartmentRef.current.reconfigure(getEditorTheme(isLight, isSource)),
          frontmatterCompartmentRef.current.reconfigure(isSource ? [] : hiddenFrontmatterField),
          sourceModeCompartmentRef.current.reconfigure(
            isSource ? buildSourceModeExtensions(isLight) : [],
          ),
          highlightCompartmentRef.current.reconfigure(isSource ? [] : highlightExtension()),
          livePreviewCompartmentRef.current.reconfigure(
            isSource
              ? []
              : livePreviewExtension({
                  highlighter: getDefaultHighlighter(isLight ? "light-plus" : "dark-plus"),
                  shouldRenderFencedBlock: (lang) =>
                    (propsRef.current.codeBlockRegistry ?? fallbackCodeBlockRegistry).hasRenderer(lang),
                  renderFencedBlock: (lang, code, onEditSource) => {
                    const dom = document.createElement("div");
                    const root = createRoot(dom);
                    const reg = propsRef.current.codeBlockRegistry ?? fallbackCodeBlockRegistry;
                    const norm = normalizeLanguage(lang);
                    root.render(
                      <FencedCodeBlock
                        registry={reg}
                        language={lang}
                        code={code}
                        hideHeader={norm === "mermaid"}
                        onEditSource={onEditSource}
                      />,
                    );
                    return {
                      dom,
                      destroy: () => queueMicrotask(() => root.unmount()),
                    };
                  },
                }),
          ),
          wikiLinkCompartmentRef.current.reconfigure(
            isSource
              ? []
              : wikiLinkExtension({
                  onOpenOrCreateWikiLink: (target, opts) =>
                    propsRef.current.onOpenOrCreateWikiLink?.(target, opts),
                  onOpenExternalUrl: (url) => propsRef.current.onOpenExternalUrl?.(url),
                  renderEmbedWidget: propsRef.current.renderEmbedWidget
                    ? (embed) => propsRef.current.renderEmbedWidget!(embed)
                    : undefined,
                  getTimeFormat: () => propsRef.current.timeFormat ?? "24h",
                }),
          ),
          todoPillCompartmentRef.current.reconfigure(
            isSource
              ? []
              : todoPillExtension({
                  onToggleTodo: (e) => propsRef.current.onToggleTodo?.(e),
                  onTodoPropertyClick: (e) => propsRef.current.onTodoPropertyClick?.(e),
                }),
          ),
          noteEventsCompartmentRef.current.reconfigure(
            !isSource && !props.isEvent
              ? createNoteEventsFooterField(
                  () => ({
                    loadEventCard: propsRef.current.loadEventCard,
                    getCachedCard: (eventPath) => prefetchedCardsRef.current[eventPath],
                    isPrefetching: () => prefetchInFlightRef.current,
                    onOpenEvent: (eventPath) =>
                      propsRef.current.onOpenOrCreateWikiLink?.(eventPath, { newTab: true }),
                    onToggleTodo: (todoId, completed) =>
                      propsRef.current.onToggleEventTodo?.(todoId, completed),
                    subscribeRefresh: (cb) => {
                      footerRefreshListenersRef.current.add(cb);
                      return () => {
                        footerRefreshListenersRef.current.delete(cb);
                      };
                    },
                    onLoadingChange: setEventsLoading,
                  }),
                  footerDomCacheRef.current,
                )
              : [],
          ),
        ],
      });
    }, [isSourceMode, props.isEvent, props.themeMode, props.timeFormat]);

    const footerRawForPrefetch = (() => {
      if (isSourceMode || props.isEvent || !props.loadEventCard) return "";
      const markerIdx = props.value.lastIndexOf("<!-- braindump:events:start -->");
      if (markerIdx >= 0) return props.value.slice(markerIdx);
      const headingIdx = props.value.lastIndexOf("\n## Events");
      if (headingIdx >= 0) return props.value.slice(headingIdx);
      if (props.value.startsWith("## Events")) return props.value;
      return "";
    })();

    useEffect(() => {
      const notifyFooter = () => {
        for (const cb of footerRefreshListenersRef.current) {
          cb();
        }
      };

      const load = props.loadEventCard;
      if (isSourceMode || props.isEvent || !load) {
        prefetchInFlightRef.current = false;
        setEventsLoading(false);
        notifyFooter();
        return;
      }

      if (!footerRawForPrefetch) {
        prefetchInFlightRef.current = false;
        setEventsLoading(false);
        return;
      }

      const doc = Text.of(footerRawForPrefetch.split(/\r?\n/));
      const span = findProtectedEventsFooterSpan(doc);
      if (!span) {
        prefetchInFlightRef.current = false;
        setEventsLoading(false);
        return;
      }

      const footerEvents = parseFooterLinkedEvents(doc.sliceString(span.from, span.to));
      const missing = footerEvents.filter((ev) => !prefetchedCardsRef.current[ev.path]);
      if (missing.length === 0) {
        prefetchInFlightRef.current = false;
        setEventsLoading(false);
        notifyFooter();
        return;
      }

      let cancelled = false;
      let notifyTimer: number | undefined;
      let batchYieldTimer: number | undefined;
      const SCROLL_IDLE_MS = 350;
      const notifyFooterWhenIdle = () => {
        if (cancelled) return;
        const elapsed = Date.now() - lastScrollAtRef.current;
        if (elapsed < SCROLL_IDLE_MS) {
          if (notifyTimer !== undefined) {
            window.clearTimeout(notifyTimer);
          }
          notifyTimer = window.setTimeout(() => {
            notifyTimer = undefined;
            notifyFooterWhenIdle();
          }, SCROLL_IDLE_MS - elapsed);
          return;
        }
        notifyFooter();
      };

      const yieldBetweenBatches = () =>
        new Promise<void>((resolve) => {
          const elapsed = Date.now() - lastScrollAtRef.current;
          const delay = elapsed < SCROLL_IDLE_MS ? SCROLL_IDLE_MS - elapsed : 30;
          batchYieldTimer = window.setTimeout(() => {
            batchYieldTimer = undefined;
            resolve();
          }, delay);
        });

      prefetchInFlightRef.current = true;
      setEventsLoading(true);
      notifyFooter();

      const runPrefetch = async () => {
        const BATCH_SIZE = 6;
        const NOTIFY_EVERY_BATCHES = 8;
        try {
          for (let i = 0, batchIdx = 0; i < missing.length; i += BATCH_SIZE, batchIdx++) {
            if (cancelled) return;
            if (batchIdx > 0) {
              await yieldBetweenBatches();
              if (cancelled) return;
            }
            const slice = missing.slice(i, i + BATCH_SIZE);
            const resolved = await Promise.all(
              slice.map(async (ev) => {
                try {
                  const card = await load(ev.path);
                  return { path: ev.path, card };
                } catch {
                  return { path: ev.path, card: null };
                }
              }),
            );
            if (cancelled) return;
            for (const item of resolved) {
              if (item.card) {
                prefetchedCardsRef.current[item.path] = item.card;
              }
            }
            if ((batchIdx + 1) % NOTIFY_EVERY_BATCHES === 0) {
              notifyFooterWhenIdle();
            }
          }
        } finally {
          if (!cancelled) {
            prefetchInFlightRef.current = false;
            setEventsLoading(false);
            notifyFooterWhenIdle();
          }
        }
      };

      void runPrefetch();
      return () => {
        cancelled = true;
        if (notifyTimer !== undefined) {
          window.clearTimeout(notifyTimer);
        }
        if (batchYieldTimer !== undefined) {
          window.clearTimeout(batchYieldTimer);
        }
      };
    }, [footerRawForPrefetch, props.loadEventCard, isSourceMode, props.isEvent]);

    useEffect(() => {
      const scroller = viewRef.current?.scrollDOM;
      if (!scroller) return;
      const target = initialScrollTopRef.current;

      const markUserScrolled = () => {
        userScrolledRef.current = true;
        restoringScrollRef.current = false;
        lastScrollAtRef.current = Date.now();
      };

      const onScroll = () => {
        const currentTop = scroller.scrollTop;
        if (restoringScrollRef.current && !userScrolledRef.current) {
          if (currentTop <= target + 2) {
            return;
          }
          restoringScrollRef.current = false;
        }
        lastScrollAtRef.current = Date.now();
        onScrollChangeRef.current?.(currentTop);
      };

      scroller.addEventListener("scroll", onScroll, { passive: true });
      scroller.addEventListener("wheel", markUserScrolled, { passive: true });
      scroller.addEventListener("pointerdown", markUserScrolled, { passive: true });
      scroller.addEventListener("touchstart", markUserScrolled, { passive: true });
      scroller.addEventListener("keydown", markUserScrolled, { passive: true });

      if (target <= 0) {
        return () => {
          scroller.removeEventListener("scroll", onScroll);
          scroller.removeEventListener("wheel", markUserScrolled);
          scroller.removeEventListener("pointerdown", markUserScrolled);
          scroller.removeEventListener("touchstart", markUserScrolled);
          scroller.removeEventListener("keydown", markUserScrolled);
        };
      }

      let settleTimer: number | undefined;
      let observer: ResizeObserver | undefined;

      const scheduleSettle = () => {
        if (settleTimer !== undefined) {
          window.clearTimeout(settleTimer);
        }
        settleTimer = window.setTimeout(() => {
          if (scroller.scrollTop >= target - 2) {
            restoringScrollRef.current = false;
            observer?.disconnect();
          }
        }, 400);
      };

      const applyScroll = () => {
        if (userScrolledRef.current || !restoringScrollRef.current) return;
        scroller.scrollTop = target;
        scheduleSettle();
      };

      applyScroll();
      const raf = window.requestAnimationFrame(applyScroll);
      const contentEl = viewRef.current?.contentDOM;
      if (contentEl && typeof ResizeObserver !== "undefined") {
        observer = new ResizeObserver(() => {
          if (userScrolledRef.current || !restoringScrollRef.current) {
            observer?.disconnect();
            return;
          }
          applyScroll();
        });
        observer.observe(contentEl);
      }
      return () => {
        if (settleTimer !== undefined) {
          window.clearTimeout(settleTimer);
        }
        scroller.removeEventListener("scroll", onScroll);
        scroller.removeEventListener("wheel", markUserScrolled);
        scroller.removeEventListener("pointerdown", markUserScrolled);
        scroller.removeEventListener("touchstart", markUserScrolled);
        scroller.removeEventListener("keydown", markUserScrolled);
        window.cancelAnimationFrame(raf);
        observer?.disconnect();
      };
    }, []);

    const runCommand = (command: (view: EditorView) => boolean) => {
      const view = viewRef.current;
      if (view) command(view);
    };

    return (
      <div
        className="bd-markdown-editor"
        style={{
          position: "relative",
          display: "flex",
          flexDirection: "column",
          height: "100%",
          minHeight: "100%",
        }}
      >
        <div
          className="bd-editor-banner"
          style={{
            flexShrink: 0,
            display: "flex",
            justifyContent: "flex-end",
            alignItems: "center",
            gap: "6px",
            padding: "0 29px 0 6px",
            lineHeight: 1,
            background: "var(--bd-bg-app, #181a1f)",
          }}
        >
          {eventsLoading && (
            <span
              data-testid="editor-loading-events-indicator"
              role="status"
              style={{
                fontSize: "12px",
                fontWeight: 700,
                color: "var(--bd-pill-text, #e5c07b)",
                marginRight: "auto",
              }}
            >
              Loading events...
            </span>
          )}
          {!props.isEvent && (
            <button
              type="button"
              aria-label="Jump to Events"
              title="Jump to Events"
              onClick={() => {
                const view = viewRef.current;
                if (view) {
                  let targetLine = view.state.doc.line(view.state.doc.lines);
                  for (let ln = 1; ln <= view.state.doc.lines; ln++) {
                    const line = view.state.doc.line(ln);
                    const trimmed = line.text.trim();
                    if (trimmed === "## Events") {
                      targetLine = line;
                      break;
                    }
                    if (trimmed === "<!-- braindump:events:start -->" && ln < view.state.doc.lines) {
                      targetLine = view.state.doc.line(ln + 1);
                      break;
                    }
                  }
                  view.dispatch({
                    selection: { anchor: targetLine.from },
                    effects: EditorView.scrollIntoView(targetLine.from, { y: "start" }),
                  });
                  view.focus();
                }
                const footerEl = containerRef.current
                  ?.closest(".bd-markdown-editor")
                  ?.querySelector(".bd-note-events-footer");
                if (footerEl && typeof footerEl.scrollIntoView === "function") {
                  footerEl.scrollIntoView({ behavior: "smooth", block: "start" });
                }
              }}
              style={{
                background: "transparent",
                border: "none",
                color: "var(--bd-text-muted, #9da5b4)",
                cursor: "pointer",
                display: "inline-flex",
                alignItems: "center",
                padding: 0,
                lineHeight: 1,
              }}
            >
              <ThemeIcon name="calendar" size={14} />
            </button>
          )}
          {props.onOpenProperties && (
            <button
              type="button"
              aria-label="Edit Properties"
              title="Properties"
              onClick={props.onOpenProperties}
              style={{
                background: "transparent",
                border: "none",
                color: "var(--bd-text-muted, #9da5b4)",
                cursor: "pointer",
                display: "inline-flex",
                alignItems: "center",
                padding: 0,
                lineHeight: 1,
              }}
            >
              <ThemeIcon name="properties" size={14} />
            </button>
          )}
          <button
            type="button"
            aria-label="Toggle Source Mode"
            aria-pressed={isSourceMode}
            title={isSourceMode ? "Switch to Live Preview" : "Switch to Source Mode"}
            onClick={() => setInternalSourceMode((prev) => !prev)}
            style={{
              background: "transparent",
              border: "none",
              color: isSourceMode
                ? "var(--bd-link-color, #61afef)"
                : "var(--bd-text-muted, #9da5b4)",
              cursor: "pointer",
              display: "inline-flex",
              alignItems: "center",
              padding: 0,
              lineHeight: 1,
            }}
          >
            <ThemeIcon name="sourceMode" size={14} />
          </button>
        </div>
        {selection.hasSelection && (
          <HighlightToolbar
            activeColor={selection.activeColor}
            onApplyColor={(color) => runCommand(setHighlightColorCommand(color))}
            onRemove={() => runCommand(removeHighlightCommand)}
          />
        )}
        <div
          ref={containerRef}
          data-file-drop-target="true"
          style={{
            flex: 1,
            display: "flex",
            flexDirection: "column",
            minHeight: 0,
            overflow: "hidden",
          }}
        />
      </div>
    );
  },
);
