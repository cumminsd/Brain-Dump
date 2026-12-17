import { EditorSelection, StateEffect, StateField, type Extension } from "@codemirror/state";
import { EditorView, ViewPlugin } from "@codemirror/view";
import { HIGHLIGHT_BACKGROUNDS, HIGHLIGHT_COLORS } from "./highlightExtension";

export type AssetImportMode = "link" | "embed";

/** Mind-relative asset path, optionally with the mode the host actually used. */
export type ImportedAsset = string | { assetPath: string; mode: AssetImportMode };

export interface ClipboardHandlerOptions {
  /** Copies `file` into the Mind's typed `assets/` folder and returns its path. */
  onImportClipboardAsset?: (file: File, mode: AssetImportMode) => Promise<ImportedAsset>;
  /** Handle DOM file drops inside CodeMirror. Set false when native host file drop handles them. Defaults to true. */
  handleFileDrop?: boolean;
  /** Mode for non-image files (images always embed). Defaults to "link". */
  fileImportMode?: AssetImportMode;
  /** Resolves a page title so a bare pasted URL can become `[Title](url)`. */
  resolveUrlTitle?: (url: string) => Promise<string | null | undefined>;
  /**
   * Receives async import/title failures. When omitted the error is rethrown
   * so it surfaces as an unhandled rejection instead of vanishing.
   */
  onClipboardError?: (error: unknown) => void;
}

// ---------- Markdown -> sanitized clipboard HTML ----------

function escapeHtml(text: string): string {
  return text
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function inlineToHtml(escaped: string): string {
  const codeSpans: string[] = [];
  let html = escaped.replace(/`([^`\n]+)`/g, (_m, code: string) => {
    codeSpans.push(`<code>${code}</code>`);
    return `\uE000${codeSpans.length - 1}\uE000`;
  });
  html = html
    .replace(
      new RegExp(`==(?:\\{(${HIGHLIGHT_COLORS.join("|")})\\})?(?!\\s)(.+?)(?<!\\s)==`, "g"),
      (_m, color: keyof typeof HIGHLIGHT_BACKGROUNDS | undefined, text: string) => {
        const c = color ?? "yellow";
        return `<mark data-highlight-color="${c}" style="background-color:${HIGHLIGHT_BACKGROUNDS[c]}">${text}</mark>`;
      },
    )
    .replace(/(\*\*|__)(?!\s)(.+?)(?<!\s)\1/g, "<strong>$2</strong>")
    .replace(/(?<![\w*])\*(?![\s*])([^*\n]+?)(?<![\s*])\*(?!\*)/g, "<em>$1</em>")
    .replace(/!?\[\[([^\]|\n]+)(?:\|([^\]\n]*))?\]\]/g, (_m, target: string, alias?: string) => alias || target)
    .replace(/\[([^\]\n]+)\]\((https?:\/\/[^\s)]+)\)/g, '<a href="$2">$1</a>');
  return html.replace(/\uE000(\d+)\uE000/g, (_m, i: string) => codeSpans[Number(i)]);
}

/** Convert Markdown to a small, sanitized HTML subset for external apps. */
export function markdownToClipboardHtml(markdown: string): string {
  const out: string[] = [];
  let fence: string[] | null = null;
  for (const raw of markdown.split("\n")) {
    if (/^\s{0,3}(```|~~~)/.test(raw)) {
      if (fence) {
        out.push(`<pre><code>${fence.join("\n")}</code></pre>`);
        fence = null;
      } else {
        fence = [];
      }
      continue;
    }
    const escaped = escapeHtml(raw);
    if (fence) {
      fence.push(escaped);
      continue;
    }
    const heading = /^(#{1,6})[ \t]+(.*)$/.exec(escaped);
    out.push(
      heading
        ? `<h${heading[1].length}>${inlineToHtml(heading[2])}</h${heading[1].length}>`
        : `${inlineToHtml(escaped)}<br>`,
    );
  }
  if (fence) out.push(`<pre><code>${fence.join("\n")}</code></pre>`);
  return out.join("");
}

// ---------- Position tracking for async insertions ----------

interface Anchor {
  from: number;
  to: number;
}

const addAnchor = StateEffect.define<{ id: number; from: number; to: number }>();
const dropAnchor = StateEffect.define<number>();

