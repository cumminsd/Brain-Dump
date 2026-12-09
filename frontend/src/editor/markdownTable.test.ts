import { EditorSelection, EditorState } from "@codemirror/state";
import { EditorView, lineNumbers } from "@codemirror/view";
import { describe, expect, it } from "vitest";
import {
  buildMarkdownTableSkeleton,
  formatAllMarkdownTables,
  formatMarkdownTable,
  markdownTableDecorationsField,
  markdownTableExtension,
} from "./markdownTable";

describe("markdownTableExtension", () => {
  it("renders GFM/Markdown tables as styled HTML tables when cursor is outside and reveals raw Markdown when cursor enters", () => {
    const parent = document.createElement("div");
    const doc = [
      "Intro line",
      "| Syntax | Description |",
      "| :--- | ---: |",
      "| Header | Title |",
      "| Paragraph | Text |",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [markdownTableExtension()],
      }),
      parent,
    });

    const table = parent.querySelector("table.cm-bd-table");
    expect(table).not.toBeNull();
    const headers = Array.from(table!.querySelectorAll("th")).map((th) => th.textContent);
    expect(headers).toEqual(["Syntax", "Description"]);
    const cells = Array.from(table!.querySelectorAll("td")).map((td) => td.textContent);
    expect(cells).toEqual(["Header", "Title", "Paragraph", "Text"]);
    expect((table!.querySelectorAll("th")[1] as HTMLElement).style.textAlign).toBe("right");

    // Moving cursor onto a table line reveals raw Markdown
    view.dispatch({ selection: EditorSelection.cursor(view.state.doc.line(2).from + 1) });
    expect(parent.querySelector("table.cm-bd-table")).toBeNull();
    expect(parent.querySelectorAll(".cm-line")[1].textContent).toBe("| Syntax    | Description |");
    expect(parent.querySelectorAll(".cm-line")[1].className).toContain("cm-bd-table-editing");

    view.destroy();
  });

  it("formats markdown tables so vertical bars align and supports Tab, Shift-Tab, and Enter navigation", () => {
    expect(
      formatMarkdownTable([
        "| Name | Role | Score |",
        "| :--- | :---: | ---: |",
        "| Ada | Engineer | 100 |",
        "| Bo | PM | 9 |",
      ]),
    ).toEqual([
      "| Name |   Role   | Score |",
      "| :--- | :------: | ----: |",
      "| Ada  | Engineer |   100 |",
      "| Bo   |    PM    |     9 |",
    ]);

    const parent = document.createElement("div");
    const doc = [
      "| Name | Role |",
      "| --- | --- |",
      "| Ada | Engineer |",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(2), // inside "Name" header cell
        extensions: [markdownTableExtension()],
      }),
      parent,
    });

    // Tab formats the table and moves from Name -> Role (skipping delimiter row on next Tab)
    const tabEvent = new KeyboardEvent("keydown", {
      key: "Tab",
      code: "Tab",
      keyCode: 9,
      bubbles: true,
      cancelable: true,
    });
    view.contentDOM.dispatchEvent(tabEvent);
    expect(tabEvent.defaultPrevented).toBe(true);
    expect(view.state.doc.toString()).toBe(
      [
        "| Name | Role     |",
        "| ---- | -------- |",
        "| Ada  | Engineer |",
      ].join("\n"),
    );

    // Tab again skips the delimiter row and lands in "Ada"
    view.contentDOM.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Tab", code: "Tab", keyCode: 9, bubbles: true, cancelable: true }),
    );
    // Enter on Ada row inserts a new aligned row below
    view.contentDOM.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Enter", code: "Enter", keyCode: 13, bubbles: true, cancelable: true }),
    );
    expect(view.state.doc.toString()).toBe(
      [
        "| Name | Role     |",
        "| ---- | -------- |",
        "| Ada  | Engineer |",
        "|      |          |",
      ].join("\n"),
    );

    view.destroy();
  });

  it("auto-formats a ragged table as soon as the cursor enters it for editing", () => {
    const parent = document.createElement("div");
    const doc = [
      "Intro",
      "| Name | Role |",
      "| --- | --- |",
      "| Ada | Engineer |",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [markdownTableExtension()],
      }),
      parent,
    });

    // Move cursor from outside ("Intro") into "Engineer"
    const engineerPos = doc.indexOf("Engineer") + 3;
    view.dispatch({ selection: EditorSelection.cursor(engineerPos) });

    const expectedDoc = [
      "Intro",
      "| Name | Role     |",
      "| ---- | -------- |",
      "| Ada  | Engineer |",
    ].join("\n");
    expect(view.state.doc.toString()).toBe(expectedDoc);
    expect(view.state.selection.main.head).toBe(expectedDoc.indexOf("Engineer") + 3);

    view.destroy();
  });

  it("evaluates $sum (subtotals + grand total), $count, $avg, $min, $max, and $sum(left) while preserving display format", () => {
    const parent = document.createElement("div");
    const doc = [
      "Summary",
      "| Item    | Q1        | Q2     | RowTotal   |",
      "| ------- | --------: | -----: | ---------: |",
      "| Widget  | $1,000.50 | $200.0 | $sum(left) |",
      "| Gadget  |           | $49.50 | $sum(left) |",
      "| Sub 1   | $sum      | $sum   | $count     |",
      "| Sprocket| $50.00    | $10.00 | $avg       |",
      "| Sub 2   | $sum      | $min   | $max       |",
      "| Grand   | $sum      |        |            |",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [markdownTableExtension()],
      }),
      parent,
    });

    const table = parent.querySelector("table.cm-bd-table")!;
    expect(table).not.toBeNull();
    const rows = Array.from(table.querySelectorAll("tbody tr")).map((tr) =>
      Array.from(tr.querySelectorAll("td")).map((td) => td.textContent),
    );

    expect(rows).toEqual([
      ["Widget", "$1,000.50", "$200.0", "$1,200.50"],
      ["Gadget", "", "$49.50", "$49.50"],
      ["Sub 1", "$1,000.50", "$249.50", "2"],
      ["Sprocket", "$50.00", "$10.00", "$625.00"],
      ["Sub 2", "$50.00", "$10.00", "$1,200.50"],
      ["Grand", "$1,050.50", "", ""],
    ]);

    // Clicking into the table still reveals the raw formula text for lossless editing
    view.dispatch({ selection: EditorSelection.cursor(doc.indexOf("$sum")) });
    expect(parent.querySelector("table.cm-bd-table")).toBeNull();
    expect(parent.textContent).toContain("$sum");

    view.destroy();
  });

  it("does not rebuild table DOM or block decorations when moving cursor outside the table", () => {
    const parent = document.createElement("div");
    const doc = [
      "- Item 1",
      "- Item 2",
      "- Item 3",
      "",
      "| A   | B   |",
      "| --- | --- |",
      "| 1   | 2   |",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [markdownTableExtension()],
      }),
      parent,
    });

    const tableBefore = parent.querySelector("table.cm-bd-table");
    const decoBefore = view.state.field(markdownTableDecorationsField);
    expect(tableBefore).not.toBeNull();

    // Move cursor across list items outside the table
    view.dispatch({ selection: EditorSelection.cursor(view.state.doc.line(2).from) });
    view.dispatch({ selection: EditorSelection.cursor(view.state.doc.line(3).from) });
    view.dispatch({ selection: EditorSelection.cursor(view.state.doc.line(1).from) });

    expect(view.state.field(markdownTableDecorationsField)).toBe(decoBefore);
    expect(parent.querySelector("table.cm-bd-table")).toBe(tableBefore);

    view.destroy();
  });

  it("places cursor at the beginning of the table when entering from above or below via keyboard", () => {
    const parent = document.createElement("div");
    const doc = [
      "Above",
      "| A   | B   |",
      "| --- | --- |",
      "| 1   | 2   |",
      "Below",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [markdownTableExtension()],
      }),
      parent,
    });

    // Simulate keyboard ArrowDown from above landing on the hidden-host last line of the table
    const tableFrom = doc.indexOf("| A");
    const tableTo = doc.indexOf("\nBelow");
    view.dispatch({
      selection: EditorSelection.cursor(tableTo),
      userEvent: "select",
    });
    expect(view.state.selection.main.head).toBe(tableFrom);

    // Move cursor below the table, then simulate keyboard ArrowUp entering from below
    const lastLineFrom = doc.indexOf("| 1");
    view.dispatch({ selection: EditorSelection.cursor(doc.length) });
    view.dispatch({
      selection: EditorSelection.cursor(tableTo),
      userEvent: "select",
    });
    expect(view.state.selection.main.head).toBe(lastLineFrom);

    view.destroy();
  });

  it("builds an aligned markdown table skeleton for the requested rows and columns", () => {
    expect(buildMarkdownTableSkeleton(3, 2)).toBe(
      [
        "| Col 1 | Col 2 |",
        "| ----- | ----- |",
        "|       |       |",
        "|       |       |",
      ].join("\n"),
    );
  });

  it("formats all markdown tables in a document while skipping fenced code blocks", () => {
    const input = [
      "# Title",
      "| A | Longer |",
      "| - | - |",
      "| 1 | 2 |",
      "",
      "```md",
      "| Raw | Table |",
      "| --- | --- |",
      "| 1 | 22222 |",
      "```",
    ]
      .join("\n")
      .replace("| - | - |", "| --- | --- |");

    expect(formatAllMarkdownTables(input)).toBe(
      [
        "# Title",
        "| A   | Longer |",
        "| --- | ------ |",
        "| 1   | 2      |",
        "",
        "```md",
        "| Raw | Table |",
        "| --- | --- |",
        "| 1 | 22222 |",
        "```",
      ].join("\n"),
    );
  });

  it("hides gutter line numbers for hidden table lines and restores them when editing", () => {
    const parent = document.createElement("div");
    const doc = [
      "Intro",
      "| A   | B   |",
      "| --- | --- |",
      "| 1   | 2   |",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [lineNumbers(), markdownTableExtension()],
      }),
      parent,
    });

    const hiddenGutters = parent.querySelectorAll(".cm-gutterElement.cm-bd-gutter-hidden");
    expect(hiddenGutters.length).toBe(2);
    const visibleGutters = Array.from(
      parent.querySelectorAll(".cm-lineNumbers .cm-gutterElement:not(.cm-bd-gutter-hidden)"),
    )
      .map((el) => el.textContent?.trim())
      .filter(Boolean);
    expect(visibleGutters).toContain("1");
    expect(visibleGutters).toContain("2");
    expect(visibleGutters).not.toContain("3");
    expect(visibleGutters).not.toContain("4");

    // Entering the table restores all line numbers
    view.dispatch({ selection: EditorSelection.cursor(doc.indexOf("| A")) });
    expect(parent.querySelectorAll(".cm-gutterElement.cm-bd-gutter-hidden").length).toBe(0);

    view.destroy();
  });
});
