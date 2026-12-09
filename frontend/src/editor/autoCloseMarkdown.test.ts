import { EditorSelection, EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { describe, expect, it } from "vitest";
import { autoCloseMarkdownExtension } from "./autoCloseMarkdown";
import { livePreviewExtension } from "./livePreviewExtension";

function typeChar(view: EditorView, ch: string) {
  const pos = view.state.selection.main.head;
  view.dispatch({
    changes: { from: pos, to: pos, insert: ch },
    selection: EditorSelection.cursor(pos + ch.length),
    userEvent: "input.type",
  });
}

describe("autoCloseMarkdownExtension", () => {
  it("auto-closes [ to [] and [[ to [[]], and skips overtype ]", () => {
    const parent = document.createElement("div");
    const view = new EditorView({
      state: EditorState.create({
        doc: "See ",
        selection: EditorSelection.cursor(4),
        extensions: [autoCloseMarkdownExtension()],
      }),
      parent,
    });

    typeChar(view, "[");
    expect(view.state.doc.toString()).toBe("See []");
    expect(view.state.selection.main.head).toBe(5);

    typeChar(view, "[");
    expect(view.state.doc.toString()).toBe("See [[]]");
    expect(view.state.selection.main.head).toBe(6);

    typeChar(view, "A");
    expect(view.state.doc.toString()).toBe("See [[A]]");
    expect(view.state.selection.main.head).toBe(7);

    // Typing ] skips over the existing closing ]
    typeChar(view, "]");
    expect(view.state.doc.toString()).toBe("See [[A]]");
    expect(view.state.selection.main.head).toBe(8);

    typeChar(view, "]");
    expect(view.state.doc.toString()).toBe("See [[A]]");
    expect(view.state.selection.main.head).toBe(9);

    view.destroy();
  });

  it("auto-closes ``` at the start of a line and does not re-close when closing an open fence", () => {
    const parent = document.createElement("div");
    const view = new EditorView({
      state: EditorState.create({
        doc: "",
        selection: EditorSelection.cursor(0),
        extensions: [livePreviewExtension(), autoCloseMarkdownExtension()],
      }),
      parent,
    });

    typeChar(view, "`");
    typeChar(view, "`");
    expect(view.state.doc.toString()).toBe("``");

    typeChar(view, "`");
    expect(view.state.doc.toString()).toBe("```\n\n```");
    expect(view.state.selection.main.head).toBe(3);

    // Move inside an unclosed fenced block and type ``` — should NOT append another closing fence
    const view2 = new EditorView({
      state: EditorState.create({
        doc: "```go\nfmt.Println()\n",
        selection: EditorSelection.cursor("```go\nfmt.Println()\n".length),
        extensions: [livePreviewExtension(), autoCloseMarkdownExtension()],
      }),
      parent,
    });

    typeChar(view2, "`");
    typeChar(view2, "`");
    typeChar(view2, "`");
    expect(view2.state.doc.toString()).toBe("```go\nfmt.Println()\n```");

    view.destroy();
    view2.destroy();
  });

  it("auto-closes *, **, ***, and ~~, handles space for bullet lists, and overtypes closing markers", () => {
    const parent = document.createElement("div");
    const view = new EditorView({
      state: EditorState.create({
        doc: "",
        selection: EditorSelection.cursor(0),
        extensions: [autoCloseMarkdownExtension()],
      }),
      parent,
    });

    // * -> ** -> ***
    typeChar(view, "*");
    expect(view.state.doc.toString()).toBe("**");
    expect(view.state.selection.main.head).toBe(1);

    typeChar(view, "*");
    expect(view.state.doc.toString()).toBe("****");
    expect(view.state.selection.main.head).toBe(2);

    typeChar(view, "*");
    expect(view.state.doc.toString()).toBe("******");
    expect(view.state.selection.main.head).toBe(3);

    typeChar(view, "x");
    expect(view.state.doc.toString()).toBe("***x***");
    typeChar(view, "*");
    typeChar(view, "*");
    typeChar(view, "*");
    expect(view.state.doc.toString()).toBe("***x***");
    expect(view.state.selection.main.head).toBe(7);

    // Bullet list: typing space after * drops the auto-closed *
    const bulletView = new EditorView({
      state: EditorState.create({
        doc: "",
        selection: EditorSelection.cursor(0),
        extensions: [autoCloseMarkdownExtension()],
      }),
      parent,
    });
    typeChar(bulletView, "*");
    typeChar(bulletView, " ");
    expect(bulletView.state.doc.toString()).toBe("* ");
    expect(bulletView.state.selection.main.head).toBe(2);

    // ~~ strikethrough (single ~ does not auto-close, second ~ auto-closes to ~~~~)
    const strikeView = new EditorView({
      state: EditorState.create({
        doc: "",
        selection: EditorSelection.cursor(0),
        extensions: [autoCloseMarkdownExtension()],
      }),
      parent,
    });
    typeChar(strikeView, "~");
    expect(strikeView.state.doc.toString()).toBe("~");
    typeChar(strikeView, "~");
    expect(strikeView.state.doc.toString()).toBe("~~~~");
    expect(strikeView.state.selection.main.head).toBe(2);

    typeChar(strikeView, "s");
    expect(strikeView.state.doc.toString()).toBe("~~s~~");
    typeChar(strikeView, "~");
    typeChar(strikeView, "~");
    expect(strikeView.state.doc.toString()).toBe("~~s~~");
    expect(strikeView.state.selection.main.head).toBe(5);

    view.destroy();
    bulletView.destroy();
    strikeView.destroy();
  });
});