const anchorField = StateField.define<Map<number, Anchor>>({
  create: () => new Map(),
  update(anchors, tr) {
    let next = anchors;
    if (tr.docChanged && anchors.size > 0) {
      next = new Map();
      for (const [id, a] of anchors) {
        const from = tr.changes.mapPos(a.from, 1);
        // A zero-width anchor must not invert when text is typed at its point.
        next.set(id, { from, to: Math.max(from, tr.changes.mapPos(a.to, -1)) });
      }
    }
    for (const e of tr.effects) {
      if (e.is(addAnchor)) {
        next = new Map(next).set(e.value.id, { from: e.value.from, to: e.value.to });
      } else if (e.is(dropAnchor)) {
        next = new Map(next);
        next.delete(e.value);
      }
    }
    return next;
  },
});

// ---------- Helpers ----------

function isHttpUrl(text: string): boolean {
  if (/\s/.test(text)) return false;
  try {
    const { protocol } = new URL(text);
    return protocol === "http:" || protocol === "https:";
  } catch {
    return false;
  }
}

function assetMarkdown(imported: ImportedAsset, requested: AssetImportMode): string {
  const { assetPath, mode } =
    typeof imported === "string" ? { assetPath: imported, mode: requested } : imported;
  return mode === "embed" ? `![[${assetPath}]]` : `[[${assetPath}]]`;
}

function linkLabel(text: string): string {
  return text.replace(/\s+/g, " ").trim().replace(/[[\]]/g, "\\$&");
}

// ---------- Extension ----------

