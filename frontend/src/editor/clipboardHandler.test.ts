import { EditorSelection, EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { describe, expect, it, vi } from "vitest";
import { clipboardHandlerExtension, markdownToClipboardHtml } from "./clipboardHandler";

function createClipboardEvent(
  type: "paste" | "copy" | "cut",
  init: {
    textPlain?: string;
    files?: File[];
  } = {},
): { event: ClipboardEvent; store: Map<string, string> } {
  const store = new Map<string, string>();
  if (init.textPlain !== undefined) {
    store.set("text/plain", init.textPlain);
  }
  const files = init.files ?? [];
  const clipboardData = {
    files,
    items: files.map((file) => ({
      kind: "file",
      type: file.type,
      getAsFile: () => file,
    })),
    getData: (format: string) => store.get(format) ?? "",
    setData: (format: string, value: string) => {
      store.set(format, value);
    },
  } as unknown as DataTransfer;

  const event = new Event(type, { bubbles: true, cancelable: true }) as ClipboardEvent;
  Object.defineProperty(event, "clipboardData", { value: clipboardData });
  return { event, store };
}

describe("clipboardHandler — Smart Paste, Drop & Dual-Format Copy/Cut", () => {
  it("imports pasted image/* files with mode 'embed' and inserts ![[assets/images/...]]", async () => {
    const onImportClipboardAsset = vi
      .fn()
      .mockResolvedValue("assets/images/paste-20261128.png");
    const parent = document.createElement("div");
    const view = new EditorView({
      state: EditorState.create({
        doc: "Diagram: ",
        selection: EditorSelection.cursor("Diagram: ".length),
        extensions: [clipboardHandlerExtension({ onImportClipboardAsset })],
      }),
      parent,
    });

    const imgFile = new File(["png-bytes"], "diagram.png", { type: "image/png" });
    const { event } = createClipboardEvent("paste", { files: [imgFile] });
    view.contentDOM.dispatchEvent(event);

    expect(event.defaultPrevented).toBe(true);
    expect(onImportClipboardAsset).toHaveBeenCalledWith(imgFile, "embed");

    await vi.waitFor(() => {
      expect(view.state.doc.toString()).toBe(
        "Diagram: ![[assets/images/paste-20261128.png]]",
      );
    });
    view.destroy();
  });

  it("imports pasted/dropped documents (.pdf, .docx, .xlsx, .pptx) via onImportClipboardAsset", async () => {
    const onImportClipboardAsset = vi.fn().mockImplementation(async (file: File, mode: string) => ({
      assetPath: `assets/pdfs/${file.name}`,
      mode,
    }));
    const parent = document.createElement("div");
    const view = new EditorView({
      state: EditorState.create({
        doc: "Spec: ",
        selection: EditorSelection.cursor("Spec: ".length),
        extensions: [
          clipboardHandlerExtension({
            onImportClipboardAsset,
            fileImportMode: "link",
          }),
        ],
      }),
      parent,
    });

    const pdfFile = new File(["%PDF-1.7"], "architecture.pdf", {
      type: "application/pdf",
    });
    const { event: pasteEv } = createClipboardEvent("paste", { files: [pdfFile] });
    view.contentDOM.dispatchEvent(pasteEv);

    expect(onImportClipboardAsset).toHaveBeenCalledWith(pdfFile, "link");
    await vi.waitFor(() => {
      expect(view.state.doc.toString()).toBe("Spec: [[assets/pdfs/architecture.pdf]]");
    });

    // Also test dragover prevents default and sets dropEffect="copy"
    const dragOverEvent = new Event("dragover", { bubbles: true, cancelable: true }) as DragEvent;
    const dragOverTransfer = { types: ["Files"], dropEffect: "none" };
    Object.defineProperty(dragOverEvent, "dataTransfer", { value: dragOverTransfer });
    view.contentDOM.dispatchEvent(dragOverEvent);
    expect(dragOverEvent.defaultPrevented).toBe(true);
    expect(dragOverTransfer.dropEffect).toBe("copy");

    // Also test drop with embed mode
    const pptxFile = new File(["pptx"], "deck.pptx", {
      type: "application/vnd.openxmlformats-officedocument.presentationml.presentation",
    });
    onImportClipboardAsset.mockResolvedValueOnce({
      assetPath: "assets/powerpoint/deck.pptx",
      mode: "embed",
    });
    const dropEvent = new Event("drop", { bubbles: true, cancelable: true }) as DragEvent;
    Object.defineProperty(dropEvent, "dataTransfer", {
      value: { files: [pptxFile] },
    });
    view.contentDOM.dispatchEvent(dropEvent);

    await vi.waitFor(() => {
      expect(view.state.doc.toString()).toContain("![[assets/powerpoint/deck.pptx]]");
    });
    view.destroy();
  });

  it("wraps [selected text](url) when pasting a URL over a non-empty selection", () => {
    const resolveUrlTitle = vi.fn();
    const parent = document.createElement("div");
    const doc = "Check Go CDK Docs for details.";
    const from = doc.indexOf("Go CDK Docs");
    const to = from + "Go CDK Docs".length;

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.range(from, to),
        extensions: [clipboardHandlerExtension({ resolveUrlTitle })],
      }),
      parent,
    });

    const { event } = createClipboardEvent("paste", {
      textPlain: "https://gocloud.dev/howto/blob/",
    });
    view.contentDOM.dispatchEvent(event);

    expect(event.defaultPrevented).toBe(true);
    expect(resolveUrlTitle).not.toHaveBeenCalled();
    expect(view.state.doc.toString()).toBe(
      "Check [Go CDK Docs](https://gocloud.dev/howto/blob/) for details.",
    );
    view.destroy();
  });

  it("pastes bare URL immediately and upgrades asynchronously to [Fetched Title](url) via resolveUrlTitle", async () => {
    let finishFetch!: (title: string) => void;
    const resolveUrlTitle = vi.fn(
      () =>
        new Promise<string>((resolve) => {
          finishFetch = resolve;
        }),
    );

    const parent = document.createElement("div");
    const view = new EditorView({
      state: EditorState.create({
        doc: "Reference: ",
        selection: EditorSelection.cursor("Reference: ".length),
        extensions: [clipboardHandlerExtension({ resolveUrlTitle })],
      }),
      parent,
    });

    const { event } = createClipboardEvent("paste", {
      textPlain: "https://gocloud.dev",
    });
    view.contentDOM.dispatchEvent(event);

    // Immediately inserts bare URL while title fetches
    expect(view.state.doc.toString()).toBe("Reference: https://gocloud.dev");
    expect(resolveUrlTitle).toHaveBeenCalledWith("https://gocloud.dev");

    finishFetch("Go Cloud Development Kit");
    await vi.waitFor(() => {
      expect(view.state.doc.toString()).toBe(
        "Reference: [Go Cloud Development Kit](https://gocloud.dev)",
      );
    });
    view.destroy();
  });

  it("populates both text/plain (clean Markdown) and sanitized text/html on copy and cut", () => {
    const html = markdownToClipboardHtml(
      "Agreed on **Go CDK** with =={green}approved== and <script>alert(1)</script>",
    );
    expect(html).toContain("<strong>Go CDK</strong>");
    expect(html).toContain('data-highlight-color="green"');
    expect(html).not.toContain("<script>");

    const parent = document.createElement("div");
    const doc = "Copy **important** =={yellow}note== here";
    const from = doc.indexOf("**important**");
    const to = doc.indexOf(" here");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.range(from, to),
        extensions: [clipboardHandlerExtension({})],
      }),
      parent,
    });

    const { event: copyEv, store: copyStore } = createClipboardEvent("copy");
    view.contentDOM.dispatchEvent(copyEv);
    expect(copyEv.defaultPrevented).toBe(true);
    expect(copyStore.get("text/plain")).toBe("**important** =={yellow}note==");
    expect(copyStore.get("text/html")).toContain("<strong>important</strong>");
    expect(view.state.doc.toString()).toBe(doc);

    const { event: cutEv, store: cutStore } = createClipboardEvent("cut");
    view.contentDOM.dispatchEvent(cutEv);
    expect(cutEv.defaultPrevented).toBe(true);
    expect(cutStore.get("text/plain")).toBe("**important** =={yellow}note==");
    expect(view.state.doc.toString()).toBe("Copy  here");

    view.destroy();
  });

  it("does not dispatch into a view destroyed while an async import was in flight", async () => {
    let resolveImport!: (path: string) => void;
    const onImportClipboardAsset = vi.fn(
      () => new Promise<string>((resolve) => (resolveImport = resolve)),
    );
    const onClipboardError = vi.fn();
    const view = new EditorView({
      state: EditorState.create({
        doc: "x",
        extensions: [clipboardHandlerExtension({ onImportClipboardAsset, onClipboardError })],
      }),
      parent: document.createElement("div"),
    });
    const { event } = createClipboardEvent("paste", {
      files: [new File(["b"], "a.png", { type: "image/png" })],
    });
    view.contentDOM.dispatchEvent(event);
    expect(onImportClipboardAsset).toHaveBeenCalled();

    view.destroy();
    const dispatch = vi.spyOn(view, "dispatch");
    resolveImport("assets/images/a.png");
    await new Promise((r) => setTimeout(r, 0));

    expect(dispatch).not.toHaveBeenCalled();
    expect(onClipboardError).not.toHaveBeenCalled();
  });

  it("does not dispatch into a destroyed view when the async work fails", async () => {
    let rejectImport!: (e: Error) => void;
    const onImportClipboardAsset = vi.fn(
      () => new Promise<string>((_resolve, reject) => (rejectImport = reject)),
    );
    const onClipboardError = vi.fn();
    const view = new EditorView({
      state: EditorState.create({
        doc: "",
        extensions: [clipboardHandlerExtension({ onImportClipboardAsset, onClipboardError })],
      }),
      parent: document.createElement("div"),
    });
    const { event } = createClipboardEvent("paste", {
      files: [new File(["b"], "a.png", { type: "image/png" })],
    });
    view.contentDOM.dispatchEvent(event);
    view.destroy();
    const dispatch = vi.spyOn(view, "dispatch");
    rejectImport(new Error("boom"));
    await new Promise((r) => setTimeout(r, 0));
    expect(dispatch).not.toHaveBeenCalled();
  });

  it("prefixes pasted multi-line text with > when pasting inside a blockquote", () => {
    const view = new EditorView({
      state: EditorState.create({
        doc: "> ",
        selection: EditorSelection.cursor(2),
        extensions: [clipboardHandlerExtension({})],
      }),
      parent: document.createElement("div"),
    });

    const { event } = createClipboardEvent("paste", {
      textPlain: "line 1\nline 2\n\nline 3",
    });
    view.contentDOM.dispatchEvent(event);
    expect(event.defaultPrevented).toBe(true);
    expect(view.state.doc.toString()).toBe("> line 1\n> line 2\n> \n> line 3");
    view.destroy();
  });

  it("skips DOM file drop import when handleFileDrop is false so native file drop does not duplicate links", () => {
    const onImportClipboardAsset = vi.fn().mockResolvedValue("assets/images/pic.png");
    const view = new EditorView({
      state: EditorState.create({
        doc: "Hello",
        extensions: [clipboardHandlerExtension({ onImportClipboardAsset, handleFileDrop: false })],
      }),
      parent: document.createElement("div"),
    });

    const dropEvent = new Event("drop", { bubbles: true, cancelable: true }) as unknown as DragEvent;
    Object.defineProperty(dropEvent, "dataTransfer", {
      value: { files: [new File(["x"], "pic.png", { type: "image/png" })] },
    });
    view.contentDOM.dispatchEvent(dropEvent);
    expect(dropEvent.defaultPrevented).toBe(true);
    expect(onImportClipboardAsset).not.toHaveBeenCalled();
    view.destroy();
  });
});
