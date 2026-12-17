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

  it("auto-closes inline backticks `, highlights ==, underscores _, and link ()", () => {
    const parent = document.createElement("div");

    // Inline code `code`
    const codeView = new EditorView({
      state: EditorState.create({ doc: "Run ", selection: EditorSelection.cursor(4), extensions: [autoCloseMarkdownExtension()] }),
      parent,
    });
    typeChar(codeView, "`");
    expect(codeView.state.doc.toString()).toBe("Run ``");
    expect(codeView.state.selection.main.head).toBe(5);
    typeChar(codeView, "ls");
    typeChar(codeView, "`");
    expect(codeView.state.doc.toString()).toBe("Run `ls`");
    expect(codeView.state.selection.main.head).toBe(8);

    // Highlight ==text==
    const hiView = new EditorView({
      state: EditorState.create({ doc: "", selection: EditorSelection.cursor(0), extensions: [autoCloseMarkdownExtension()] }),
      parent,
    });
    typeChar(hiView, "=");
    expect(hiView.state.doc.toString()).toBe("=");
    typeChar(hiView, "=");
    expect(hiView.state.doc.toString()).toBe("====");
    expect(hiView.state.selection.main.head).toBe(2);
    typeChar(hiView, "hi");
    typeChar(hiView, "=");
    typeChar(hiView, "=");
    expect(hiView.state.doc.toString()).toBe("==hi==");
    expect(hiView.state.selection.main.head).toBe(6);

    // Underscores _em_ while leaving snake_case untouched
    const emView = new EditorView({
      state: EditorState.create({ doc: "a ", selection: EditorSelection.cursor(2), extensions: [autoCloseMarkdownExtension()] }),
      parent,
    });
    typeChar(emView, "_");
    expect(emView.state.doc.toString()).toBe("a __");
    typeChar(emView, "b");
    typeChar(emView, "_");
    expect(emView.state.doc.toString()).toBe("a _b_");

    const snakeView = new EditorView({
      state: EditorState.create({ doc: "my", selection: EditorSelection.cursor(2), extensions: [autoCloseMarkdownExtension()] }),
      parent,
    });
    typeChar(snakeView, "_");
    expect(snakeView.state.doc.toString()).toBe("my_");

    // Markdown link [label](url)
    const linkView = new EditorView({
      state: EditorState.create({ doc: "[Docs]", selection: EditorSelection.cursor(6), extensions: [autoCloseMarkdownExtension()] }),
      parent,
    });
    typeChar(linkView, "(");
    expect(linkView.state.doc.toString()).toBe("[Docs]()");
    expect(linkView.state.selection.main.head).toBe(7);
    typeChar(linkView, "https://x.test");
    typeChar(linkView, ")");
    expect(linkView.state.doc.toString()).toBe("[Docs](https://x.test)");
    expect(linkView.state.selection.main.head).toBe(22);

    codeView.destroy();
    hiView.destroy();
    emView.destroy();
    snakeView.destroy();
    linkView.destroy();
  });

  it("wraps selected text with markdown delimiters and normalizes -[] / [] into - [ ]", () => {
    const parent = document.createElement("div");

    const wrapView = new EditorView({
      state: EditorState.create({
        doc: "hello world",
        selection: EditorSelection.range(0, 5),
        extensions: [autoCloseMarkdownExtension()],
      }),
      parent,
    });
    wrapView.dispatch({
      changes: { from: 0, to: 5, insert: "*" },
      selection: EditorSelection.cursor(1),
      userEvent: "input.type",
    });
    expect(wrapView.state.doc.toString()).toBe("*hello* world");
    // Pressing * again upgrades *hello* -> **hello**
    wrapView.dispatch({
      changes: { from: 0, to: 7, insert: "*" },
      selection: EditorSelection.cursor(1),
      userEvent: "input.type",
    });
    expect(wrapView.state.doc.toString()).toBe("**hello** world");

    const todoView = new EditorView({
      state: EditorState.create({ doc: "-[]", selection: EditorSelection.cursor(3), extensions: [autoCloseMarkdownExtension()] }),
      parent,
    });
    typeChar(todoView, " ");
    expect(todoView.state.doc.toString()).toBe("- [ ] ");
    expect(todoView.state.selection.main.head).toBe(6);

    wrapView.destroy();
    todoView.destroy();
  });

  it("jumps past closing ]] when pressing Tab inside a WikiLink", () => {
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
    typeChar(view, "[");
    typeChar(view, "Project Plan");
    expect(view.state.doc.toString()).toBe("See [[Project Plan]]");
    expect(view.state.selection.main.head).toBe(18);

    view.contentDOM.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", bubbles: true, cancelable: true }));
    expect(view.state.doc.toString()).toBe("See [[Project Plan]]");
    expect(view.state.selection.main.head).toBe(20);

    view.destroy();
  });

  it("wraps all selected ranges when typing a delimiter with multiple selections", () => {
    const view = new EditorView({
      state: EditorState.create({
        doc: "alpha beta gamma",
        selection: EditorSelection.create([
          EditorSelection.range(0, 5),
          EditorSelection.range(11, 16),
        ]),
        extensions: [EditorState.allowMultipleSelections.of(true), autoCloseMarkdownExtension()],
      }),
    });

    view.dispatch({
      changes: [
        { from: 0, to: 5, insert: "*" },
        { from: 11, to: 16, insert: "*" },
      ],
      userEvent: "input.type",
    });
    expect(view.state.doc.toString()).toBe("*alpha* beta *gamma*");
    expect(view.state.selection.ranges).toHaveLength(2);
    view.destroy();
  });
});