export function clipboardHandlerExtension(options: ClipboardHandlerOptions = {}): Extension {
  let nextId = 0;
  const { onImportClipboardAsset, resolveUrlTitle, fileImportMode = "link" } = options;

  // Async work can outlive the editor; once a view is destroyed nothing may be dispatched to it.
  const destroyedViews = new WeakSet<EditorView>();
  const destroyTracker = ViewPlugin.define((view) => ({
    destroy() {
      destroyedViews.add(view);
    },
  }));

  const reportError = (error: unknown) => {
    if (!options.onClipboardError) throw error;
    options.onClipboardError(error);
  };

  /** Run async work; its result is applied at the tracked insertion point. */
  const insertLater = (
    view: EditorView,
    from: number,
    to: number,
    work: () => Promise<string | null>,
    guard?: (current: string) => boolean,
  ) => {
    const id = nextId++;
    view.dispatch({ effects: addAnchor.of({ id, from, to }) });
    void work()
      .then((text) => {
        if (destroyedViews.has(view)) return;
        const anchor = view.state.field(anchorField).get(id);
        if (!anchor) return;
        const current = view.state.sliceDoc(anchor.from, anchor.to);
        if (text !== null && (!guard || guard(current))) {
          view.dispatch({
            changes: { from: anchor.from, to: anchor.to, insert: text },
            selection: EditorSelection.cursor(anchor.from + text.length),
            effects: dropAnchor.of(id),
            scrollIntoView: true,
            userEvent: "input.paste",
          });
        } else {
          view.dispatch({ effects: dropAnchor.of(id) });
        }
      })
      .catch((error: unknown) => {
        if (destroyedViews.has(view)) return;
        view.dispatch({ effects: dropAnchor.of(id) });
        reportError(error);
      });
  };

  const importFiles = (view: EditorView, files: File[], pos: number): boolean => {
    if (!onImportClipboardAsset || files.length === 0) return false;
    insertLater(view, pos, pos, async () => {
      const parts = await Promise.all(
        files.map(async (file) => {
          const requested: AssetImportMode = file.type.startsWith("image/") ? "embed" : fileImportMode;
          return assetMarkdown(await onImportClipboardAsset(file, requested), requested);
        }),
      );
      return parts.join("\n");
    });
    return true;
  };

  const paste = (event: ClipboardEvent, view: EditorView): boolean => {
    const data = event.clipboardData;
    if (!data) return false;
    const text = data.getData("text/plain");
    const files = Array.from(data.files ?? []);
    const head = view.state.selection.main;

    // Spreadsheet/Word copies carry a rendered image beside real text; keep the text.
    if (files.length > 0 && (files.some((f) => f.type.startsWith("image/")) || !text)) {
      if (!importFiles(view, files, head.head)) return false;
      event.preventDefault();
      return true;
    }

    if (text && text.includes("\n")) {
      const line = view.state.doc.lineAt(head.from);
      const bqMatch = /^(\s*(?:>\s*)+)/.exec(line.text);
      if (bqMatch && head.from >= line.from + bqMatch[1].length) {
        const quotePrefix = bqMatch[1].endsWith(" ") ? bqMatch[1] : `${bqMatch[1]} `;
        const normalizedLines = text.replace(/\r\n/g, "\n").split("\n");
        const insert = normalizedLines
          .map((l, idx) => (idx === 0 ? l : `${quotePrefix}${l}`))
          .join("\n");
        event.preventDefault();
        view.dispatch({
          changes: { from: head.from, to: head.to, insert },
          selection: EditorSelection.cursor(head.from + insert.length),
          scrollIntoView: true,
          userEvent: "input.paste",
        });
        return true;
      }
    }

    const url = text.trim();
    if (!isHttpUrl(url)) return false;

    if (!head.empty) {
      const selected = view.state.sliceDoc(head.from, head.to);
      if (selected.includes("\n")) return false;
      event.preventDefault();
      const insert = `[${linkLabel(selected)}](${url})`;
      view.dispatch({
        changes: { from: head.from, to: head.to, insert },
        selection: EditorSelection.cursor(head.from + insert.length),
        userEvent: "input.paste",
      });
      return true;
    }

    if (!resolveUrlTitle) return false;
    event.preventDefault();
    view.dispatch({
      changes: { from: head.head, insert: url },
      selection: EditorSelection.cursor(head.head + url.length),
      userEvent: "input.paste",
    });
    insertLater(
      view,
      head.head,
      head.head + url.length,
      async () => {
        const title = await resolveUrlTitle(url);
        const label = title ? linkLabel(title) : "";
        return label ? `[${label}](${url})` : null;
      },
      (current) => current === url,
    );
    return true;
  };

  const dragover = (event: DragEvent): boolean => {
    if (!onImportClipboardAsset) return false;
    const types = Array.from(event.dataTransfer?.types ?? []);
    if (!types.includes("Files") && (event.dataTransfer?.files?.length ?? 0) === 0) {
      return false;
    }
    event.preventDefault();
    if (event.dataTransfer) {
      event.dataTransfer.dropEffect = "copy";
    }
    // Return false so CodeMirror's dropCursor() handler also receives dragover.
    return false;
  };

  const drop = (event: DragEvent, view: EditorView): boolean => {
    const files = Array.from(event.dataTransfer?.files ?? []);
    if (files.length === 0) return false;
    if (options.handleFileDrop === false) {
      event.preventDefault();
      return true;
    }
    const hasPoint = Number.isFinite(event.clientX) && Number.isFinite(event.clientY);
    const contentBottom = view.contentDOM.getBoundingClientRect().bottom;
    const pos =
      hasPoint && contentBottom > 0 && event.clientY > contentBottom
        ? view.state.doc.length
        : (hasPoint ? view.posAtCoords({ x: event.clientX, y: event.clientY }) : null) ??
          view.state.selection.main.head;
    if (!importFiles(view, files, pos)) return false;
    event.preventDefault();
    return true;
  };

  const copyOrCut = (event: ClipboardEvent, view: EditorView, cut: boolean): boolean => {
    const ranges = view.state.selection.ranges.filter((r) => !r.empty);
    if (ranges.length === 0 || !event.clipboardData) return false;
    const markdown = ranges.map((r) => view.state.sliceDoc(r.from, r.to)).join(view.state.lineBreak);
    event.clipboardData.setData("text/plain", markdown);
    event.clipboardData.setData("text/html", markdownToClipboardHtml(markdown));
    event.preventDefault();
    if (cut) {
      view.dispatch({
        changes: ranges.map((r) => ({ from: r.from, to: r.to })),
        userEvent: "delete.cut",
      });
    }
    return true;
  };

  return [
    anchorField,
    destroyTracker,
    EditorView.domEventHandlers({
      paste,
      dragover,
      drop,
      copy: (event, view) => copyOrCut(event, view, false),
      cut: (event, view) => copyOrCut(event, view, true),
    }),
  ];
}
