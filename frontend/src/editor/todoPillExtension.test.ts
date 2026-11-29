import { EditorSelection, EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { fireEvent } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import {
  parseTodoLine,
  todoPillExtension,
  toggleTodoLineText,
  updateTodoPropertyInLine,
} from "./todoPillExtension";

describe("todoPillExtension — Inline [key:: value] Todo Property Pills & Checkboxes", () => {
  it("parses - [ ] and - [x] lines with inline [key:: value] properties accurately", () => {
    const line =
      "  - [ ] Finalize key derivation [category:: Security] [priority:: High] [due:: 2026-12-05]";
    const parsed = parseTodoLine(line, 4, 100);
    expect(parsed).not.toBeNull();
    expect(parsed?.checked).toBe(false);
    expect(parsed?.lineNumber).toBe(4);
    expect(parsed?.properties.map((p) => ({ key: p.key, value: p.value }))).toEqual([
      { key: "category", value: "Security" },
      { key: "priority", value: "High" },
      { key: "due", value: "2026-12-05" },
    ]);

    expect(parseTodoLine("Regular bullet - item [category:: Security]")).toBeNull();
  });

  it("toggles todo state and updates inline property values losslessly", () => {
    const unchecked = "- [ ] Schedule pen test [category:: Security] [due:: 2026-12-15]";
    const checked = toggleTodoLineText(unchecked);
    expect(checked).toBe("- [x] Schedule pen test [category:: Security] [due:: 2026-12-15]");
    expect(toggleTodoLineText(checked)).toBe(unchecked);

    const updatedCategory = updateTodoPropertyInLine(unchecked, "category", "Compliance");
    expect(updatedCategory).toBe(
      "- [ ] Schedule pen test [category:: Compliance] [due:: 2026-12-15]",
    );
  });

  it("renders interactive checkbox and colored property pills on inactive lines and mutates Markdown on toggle", () => {
    const onToggleTodo = vi.fn();
    const onTodoPropertyClick = vi.fn();
    const parent = document.createElement("div");
    const doc = [
      "# Action Items",
      "- [ ] Finalize AES spec [category:: Security] [due:: 2026-12-05]",
      "- [x] Share IAM template [category:: Engineering]",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [
          todoPillExtension({
            onToggleTodo,
            onTodoPropertyClick,
          }),
        ],
      }),
      parent,
    });

    const checkboxes = parent.querySelectorAll<HTMLInputElement>(
      "input.cm-bd-todo-checkbox",
    );
    expect(checkboxes.length).toBe(2);
    expect(checkboxes[0].checked).toBe(false);
    expect(checkboxes[1].checked).toBe(true);

    const pills = parent.querySelectorAll<HTMLElement>(".cm-bd-todo-pill");
    expect(pills.length).toBe(3);
    expect(pills[0].dataset.propKey).toBe("category");
    expect(pills[0].dataset.propValue).toBe("Security");
    expect(pills[1].dataset.propKey).toBe("due");
    expect(pills[1].dataset.propValue).toBe("2026-12-05");

    // Click pill -> invokes onTodoPropertyClick
    fireEvent.click(pills[0]);
    expect(onTodoPropertyClick).toHaveBeenCalledTimes(1);
    expect(onTodoPropertyClick).toHaveBeenCalledWith(
      expect.objectContaining({
        key: "category",
        value: "Security",
        lineNumber: 2,
      }),
    );

    // Click first checkbox -> mutates "- [ ]" to "- [x]" in plain Markdown buffer!
    fireEvent.click(checkboxes[0]);
    expect(view.state.doc.line(2).text).toBe(
      "- [x] Finalize AES spec [category:: Security] [due:: 2026-12-05]",
    );
    expect(onToggleTodo).toHaveBeenCalledWith({
      lineNumber: 2,
      checked: true,
      lineText: "- [x] Finalize AES spec [category:: Security] [due:: 2026-12-05]",
    });

    // Moving cursor onto line 2 reveals raw "[category:: Security] [due:: 2026-12-05]"
    view.dispatch({ selection: EditorSelection.cursor(view.state.doc.line(2).from + 6) });
    expect(parent.querySelectorAll(".cm-line")[1].textContent).toBe(
      "- [x] Finalize AES spec [category:: Security] [due:: 2026-12-05]",
    );

    view.destroy();
  });
});
