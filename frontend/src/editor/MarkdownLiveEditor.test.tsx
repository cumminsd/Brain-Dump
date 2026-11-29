import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { createRef } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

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
});
