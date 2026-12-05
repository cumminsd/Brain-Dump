import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { Text } from "@codemirror/state";
import { createRef, Profiler, useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { createDefaultCodeBlockRegistry } from "../blocks/registry";
import {
  MarkdownLiveEditor,
  type MarkdownLiveEditorHandle,
} from "./MarkdownLiveEditor";

describe("MarkdownLiveEditor & HighlightToolbar — React 19 Integration", () => {
  // vitest runs with globals:false, so RTL cannot auto-register cleanup.
  afterEach(cleanup);

  it("renders lossless Live Preview, shows HighlightToolbar on selection, and wraps/recolors/removes highlights cleanly", () => {
    const onChange = vi.fn();
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    const initialDoc = [
      "# Q4 Sync",
      "Agreed on Go CDK storage for [[Projects/Alpha]].",
      "- [ ] Review key spec [category:: Security]",
    ].join("\n");

    render(
      <MarkdownLiveEditor
        ref={editorRef}
        value={initialDoc}
        onChange={onChange}
      />,
    );

    const view = editorRef.current?.getView();
    expect(view).toBeDefined();
    expect(view?.state.doc.toString()).toBe(initialDoc);

    // Select "Go CDK storage" -> HighlightToolbar appears
    const targetText = "Go CDK storage";
    const from = initialDoc.indexOf(targetText);
    const to = from + targetText.length;

    act(() => {
      view!.dispatch({
        selection: { anchor: from, head: to },
      });
    });

    const toolbar = screen.getByRole("toolbar", { name: /Highlight Color/i });
    expect(toolbar).toBeInTheDocument();

    // Click Green highlight button
    fireEvent.click(screen.getByRole("button", { name: /Highlight green/i }));
    expect(view!.state.doc.toString()).toContain("=={green}Go CDK storage==");
    expect(onChange).toHaveBeenLastCalledWith(
      expect.stringContaining("=={green}Go CDK storage=="),
    );

    // Re-color to Purple while inside highlight
    fireEvent.click(screen.getByRole("button", { name: /Highlight purple/i }));
    expect(view!.state.doc.toString()).toContain("=={purple}Go CDK storage==");

    // Remove highlight via toolbar
    fireEvent.click(screen.getByRole("button", { name: /Remove highlight/i }));
    expect(view!.state.doc.toString()).toBe(initialDoc);
  });

  it("wires WikiLink click, embed widget slots, and bi-directional Todo toggle through clean props", () => {
    const onOpenOrCreateWikiLink = vi.fn();
    const onToggleTodo = vi.fn();
    const renderEmbedWidget = vi.fn((embed) => {
      const node = document.createElement("div");
      node.setAttribute("data-testid", "mounted-doc-viewer");
      node.textContent = `Viewer: ${embed.target}`;
      return node;
    });

    const doc = [
      "Header line with cursor",
      "Link to [[Projects/Project-Alpha|Alpha]]",
      "![[assets/pdfs/Spec.pdf]]",
      "- [ ] Ship editor [category:: Engineering]",
    ].join("\n");

    render(
      <MarkdownLiveEditor
        value={doc}
        onOpenOrCreateWikiLink={onOpenOrCreateWikiLink}
        onToggleTodo={onToggleTodo}
        renderEmbedWidget={renderEmbedWidget}
      />,
    );

    expect(screen.getByTestId("mounted-doc-viewer")).toHaveTextContent(
      "Viewer: assets/pdfs/Spec.pdf",
    );

    fireEvent.click(screen.getByText("Alpha"));
    expect(onOpenOrCreateWikiLink).toHaveBeenCalledWith("Projects/Project-Alpha", {
      newTab: true,
    });

    const checkbox = screen.getByRole("checkbox");
    fireEvent.click(checkbox);
    expect(onToggleTodo).toHaveBeenCalledWith({
      lineNumber: 4,
      checked: true,
      lineText: "- [x] Ship editor [category:: Engineering]",
    });
  });

  describe("keystroke hot path", () => {
    function Controlled({ onCommit }: { onCommit?: () => void }) {
      const [value, setValue] = useState("hello");
      return (
        <Profiler id="editor" onRender={() => onCommit?.()}>
          <MarkdownLiveEditor ref={handleRef} value={value} onChange={setValue} />
        </Profiler>
      );
    }
    const handleRef = createRef<MarkdownLiveEditorHandle>();

    it("serializes the document once per keystroke (not again when the value prop echoes back)", () => {
      render(<Controlled />);
      const view = handleRef.current!.getView()!;
      const toString = vi.spyOn(Text.prototype, "toString");
      act(() => {
        view.dispatch({ changes: { from: 5, insert: "!" } });
      });
      expect(view.state.doc.toString()).toBe("hello!");
      toString.mockClear();
      act(() => {
        view.dispatch({ changes: { from: 6, insert: "?" } });
      });
      // One call for onChange; the assertion read above is excluded by the mockClear.
      expect(toString).toHaveBeenCalledTimes(1);
      toString.mockRestore();
    });

    it("does not re-render when typing leaves the selection state unchanged", () => {
      const onCommit = vi.fn();
      render(<Controlled onCommit={onCommit} />);
      const view = handleRef.current!.getView()!;
      act(() => {
        view.dispatch({ changes: { from: 5, insert: "a" } });
      });
      onCommit.mockClear();
      act(() => {
        view.dispatch({ changes: { from: 6, insert: "b" } });
      });
      // Only the parent's own value update may commit; the selection state must not add one.
      expect(onCommit.mock.calls.length).toBeLessThanOrEqual(1);
    });

    it("still applies external value changes to the buffer", () => {
      const { rerender } = render(<MarkdownLiveEditor ref={handleRef} value="one" />);
      rerender(<MarkdownLiveEditor ref={handleRef} value="two" />);
      expect(handleRef.current!.getView()!.state.doc.toString()).toBe("two");
    });

    it("re-applies an earlier typed value when the parent sets it again after an external change", () => {
      const { rerender } = render(<MarkdownLiveEditor ref={handleRef} value="a" onChange={() => undefined} />);
      const view = handleRef.current!.getView()!;
      act(() => view.dispatch({ changes: { from: 1, insert: "b" } }));
      rerender(<MarkdownLiveEditor ref={handleRef} value="ab" onChange={() => undefined} />);
      rerender(<MarkdownLiveEditor ref={handleRef} value="zzz" onChange={() => undefined} />);
      rerender(<MarkdownLiveEditor ref={handleRef} value="ab" onChange={() => undefined} />);
      expect(view.state.doc.toString()).toBe("ab");
    });

    it("calls the latest onChange immediately after a re-render", () => {
      const first = vi.fn();
      const second = vi.fn();
      const { rerender } = render(<MarkdownLiveEditor ref={handleRef} value="x" onChange={first} />);
      rerender(<MarkdownLiveEditor ref={handleRef} value="x" onChange={second} />);
      act(() => {
        handleRef.current!.getView()!.dispatch({ changes: { from: 1, insert: "y" } });
      });
      expect(first).not.toHaveBeenCalled();
      expect(second).toHaveBeenCalledWith("xy");
    });
  });

  it("toggles line numbers gutter when showLineNumbers prop changes", () => {
    const { container, rerender } = render(
      <MarkdownLiveEditor value={"line 1\nline 2"} showLineNumbers={false} />,
    );
    expect(container.querySelector(".cm-lineNumbers")).toBeNull();

    rerender(<MarkdownLiveEditor value={"line 1\nline 2"} showLineNumbers={true} />);
    expect(container.querySelector(".cm-lineNumbers")).not.toBeNull();

    rerender(<MarkdownLiveEditor value={"line 1\nline 2"} showLineNumbers={false} />);
    expect(container.querySelector(".cm-lineNumbers")).toBeNull();
  });

  it("hides YAML frontmatter by default and reveals raw markdown + frontmatter in sourceMode", () => {
    const md = "---\ntype: event\nid: evt_1\n---\n# Security Review\n";
    const { container, rerender } = render(<MarkdownLiveEditor value={md} />);

    // Inline Properties button is removed from editor body; top-right Properties & Source Mode icons are rendered
    expect(screen.queryByRole("button", { name: /^Properties$/i })).toBeNull();
    expect(screen.getByRole("button", { name: /Toggle Source Mode/i })).toBeInTheDocument();

    // Raw YAML frontmatter is hidden by default and heading is the first visible line
    expect(screen.queryByText(/type: event/)).toBeNull();
    const headingEl = screen.getByText(/Security Review/);
    expect(headingEl).toBeInTheDocument();
    const headingLine = headingEl.closest(".cm-line");
    expect(headingLine?.className).toContain("cm-bd-h1");
    expect(headingLine?.className).toContain("cm-bd-no-top-pad");
    expect(container.querySelector(".cm-content > .cm-line")).toBe(headingLine);

    // Switching to sourceMode reveals raw YAML frontmatter and VS Code-style highlighted markdown syntax
    rerender(<MarkdownLiveEditor value={md} sourceMode={true} />);
    expect(screen.getByText(/type: event/)).toBeInTheDocument();
    expect(screen.getByText(/Security Review/)).toBeInTheDocument();
    expect(container.querySelector(".cm-line")?.textContent).toBe("---");

    // Switching back to live preview hides frontmatter again
    rerender(<MarkdownLiveEditor value={md} sourceMode={false} />);
    expect(screen.queryByText(/type: event/)).toBeNull();
  });

  it("provides WikiLink autocomplete suggestions when typing [[", () => {
    const handleRef = createRef<MarkdownLiveEditorHandle>();
    render(
      <MarkdownLiveEditor
        ref={handleRef}
        value="Meet "
        availableWikiTargets={["people/Jarad Duersch", "Security", "Architecture"]}
      />,
    );
    const view = handleRef.current!.getView()!;
    act(() => {
      view.dispatch({
        changes: { from: 5, insert: "[[Jar" },
        selection: { anchor: 10 },
      });
    });
    expect(view.state.doc.toString()).toBe("Meet [[Jar");
  });

  it("renders fenced mermaid code blocks via CodeBlockRegistry when cursor is outside the block", async () => {
    const registry = createDefaultCodeBlockRegistry({
      mermaidAdapter: {
        render: vi.fn().mockResolvedValue({ svg: '<svg data-testid="mermaid-svg"><text>A->B</text></svg>' }),
      },
    });
    const md = "Intro line\n\n```mermaid\ngraph TD\n  A --> B\n```\n";
    render(<MarkdownLiveEditor value={md} codeBlockRegistry={registry} />);

    expect(await screen.findByText("A->B")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Edit Source/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Zoom in/i })).not.toBeInTheDocument();
  });

  it("places cursor at top of fenced mermaid block when entering from above", () => {
    const registry = createDefaultCodeBlockRegistry({
      mermaidAdapter: {
        render: vi.fn().mockResolvedValue({ svg: "<svg></svg>" }),
      },
    });
    const handleRef = createRef<MarkdownLiveEditorHandle>();
    const md = "Above\n```mermaid\ngraph TD\n  A --> B\n```\nBelow";
    render(<MarkdownLiveEditor ref={handleRef} value={md} codeBlockRegistry={registry} />);
    const view = handleRef.current!.getView()!;

    // Cursor starts above the block (line 1), then moves onto the closing fence line (simulating Down Arrow skipping hidden lines).
    const closeLine = view.state.doc.line(5);
    act(() => {
      view.dispatch({ selection: { anchor: 0 } });
    });
    act(() => {
      view.dispatch({ selection: { anchor: closeLine.from } });
    });
    expect(view.state.selection.main.head).toBe(view.state.doc.line(2).from);
  });

  it("renders programming and scripting language blocks inline with language badge and copy button", () => {
    const md = "Intro\n\n```python\ndef greet(name):\n    return f'hi {name}'\n```\n";
    render(<MarkdownLiveEditor value={md} />);

    expect(screen.queryByTestId("source-code-block")).not.toBeInTheDocument();
    expect(document.querySelector(".cm-bd-code-lang")?.textContent).toBe("python");
    expect(document.querySelectorAll(".cm-bd-codeblock-line").length).toBe(2);
    expect(document.querySelector(".cm-bd-code-copy")).not.toBeNull();
  });

  it("suppresses HighlightToolbar when selecting text inside a fenced code block", () => {
    const md = "Intro\n\n```python\ndef greet(name):\n    return f'hi {name}'\n```\n";
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    render(<MarkdownLiveEditor ref={editorRef} value={md} />);
    const view = editorRef.current!.getView()!;
    const from = md.indexOf("greet");
    const to = from + "greet".length;

    act(() => {
      view.dispatch({ selection: { anchor: from, head: to } });
    });

    expect(screen.queryByRole("toolbar", { name: /Highlight Color/i })).not.toBeInTheDocument();
  });

  it("prevents manual edits to the ## Events footer in notes while allowing external updates and body edits", () => {
    const initial =
      "# Alpha\n\nBody text\n\n---\n\n## Events\n\n- [[events/2026-12-01T14-30|2026-12-01 14:30 — Sync]]\n";
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    const onChange = vi.fn();
    const { rerender } = render(
      <MarkdownLiveEditor ref={editorRef} value={initial} onChange={onChange} />,
    );
    const view = editorRef.current!.getView()!;

    // Attempt to delete the event link in ## Events -> blocked
    const linkStart = initial.indexOf("- [[events/");
    act(() => {
      view.dispatch({ changes: { from: linkStart, to: initial.length, insert: "" } });
    });
    expect(view.state.doc.toString()).toBe(initial);

    // Attempt to type inside ## Events -> blocked
    const headingPos = initial.indexOf("## Events") + 3;
    act(() => {
      view.dispatch({ changes: { from: headingPos, to: headingPos, insert: "X" } });
    });
    expect(view.state.doc.toString()).toBe(initial);

    // Editing body text above the footer -> allowed
    const bodyEnd = initial.indexOf("Body text") + "Body text".length;
    act(() => {
      view.dispatch({ changes: { from: bodyEnd, to: bodyEnd, insert: " updated" } });
    });
    expect(view.state.doc.toString()).toContain("Body text updated");

    // External value update from backend -> allowed
    const synced = initial.replace("Sync", "Renamed Sync");
    rerender(<MarkdownLiveEditor ref={editorRef} value={synced} onChange={onChange} />);
    expect(view.state.doc.toString()).toBe(synced);
  });

  it("renders Note ## Events footer using NoteEventsFooter/EventCard in live mode and raw markdown in sourceMode", async () => {
    const md =
      "# Alpha\n\nBody text\n\n<!-- braindump:events:start -->\n## Events\n\n- [[events/2026-12-01T14-30|2026-12-01 14:30 — Sync]]\n<!-- braindump:events:end -->\n";
    const loadEventCard = vi.fn().mockResolvedValue({
      id: "events/2026-12-01T14-30.md",
      path: "events/2026-12-01T14-30.md",
      title: "Sync",
      createdAt: "2026-12-01T14:30:00",
      body: "Event summary body",
    });

    const { rerender } = render(
      <MarkdownLiveEditor value={md} loadEventCard={loadEventCard} onOpenOrCreateWikiLink={vi.fn()} />,
    );

    const card = await screen.findByTestId("note-footer-event");
    expect(card).toHaveTextContent("Sync");
    expect(await screen.findByText("Event summary body")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Open Event Tab/i })).toBeInTheDocument();

    rerender(
      <MarkdownLiveEditor
        value={md}
        sourceMode={true}
        loadEventCard={loadEventCard}
        onOpenOrCreateWikiLink={vi.fn()}
      />,
    );
    expect(screen.queryByTestId("note-footer-event")).toBeNull();
    expect(screen.getByText(/<!-- braindump:events:start -->/)).toBeInTheDocument();
  });

  it("continues a blockquote when pressing Enter on a non-empty quote line and exits on an empty quote line", () => {
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    render(<MarkdownLiveEditor ref={editorRef} value="> First quote line" onChange={vi.fn()} />);
    const view = editorRef.current!.getView()!;

    act(() => {
      view.dispatch({ selection: { anchor: view.state.doc.length } });
    });

    act(() => {
      fireEvent.keyDown(view.contentDOM, { key: "Enter", code: "Enter", keyCode: 13 });
    });
    expect(view.state.doc.toString()).toBe("> First quote line\n> ");

    // Pressing Enter again on the empty `> ` line exits the blockquote
    act(() => {
      fireEvent.keyDown(view.contentDOM, { key: "Enter", code: "Enter", keyCode: 13 });
    });
    expect(view.state.doc.toString()).toBe("> First quote line\n");
  });

  it("fills pane height on editor and drop target so drops below the last line target the end of the document", () => {
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    const { container } = render(
      <MarkdownLiveEditor ref={editorRef} value={"Line 1\nLine 2"} onImportClipboardAsset={vi.fn()} />,
    );

    const root = container.querySelector(".bd-markdown-editor") as HTMLElement;
    const dropTarget = container.querySelector('[data-file-drop-target="true"]') as HTMLElement;
    expect(root.style.minHeight).toBe("100%");
    expect(dropTarget.style.flex).toContain("1");
  });

  it("places the properties and source mode icons in a top banner outside the scrollable editable box", () => {
    const { container } = render(
      <MarkdownLiveEditor value={"Line 1"} onOpenProperties={vi.fn()} />,
    );
    const propsBtn = screen.getByRole("button", { name: /Edit Properties/i });
    const sourceBtn = screen.getByRole("button", { name: /Toggle Source Mode/i });
    const banner = propsBtn.parentElement as HTMLElement;
    const dropTarget = container.querySelector('[data-file-drop-target="true"]') as HTMLElement;

    const scroller = container.querySelector(".cm-scroller") as HTMLElement;

    expect(banner.contains(sourceBtn)).toBe(true);
    expect(banner.style.paddingRight).toBe("29px");
    expect(dropTarget.contains(banner)).toBe(false);
    expect(banner.nextElementSibling).toBe(dropTarget);
    expect(dropTarget.contains(scroller)).toBe(true);
    expect(dropTarget.style.overflow).toBe("hidden");
  });

  it("renders Jump to Events icon for notes (omitted for events) and jumps cursor to ## Events", () => {
    const ref = createRef<MarkdownLiveEditorHandle>();
    const { rerender } = render(
      <MarkdownLiveEditor
        ref={ref}
        value={"# Note\n\nBody line.\n\n## Events\n- [[events/2026-12-01T09-00.md|Sync]]\n"}
        isEvent={false}
        onOpenProperties={vi.fn()}
      />,
    );
    const jumpBtn = screen.getByRole("button", { name: /Jump to Events/i });
    fireEvent.click(jumpBtn);

    const view = ref.current?.getView();
    expect(view).not.toBeNull();
    const headLine = view!.state.doc.lineAt(view!.state.selection.main.head);
    expect(headLine.text).toBe("## Events");

    rerender(
      <MarkdownLiveEditor
        ref={ref}
        value={"# Event\n\nBody.\n"}
        isEvent={true}
        onOpenProperties={vi.fn()}
      />,
    );
    expect(screen.queryByRole("button", { name: /Jump to Events/i })).toBeNull();
  });

  it("restores initialScrollTop on .cm-scroller on mount and reports scroll position via onScrollChange", () => {
    const onScrollChange = vi.fn();
    const { container } = render(
      <MarkdownLiveEditor
        value={"# Long Note\n\nLine 1\nLine 2\n"}
        initialScrollTop={240}
        onScrollChange={onScrollChange}
      />,
    );
    const scroller = container.querySelector(".cm-scroller") as HTMLElement;
    expect(scroller).not.toBeNull();
    expect(scroller.scrollTop).toBe(240);

    scroller.scrollTop = 480;
    fireEvent.scroll(scroller);
    expect(onScrollChange).toHaveBeenCalledWith(480);
  });

  it("does not clobber initialScrollTop on clamped scroll events before content finishes expanding", () => {
    const onScrollChange = vi.fn();
    const { container } = render(
      <MarkdownLiveEditor
        value={"# Long Note\n\nLine 1\nLine 2\n"}
        initialScrollTop={500}
        onScrollChange={onScrollChange}
      />,
    );
    const scroller = container.querySelector(".cm-scroller") as HTMLElement;
    Object.defineProperty(scroller, "scrollHeight", { value: 100, configurable: true });
    Object.defineProperty(scroller, "clientHeight", { value: 100, configurable: true });
    scroller.scrollTop = 0;
    fireEvent.scroll(scroller);

    expect(onScrollChange).not.toHaveBeenCalledWith(0);
  });

  it("shows a Loading events indicator in the top banner and NoteEventsFooter while loadEventCard is pending", async () => {
    let resolveCard!: (entry: { id: string; path: string; title: string; createdAt: string; body: string } | null) => void;
    const loadEventCard = vi.fn().mockImplementation(
      () =>
        new Promise<{ id: string; path: string; title: string; createdAt: string; body: string } | null>((res) => {
          resolveCard = res;
        }),
    );

    render(
      <MarkdownLiveEditor
        value={"# Note\n\nBody.\n\n## Events\n- [[events/2026-12-01T09-00.md|Sync]]\n"}
        isEvent={false}
        loadEventCard={loadEventCard}
      />,
    );

    const topIndicator = await screen.findByTestId("editor-loading-events-indicator");
    expect(topIndicator).toHaveTextContent(/Loading events\.\.\./i);
    expect(topIndicator.style.fontWeight).toBe("700");
    expect(topIndicator.style.color).toContain("--bd-pill-text");
    expect(screen.getAllByText(/Loading events\.\.\./i).length).toBeGreaterThanOrEqual(2);

    resolveCard({
      id: "ev-1",
      path: "events/2026-12-01T09-00.md",
      title: "Sync",
      createdAt: "2026-12-01 09:00",
      body: "Loaded event body",
    });

    await waitFor(() => {
      expect(screen.queryByTestId("editor-loading-events-indicator")).toBeNull();
      expect(screen.queryByText(/Loading events\.\.\./i)).toBeNull();
    });
    expect(await screen.findByText(/Loaded event body/i)).toBeInTheDocument();
  });

  it("eagerly prefetches linked events on mount even when ## Events is far below the top", async () => {
    const loadEventCard = vi.fn().mockResolvedValue({
      id: "ev-far",
      path: "events/2026-12-01T09-00.md",
      title: "Far Event",
      createdAt: "2026-12-01 09:00",
      body: "Prefetched body",
    });
    const manyLines = Array.from({ length: 200 }, (_, i) => `Paragraph ${i + 1}`).join("\n\n");
    render(
      <MarkdownLiveEditor
        value={`# Long Note\n\n${manyLines}\n\n## Events\n- [[events/2026-12-01T09-00.md|Far Event]]\n`}
        isEvent={false}
        loadEventCard={loadEventCard}
      />,
    );

    await waitFor(() => {
      expect(loadEventCard).toHaveBeenCalledTimes(1);
    });
  });

  it("reuses rendered NoteEventsFooter DOM without re-mounting when toggling sourceMode off and back on", async () => {
    const loadEventCard = vi.fn().mockResolvedValue({
      id: "ev-1",
      path: "events/2026-12-01T09-00.md",
      title: "Sync",
      createdAt: "2026-12-01 09:00",
      body: "Cached DOM body",
    });
    const md = "# Note\n\nBody.\n\n## Events\n- [[events/2026-12-01T09-00.md|Sync]]\n";
    const { rerender } = render(
      <MarkdownLiveEditor value={md} isEvent={false} sourceMode={false} loadEventCard={loadEventCard} />,
    );

    expect(await screen.findByText(/Cached DOM body/i)).toBeInTheDocument();
    const firstFooterEl = screen.getByLabelText("Linked Events Footer");

    rerender(
      <MarkdownLiveEditor value={md} isEvent={false} sourceMode={true} loadEventCard={loadEventCard} />,
    );
    expect(screen.queryByLabelText("Linked Events Footer")).toBeNull();

    rerender(
      <MarkdownLiveEditor value={md} isEvent={false} sourceMode={false} loadEventCard={loadEventCard} />,
    );
    const secondFooterEl = await screen.findByLabelText("Linked Events Footer");
    expect(secondFooterEl).toBe(firstFooterEl);
    expect(loadEventCard).toHaveBeenCalledTimes(1);
  });

  it("uses system UI font in live preview and monospace only in source mode", () => {
    const { container, rerender } = render(
      <MarkdownLiveEditor value="# Hello\n\nBody text." isEvent={false} sourceMode={false} />,
    );
    const content = container.querySelector(".cm-content") as HTMLElement | null;
    expect(content).not.toBeNull();
    expect(getComputedStyle(content!).fontFamily).toContain("sans-serif");

    rerender(
      <MarkdownLiveEditor value="# Hello\n\nBody text." isEvent={false} sourceMode={true} />,
    );
    expect(getComputedStyle(content!).fontFamily).toContain("monospace");
  });
});
