import { EditorState } from "@codemirror/state";
import { CompletionContext } from "@codemirror/autocomplete";
import { describe, expect, it } from "vitest";
import { createTodoPropertyCompletionSource } from "./todoPropertyCompletion";

function completeAt(doc: string, pos: number, categories: string[] = ["Work", "Security"]) {
  const state = EditorState.create({ doc });
  const ctx = new CompletionContext(state, pos, true);
  const source = createTodoPropertyCompletionSource({
    getCategories: () => categories,
    getNow: () => new Date(2026, 11, 2, 10, 0, 0), // Dec 2, 2026
  });
  return source(ctx);
}

describe("todoPropertyCompletion", () => {
  it("returns null on non-todo lines and on [[ wikilinks", () => {
    expect(completeAt("Regular note [cat", 17)).toBeNull();
    expect(completeAt("- [ ] Link to [[Proj", 20)).toBeNull();
  });

  it("offers category, due, and priority shortcuts when typing [ on a todo line", () => {
    const doc = "- [ ] Rotate keys [";
    const res = completeAt(doc, doc.length, ["Security", "Work"]);
    expect(res).not.toBeNull();
    const labels = res!.options.map((o) => o.label);
    expect(labels).toContain("[category:: Security]");
    expect(labels).toContain("[category:: Work]");
    expect(labels).toContain("[due:: 2026-12-02] (Today)");
    expect(labels).toContain("[due:: 2026-12-03] (Tomorrow)");
    expect(labels).toContain("[priority:: High]");
  });

  it("filters property shortcuts by typed key prefix", () => {
    const doc = "- [ ] Rotate keys [pri";
    const res = completeAt(doc, doc.length);
    expect(res).not.toBeNull();
    const labels = res!.options.map((o) => o.label);
    expect(labels).toEqual(["[priority:: High]", "[priority:: Medium]", "[priority:: Low]"]);
  });

  it("autocompletes existing category values after [category:: ", () => {
    const doc = "- [ ] Rotate keys [category:: Sec";
    const res = completeAt(doc, doc.length, ["Security", "Work", "Setup"]);
    expect(res).not.toBeNull();
    const labels = res!.options.map((o) => o.label);
    expect(labels).toEqual(["Security"]);
    expect(res!.options[0].apply).toBe("Security]");
  });

  it("autocompletes priority and due values inside [priority:: and [due::", () => {
    const priDoc = "- [ ] Task [priority:: m";
    const priRes = completeAt(priDoc, priDoc.length);
    expect(priRes!.options.map((o) => o.label)).toEqual(["Medium"]);

    const dueDoc = "- [ ] Task [due:: ";
    const dueRes = completeAt(dueDoc, dueDoc.length);
    expect(dueRes!.options.map((o) => o.label)).toEqual([
      "2026-12-02 (Today)",
      "2026-12-03 (Tomorrow)",
      "2026-12-09 (+7 days)",
    ]);
  });
});
