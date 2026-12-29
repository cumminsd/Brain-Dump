import {
  addCursorAbove,
  addCursorBelow,
  defaultKeymap,
  history,
  historyKeymap,
  indentWithTab,
} from "@codemirror/commands";
import type { CompletionContext, CompletionResult } from "@codemirror/autocomplete";
import { markdown, markdownLanguage } from "@codemirror/lang-markdown";
import { HighlightStyle, indentUnit, syntaxHighlighting } from "@codemirror/language";
import {
  Annotation,
  Compartment,
  EditorSelection,
  EditorState,
  Prec,
  type StateEffect,
  StateField,
  Text,
} from "@codemirror/state";
import {
  Decoration,
  type DecorationSet,
  EditorView,
  ViewPlugin,
  type ViewUpdate,
  WidgetType,
  drawSelection,
  dropCursor,
  keymap,
  lineNumbers,
} from "@codemirror/view";
import { tags } from "@lezer/highlight";
import { forwardRef, useCallback, useEffect, useImperativeHandle, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { EventCategorySelect } from "../features/EventCategorySelect";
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
import { autoCloseMarkdownExtension } from "./autoCloseMarkdown";
import { emojiCompletionExtension } from "./emojiCompletion";
import {
  orderedListRenumberExtension,
  skipOrderedListRenumber,
} from "./orderedListRenumber";
import { createTodoPropertyCompletionSource } from "./todoPropertyCompletion";
import {
  createWikiLinkCompletionSource,
  wikiLinkAddToOptions,
} from "./wikiLinkCompletion";
import { HighlightToolbar } from "./HighlightToolbar";
import {
  highlightExtension,
  highlightsAtSelection,
  removeHighlightCommand,
  setHighlightColorCommand,
  type HighlightColor,
} from "./highlightExtension";
import { isSelectionInFencedCodeBlock, livePreviewExtension } from "./livePreviewExtension";
import { buildMarkdownTableSkeleton } from "./markdownTable";
import {
  todoPillExtension,
  type TodoPropertyClickEvent,
  type TodoToggleEvent,
} from "./todoPillExtension";
import { wikiLinkExtension, type EmbedDescriptor } from "./wikiLinkExtension";
import type { TimeFormat } from "../features/dateHelpers";
import { formatDuration } from "../features/RecorderPanel";
import { findMatchOffsets } from "../features/highlightText";
import { MarkdownPreviewProvider } from "../features/MarkdownPreviewContext";
import { NoteEventsFooter } from "../features/NoteEventsFooter";
import type { DailyEventEntry, EventSortOrder, LinkedEventEntry } from "../features/types";
import { DocumentFindBar } from "./DocumentFindBar";
import { protectedEventsFooterSpanField } from "./eventsFooterParser";
import {
  extractEventTranscript,
  extractTranscriptSpeakers,
  parseEventAudioPaths,
} from "./eventRecordings";
import {
  docSearchHighlightField,
  setDocSearchHighlightsEffect,
  useDocumentSearch,
} from "./useDocumentSearch";
import { useEventFooterPrefetch } from "./useEventFooterPrefetch";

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
  /** Disable DOM file-drop import when the host (e.g. Wails WindowFilesDropped) already handles OS file drops. */
  nativeFileDropEnabled?: boolean;
  fileImportMode?: AssetImportMode;
  resolveUrlTitle?: (url: string) => Promise<string | null | undefined>;
  onClipboardError?: (error: unknown) => void;
  showLineNumbers?: boolean;
  timeFormat?: TimeFormat;
  noteEventsSortOrder?: EventSortOrder;
  sourceMode?: boolean;
  onOpenProperties?: () => void;
  onPrint?: (linkedEvents: LinkedEventEntry[]) => void;
  isEvent?: boolean;
  recordingState?: "idle" | "this-event" | "other-event";
  recordingPaused?: boolean;
  recordingElapsedSeconds?: number;
  onToggleRecording?: () => Promise<void> | void;
  onTogglePauseRecording?: () => Promise<void> | void;
  onTranscribeRecording?: (audioPath: string) => Promise<void> | void;
  onDeleteRecording?: (audioPath: string) => Promise<void> | void;
  onExportRecording?: (audioPath: string, format: string) => Promise<void> | void;
  onLoadRecordingUrl?: (audioPath: string) => Promise<string>;
  audioExportFormats?: string[];
  onSummarizeTranscript?: (transcriptText: string) => Promise<void> | void;
  onRenameTranscriptSpeaker?: (oldName: string, newName: string) => void;
  eventCategory?: string;
  onChangeEventCategory?: (category: string) => void;
  initialScrollTop?: number;
  onScrollChange?: (scrollTop: number) => void;
  initialCursor?: { line: number; column: number };
  onCursorChange?: (cursor: { line: number; column: number }) => void;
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
  /** Render in non-editable live-preview mode without editor chrome/toolbar. */
  readOnly?: boolean;
  /** Highlight search matches when used in readOnly preview mode. */
  externalSearch?: {
    query: string;
    caseSensitive: boolean;
    activeMatchIndex: number | null;
  };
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
        height: "auto",
        minHeight: "100%",
      },
      ".cm-scroller": {
        overflow: "visible",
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
      ".cm-bd-selection-cursor": {
        display: "inline-block",
        width: "0",
        height: "1.15em",
        verticalAlign: "text-bottom",
        borderLeft: "2px solid var(--bd-link-color, #61afef)",
        pointerEvents: "none",
      },
      ".cm-scroller > .cm-selectionLayer": {
        zIndex: "1 !important",
        pointerEvents: "none",
      },
      ".cm-content ::selection": {
        backgroundColor: "transparent !important",
      },
      ".cm-selectionBackground, &.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground":
        {
          backgroundColor: `${isDark ? "rgba(97, 175, 239, 0.24)" : "rgba(37, 99, 235, 0.20)"} !important`,
        },
      ".cm-gutters": {
        backgroundColor: "var(--bd-bg-app, #181a1f)",
        color: "var(--bd-text-faint, #5c6370)",
        borderRight: "1px solid var(--bd-border, #282c34)",
        paddingLeft: "16px",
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
        borderRadius: "8px",
        color: "var(--bd-text, #dcdfe4)",
        fontFamily: SYSTEM_UI_FONT_FAMILY,
        fontSize: "var(--bd-font-size-system, 13px)",
        maxWidth: "420px",
      },
      ".cm-tooltip.cm-tooltip-autocomplete > ul": {
        padding: "8px",
        fontFamily: SYSTEM_UI_FONT_FAMILY,
        maxHeight: "260px",
      },
      ".cm-tooltip.cm-tooltip-autocomplete > ul > li": {
        padding: "8px 12px",
        borderRadius: "5px",
        marginBottom: "8px",
      },
      ".cm-tooltip.cm-tooltip-autocomplete > ul > li:last-child": {
        marginBottom: "0",
      },
      ".cm-tooltip.cm-tooltip-autocomplete > ul > li:has(.cm-bd-wiki-subtitle), .cm-tooltip.cm-tooltip-autocomplete > ul > li:has(.cm-bd-wiki-alias-icon)":
        {
          display: "flex",
          flexWrap: "wrap",
          alignItems: "center",
          columnGap: "12px",
          rowGap: "4px",
        },
      ".cm-completionIcon-wiki-file, .cm-completionIcon-wiki-alias": {
        display: "none",
      },
      ".cm-tooltip.cm-tooltip-autocomplete > ul > li:has(.cm-bd-wiki-subtitle) .cm-completionLabel, .cm-tooltip.cm-tooltip-autocomplete > ul > li:has(.cm-bd-wiki-alias-icon) .cm-completionLabel":
        {
          order: "1",
          fontFamily: SYSTEM_UI_FONT_FAMILY,
          fontSize: "13px",
          lineHeight: "1.35",
        },
      ".cm-tooltip-autocomplete .cm-completionMatchedText": {
        fontWeight: "700",
        textDecoration: "none",
        color: isDark ? "#ffffff" : "#111827",
      },
      ".cm-tooltip-autocomplete ul li[aria-selected]": {
        backgroundColor: "rgba(97, 175, 239, 0.3)",
        color: isDark ? "#ffffff" : "#111827",
      },
      ".cm-bd-wiki-subtitle": {
        order: "3",
        flexBasis: "100%",
        fontSize: "11px",
        lineHeight: "1.25",
        color: "var(--bd-text-muted, #9da5b4)",
        whiteSpace: "nowrap",
        overflow: "hidden",
        textOverflow: "ellipsis",
      },
      ".cm-bd-wiki-alias-icon": {
        order: "2",
        marginLeft: "auto",
        display: "inline-flex",
        alignItems: "center",
        flexShrink: "0",
        color: "var(--bd-text-muted, #9da5b4)",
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

class SelectionHeadCursorWidget extends WidgetType {
  eq(): boolean {
    return true;
  }
  toDOM(): HTMLElement {
    const span = document.createElement("span");
    span.className = "cm-bd-selection-cursor";
    span.setAttribute("aria-hidden", "true");
    return span;
  }
}

const selectionHeadWidget = Decoration.widget({
  widget: new SelectionHeadCursorWidget(),
  side: 1,
});

function buildSelectionHeadDecorations(state: EditorState): DecorationSet {
  const ranges = state.selection.ranges
    .filter((r) => !r.empty)
    .map((r) => selectionHeadWidget.range(r.head));
  return ranges.length > 0 ? Decoration.set(ranges, true) : Decoration.none;
}

const selectionHeadCursorPlugin = ViewPlugin.fromClass(
  class {
    decorations: DecorationSet;
    constructor(view: EditorView) {
      this.decorations = buildSelectionHeadDecorations(view.state);
    }
    update(update: ViewUpdate) {
      if (update.docChanged || update.selectionSet) {
        this.decorations = buildSelectionHeadDecorations(update.view.state);
      }
    }
  },
  { decorations: (v) => v.decorations },
);

const hiddenEventsFooterField = StateField.define<DecorationSet>({
  create(state) {
    const span = state.field(protectedEventsFooterSpanField);
    return span ? Decoration.set([Decoration.replace({ block: true }).range(span.from, span.to)]) : Decoration.none;
  },
  update(deco, tr) {
    if (!tr.docChanged) return deco;
    const span = tr.state.field(protectedEventsFooterSpanField);
    return span ? Decoration.set([Decoration.replace({ block: true }).range(span.from, span.to)]) : Decoration.none;
  },
  provide: (f) => EditorView.decorations.from(f),
});

function findFrontmatterEndOffset(state: EditorState): number {
  if (state.doc.length < 7) return 0;
  const head = state.doc.sliceString(0, Math.min(state.doc.length, 4096));
  const match = head.match(/^---\r?\n[\s\S]*?\r?\n---/);
  return match ? match[0].length : 0;
}

function findProtectedFrontmatterEnd(state: EditorState): number {
  const fmEnd = findFrontmatterEndOffset(state);
  if (fmEnd <= 0) return 0;
  const tail = state.doc.sliceString(fmEnd, Math.min(state.doc.length, fmEnd + 2));
  const nl = tail.match(/^\r?\n/);
  return fmEnd + (nl ? nl[0].length : 0);
}

function clampSelectionToBody(state: EditorState, selection: EditorSelection): EditorSelection | null {
  const protectedEnd = findProtectedFrontmatterEnd(state);
  if (protectedEnd <= 0) return null;
  let changed = false;
  const clampedRanges = selection.ranges.map((r) => {
    if (r.anchor >= protectedEnd && r.head >= protectedEnd) return r;
    changed = true;
    return EditorSelection.range(
      Math.max(protectedEnd, r.anchor),
      Math.max(protectedEnd, r.head),
    );
  });
  return changed ? EditorSelection.create(clampedRanges, selection.mainIndex) : null;
}

const hiddenFrontmatterProtectionFilter = EditorState.transactionFilter.of((tr) => {
  if (tr.docChanged && !tr.annotation(externalValue)) {
    const protectedEnd = findProtectedFrontmatterEnd(tr.startState);
    if (protectedEnd > 0) {
      const kept: { from: number; to: number; insert: string }[] = [];
      let modified = false;
      tr.changes.iterChanges((fromA, toA, _fromB, _toB, inserted) => {
        if (toA < protectedEnd || (fromA < protectedEnd && toA === protectedEnd)) {
          modified = true;
          return;
        }
        if (fromA < protectedEnd) {
          modified = true;
          kept.push({ from: protectedEnd, to: toA, insert: inserted.toString() });
          return;
        }
        kept.push({ from: fromA, to: toA, insert: inserted.toString() });
      });
      if (modified) {
        if (kept.length === 0) {
          const clamped = clampSelectionToBody(tr.startState, tr.selection ?? tr.startState.selection);
          return clamped ? [{ selection: clamped }] : [];
        }
        const nextTr = tr.startState.update({
          changes: kept,
          selection: tr.selection,
          effects: tr.effects,
          scrollIntoView: tr.scrollIntoView,
        });
        const clamped = clampSelectionToBody(nextTr.state, nextTr.state.selection);
        if (clamped) {
          return tr.startState.update({
            changes: kept,
            selection: clamped,
            effects: tr.effects,
            scrollIntoView: tr.scrollIntoView,
          });
        }
        return [nextTr];
      }
    }
  }
  const clamped = clampSelectionToBody(tr.state, tr.state.selection);
  if (clamped) {
    return tr.startState.update({
      changes: tr.changes,
      selection: clamped,
      effects: tr.effects,
      scrollIntoView: tr.scrollIntoView,
      annotations: tr.annotation(externalValue) ? externalValue.of(true) : undefined,
    });
  }
  return tr;
});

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
  let hasSelection = false;
  let activeColor: HighlightColor | null = null;
  for (const r of state.selection.ranges) {
    if (isSelectionInFencedCodeBlock(state.doc, r.from, r.to, { allowMarkdownFences: true })) {
      continue;
    }
    const highlight = highlightsAtSelection(state, r.from, r.to)[0];
    if (!r.empty || highlight !== undefined) {
      hasSelection = true;
      if (activeColor === null && highlight) {
        activeColor = highlight.color;
      }
    }
  }
  return { hasSelection, activeColor };
}

/**
 * CodeMirror 6 lossless Live Preview Markdown editor. Callback props are read
 * through a ref so changing them never rebuilds the editor.
 */
const fallbackCodeBlockRegistry = createDefaultCodeBlockRegistry();

export const MarkdownLiveEditor = forwardRef<MarkdownLiveEditorHandle, MarkdownLiveEditorProps>(
  function MarkdownLiveEditor(props, ref) {
    const dropTargetRef = useRef<HTMLDivElement>(null);
    const scrollerRef = useRef<HTMLDivElement>(null);
    const containerRef = useRef<HTMLDivElement>(null);
    const viewRef = useRef<EditorView | null>(null);
    const initialScrollTopRef = useRef(props.initialScrollTop ?? 0);
    const restoringScrollRef = useRef((props.initialScrollTop ?? 0) > 0);
    const userScrolledRef = useRef(false);
    const lastScrollAtRef = useRef(0);
    const onScrollChangeRef = useRef(props.onScrollChange);
    onScrollChangeRef.current = props.onScrollChange;
    const lineNumbersCompartmentRef = useRef(new Compartment());
    const frontmatterCompartmentRef = useRef(new Compartment());
    const themeCompartmentRef = useRef(new Compartment());
    const livePreviewCompartmentRef = useRef(new Compartment());
    const wikiLinkCompartmentRef = useRef(new Compartment());
    const highlightCompartmentRef = useRef(new Compartment());
    const todoPillCompartmentRef = useRef(new Compartment());
    const sourceModeCompartmentRef = useRef(new Compartment());
    const noteEventsCompartmentRef = useRef(new Compartment());
    const readOnlyCompartmentRef = useRef(new Compartment());
    const propsRef = useRef(props);
    // Last text the editor itself reported; lets the value effect skip re-serializing on echo.
    const lastEmittedRef = useRef<string | null>(null);
    const [internalSourceMode, setInternalSourceMode] = useState(false);
    const isSourceMode = props.sourceMode ?? internalSourceMode;
    const [recordingBusy, setRecordingBusy] = useState(false);
    const [transcribingPath, setTranscribingPath] = useState<string | null>(null);
    const [deletingPath, setDeletingPath] = useState<string | null>(null);
    const [playbackUrls, setPlaybackUrls] = useState<Record<string, string>>({});
    const [loadingPlaybackPath, setLoadingPlaybackPath] = useState<string | null>(null);
    const [recordingActionError, setRecordingActionError] = useState<string | null>(null);
    const [summarizingTranscript, setSummarizingTranscript] = useState(false);
    const [summarizeError, setSummarizeError] = useState<string | null>(null);
    const [renamingSpeaker, setRenamingSpeaker] = useState<string | null>(null);
    const [speakerDraft, setSpeakerDraft] = useState("");
    const eventAudioPaths = props.isEvent ? parseEventAudioPaths(props.value) : [];
    const transcriptSpeakers = props.isEvent ? extractTranscriptSpeakers(props.value) : [];
    const eventTranscriptText = props.isEvent ? extractEventTranscript(props.value) : "";
    const showEventMediaBar =
      props.isEvent &&
      !props.readOnly &&
      (eventAudioPaths.length > 0 ||
        (transcriptSpeakers.length > 0 && Boolean(props.onRenameTranscriptSpeaker)) ||
        (eventTranscriptText.length > 0 && Boolean(props.onSummarizeTranscript)));
    const [selection, setSelection] = useState<SelectionInfo>({
      hasSelection: false,
      activeColor: null,
    });
    const [editorContextMenu, setEditorContextMenu] = useState<{
      x: number;
      y: number;
      insertPos: number;
    } | null>(null);
    const editorContextMenuRef = useRef<HTMLDivElement | null>(null);
    const [tableMenu, setTableMenu] = useState<{ x: number; y: number; insertPos: number } | null>(
      null,
    );
    const [tableRows, setTableRows] = useState("3");
    const [tableCols, setTableCols] = useState("3");
    const tableMenuRef = useRef<HTMLDivElement | null>(null);

    useEffect(() => {
      if (!editorContextMenu) return;
      const onMouseDown = (ev: MouseEvent) => {
        if (
          editorContextMenuRef.current &&
          !editorContextMenuRef.current.contains(ev.target as Node)
        ) {
          setEditorContextMenu(null);
        }
      };
      const onKeyDown = (ev: KeyboardEvent) => {
        if (ev.key === "Escape") setEditorContextMenu(null);
      };
      window.addEventListener("mousedown", onMouseDown);
      window.addEventListener("keydown", onKeyDown);
      return () => {
        window.removeEventListener("mousedown", onMouseDown);
        window.removeEventListener("keydown", onKeyDown);
      };
    }, [editorContextMenu]);

    useEffect(() => {
      if (!tableMenu) return;
      const onMouseDown = (ev: MouseEvent) => {
        if (tableMenuRef.current && !tableMenuRef.current.contains(ev.target as Node)) {
          setTableMenu(null);
        }
      };
      const onKeyDown = (ev: KeyboardEvent) => {
        if (ev.key === "Escape") setTableMenu(null);
      };
      window.addEventListener("mousedown", onMouseDown);
      window.addEventListener("keydown", onKeyDown);
      return () => {
        window.removeEventListener("mousedown", onMouseDown);
        window.removeEventListener("keydown", onKeyDown);
      };
    }, [tableMenu]);

    const handleInsertTable = useCallback(() => {
      const view = viewRef.current;
      if (!view || !tableMenu) return;
      const rows = Math.max(2, Math.min(50, Number(tableRows) || 3));
      const cols = Math.max(1, Math.min(20, Number(tableCols) || 3));
      const skeleton = buildMarkdownTableSkeleton(rows, cols);
      const pos = Math.max(0, Math.min(view.state.doc.length, tableMenu.insertPos));
      const line = view.state.doc.lineAt(pos);
      const insertAt = line.text.trim() === "" ? line.from : line.to;
      const prefix = line.text.trim() === "" ? "" : "\n";
      const text = `${prefix}${skeleton}`;
      view.dispatch({
        changes: {
          from: line.text.trim() === "" ? line.from : insertAt,
          to: line.text.trim() === "" ? line.to : insertAt,
          insert: text,
        },
        selection: EditorSelection.cursor(insertAt + prefix.length + 2),
        userEvent: "input",
      });
      setTableMenu(null);
      view.focus();
    }, [tableCols, tableMenu, tableRows]);

    propsRef.current = props;

    const { hasFooter, footerEvents, eventsLoading } = useEventFooterPrefetch({
      value: props.value,
      isEvent: Boolean(props.isEvent),
      isSourceMode,
      loadEventCard: props.loadEventCard,
      lastScrollAtRef,
      viewRef,
    });

    const cancelScrollRestore = useCallback(() => {
      restoringScrollRef.current = false;
      userScrolledRef.current = true;
    }, []);

    const search = useDocumentSearch({
      viewRef,
      isSourceMode,
      isEvent: Boolean(props.isEvent),
      footerEvents,
      onBeforeSearchScroll: cancelScrollRestore,
    });
    const findOpenRef = useRef(false);
    findOpenRef.current = search.findOpen;
    const openFindBarRef = useRef(search.openFindBar);
    openFindBarRef.current = search.openFindBar;
    const bumpDocVersionRef = useRef(search.bumpDocVersion);
    bumpDocVersionRef.current = search.bumpDocVersion;

    useEffect(() => {
      if (props.readOnly) return undefined;
      const rootEl = dropTargetRef.current;
      const paneEl =
        rootEl?.closest<HTMLElement>('[data-testid^="workspace-pane-body-"]') ??
        rootEl?.closest<HTMLElement>('[data-testid^="workspace-pane-"]');
      if (!paneEl) return undefined;
      const onOpenFind = (ev: Event) => {
        const detail = (ev as CustomEvent<{ withReplace?: boolean }>).detail;
        openFindBarRef.current(Boolean(detail?.withReplace));
      };
      paneEl.addEventListener("braindump:open-find", onOpenFind);
      return () => paneEl.removeEventListener("braindump:open-find", onOpenFind);
    }, [props.readOnly]);

    useImperativeHandle(ref, () => ({ getView: () => viewRef.current }), []);

    useEffect(() => {
      const parent = containerRef.current;
      if (!parent) return undefined;
      const initial = propsRef.current;
      const latest = () => propsRef.current;
      const initialDoc = Text.of(initial.value.split(/\r?\n/));
      let initialSelection: EditorSelection | undefined;
      if (initial.initialCursor && (initial.initialCursor.line > 1 || initial.initialCursor.column > 1)) {
        const clampedLine = Math.max(1, Math.min(initialDoc.lines, Math.floor(initial.initialCursor.line)));
        const lineObj = initialDoc.line(clampedLine);
        const clampedCol = Math.max(1, Math.min(lineObj.length + 1, Math.floor(initial.initialCursor.column)));
        initialSelection = EditorSelection.single(lineObj.from + clampedCol - 1);
      }
      let lastEmittedCursorKey = "";
      const view = new EditorView({
        parent,
        state: EditorState.create({
          doc: initialDoc,
          selection: initialSelection,
          extensions: [
            history(),
            Prec.high(
              keymap.of([
                {
                  key: "Enter",
                  run: (edView) => {
                    const sel = edView.state.selection.main;
                    if (
                      !sel.empty ||
                      isSelectionInFencedCodeBlock(edView.state.doc, sel.from, sel.to, {
                        allowMarkdownFences: true,
                      })
                    ) {
                      return false;
                    }
                    const line = edView.state.doc.lineAt(sel.head);
                    const bqMatch = /^(\s*(?:>\s*)+)(.*)$/.exec(line.text);
                    const quotePrefix = bqMatch
                      ? bqMatch[1].endsWith(" ")
                        ? bqMatch[1]
                        : `${bqMatch[1]} `
                      : "";
                    const innerText = bqMatch ? bqMatch[2] : line.text;

                    const todoMatch = /^(\s*[-*])\s+\[[ xX]\]\s*(.*)$/.exec(innerText);
                    const bulletMatch = todoMatch ? null : /^(\s*[-*+])\s+(.*)$/.exec(innerText);
                    const orderedMatch =
                      todoMatch || bulletMatch ? null : /^(\s*)(\d+)\.\s+(.*)$/.exec(innerText);

                    let rest: string | null = null;
                    let nextPrefix = "";
                    let isNestedListInQuote = false;
                    if (todoMatch) {
                      rest = todoMatch[2];
                      nextPrefix = `${quotePrefix}${todoMatch[1]} [ ] `;
                      isNestedListInQuote = Boolean(bqMatch);
                    } else if (bulletMatch) {
                      rest = bulletMatch[2];
                      nextPrefix = `${quotePrefix}${bulletMatch[1]} `;
                      isNestedListInQuote = Boolean(bqMatch);
                    } else if (orderedMatch) {
                      rest = orderedMatch[3];
                      nextPrefix = `${quotePrefix}${orderedMatch[1]}${Number(orderedMatch[2]) + 1}. `;
                      isNestedListInQuote = Boolean(bqMatch);
                    } else if (bqMatch) {
                      rest = bqMatch[2];
                      nextPrefix = quotePrefix;
                    }
                    if (rest === null) return false;
                    if (rest.trim().length === 0) {
                      const exitText = isNestedListInQuote ? quotePrefix : "";
                      edView.dispatch({
                        changes: { from: line.from, to: line.to, insert: exitText },
                        selection: { anchor: line.from + exitText.length },
                      });
                      return true;
                    }
                    const insert = `\n${nextPrefix}`;
                    edView.dispatch({
                      changes: { from: sel.head, to: sel.head, insert },
                      selection: { anchor: sel.head + insert.length },
                    });
                    return true;
                  },
                },
              ]),
            ),
            EditorState.allowMultipleSelections.of(true),
            indentUnit.of("  "),
            autoCloseMarkdownExtension(),
            orderedListRenumberExtension(),
            keymap.of([
              { key: "Ctrl-ArrowUp", run: addCursorAbove },
              { key: "Ctrl-ArrowDown", run: addCursorBelow },
              indentWithTab,
              ...defaultKeymap,
              ...historyKeymap,
            ]),
            drawSelection(),
            selectionHeadCursorPlugin,
            dropCursor(),
            EditorView.lineWrapping,
            readOnlyCompartmentRef.current.of([
              EditorState.readOnly.of(Boolean(initial.readOnly)),
              EditorView.editable.of(!initial.readOnly),
            ]),
            themeCompartmentRef.current.of(
              getEditorTheme(initial.themeMode === "light", Boolean(initial.sourceMode)),
            ),
            lineNumbersCompartmentRef.current.of(initial.showLineNumbers ? lineNumbers() : []),
            frontmatterCompartmentRef.current.of(
              initial.sourceMode ? [] : [hiddenFrontmatterField, hiddenFrontmatterProtectionFilter],
            ),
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
                    onOpenExternalUrl: (url) => latest().onOpenExternalUrl?.(url),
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
            protectedEventsFooterSpanField,
            noteEventsCompartmentRef.current.of(
              !initial.sourceMode && !initial.isEvent ? hiddenEventsFooterField : [],
            ),
            docSearchHighlightField,
            EditorState.transactionFilter.of((tr) => {
              if (latest().isEvent || tr.annotation(externalValue) || !tr.docChanged) {
                return tr;
              }
              const span = tr.startState.field(protectedEventsFooterSpanField);
              if (!span || span.from !== tr.startState.doc.lineAt(span.from).from) {
                return tr;
              }
              let rewritten = false;
              let insertedAtFooterStartLen = 0;
              const changes: { from: number; to: number; insert: string }[] = [];
              tr.changes.iterChanges((fromA, toA, _fromB, _toB, inserted) => {
                const text = inserted.toString();
                if (fromA === span.from && toA === span.from && text.length > 0 && !text.endsWith("\n")) {
                  rewritten = true;
                  insertedAtFooterStartLen = text.length;
                  changes.push({ from: fromA, to: toA, insert: `${text}\n\n` });
                  return;
                }
                changes.push({ from: fromA, to: toA, insert: text });
              });
              if (!rewritten) return tr;
              return tr.startState.update({
                changes,
                selection: EditorSelection.cursor(span.from + insertedAtFooterStartLen),
                effects: tr.effects,
                scrollIntoView: tr.scrollIntoView,
              });
            }),
            EditorState.changeFilter.of((tr) => {
              if (latest().isEvent || tr.annotation(externalValue)) {
                return true;
              }
              const span = tr.startState.field(protectedEventsFooterSpanField);
              if (!span) {
                return true;
              }
              let touchesFooter = false;
              tr.changes.iterChangedRanges((fromA, toA) => {
                if (fromA === toA) {
                  if (fromA > span.from && fromA <= span.to) {
                    touchesFooter = true;
                  }
                } else if (fromA < span.to && toA > span.from) {
                  touchesFooter = true;
                }
              });
              return !touchesFooter;
            }),
            emojiCompletionExtension(
              [
                createWikiLinkCompletionSource(() => latest().availableWikiTargets ?? []),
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
              ],
              { addToOptions: wikiLinkAddToOptions },
            ),
            clipboardHandlerExtension({
              onImportClipboardAsset: initial.onImportClipboardAsset
                ? (file, mode) => latest().onImportClipboardAsset!(file, mode)
                : undefined,
              handleFileDrop: !initial.nativeFileDropEnabled,
              fileImportMode: initial.fileImportMode,
              resolveUrlTitle: initial.resolveUrlTitle
                ? (url) => latest().resolveUrlTitle!(url)
                : undefined,
              onClipboardError: initial.onClipboardError
                ? (error) => latest().onClipboardError!(error)
                : undefined,
            }),
            EditorView.updateListener.of((update) => {
              if (update.docChanged && findOpenRef.current) {
                bumpDocVersionRef.current();
              }
              if (update.docChanged && !update.transactions.some((t) => t.annotation(externalValue))) {
                const onChange = latest().onChange;
                if (onChange) {
                  const text = update.state.doc.toString();
                  lastEmittedRef.current = text;
                  onChange(text);
                }
              }
              if (update.docChanged || update.selectionSet) {
                const next = readSelection(update.state);
                // Keep the previous object when nothing changed so typing does not re-render.
                setSelection((prev) =>
                  prev.hasSelection === next.hasSelection && prev.activeColor === next.activeColor ? prev : next,
                );
                if (update.selectionSet) {
                  const onCursorChange = latest().onCursorChange;
                  if (onCursorChange) {
                    const head = update.state.selection.main.head;
                    const lineObj = update.state.doc.lineAt(head);
                    const nextCursor = { line: lineObj.number, column: head - lineObj.from + 1 };
                    const cursorKey = `${nextCursor.line}:${nextCursor.column}`;
                    if (cursorKey !== lastEmittedCursorKey) {
                      lastEmittedCursorKey = cursorKey;
                      onCursorChange(nextCursor);
                    }
                  }
                }
              }
            }),
          ],
        }),
      });
      viewRef.current = view;
      if (!initial.sourceMode) {
        const clamped = clampSelectionToBody(view.state, view.state.selection);
        if (clamped) {
          view.dispatch({ selection: clamped });
        }
      }
      const hostPaneBody = parent.closest('[data-testid^="workspace-pane-body-"]');
      if (hostPaneBody && document.activeElement === hostPaneBody) {
        view.contentDOM.focus({ preventScroll: true });
      }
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
      const dropTargetEl = dropTargetRef.current ?? parent;
      dropTargetEl.addEventListener("braindump:files-dropped", onNativeFilesDropped);
      return () => {
        dropTargetEl.removeEventListener("braindump:files-dropped", onNativeFilesDropped);
        view.destroy();
        viewRef.current = null;
      };
    }, []);

    useEffect(() => {
      const view = viewRef.current;
      if (!view || props.value === lastEmittedRef.current) return;
      const oldText = view.state.doc.toString();
      if (props.value === oldText) return;
      lastEmittedRef.current = null;

      const curHead = view.state.selection.main.head;
      const curLine = view.state.doc.lineAt(curHead);
      const curCol = curHead - curLine.from;

      let prefix = 0;
      const minLen = Math.min(oldText.length, props.value.length);
      while (prefix < minLen && oldText[prefix] === props.value[prefix]) {
        prefix += 1;
      }
      let suffix = 0;
      while (
        suffix < minLen - prefix &&
        oldText[oldText.length - 1 - suffix] === props.value[props.value.length - 1 - suffix]
      ) {
        suffix += 1;
      }

      const nextDoc = Text.of(props.value.split("\n"));
      const targetLine = nextDoc.line(Math.min(nextDoc.lines, curLine.number));
      const targetPos = targetLine.from + Math.min(curCol, targetLine.length);

      view.dispatch({
        changes: {
          from: prefix,
          to: oldText.length - suffix,
          insert: props.value.slice(prefix, props.value.length - suffix),
        },
        selection: EditorSelection.cursor(targetPos),
        annotations: [externalValue.of(true), skipOrderedListRenumber.of(true)],
      });
    }, [props.value]);

    useEffect(() => {
      const view = viewRef.current;
      if (!view) return;
      view.dispatch({
        effects: readOnlyCompartmentRef.current.reconfigure([
          EditorState.readOnly.of(Boolean(props.readOnly)),
          EditorView.editable.of(!props.readOnly),
        ]),
      });
    }, [props.readOnly]);

    useEffect(() => {
      const view = viewRef.current;
      if (!view || !props.readOnly) return;
      const ext = props.externalSearch;
      if (!ext || !ext.query) {
        view.dispatch({ effects: setDocSearchHighlightsEffect.of(Decoration.none) });
        return;
      }
      const docText = view.state.doc.toString();
      const offsets = findMatchOffsets(docText, ext.query, ext.caseSensitive);
      const ranges = offsets.map((m, idx) =>
        Decoration.mark({
          class:
            ext.activeMatchIndex === idx
              ? "bd-search-match bd-search-match-active"
              : "bd-search-match",
        }).range(m.from, m.to),
      );
      const effects: StateEffect<unknown>[] = [
        setDocSearchHighlightsEffect.of(Decoration.set(ranges, true)),
      ];
      if (ext.activeMatchIndex !== null && offsets[ext.activeMatchIndex]) {
        effects.push(
          EditorView.scrollIntoView(offsets[ext.activeMatchIndex].from, { y: "center" }),
        );
      }
      view.dispatch({ effects });
    }, [props.readOnly, props.externalSearch, props.value]);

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
      view.dispatch({
        effects: readOnlyCompartmentRef.current.reconfigure([
          EditorState.readOnly.of(Boolean(props.readOnly)),
          EditorView.editable.of(!props.readOnly),
        ]),
      });
    }, [props.readOnly]);

    useEffect(() => {
      const view = viewRef.current;
      if (!view || !props.readOnly) return;
      const ext = props.externalSearch;
      if (!ext || !ext.query) {
        view.dispatch({ effects: setDocSearchHighlightsEffect.of(Decoration.none) });
        return;
      }
      const docText = view.state.doc.toString();
      const offsets = findMatchOffsets(docText, ext.query, ext.caseSensitive);
      const ranges = offsets.map((m, idx) =>
        Decoration.mark({
          class:
            ext.activeMatchIndex === idx
              ? "bd-search-match bd-search-match-active"
              : "bd-search-match",
        }).range(m.from, m.to),
      );
      const effects: StateEffect<unknown>[] = [
        setDocSearchHighlightsEffect.of(Decoration.set(ranges, true)),
      ];
      if (ext.activeMatchIndex !== null && offsets[ext.activeMatchIndex]) {
        effects.push(
          EditorView.scrollIntoView(offsets[ext.activeMatchIndex].from, { y: "center" }),
        );
      }
      view.dispatch({ effects });
    }, [props.readOnly, props.externalSearch, props.value]);

    useEffect(() => {
      const view = viewRef.current;
      if (!view) return;
      const isLight = props.themeMode === "light";
      const isSource = Boolean(isSourceMode);
      const clamped = !isSource ? clampSelectionToBody(view.state, view.state.selection) : null;
      view.dispatch({
        ...(clamped ? { selection: clamped } : {}),
        effects: [
          themeCompartmentRef.current.reconfigure(getEditorTheme(isLight, isSource)),
          frontmatterCompartmentRef.current.reconfigure(
            isSource ? [] : [hiddenFrontmatterField, hiddenFrontmatterProtectionFilter],
          ),
          sourceModeCompartmentRef.current.reconfigure(
            isSource ? buildSourceModeExtensions(isLight) : [],
          ),
          highlightCompartmentRef.current.reconfigure(isSource ? [] : highlightExtension()),
          livePreviewCompartmentRef.current.reconfigure(
            isSource
              ? []
              : livePreviewExtension({
                  highlighter: getDefaultHighlighter(isLight ? "light-plus" : "dark-plus"),
                  onOpenExternalUrl: (url) => propsRef.current.onOpenExternalUrl?.(url),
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
            !isSource && !props.isEvent ? hiddenEventsFooterField : [],
          ),
        ],
      });
    }, [isSourceMode, props.isEvent, props.themeMode, props.timeFormat]);

    useEffect(() => {
      const scroller = scrollerRef.current;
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

    const handleOpenEvent = useCallback((eventPath: string) => {
      propsRef.current.onOpenOrCreateWikiLink?.(eventPath, { newTab: true });
    }, []);

    const handleToggleEventTodo = useCallback((todoId: string, completed: boolean) => {
      return propsRef.current.onToggleEventTodo?.(todoId, completed);
    }, []);

    const runCommand = (cmd: (view: EditorView) => boolean) => {
      const view = viewRef.current;
      if (!view) return;
      cmd(view);
      view.focus();
    };

    if (props.readOnly) {
      return <div ref={containerRef} className="bd-markdown-readonly" />;
    }

    return (
      <div
        className="bd-markdown-editor"
        onKeyDown={(e) => {
          if (e.key === "Escape" && search.findOpen) {
            e.preventDefault();
            e.stopPropagation();
            search.closeFindBar();
            return;
          }
          const isMod = e.ctrlKey || e.metaKey;
          if (!isMod) return;
          const lower = e.key.toLowerCase();
          if (lower === "f" || lower === "h") {
            e.preventDefault();
            e.stopPropagation();
            search.openFindBar(lower === "h");
          }
        }}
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
                const footerEl = scrollerRef.current?.querySelector(".bd-note-events-footer") as HTMLElement | null;
                if (footerEl && scrollerRef.current) {
                  scrollerRef.current.scrollTop = Math.max(0, footerEl.offsetTop - 12);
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
          {props.isEvent && props.onToggleRecording && (
            <>
              {props.recordingState === "this-event" && props.onTogglePauseRecording && (
                <button
                  type="button"
                  aria-label={props.recordingPaused ? "Resume Recording" : "Pause Recording"}
                  title={props.recordingPaused ? "Resume Recording" : "Pause Recording"}
                  disabled={recordingBusy}
                  onClick={() => {
                    if (!props.onTogglePauseRecording || recordingBusy) return;
                    setRecordingActionError(null);
                    setRecordingBusy(true);
                    Promise.resolve(props.onTogglePauseRecording())
                      .catch((err: unknown) => {
                        setRecordingActionError(err instanceof Error ? err.message : String(err));
                      })
                      .finally(() => {
                        setRecordingBusy(false);
                      });
                  }}
                  style={{
                    background: props.recordingPaused
                      ? "rgba(229, 192, 123, 0.18)"
                      : "transparent",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    borderRadius: "4px",
                    color: props.recordingPaused
                      ? "var(--bd-warning-text, #e5c07b)"
                      : "var(--bd-text-muted, #9da5b4)",
                    cursor: recordingBusy ? "not-allowed" : "pointer",
                    display: "inline-flex",
                    alignItems: "center",
                    gap: "4px",
                    padding: "2px 6px",
                    fontSize: "11px",
                    lineHeight: 1,
                  }}
                >
                  <ThemeIcon name={props.recordingPaused ? "play" : "pause"} size={12} />
                  <span>{props.recordingPaused ? "Resume" : "Pause"}</span>
                </button>
              )}
              <button
                type="button"
                aria-label={props.recordingState === "this-event" ? "Stop Recording" : "Start Recording"}
                title={
                  props.recordingState === "this-event"
                    ? "Stop Recording"
                    : props.recordingState === "other-event"
                      ? "Recording active on another event"
                      : "Record Mic + Speaker"
                }
                disabled={recordingBusy || props.recordingState === "other-event"}
                onClick={() => {
                  if (!props.onToggleRecording || recordingBusy) return;
                  setRecordingActionError(null);
                  setRecordingBusy(true);
                  Promise.resolve(props.onToggleRecording())
                    .catch((err: unknown) => {
                      setRecordingActionError(err instanceof Error ? err.message : String(err));
                    })
                    .finally(() => {
                      setRecordingBusy(false);
                    });
                }}
                style={{
                  background:
                    props.recordingState === "this-event"
                      ? "rgba(224, 108, 117, 0.18)"
                      : "transparent",
                  border:
                    props.recordingState === "this-event"
                      ? "1px solid var(--bd-danger-text, #e06c75)"
                      : "none",
                  borderRadius: "4px",
                  color:
                    props.recordingState === "this-event"
                      ? "var(--bd-danger-text, #e06c75)"
                      : "var(--bd-text-muted, #9da5b4)",
                  cursor:
                    recordingBusy || props.recordingState === "other-event"
                      ? "not-allowed"
                      : "pointer",
                  display: "inline-flex",
                  alignItems: "center",
                  gap: "4px",
                  padding: props.recordingState === "this-event" ? "2px 6px" : "0",
                  fontSize: "11px",
                  fontVariantNumeric: "tabular-nums",
                  lineHeight: 1,
                  opacity: props.recordingState === "other-event" ? 0.45 : 1,
                }}
              >
                <ThemeIcon name="recorder" size={14} />
                {props.recordingState === "this-event" && (
                  <span>Stop ({formatDuration(props.recordingElapsedSeconds ?? 0)})</span>
                )}
              </button>
            </>
          )}
          {props.isEvent && props.onChangeEventCategory && (
            <EventCategorySelect
              compact
              category={props.eventCategory}
              onChange={props.onChangeEventCategory}
            />
          )}
          {props.onPrint && (
            <button
              type="button"
              aria-label="Export / Print PDF"
              title="Export / Print PDF"
              onClick={() => props.onPrint?.(footerEvents)}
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
              <ThemeIcon name="printer" size={14} />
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
        {search.findOpen && (
          <DocumentFindBar
            findInputRef={search.findInputRef}
            findQuery={search.findQuery}
            replaceQuery={search.replaceQuery}
            replaceOpen={search.replaceOpen}
            caseSensitive={search.caseSensitive}
            totalMatches={search.totalMatches}
            clampedMatchIdx={search.clampedMatchIdx}
            noteMatchCount={search.noteMatches.length}
            readOnly={Boolean(viewRef.current?.state.readOnly)}
            onFindQueryChange={search.setFindQuery}
            onReplaceQueryChange={search.setReplaceQuery}
            onToggleReplace={search.toggleReplace}
            onToggleCaseSensitive={search.toggleCaseSensitive}
            onStepMatch={search.stepMatch}
            onReplaceCurrent={search.handleReplaceCurrent}
            onReplaceAll={search.handleReplaceAll}
            onClose={search.closeFindBar}
          />
        )}
        {selection.hasSelection && (
          <HighlightToolbar
            activeColor={selection.activeColor}
            onApplyColor={(color) => runCommand(setHighlightColorCommand(color))}
            onRemove={() => runCommand(removeHighlightCommand)}
          />
        )}
        <div
          ref={dropTargetRef}
          data-file-drop-target="true"
          style={{
            flex: 1,
            display: "flex",
            flexDirection: "column",
            minHeight: 0,
            overflow: "hidden",
          }}
        >
          <div
            ref={scrollerRef}
            className="bd-editor-scroller"
            onContextMenu={(ev) => {
              if (props.readOnly) return;
              const view = viewRef.current;
              if (!view) return;
              ev.preventDefault();
              const pos =
                view.posAtCoords({ x: ev.clientX, y: ev.clientY }) ?? view.state.selection.main.head;
              setTableMenu(null);
              setEditorContextMenu({ x: ev.clientX, y: ev.clientY, insertPos: pos });
            }}
            style={{
              flex: 1,
              minHeight: 0,
              overflowY: "auto",
              overflowAnchor: "none",
              overscrollBehavior: "contain",
              display: "flex",
              flexDirection: "column",
            }}
          >
            <div ref={containerRef} style={{ flex: (hasFooter && !isSourceMode && !props.isEvent) || showEventMediaBar ? "0 0 auto" : "1 0 auto" }} />
            {showEventMediaBar && (
              <div
                data-testid="event-recordings-bar"
                style={{
                  margin: "12px 16px 24px 56px",
                  padding: "10px 12px",
                  border: "1px solid var(--bd-border, #2c313c)",
                  borderRadius: "6px",
                  background: "var(--bd-bg-elevated, #21252b)",
                  display: "flex",
                  flexDirection: "column",
                  gap: "8px",
                  fontSize: "12px",
                }}
              >
                {eventAudioPaths.length > 0 && (
                  <div style={{ display: "flex", flexDirection: "column", gap: "6px" }}>
                    <strong style={{ color: "var(--bd-text-strong, #ffffff)", fontSize: "12px" }}>
                      Recordings ({eventAudioPaths.length})
                    </strong>
                    {eventAudioPaths.map((audioPath) => {
                      const label = audioPath.split("/").pop() ?? audioPath;
                      const isTranscribing = transcribingPath === audioPath;
                      const isDeleting = deletingPath === audioPath;
                      const isLoadingPlay = loadingPlaybackPath === audioPath;
                      const playbackSrc = playbackUrls[audioPath];
                      const busy = transcribingPath !== null || deletingPath !== null;
                      return (
                        <div key={audioPath} style={{ display: "flex", flexDirection: "column", gap: "6px" }}>
                        <div
                          style={{
                            display: "flex",
                            alignItems: "center",
                            justifyContent: "space-between",
                            gap: "8px",
                          }}
                        >
                          <span style={{ color: "var(--bd-text, #dcdfe4)", overflow: "hidden", textOverflow: "ellipsis" }}>
                            {label}
                          </span>
                          <div style={{ display: "inline-flex", alignItems: "center", gap: "6px", flexShrink: 0 }}>
                            {props.onLoadRecordingUrl && (
                              <button
                                type="button"
                                className="bd-btn"
                                aria-label={playbackSrc ? `Hide player for ${label}` : `Play ${label}`}
                                disabled={busy || isLoadingPlay}
                                style={{ display: "inline-flex", alignItems: "center", gap: "4px" }}
                                onClick={() => {
                                  if (playbackSrc) {
                                    if (playbackSrc.startsWith("blob:") && typeof URL.revokeObjectURL === "function") {
                                      URL.revokeObjectURL(playbackSrc);
                                    }
                                    setPlaybackUrls((prev) => {
                                      const next = { ...prev };
                                      delete next[audioPath];
                                      return next;
                                    });
                                    return;
                                  }
                                  setRecordingActionError(null);
                                  setLoadingPlaybackPath(audioPath);
                                  Promise.resolve(props.onLoadRecordingUrl?.(audioPath))
                                    .then((url) => {
                                      if (url) {
                                        setPlaybackUrls((prev) => ({ ...prev, [audioPath]: url }));
                                      }
                                    })
                                    .catch((err: unknown) => {
                                      setRecordingActionError(err instanceof Error ? err.message : String(err));
                                    })
                                    .finally(() => {
                                      setLoadingPlaybackPath(null);
                                    });
                                }}
                              >
                                <ThemeIcon name="play" size={12} />
                                <span>{isLoadingPlay ? "Loading..." : playbackSrc ? "Hide" : "Play"}</span>
                              </button>
                            )}
                            {props.onTranscribeRecording && (
                              <button
                                type="button"
                                className="bd-btn"
                                disabled={busy}
                                onClick={() => {
                                  setRecordingActionError(null);
                                  setTranscribingPath(audioPath);
                                  Promise.resolve(props.onTranscribeRecording?.(audioPath))
                                    .catch((err: unknown) => {
                                      setRecordingActionError(err instanceof Error ? err.message : String(err));
                                    })
                                    .finally(() => {
                                      setTranscribingPath(null);
                                    });
                                }}
                              >
                                {isTranscribing ? "Transcribing..." : "Transcribe"}
                              </button>
                            )}
                            {props.onExportRecording && (
                              <select
                                aria-label={`Export ${label} as`}
                                className="bd-btn"
                                value=""
                                disabled={busy}
                                style={{ width: "auto" }}
                                onChange={(e) => {
                                  const fmt = e.target.value;
                                  if (!fmt) return;
                                  setRecordingActionError(null);
                                  Promise.resolve(props.onExportRecording?.(audioPath, fmt)).catch(
                                    (err: unknown) => {
                                      setRecordingActionError(
                                        err instanceof Error ? err.message : String(err),
                                      );
                                    },
                                  );
                                }}
                              >
                                <option value="">Export As...</option>
                                {(props.audioExportFormats ?? ["wav"]).map((fmt) => (
                                  <option key={fmt} value={fmt}>
                                    {fmt.toUpperCase()} (.{fmt})
                                  </option>
                                ))}
                              </select>
                            )}
                            {props.onDeleteRecording && (
                              <button
                                type="button"
                                className="bd-btn"
                                aria-label={`Delete ${label}`}
                                title="Delete recording"
                                disabled={busy}
                                style={{
                                  color: "var(--bd-danger-text, #e06c75)",
                                  display: "inline-flex",
                                  alignItems: "center",
                                  gap: "4px",
                                }}
                                onClick={() => {
                                  setRecordingActionError(null);
                                  setDeletingPath(audioPath);
                                  Promise.resolve(props.onDeleteRecording?.(audioPath))
                                    .catch((err: unknown) => {
                                      setRecordingActionError(err instanceof Error ? err.message : String(err));
                                    })
                                    .finally(() => {
                                      setDeletingPath(null);
                                    });
                                }}
                              >
                                <ThemeIcon name="trash" size={13} />
                                <span>{isDeleting ? "Deleting..." : "Delete"}</span>
                              </button>
                            )}
                          </div>
                        </div>
                        {playbackSrc && (
                          <audio
                            aria-label={`Playback ${label}`}
                            controls
                            autoPlay
                            src={playbackSrc}
                            onError={(e) => {
                              const mediaErr = e.currentTarget.error;
                              const detail = mediaErr
                                ? ` (code ${mediaErr.code}${mediaErr.message ? `: ${mediaErr.message}` : ""})`
                                : "";
                              setRecordingActionError(`Failed to play audio recording${detail}.`);
                            }}
                            style={{ width: "100%", height: "32px" }}
                          />
                        )}
                        </div>
                      );
                    })}
                  </div>
                )}

                {eventTranscriptText.length > 0 && props.onSummarizeTranscript && (
                  <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: "8px", flexWrap: "wrap" }}>
                    <span style={{ color: "var(--bd-text-muted, #9da5b4)" }}>
                      Transcript ({eventTranscriptText.split(/\r?\n/).length} lines)
                    </span>
                    <button
                      type="button"
                      className="bd-btn"
                      disabled={summarizingTranscript || transcribingPath !== null}
                      onClick={() => {
                        if (!props.onSummarizeTranscript || summarizingTranscript) return;
                        setSummarizeError(null);
                        setSummarizingTranscript(true);
                        Promise.resolve(props.onSummarizeTranscript(eventTranscriptText))
                          .catch((err: unknown) => {
                            setSummarizeError(err instanceof Error ? err.message : String(err));
                          })
                          .finally(() => {
                            setSummarizingTranscript(false);
                          });
                      }}
                    >
                      {summarizingTranscript ? "Summarizing..." : "Summarize Transcript"}
                    </button>
                  </div>
                )}

                {(summarizeError || recordingActionError) && (
                  <div role="alert" style={{ color: "var(--bd-danger-text, #e06c75)", fontSize: "11px" }}>
                    {recordingActionError ?? summarizeError}
                  </div>
                )}

                {transcriptSpeakers.length > 0 && props.onRenameTranscriptSpeaker && (
                  <div style={{ display: "flex", alignItems: "center", flexWrap: "wrap", gap: "6px" }}>
                    <span style={{ color: "var(--bd-text-muted, #9da5b4)" }}>Speakers:</span>
                    {transcriptSpeakers.map((speaker) =>
                      renamingSpeaker === speaker ? (
                        <form
                          key={speaker}
                          style={{ display: "inline-flex", alignItems: "center", gap: "4px" }}
                          onSubmit={(ev) => {
                            ev.preventDefault();
                            if (speakerDraft.trim()) {
                              props.onRenameTranscriptSpeaker?.(speaker, speakerDraft.trim());
                            }
                            setRenamingSpeaker(null);
                          }}
                        >
                          <input
                            type="text"
                            className="bd-input"
                            aria-label={`Rename ${speaker}`}
                            value={speakerDraft}
                            onChange={(ev) => setSpeakerDraft(ev.target.value)}
                            autoFocus
                            style={{ width: "120px", padding: "2px 6px", fontSize: "12px" }}
                          />
                          <button type="submit" className="bd-btn">
                            Save
                          </button>
                          <button
                            type="button"
                            className="bd-btn"
                            onClick={() => setRenamingSpeaker(null)}
                          >
                            Cancel
                          </button>
                        </form>
                      ) : (
                        <button
                          key={speaker}
                          type="button"
                          className="bd-pill"
                          title={`Rename ${speaker}`}
                          style={{ cursor: "pointer" }}
                          onClick={() => {
                            setRenamingSpeaker(speaker);
                            setSpeakerDraft(speaker);
                          }}
                        >
                          {speaker}
                        </button>
                      ),
                    )}
                  </div>
                )}
              </div>
            )}
            {hasFooter && !isSourceMode && !props.isEvent && (
              <div style={{ padding: "0 16px 24px 56px" }}>
                <MarkdownPreviewProvider
                  value={{
                    onOpenOrCreateWikiLink: props.onOpenOrCreateWikiLink,
                    onOpenExternalUrl: props.onOpenExternalUrl,
                    renderEmbedWidget: props.renderEmbedWidget,
                    themeMode: props.themeMode,
                    timeFormat: props.timeFormat,
                    codeBlockRegistry: props.codeBlockRegistry,
                    availableWikiTargets: props.availableWikiTargets,
                    availableTodoCategories: props.availableTodoCategories,
                  }}
                >
                  <NoteEventsFooter
                    events={footerEvents}
                    sortOrder={props.noteEventsSortOrder}
                    onOpenEvent={handleOpenEvent}
                    onToggleTodo={handleToggleEventTodo}
                    isLoadingEvents={eventsLoading}
                    searchHighlight={search.searchHighlight}
                  />
                </MarkdownPreviewProvider>
              </div>
            )}
            <div aria-hidden="true" data-testid="editor-scroll-overscroll" style={{ height: "50vh", flexShrink: 0 }} />
          </div>
          {editorContextMenu && (
            <div
              ref={editorContextMenuRef}
              role="menu"
              aria-label="Editor context menu"
              style={{
                position: "fixed",
                left: `${Math.max(8, Math.min(editorContextMenu.x, (typeof window !== "undefined" ? window.innerWidth : 800) - 180))}px`,
                top: `${Math.max(8, Math.min(editorContextMenu.y, (typeof window !== "undefined" ? window.innerHeight : 600) - 160))}px`,
                zIndex: 400,
                background: "var(--bd-bg-elevated, #21252b)",
                border: "1px solid var(--bd-border-strong, #3e4451)",
                borderRadius: "6px",
                padding: "4px",
                boxShadow: "0 8px 24px rgba(0, 0, 0, 0.35)",
                display: "flex",
                flexDirection: "column",
                minWidth: "160px",
                color: "var(--bd-text, #dcdfe4)",
                fontSize: "12px",
              }}
            >
              {(() => {
                const view = viewRef.current;
                const nonEmptyRanges = view
                  ? view.state.selection.ranges.filter((r) => !r.empty)
                  : [];
                const hasSelectedText = nonEmptyRanges.length > 0;
                const itemStyle = (disabled = false): React.CSSProperties => ({
                  textAlign: "left",
                  background: "transparent",
                  color: disabled ? "var(--bd-text-faint, #6c7380)" : "var(--bd-text, #dcdfe4)",
                  border: "none",
                  borderRadius: "4px",
                  padding: "6px 10px",
                  cursor: disabled ? "not-allowed" : "pointer",
                  fontSize: "12px",
                });
                const copySelected = async () => {
                  if (!view || nonEmptyRanges.length === 0) return;
                  const text = nonEmptyRanges
                    .map((r) => view.state.sliceDoc(r.from, r.to))
                    .join("\n");
                  await navigator.clipboard?.writeText(text);
                };
                return (
                  <>
                    <button
                      type="button"
                      role="menuitem"
                      disabled={!hasSelectedText}
                      style={itemStyle(!hasSelectedText)}
                      onClick={() => {
                        if (!view || !hasSelectedText) return;
                        void copySelected().then(() => {
                          const changes = nonEmptyRanges.map((r) => ({
                            from: r.from,
                            to: r.to,
                            insert: "",
                          }));
                          const spec = view.state.changes(changes);
                          const nextRanges = nonEmptyRanges.map((r) =>
                            EditorSelection.cursor(spec.mapPos(r.from, 1)),
                          );
                          view.dispatch({
                            changes: spec,
                            selection: EditorSelection.create(nextRanges),
                            userEvent: "delete.cut",
                          });
                        });
                        setEditorContextMenu(null);
                        view.focus();
                      }}
                    >
                      Cut
                    </button>
                    <button
                      type="button"
                      role="menuitem"
                      disabled={!hasSelectedText}
                      style={itemStyle(!hasSelectedText)}
                      onClick={() => {
                        void copySelected();
                        setEditorContextMenu(null);
                        view?.focus();
                      }}
                    >
                      Copy
                    </button>
                    <button
                      type="button"
                      role="menuitem"
                      style={itemStyle(false)}
                      onClick={() => {
                        const target = editorContextMenu;
                        setEditorContextMenu(null);
                        if (!view) return;
                        void navigator.clipboard
                          ?.readText()
                          .then((text) => {
                            if (!text) return;
                            const normalized = text.replace(/\r\n/g, "\n");
                            const ranges = view.state.selection.ranges;
                            const lines = normalized.split("\n");
                            const targetRanges =
                              ranges.length === 1 && ranges[0].empty
                                ? [EditorSelection.cursor(target.insertPos)]
                                : ranges;
                            const changes = targetRanges.map((r, idx) => ({
                              from: r.from,
                              to: r.to,
                              insert:
                                targetRanges.length > 1 && lines.length === targetRanges.length
                                  ? lines[idx]
                                  : normalized,
                            }));
                            const spec = view.state.changes(changes);
                            const nextRanges = targetRanges.map((r) =>
                              EditorSelection.cursor(spec.mapPos(r.to, 1)),
                            );
                            view.dispatch({
                              changes: spec,
                              selection: EditorSelection.create(
                                nextRanges,
                                view.state.selection.mainIndex,
                              ),
                              scrollIntoView: true,
                              userEvent: "input.paste",
                            });
                            view.focus();
                          })
                          .catch(() => {
                            view.focus();
                          });
                      }}
                    >
                      Paste
                    </button>
                    <div
                      style={{
                        height: "1px",
                        background: "var(--bd-border-subtle, #2b303a)",
                        margin: "4px 2px",
                      }}
                    />
                    <button
                      type="button"
                      role="menuitem"
                      style={itemStyle(false)}
                      onClick={() => {
                        const target = editorContextMenu;
                        setEditorContextMenu(null);
                        setTableMenu(target);
                      }}
                    >
                      Insert Table...
                    </button>
                  </>
                );
              })()}
            </div>
          )}
          {tableMenu && (
            <div
              ref={tableMenuRef}
              role="dialog"
              aria-label="Insert Table"
              style={{
                position: "fixed",
                left: `${Math.max(8, Math.min(tableMenu.x, (typeof window !== "undefined" ? window.innerWidth : 800) - 220))}px`,
                top: `${Math.max(8, Math.min(tableMenu.y, (typeof window !== "undefined" ? window.innerHeight : 600) - 150))}px`,
                zIndex: 400,
                background: "var(--bd-bg-elevated, #21252b)",
                border: "1px solid var(--bd-border-strong, #3e4451)",
                borderRadius: "8px",
                padding: "10px 12px",
                boxShadow: "0 8px 24px rgba(0, 0, 0, 0.35)",
                display: "flex",
                flexDirection: "column",
                gap: "8px",
                width: "200px",
                color: "var(--bd-text, #dcdfe4)",
                fontSize: "12px",
              }}
            >
              <strong style={{ fontSize: "12px" }}>Insert Table</strong>
              <form
                onSubmit={(ev) => {
                  ev.preventDefault();
                  handleInsertTable();
                }}
                style={{ display: "flex", flexDirection: "column", gap: "8px" }}
              >
                <div style={{ display: "flex", gap: "8px" }}>
                  <label style={{ display: "flex", flexDirection: "column", gap: "3px", flex: 1 }}>
                    <span>Rows</span>
                    <input
                      type="number"
                      min={2}
                      max={50}
                      value={tableRows}
                      onChange={(ev) => setTableRows(ev.target.value)}
                      style={{
                        width: "100%",
                        boxSizing: "border-box",
                        background: "var(--bd-bg-app, #181a1f)",
                        color: "var(--bd-text, #dcdfe4)",
                        border: "1px solid var(--bd-border-strong, #3e4451)",
                        borderRadius: "4px",
                        padding: "3px 6px",
                        fontSize: "12px",
                      }}
                    />
                  </label>
                  <label style={{ display: "flex", flexDirection: "column", gap: "3px", flex: 1 }}>
                    <span>Columns</span>
                    <input
                      type="number"
                      min={1}
                      max={20}
                      value={tableCols}
                      onChange={(ev) => setTableCols(ev.target.value)}
                      style={{
                        width: "100%",
                        boxSizing: "border-box",
                        background: "var(--bd-bg-app, #181a1f)",
                        color: "var(--bd-text, #dcdfe4)",
                        border: "1px solid var(--bd-border-strong, #3e4451)",
                        borderRadius: "4px",
                        padding: "3px 6px",
                        fontSize: "12px",
                      }}
                    />
                  </label>
                </div>
                <div style={{ display: "flex", justifyContent: "flex-end", gap: "6px" }}>
                  <button
                    type="button"
                    onClick={() => setTableMenu(null)}
                    style={{
                      background: "transparent",
                      color: "var(--bd-text-muted, #9da5b4)",
                      border: "1px solid var(--bd-border-strong, #3e4451)",
                      borderRadius: "4px",
                      padding: "4px 8px",
                      cursor: "pointer",
                      fontSize: "12px",
                    }}
                  >
                    Cancel
                  </button>
                  <button
                    type="submit"
                    style={{
                      background: "var(--bd-link-color, #61afef)",
                      color: "#181a1f",
                      fontWeight: 600,
                      border: "none",
                      borderRadius: "4px",
                      padding: "4px 10px",
                      cursor: "pointer",
                      fontSize: "12px",
                    }}
                  >
                    Insert
                  </button>
                </div>
              </form>
            </div>
          )}
        </div>
      </div>
    );
  },
);
