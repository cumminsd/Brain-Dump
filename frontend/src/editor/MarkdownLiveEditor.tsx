import { defaultKeymap, history, historyKeymap } from "@codemirror/commands";
import { Annotation, EditorState } from "@codemirror/state";
import { EditorView, keymap } from "@codemirror/view";
import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from "react";
import {
  clipboardHandlerExtension,
  type AssetImportMode,
  type ImportedAsset,
} from "./clipboardHandler";
import { emojiCompletionExtension } from "./emojiCompletion";
import { HighlightToolbar } from "./HighlightToolbar";
import {
  highlightExtension,
  highlightsAtSelection,
  removeHighlightCommand,
  setHighlightColorCommand,
  type HighlightColor,
} from "./highlightExtension";
import { livePreviewExtension } from "./livePreviewExtension";
import {
  todoPillExtension,
  type TodoPropertyClickEvent,
  type TodoToggleEvent,
} from "./todoPillExtension";
import { wikiLinkExtension, type EmbedDescriptor } from "./wikiLinkExtension";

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
  onTodoPropertyClick?: (event: TodoPropertyClickEvent) => void;
  /**
   * Mounts embeds (`![[asset]]`, `![title](url)`). Whether this, or
   * `onImportClipboardAsset` / `resolveUrlTitle`, is provided is read once at mount.
   */
  renderEmbedWidget?: (embed: EmbedDescriptor) => HTMLElement;
  onImportClipboardAsset?: (file: File, mode: AssetImportMode) => Promise<ImportedAsset>;
  fileImportMode?: AssetImportMode;
  resolveUrlTitle?: (url: string) => Promise<string | null | undefined>;
  onClipboardError?: (error: unknown) => void;
}

const externalValue = Annotation.define<boolean>();

interface SelectionInfo {
  hasSelection: boolean;
  activeColor: HighlightColor | null;
}

function readSelection(state: EditorState): SelectionInfo {
  const { from, to, empty } = state.selection.main;
  const highlight = highlightsAtSelection(state, from, to)[0];
  return { hasSelection: !empty || highlight !== undefined, activeColor: highlight?.color ?? null };
}

/**
 * CodeMirror 6 lossless Live Preview Markdown editor. Callback props are read
 * through a ref so changing them never rebuilds the editor.
 */
export const MarkdownLiveEditor = forwardRef<MarkdownLiveEditorHandle, MarkdownLiveEditorProps>(
  function MarkdownLiveEditor(props, ref) {
    const containerRef = useRef<HTMLDivElement>(null);
    const viewRef = useRef<EditorView | null>(null);
    const propsRef = useRef(props);
    // Last text the editor itself reported; lets the value effect skip re-serializing on echo.
    const lastEmittedRef = useRef<string | null>(null);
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
            keymap.of([...defaultKeymap, ...historyKeymap]),
            EditorView.lineWrapping,
            highlightExtension(),
            livePreviewExtension(),
            wikiLinkExtension({
              onOpenOrCreateWikiLink: (target, opts) => latest().onOpenOrCreateWikiLink?.(target, opts),
              onOpenExternalUrl: (url) => latest().onOpenExternalUrl?.(url),
              renderEmbedWidget: initial.renderEmbedWidget
                ? (embed) => latest().renderEmbedWidget!(embed)
                : undefined,
            }),
            todoPillExtension({
              onToggleTodo: (e) => latest().onToggleTodo?.(e),
              onTodoPropertyClick: (e) => latest().onTodoPropertyClick?.(e),
            }),
            emojiCompletionExtension(),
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
      return () => {
        view.destroy();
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

    const runCommand = (command: (view: EditorView) => boolean) => {
      const view = viewRef.current;
      if (view) command(view);
    };

    return (
      <div className="bd-markdown-editor" style={{ position: "relative" }}>
        {selection.hasSelection && (
          <HighlightToolbar
            activeColor={selection.activeColor}
            onApplyColor={(color) => runCommand(setHighlightColorCommand(color))}
            onRemove={() => runCommand(removeHighlightCommand)}
          />
        )}
        <div ref={containerRef} />
      </div>
    );
  },
);
