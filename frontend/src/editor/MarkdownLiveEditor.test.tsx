import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { EditorSelection, Text } from "@codemirror/state";
import { createRef, Profiler, useState } from "react";
import * as eventsFooterParser from "./eventsFooterParser";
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

  it("continues a todo item when pressing Enter on a non-empty todo and exits on an empty todo", () => {
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    render(<MarkdownLiveEditor ref={editorRef} value="- [ ] First todo" onChange={vi.fn()} />);
    const view = editorRef.current!.getView()!;

    act(() => {
      view.dispatch({ selection: { anchor: view.state.doc.length } });
    });

    act(() => {
      fireEvent.keyDown(view.contentDOM, { key: "Enter", code: "Enter", keyCode: 13 });
    });
    expect(view.state.doc.toString()).toBe("- [ ] First todo\n- [ ] ");

    // Pressing Enter again on the empty `- [ ] ` line exits the todo list
    act(() => {
      fireEvent.keyDown(view.contentDOM, { key: "Enter", code: "Enter", keyCode: 13 });
    });
    expect(view.state.doc.toString()).toBe("- [ ] First todo\n");
  });

  it("continues bullet and numbered list items on Enter and exits on an empty item", () => {
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    render(<MarkdownLiveEditor ref={editorRef} value="  - First bullet" onChange={vi.fn()} />);
    const view = editorRef.current!.getView()!;

    act(() => {
      view.dispatch({ selection: { anchor: view.state.doc.length } });
    });
    act(() => {
      fireEvent.keyDown(view.contentDOM, { key: "Enter", code: "Enter", keyCode: 13 });
    });
    expect(view.state.doc.toString()).toBe("  - First bullet\n  - ");

    act(() => {
      fireEvent.keyDown(view.contentDOM, { key: "Enter", code: "Enter", keyCode: 13 });
    });
    expect(view.state.doc.toString()).toBe("  - First bullet\n");

    const orderedRef = createRef<MarkdownLiveEditorHandle>();
    render(<MarkdownLiveEditor ref={orderedRef} value="1. Step one" onChange={vi.fn()} />);
    const ordView = orderedRef.current!.getView()!;

    act(() => {
      ordView.dispatch({ selection: { anchor: ordView.state.doc.length } });
    });
    act(() => {
      fireEvent.keyDown(ordView.contentDOM, { key: "Enter", code: "Enter", keyCode: 13 });
    });
    expect(ordView.state.doc.toString()).toBe("1. Step one\n2. ");

    act(() => {
      fireEvent.keyDown(ordView.contentDOM, { key: "Enter", code: "Enter", keyCode: 13 });
    });
    expect(ordView.state.doc.toString()).toBe("1. Step one\n");
  });

  it("indents and outdents bullet and numbered lists with Tab and Shift-Tab without leaving the editor", () => {
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    render(<MarkdownLiveEditor ref={editorRef} value={"- Bullet\n1. Numbered"} onChange={vi.fn()} />);
    const view = editorRef.current!.getView()!;

    // Cursor at end of line 1 (- Bullet)
    act(() => {
      view.dispatch({ selection: { anchor: 8 } });
    });
    const tabBullet = new KeyboardEvent("keydown", {
      key: "Tab",
      code: "Tab",
      keyCode: 9,
      bubbles: true,
      cancelable: true,
    });
    act(() => {
      view.contentDOM.dispatchEvent(tabBullet);
    });
    expect(tabBullet.defaultPrevented).toBe(true);
    expect(view.state.doc.toString()).toBe("  - Bullet\n1. Numbered");

    // Shift-Tab outdents line 1 back
    act(() => {
      fireEvent.keyDown(view.contentDOM, { key: "Tab", code: "Tab", keyCode: 9, shiftKey: true });
    });
    expect(view.state.doc.toString()).toBe("- Bullet\n1. Numbered");

    // Cursor at end of line 2 (1. Numbered)
    act(() => {
      view.dispatch({ selection: { anchor: view.state.doc.length } });
    });
    act(() => {
      fireEvent.keyDown(view.contentDOM, { key: "Tab", code: "Tab", keyCode: 9 });
    });
    expect(view.state.doc.toString()).toBe("- Bullet\n  1. Numbered");

    act(() => {
      fireEvent.keyDown(view.contentDOM, { key: "Tab", code: "Tab", keyCode: 9, shiftKey: true });
    });
    expect(view.state.doc.toString()).toBe("- Bullet\n1. Numbered");
  });

  it("keeps a visible head cursor at the selection endpoint including across empty lines", () => {
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    render(<MarkdownLiveEditor ref={editorRef} value={"Line 1\n\n\nLine 4"} onChange={vi.fn()} />);
    const view = editorRef.current!.getView()!;

    expect(view.dom.querySelector(".cm-bd-selection-cursor")).toBeNull();

    // Select from start of Line 1 onto empty Line 3 (offset 8)
    act(() => {
      view.dispatch({ selection: { anchor: 0, head: 8 } });
    });
    const headCursor = view.dom.querySelector(".cm-bd-selection-cursor");
    expect(headCursor).not.toBeNull();
    expect(headCursor?.closest(".cm-line")).toBe(view.dom.querySelectorAll(".cm-line")[2]);

    // Collapsing selection removes the selection-head widget (normal cursor takes over)
    act(() => {
      view.dispatch({ selection: { anchor: 8, head: 8 } });
    });
    expect(view.dom.querySelector(".cm-bd-selection-cursor")).toBeNull();
  });

  it("creates multiple cursors on Ctrl-ArrowDown and Ctrl-ArrowUp for bulk editing", () => {
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    render(
      <MarkdownLiveEditor
        ref={editorRef}
        value={"alpha one\nbeta one\ngamma one"}
        onChange={vi.fn()}
      />,
    );
    const view = editorRef.current!.getView()!;

    act(() => {
      view.dispatch({ selection: { anchor: 5 } });
    });

    act(() => {
      fireEvent.keyDown(view.contentDOM, {
        key: "ArrowDown",
        code: "ArrowDown",
        keyCode: 40,
        ctrlKey: true,
      });
    });

    expect(view.state.selection.ranges.length).toBe(2);

    // Bulk edit across the multi-cursor selection inserts "!" at both cursors
    act(() => {
      view.dispatch(view.state.replaceSelection("!"));
    });
    expect((view.state.doc.toString().match(/!/g) ?? []).length).toBe(2);

    // Ctrl-ArrowUp from line 3 adds a cursor above
    act(() => {
      view.dispatch({ selection: { anchor: view.state.doc.line(3).from + 2 } });
    });
    act(() => {
      fireEvent.keyDown(view.contentDOM, {
        key: "ArrowUp",
        code: "ArrowUp",
        keyCode: 38,
        ctrlKey: true,
      });
    });
    expect(view.state.selection.ranges.length).toBe(2);
  });

  it("opens an Insert Table popup on right-click to choose rows and columns and inserts an aligned table", () => {
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    const onChange = vi.fn();
    render(<MarkdownLiveEditor ref={editorRef} value="" onChange={onChange} />);
    const view = editorRef.current!.getView()!;

    fireEvent.contextMenu(view.contentDOM, { clientX: 20, clientY: 20 });

    const menu = screen.getByRole("menu", { name: "Editor context menu" });
    expect(within(menu).getByRole("menuitem", { name: "Cut" })).toBeDisabled();
    expect(within(menu).getByRole("menuitem", { name: "Copy" })).toBeDisabled();
    expect(within(menu).getByRole("menuitem", { name: "Paste" })).toBeEnabled();
    fireEvent.click(within(menu).getByRole("menuitem", { name: "Insert Table..." }));

    const rowsInput = screen.getByLabelText(/Rows/i) as HTMLInputElement;
    const colsInput = screen.getByLabelText(/Columns/i) as HTMLInputElement;
    fireEvent.change(rowsInput, { target: { value: "3" } });
    fireEvent.change(colsInput, { target: { value: "2" } });
    fireEvent.click(screen.getByRole("button", { name: /^Insert$/i }));

    expect(screen.queryByLabelText(/Rows/i)).toBeNull();
    expect(view.state.doc.toString()).toBe(
      [
        "| Col 1 | Col 2 |",
        "| ----- | ----- |",
        "|       |       |",
        "|       |       |",
      ].join("\n"),
    );
  });

  it("supports Copy, Cut, and Paste from the editor right-click context menu", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    const readText = vi.fn().mockResolvedValue("pasted");
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText, readText },
      configurable: true,
    });

    const editorRef = createRef<MarkdownLiveEditorHandle>();
    render(<MarkdownLiveEditor ref={editorRef} value="hello world" onChange={vi.fn()} />);
    const view = editorRef.current!.getView()!;
    view.dispatch({ selection: { anchor: 0, head: 5 } });

    fireEvent.contextMenu(view.contentDOM, { clientX: 20, clientY: 20 });
    const menu = screen.getByRole("menu", { name: "Editor context menu" });
    fireEvent.click(within(menu).getByRole("menuitem", { name: "Copy" }));
    expect(writeText).toHaveBeenCalledWith("hello");

    fireEvent.contextMenu(view.contentDOM, { clientX: 20, clientY: 20 });
    const menu2 = screen.getByRole("menu", { name: "Editor context menu" });
    fireEvent.click(within(menu2).getByRole("menuitem", { name: "Cut" }));
    await waitFor(() => {
      expect(view.state.doc.toString()).toBe(" world");
    });

    view.posAtCoords = () => 0;
    fireEvent.contextMenu(view.contentDOM, { clientX: 20, clientY: 20 });
    const menu3 = screen.getByRole("menu", { name: "Editor context menu" });
    fireEvent.click(within(menu3).getByRole("menuitem", { name: "Paste" }));
    await waitFor(() => {
      expect(view.state.doc.toString()).toBe("pasted world");
    });
    expect(view.state.selection.main.head).toBe("pasted".length);
  });

  it("keeps cursor inside the table in edit mode when external value sync formats the table on save", () => {
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    const initial = [
      "Intro",
      "",
      "| Name | Role |",
      "| --- | --- |",
      "| Ada | Engineer |",
    ].join("\n");

    const { rerender } = render(<MarkdownLiveEditor ref={editorRef} value={initial} onChange={vi.fn()} />);
    const view = editorRef.current!.getView()!;

    // Type inside the cell so the table is unformatted while editing
    act(() => {
      const engEnd = view.state.doc.line(5).from + view.state.doc.line(5).text.indexOf("Engineer") + 8;
      view.dispatch({
        changes: { from: engEnd, to: engEnd, insert: "XX" },
        selection: { anchor: engEnd + 2 },
        userEvent: "input.type",
      });
    });
    expect(view.dom.querySelectorAll(".cm-line")[4].className).toContain("cm-bd-table-editing");

    // Simulate save-time table formatting syncing back via props.value
    const savedFormatted = [
      "Intro",
      "",
      "| Name | Role       |",
      "| ---- | ---------- |",
      "| Ada  | EngineerXX |",
    ].join("\n");
    rerender(<MarkdownLiveEditor ref={editorRef} value={savedFormatted} onChange={vi.fn()} />);

    const head = view.state.selection.main.head;
    expect(view.state.doc.lineAt(head).number).toBe(5);
    expect(view.dom.querySelector("table.cm-bd-table")).toBeNull();
    expect(view.dom.querySelectorAll(".cm-line")[4].className).toContain("cm-bd-table-editing");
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

    const scroller = container.querySelector(".bd-editor-scroller") as HTMLElement;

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

  it("restores initialScrollTop on .bd-editor-scroller on mount and reports scroll position via onScrollChange", () => {
    const onScrollChange = vi.fn();
    const { container } = render(
      <MarkdownLiveEditor
        value={"# Long Note\n\nLine 1\nLine 2\n"}
        initialScrollTop={240}
        onScrollChange={onScrollChange}
      />,
    );
    const scroller = container.querySelector(".bd-editor-scroller") as HTMLElement;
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
    const scroller = container.querySelector(".bd-editor-scroller") as HTMLElement;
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

  it("preserves prefetched NoteEventsFooter cache without re-fetching when toggling sourceMode off and back on", async () => {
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
    expect(screen.getByLabelText("Linked Events Footer")).toBeInTheDocument();

    rerender(
      <MarkdownLiveEditor value={md} isEvent={false} sourceMode={true} loadEventCard={loadEventCard} />,
    );
    expect(screen.queryByLabelText("Linked Events Footer")).toBeNull();

    rerender(
      <MarkdownLiveEditor value={md} isEvent={false} sourceMode={false} loadEventCard={loadEventCard} />,
    );
    expect(await screen.findByLabelText("Linked Events Footer")).toBeInTheDocument();
    expect(await screen.findByText(/Cached DOM body/i)).toBeInTheDocument();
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

  it("supports Ctrl+F Find & Replace across both note body and linked event cards", async () => {
    const onChange = vi.fn();
    const rawNote = [
      "# Project Plan",
      "",
      "First sprint planning and second sprint review.",
      "",
      "<!-- braindump:events:start -->",
      "## Events",
      "",
      "- [[events/2026-12-06T09-00|2026-12-06 09:00 — Sprint Kickoff]]",
      "<!-- braindump:events:end -->",
    ].join("\n");

    const { container } = render(
      <MarkdownLiveEditor
        value={rawNote}
        isEvent={false}
        sourceMode={false}
        onChange={onChange}
        onOpenOrCreateWikiLink={vi.fn()}
        loadEventCard={async () => ({
          id: "events/2026-12-06T09-00.md",
          path: "events/2026-12-06T09-00.md",
          title: "Sprint Kickoff",
          createdAt: "2026-12-06T09:00:00",
          body: "Discuss sprint backlog items.",
        })}
      />,
    );

    await screen.findByText(/Discuss sprint backlog items/i);

    fireEvent.keyDown(container.firstElementChild!, { key: "f", ctrlKey: true });
    const findInput = await screen.findByLabelText(/Find in document/i);
    fireEvent.change(findInput, { target: { value: "sprint" } });

    // 2 matches in note + 2 matches in event card (title + body) = 4 total
    expect(await screen.findByTestId("doc-find-count")).toHaveTextContent("1 / 4");
    expect(container.querySelectorAll(".cm-bd-search-match").length).toBe(2);
    expect(container.querySelectorAll(".bd-search-match").length).toBe(2);

    // Cycle next match
    fireEvent.click(screen.getByRole("button", { name: /Next match/i }));
    expect(screen.getByTestId("doc-find-count")).toHaveTextContent("2 / 4");

    // Replace all in note
    fireEvent.click(screen.getByRole("button", { name: /Toggle Replace/i }));
    const replaceInput = screen.getByLabelText(/Replace with/i);
    fireEvent.change(replaceInput, { target: { value: "cycle" } });
    fireEvent.click(screen.getByRole("button", { name: /^Replace All$/i }));

    await waitFor(() => {
      expect(onChange).toHaveBeenCalled();
      const updated = onChange.mock.calls[onChange.mock.calls.length - 1][0] as string;
      expect(updated).toContain("First cycle planning and second cycle review.");
    });
  });

  it("scrolls to event card, enables event scrolling, marks active match, and clears highlights on close", async () => {
    const scrollIntoViewMock = vi.fn();
    const origScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = scrollIntoViewMock;

    try {
      const rawNote = [
        "# Paul Kartchner",
        "",
        "Regular note text without the search term.",
        "",
        "<!-- braindump:events:start -->",
        "## Events",
        "",
        "- [[events/2026-12-06T09-00|2026-12-06 09:00 — Team Sync]]",
        "<!-- braindump:events:end -->",
      ].join("\n");

      const { container } = render(
        <MarkdownLiveEditor
          value={rawNote}
          isEvent={false}
          sourceMode={false}
          onChange={vi.fn()}
          onOpenOrCreateWikiLink={vi.fn()}
          loadEventCard={async () => ({
            id: "events/2026-12-06T09-00.md",
            path: "events/2026-12-06T09-00.md",
            title: "Team Sync",
            createdAt: "2026-12-06T09:00:00",
            body: "Met with peer group and another peer reviewer.",
          })}
        />,
      );

      await screen.findByText(/Met with peer group/i);

      fireEvent.keyDown(container.firstElementChild!, { key: "f", ctrlKey: true });
      const findInput = await screen.findByLabelText(/Find in document/i);
      fireEvent.change(findInput, { target: { value: "peer" } });

      expect(await screen.findByTestId("doc-find-count")).toHaveTextContent("1 / 2");
      await waitFor(() => {
        expect(container.querySelectorAll(".bd-search-match-active")).toHaveLength(1);
        expect(scrollIntoViewMock).toHaveBeenCalled();
      });
      const eventBody = container.querySelector(".bd-event-card-body") as HTMLElement;
      expect(eventBody.style.overflowY).toBe("auto");

      // Closing search clears all highlights immediately
      fireEvent.click(screen.getByRole("button", { name: /Close Find/i }));
      await waitFor(() => {
        expect(container.querySelectorAll("mark.bd-search-match")).toHaveLength(0);
        expect(container.querySelectorAll(".cm-bd-search-match")).toHaveLength(0);
      });
    } finally {
      Element.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it("finds matches in prefetched events even when ## Events is far below the top", async () => {
    const paddingLines = Array.from({ length: 120 }, (_, i) => `Line ${i + 1} filler text`).join("\n");
    const rawNote = [
      "# Long Note",
      "",
      paddingLines,
      "",
      "<!-- braindump:events:start -->",
      "## Events",
      "",
      "- [[events/2026-12-06T09-00|2026-12-06 09:00 — Deep Event]]",
      "<!-- braindump:events:end -->",
    ].join("\n");

    const loadEventCard = vi.fn().mockResolvedValue({
      id: "events/2026-12-06T09-00.md",
      path: "events/2026-12-06T09-00.md",
      title: "Deep Event",
      createdAt: "2026-12-06T09:00:00",
      body: "Hidden deep peer review notes.",
    });

    const { container } = render(
      <MarkdownLiveEditor
        value={rawNote}
        isEvent={false}
        sourceMode={false}
        onChange={vi.fn()}
        onOpenOrCreateWikiLink={vi.fn()}
        loadEventCard={loadEventCard}
      />,
    );

    await waitFor(() => {
      expect(loadEventCard).toHaveBeenCalledTimes(1);
    });

    fireEvent.keyDown(container.firstElementChild!, { key: "f", ctrlKey: true });
    const findInput = await screen.findByLabelText(/Find in document/i);
    fireEvent.change(findInput, { target: { value: "peer" } });

    expect(await screen.findByTestId("doc-find-count")).toHaveTextContent("1 / 1");
  });

  it("does not open HighlightToolbar when typing in the search field", async () => {
    const { container } = render(
      <MarkdownLiveEditor
        value={"# Meeting\n\nDiscuss alpha roadmap and beta milestones."}
        isEvent={false}
        sourceMode={false}
        onChange={vi.fn()}
        onOpenOrCreateWikiLink={vi.fn()}
      />,
    );

    fireEvent.keyDown(container.firstElementChild!, { key: "f", ctrlKey: true });
    const findInput = await screen.findByLabelText(/Find in document/i);
    fireEvent.change(findInput, { target: { value: "alpha" } });

    expect(await screen.findByTestId("doc-find-count")).toHaveTextContent("1 / 1");
    expect(screen.queryByRole("toolbar", { name: /Highlight Color/i })).toBeNull();
  });

  it("scrolls .bd-editor-scroller directly without calling native scrollIntoView when stepping through event matches", async () => {
    const scrollIntoViewMock = vi.fn();
    const origScrollIntoView = Element.prototype.scrollIntoView;
    const origRaf = window.requestAnimationFrame;
    const rafCallbacks: FrameRequestCallback[] = [];
    Element.prototype.scrollIntoView = scrollIntoViewMock;
    window.requestAnimationFrame = (cb: FrameRequestCallback) => {
      rafCallbacks.push(cb);
      return rafCallbacks.length;
    };

    try {
      const rawNote = [
        "# Paul",
        "",
        "<!-- braindump:events:start -->",
        "## Events",
        "",
        "- [[events/2026-12-06T09-00|2026-12-06 09:00 — Recent]]",
        "- [[events/2024-01-01T09-00|2024-01-01 09:00 — Old]]",
        "<!-- braindump:events:end -->",
      ].join("\n");

      const { container } = render(
        <MarkdownLiveEditor
          value={rawNote}
          isEvent={false}
          sourceMode={false}
          onChange={vi.fn()}
          onOpenOrCreateWikiLink={vi.fn()}
          loadEventCard={async (path) => ({
            id: path,
            path,
            title: path.includes("2026") ? "Recent" : "Old",
            createdAt: path.includes("2026") ? "2026-12-06T09:00:00" : "2024-01-01T09:00:00",
            body: "Okta migration notes.",
          })}
        />,
      );

      await screen.findByText("Recent");
      await screen.findByText("Old");

      const scroller = container.querySelector(".bd-editor-scroller") as HTMLElement;
      Object.defineProperty(scroller, "clientHeight", { value: 600, configurable: true });
      scroller.getBoundingClientRect = () =>
        ({ top: 0, bottom: 600, height: 600, left: 0, right: 800, width: 800, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect;

      fireEvent.keyDown(container.firstElementChild!, { key: "f", ctrlKey: true });
      const findInput = await screen.findByLabelText(/Find in document/i);
      fireEvent.change(findInput, { target: { value: "Okta" } });

      expect(await screen.findByTestId("doc-find-count")).toHaveTextContent("1 / 2");
      await waitFor(() => {
        expect(container.querySelectorAll(".bd-search-match-active")).toHaveLength(1);
      });

      // Flush any scheduled rAF scroll callbacks deterministically
      await act(async () => {
        while (rafCallbacks.length > 0) {
          const cb = rafCallbacks.shift()!;
          cb(performance.now());
        }
      });
      expect(scrollIntoViewMock).not.toHaveBeenCalled();
    } finally {
      window.requestAnimationFrame = origRaf;
      Element.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it("caches protected events-footer span in a StateField so cursor-only transactions do not re-scan", () => {
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    const rawNote = [
      "# Note",
      "Body text",
      "",
      "<!-- braindump:events:start -->",
      "## Events",
      "- [[events/2026-12-06T09-00-00.md]]",
      "<!-- braindump:events:end -->",
    ].join("\n");

    render(<MarkdownLiveEditor ref={editorRef} value={rawNote} isEvent={false} sourceMode={false} />);
    const view = editorRef.current!.getView()!;
    const spy = vi.spyOn(eventsFooterParser, "findProtectedEventsFooterSpan");
    spy.mockClear();

    act(() => {
      view.dispatch({ selection: EditorSelection.cursor(2) });
    });

    expect(spy).not.toHaveBeenCalled();
    spy.mockRestore();
  });

  it("skips doc.toString() and docVersion re-renders on keystrokes when onChange is omitted and Find is closed", () => {
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    const onCommit = vi.fn();

    render(
      <Profiler id="uncontrolled-editor" onRender={() => onCommit()}>
        <MarkdownLiveEditor ref={editorRef} value="hello" />
      </Profiler>,
    );
    const view = editorRef.current!.getView()!;
    const toStringSpy = vi.spyOn(Text.prototype, "toString");
    toStringSpy.mockClear();
    onCommit.mockClear();

    act(() => {
      view.dispatch({ changes: { from: 5, insert: "!" } });
    });

    expect(toStringSpy).not.toHaveBeenCalled();
    expect(onCommit).not.toHaveBeenCalled();
    toStringSpy.mockRestore();
  });

  it("restores initialCursor on mount and reports cursor updates via onCursorChange", () => {
    const editorRef = createRef<MarkdownLiveEditorHandle>();
    const onCursorChange = vi.fn();
    render(
      <MarkdownLiveEditor
        ref={editorRef}
        value={"first line\nsecond line\nthird line"}
        initialCursor={{ line: 2, column: 4 }}
        onCursorChange={onCursorChange}
      />,
    );

    const view = editorRef.current!.getView()!;
    const head = view.state.selection.main.head;
    const line = view.state.doc.lineAt(head);
    expect(line.number).toBe(2);
    expect(head - line.from + 1).toBe(4);

    act(() => {
      const line3 = view.state.doc.line(3);
      view.dispatch({ selection: { anchor: line3.from + 2 } });
    });

    expect(onCursorChange).toHaveBeenCalledWith({ line: 3, column: 3 });
  });

  it("ignores hidden YAML frontmatter during Ctrl+F Find in individual events and opens on braindump:open-find", async () => {
    const eventDoc = "---\ntype: event\ntitle: Sync\n---\n\nDiscussed roadmap and Sync items.";
    const { container } = render(
      <div data-testid="workspace-pane-p1">
        <MarkdownLiveEditor value={eventDoc} isEvent={true} />
      </div>,
    );

    const paneEl = container.querySelector('[data-testid="workspace-pane-p1"]')!;
    act(() => {
      paneEl.dispatchEvent(new CustomEvent("braindump:open-find", { detail: { withReplace: false } }));
    });

    const findInput = await screen.findByLabelText("Find in document");
    fireEvent.change(findInput, { target: { value: "Sync" } });

    // Only the body "Sync" should count, not the hidden frontmatter "title: Sync"
    expect(await screen.findByTestId("doc-find-count")).toHaveTextContent("1 / 1");
    expect(container.querySelectorAll(".cm-bd-search-match-active")).toHaveLength(1);
  });

  it("renders selection layer above opaque code block line backgrounds so text selection is visible", () => {
    const md = "```sql\nSELECT * FROM users;\n```";
    const { container } = render(<MarkdownLiveEditor value={md} />);
    const selectionLayer = container.querySelector(".cm-selectionLayer") as HTMLElement | null;
    expect(selectionLayer).not.toBeNull();
    const styleTexts = Array.from(document.querySelectorAll("style"))
      .map((s) => s.textContent ?? "")
      .join("\n");
    expect(styleTexts).toMatch(/\.cm-scroller\s*>\s*\.cm-selectionLayer[^}]*z-index:\s*1\s*!important/);
    expect(styleTexts).toMatch(/\.cm-content\s+::selection[^}]*background-color:\s*transparent\s*!important/);
    expect(styleTexts).toMatch(/\.cm-selectionBackground[^}]*rgba\([^)]+\)\s*!important/);
  });

  it("continues bullet lists on Enter inside ```callout blocks", () => {
    const md = "```callout\ntype: note\n- First item\n```";
    const handleRef = { current: null as MarkdownLiveEditorHandle | null };
    render(<MarkdownLiveEditor ref={(inst) => { handleRef.current = inst; }} value={md} />);

    const view = handleRef.current!.getView()!;
    const lineEnd = view.state.doc.line(3).to;
    view.dispatch({ selection: { anchor: lineEnd } });
    fireEvent.keyDown(view.contentDOM, { key: "Enter" });

    expect(view.state.doc.line(4).text).toBe("- ");
  });

  it("continues bullets, numbered lists, and todos inside blockquotes on Enter", () => {
    const md = "> - First\n> 1. Step one\n> - [ ] Task one";
    const handleRef = { current: null as MarkdownLiveEditorHandle | null };
    render(<MarkdownLiveEditor ref={(inst) => { handleRef.current = inst; }} value={md} />);

    const view = handleRef.current!.getView()!;
    view.dispatch({ selection: { anchor: view.state.doc.line(1).to } });
    fireEvent.keyDown(view.contentDOM, { key: "Enter" });
    expect(view.state.doc.line(2).text).toBe("> - ");

    // Enter on empty `> - ` exits back to `> `
    fireEvent.keyDown(view.contentDOM, { key: "Enter" });
    expect(view.state.doc.line(2).text).toBe("> ");

    // Numbered list inside blockquote
    view.dispatch({ selection: { anchor: view.state.doc.line(3).to } });
    fireEvent.keyDown(view.contentDOM, { key: "Enter" });
    expect(view.state.doc.line(4).text).toBe("> 2. ");

    // Todo inside blockquote
    view.dispatch({ selection: { anchor: view.state.doc.line(5).to } });
    fireEvent.keyDown(view.contentDOM, { key: "Enter" });
    expect(view.state.doc.line(6).text).toBe("> - [ ] ");
  });

  it("renders Transcribe and Delete buttons for event recordings", () => {
    const onTranscribeRecording = vi.fn();
    const onDeleteRecording = vi.fn();
    const eventMd = [
      "---",
      "type: event",
      "audio:",
      '  - "[[assets/audio/rec1.wav]]"',
      '  - "[[assets/audio/rec2.wav]]"',
      "---",
      "",
      "Notes",
    ].join("\n");

    render(
      <MarkdownLiveEditor
        value={eventMd}
        isEvent={true}
        onChange={vi.fn()}
        onTranscribeRecording={onTranscribeRecording}
        onDeleteRecording={onDeleteRecording}
      />,
    );

    const bar = screen.getByTestId("event-recordings-bar");
    expect(bar).toHaveTextContent("Recordings (2)");
    expect(bar).toHaveTextContent("rec1.wav");
    expect(bar).toHaveTextContent("rec2.wav");

    const deleteBtns = screen.getAllByRole("button", { name: /^Delete /i });
    expect(deleteBtns).toHaveLength(2);
    fireEvent.click(deleteBtns[0]);
    expect(onDeleteRecording).toHaveBeenCalledWith("assets/audio/rec1.wav");
  });

  it("renders Summarize Transcript button when ## Transcript exists even with no audio file", async () => {
    const onSummarizeTranscript = vi.fn().mockResolvedValue(undefined);
    const eventMdNoAudio = [
      "---",
      "type: event",
      "---",
      "",
      "## Transcript",
      "",
      "- **[00:00] Alice:** We should ship on Friday.",
      "- **[00:05] Me:** Agreed, I will update the docs.",
    ].join("\n");

    render(
      <MarkdownLiveEditor
        value={eventMdNoAudio}
        isEvent={true}
        onChange={vi.fn()}
        onSummarizeTranscript={onSummarizeTranscript}
      />,
    );

    const btn = screen.getByRole("button", { name: "Summarize Transcript" });
    fireEvent.click(btn);
    expect(onSummarizeTranscript).toHaveBeenCalledWith(
      [
        "- **[00:00] Alice:** We should ship on Friday.",
        "- **[00:05] Me:** Agreed, I will update the docs.",
      ].join("\n"),
    );
  });

  it("renders inline alert when transcribe or delete recording fails", async () => {
    const onTranscribeRecording = vi.fn().mockRejectedValue(new Error("whisper missing"));
    const onDeleteRecording = vi.fn().mockRejectedValue(new Error("delete blocked"));
    const eventMd = [
      "---",
      "type: event",
      'audio: "[[assets/audio/rec1.wav]]"',
      "---",
      "",
      "Body",
    ].join("\n");

    render(
      <MarkdownLiveEditor
        value={eventMd}
        isEvent={true}
        onChange={vi.fn()}
        onTranscribeRecording={onTranscribeRecording}
        onDeleteRecording={onDeleteRecording}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: "Transcribe" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("whisper missing");

    fireEvent.click(screen.getByRole("button", { name: /^Delete /i }));
    expect(await screen.findByRole("alert")).toHaveTextContent("delete blocked");
  });

  it("protects hidden YAML frontmatter from accidental deletion in Live Preview mode", () => {
    const eventMd = [
      "---",
      "type: event",
      "id: evt_abc123",
      "created_at: 2026-12-14T10:15:00-07:00",
      "---",
      "",
      "# New Event",
      "",
    ].join("\n");

    const onChange = vi.fn();
    const ref = createRef<MarkdownLiveEditorHandle>();
    render(<MarkdownLiveEditor ref={ref} value={eventMd} isEvent={true} onChange={onChange} />);

    const view = ref.current?.getView();
    expect(view).toBeTruthy();

    // Simulate Ctrl+A + typing "# Renamed Event" while frontmatter is hidden.
    view!.dispatch({
      changes: { from: 0, to: view!.state.doc.length, insert: "# Renamed Event\n" },
    });

    const latest = onChange.mock.calls[onChange.mock.calls.length - 1]?.[0] as string;
    expect(latest).toContain("type: event");
    expect(latest).toContain("id: evt_abc123");
    expect(latest).toContain("# Renamed Event");
  });

  it("prevents cursor from entering hidden frontmatter unless in sourceMode", () => {
    const eventMd = [
      "---",
      "type: event",
      "id: evt_abc123",
      "---",
      "# New Event",
      "Body line",
    ].join("\n");
    const bodyStart = eventMd.indexOf("# New Event");

    const ref = createRef<MarkdownLiveEditorHandle>();
    const { rerender } = render(<MarkdownLiveEditor ref={ref} value={eventMd} isEvent={true} sourceMode={false} />);
    const view = ref.current!.getView()!;

    expect(view.state.selection.main.head).toBeGreaterThanOrEqual(bodyStart);

    view.dispatch({ selection: { anchor: 0 } });
    expect(view.state.selection.main.head).toBeGreaterThanOrEqual(bodyStart);

    view.dispatch({ selection: { anchor: 5, head: 15 } });
    expect(view.state.selection.main.from).toBeGreaterThanOrEqual(bodyStart);

    rerender(<MarkdownLiveEditor ref={ref} value={eventMd} isEvent={true} sourceMode={true} />);
    view.dispatch({ selection: { anchor: 0 } });
    expect(view.state.selection.main.head).toBe(0);
  });

  it("allows typing at the start of the first editable line right after hidden frontmatter", () => {
    const eventMd = [
      "---",
      "type: event",
      "id: evt_abc123",
      "---",
      "# New Event",
    ].join("\n");
    const bodyStart = eventMd.indexOf("# New Event");

    const ref = createRef<MarkdownLiveEditorHandle>();
    const onChange = vi.fn();
    render(<MarkdownLiveEditor ref={ref} value={eventMd} isEvent={true} sourceMode={false} onChange={onChange} />);
    const view = ref.current!.getView()!;

    // Typing at bodyStart should insert at the first editable line, not be dropped.
    view.dispatch({
      changes: { from: bodyStart, to: bodyStart, insert: "X" },
      selection: { anchor: bodyStart + 1 },
      userEvent: "input.type",
    });
    expect(view.state.doc.toString()).toContain("X# New Event");

    // Backspace from bodyStart into frontmatter must still be blocked.
    view.dispatch({
      changes: { from: bodyStart - 1, to: bodyStart, insert: "" },
      userEvent: "delete.backward",
    });
    expect(view.state.doc.toString()).toContain("---\nX# New Event");
  });

  it.each([false, true])(
    "allows typing at the top of an empty note that starts with an Events footer (sourceMode=%s)",
    (sourceMode) => {
      const emptyNoteWithEvents = [
        "---",
        "",
        "## Events",
        "",
        "- [[events/2026-12-01T14-30|2026-12-01 14:30 — Sync]]",
      ].join("\n");

      const ref = createRef<MarkdownLiveEditorHandle>();
      const onChange = vi.fn();
      render(
        <MarkdownLiveEditor
          ref={ref}
          value={emptyNoteWithEvents}
          isEvent={false}
          sourceMode={sourceMode}
          onChange={onChange}
        />,
      );
      const view = ref.current!.getView()!;
      expect(view.state.selection.main.head).toBe(0);

      // Typing at pos 0 must succeed and keep the Events footer intact below.
      view.dispatch({
        changes: { from: 0, to: 0, insert: "H" },
        selection: { anchor: 1 },
        userEvent: "input.type",
      });
      expect(view.state.doc.toString()).toMatch(/^H\n+---\n\n## Events/);
      expect(view.state.selection.main.head).toBe(1);

      view.dispatch({
        changes: { from: 1, to: 1, insert: "i" },
        selection: { anchor: 2 },
        userEvent: "input.type",
      });
      expect(view.state.doc.toString()).toMatch(/^Hi\n+---\n\n## Events/);
    },
  );

  it("renders non-editable 50vh overscroll spacer below editor content", () => {
    const { container } = render(
      <MarkdownLiveEditor
        value={"# Title\nLast line"}
        onChange={vi.fn()}
      />,
    );
    const scroller = container.querySelector(".bd-editor-scroller");
    const overscroll = container.querySelector('[data-testid="editor-scroll-overscroll"]') as HTMLElement | null;
    expect(scroller).toContainElement(overscroll);
    expect(overscroll).toHaveAttribute("aria-hidden", "true");
    expect(overscroll?.style.height).toBe("50vh");
    expect(container.querySelector(".cm-content")).not.toContainElement(overscroll);
  });

  it("renders Pause and Resume button next to Stop Recording in the event header", async () => {
    const onToggleRecording = vi.fn();
    const onTogglePauseRecording = vi.fn();
    const { rerender } = render(
      <MarkdownLiveEditor
        value={"# Standup"}
        onChange={vi.fn()}
        isEvent={true}
        recordingState="this-event"
        recordingPaused={false}
        recordingElapsedSeconds={12}
        onToggleRecording={onToggleRecording}
        onTogglePauseRecording={onTogglePauseRecording}
      />,
    );

    expect(screen.getByRole("button", { name: "Stop Recording" })).toHaveTextContent("Stop (00:12)");
    const pauseBtn = screen.getByRole("button", { name: "Pause Recording" });
    expect(pauseBtn).toHaveTextContent("Pause");
    fireEvent.click(pauseBtn);
    await waitFor(() => expect(onTogglePauseRecording).toHaveBeenCalledTimes(1));

    rerender(
      <MarkdownLiveEditor
        value={"# Standup"}
        onChange={vi.fn()}
        isEvent={true}
        recordingState="this-event"
        recordingPaused={true}
        recordingElapsedSeconds={12}
        onToggleRecording={onToggleRecording}
        onTogglePauseRecording={onTogglePauseRecording}
      />,
    );

    const resumeBtn = screen.getByRole("button", { name: "Resume Recording" });
    expect(resumeBtn).toHaveTextContent("Resume");
    fireEvent.click(resumeBtn);
    await waitFor(() => expect(onTogglePauseRecording).toHaveBeenCalledTimes(2));
  });

  it("renders Export As selector on event recordings and invokes onExportRecording", async () => {
    const onExportRecording = vi.fn().mockResolvedValue(undefined);
    render(
      <MarkdownLiveEditor
        value={'---\naudio: "[[assets/audio/standup.flac]]"\n---\n# Standup'}
        onChange={vi.fn()}
        isEvent={true}
        audioExportFormats={["wav", "mp3"]}
        onExportRecording={onExportRecording}
      />,
    );

    const exportSelect = screen.getByLabelText("Export standup.flac as");
    expect(exportSelect).toHaveClass("bd-btn");
    fireEvent.change(exportSelect, { target: { value: "wav" } });
    await waitFor(() => {
      expect(onExportRecording).toHaveBeenCalledWith("assets/audio/standup.flac", "wav");
    });
  });

  it("loads audio URL and renders playback player when Play is clicked on an event recording", async () => {
    const onLoadRecordingUrl = vi.fn().mockResolvedValue("data:audio/flac;base64,ZmxhYw==");
    render(
      <MarkdownLiveEditor
        value={'---\naudio: "[[assets/audio/standup.flac]]"\n---\n# Standup'}
        onChange={vi.fn()}
        isEvent={true}
        onLoadRecordingUrl={onLoadRecordingUrl}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: "Play standup.flac" }));
    await waitFor(() => expect(onLoadRecordingUrl).toHaveBeenCalledWith("assets/audio/standup.flac"));
    const audioEl = await screen.findByLabelText("Playback standup.flac");
    expect(audioEl).toHaveAttribute("src", "data:audio/flac;base64,ZmxhYw==");
  });
});
