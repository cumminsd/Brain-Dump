import { EditorSelection, EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import {
  CompletionContext,
  startCompletion,
  type CompletionResult,
} from "@codemirror/autocomplete";
import { describe, expect, it } from "vitest";
import { emojiCompletionExtension } from "./emojiCompletion";
import {
  buildWikiLinkSuggestions,
  createWikiLinkCompletionSource,
  wikiLinkAddToOptions,
} from "./wikiLinkCompletion";

describe("wikiLinkCompletion", () => {
  const targets = [
    { path: "People/Jarad Duersch", aliases: ["Jarad"] },
    { path: "People/Jason Frandsen" },
    "Security",
  ];

  it("returns both matching aliases and file names with Obsidian-style titles and subtitles", () => {
    const results = buildWikiLinkSuggestions(targets, "Jar");

    expect(results).toEqual([
      {
        title: "Jarad",
        subtitle: "People/Jarad Duersch",
        insertTarget: "People/Jarad Duersch|Jarad",
        isAlias: true,
        path: "People/Jarad Duersch",
      },
      {
        title: "Jarad Duersch",
        subtitle: "People/",
        insertTarget: "People/Jarad Duersch",
        isAlias: false,
        path: "People/Jarad Duersch",
      },
    ]);
  });

  it("omits folder subtitle for root-level notes and supports multiple aliases", () => {
    const multiTargets = [
      { path: "People/Jarad Duersch", aliases: ["Jarad", "J-Rod"] },
      "Security",
    ];

    expect(buildWikiLinkSuggestions(multiTargets, "J-R")).toEqual([
      {
        title: "J-Rod",
        subtitle: "People/Jarad Duersch",
        insertTarget: "People/Jarad Duersch|J-Rod",
        isAlias: true,
        path: "People/Jarad Duersch",
      },
    ]);

    expect(buildWikiLinkSuggestions(multiTargets, "Sec")).toEqual([
      {
        title: "Security",
        subtitle: undefined,
        insertTarget: "Security",
        isAlias: false,
        path: "Security",
      },
    ]);
  });

  it("renders alias arrow icon and subtitle via addToOptions and preserves ordering", () => {
    const source = createWikiLinkCompletionSource(() => targets);
    const state = EditorState.create({
      doc: "Meet [[Jar",
      selection: EditorSelection.cursor(10),
    });
    const ctx = new CompletionContext(state, 10, true);
    const result = source(ctx) as CompletionResult | null;

    expect(result).not.toBeNull();
    expect(result!.filter).toBe(false);
    expect(result!.options).toHaveLength(2);

    const aliasOpt = result!.options[0];
    const fileOpt = result!.options[1];
    expect(aliasOpt.label).toBe("Jarad");
    expect(aliasOpt.apply).toBe("People/Jarad Duersch|Jarad]]");
    expect(fileOpt.label).toBe("Jarad Duersch");
    expect(fileOpt.apply).toBe("People/Jarad Duersch]]");
    expect(result!.getMatch?.(aliasOpt)).toEqual([0, 3]);

    const parent = document.createElement("div");
    const view = new EditorView({
      state: EditorState.create({
        doc: "Meet [[Jar",
        selection: EditorSelection.cursor(10),
        extensions: [emojiCompletionExtension([source], { addToOptions: wikiLinkAddToOptions })],
      }),
      parent,
    });
    startCompletion(view);

    const aliasSub = wikiLinkAddToOptions[0].render(aliasOpt);
    const aliasIcon = wikiLinkAddToOptions[1].render(aliasOpt);
    expect(aliasSub?.textContent).toBe("People/Jarad Duersch");
    expect(aliasIcon?.className).toBe("cm-bd-wiki-alias-icon");

    const fileSub = wikiLinkAddToOptions[0].render(fileOpt);
    const fileIcon = wikiLinkAddToOptions[1].render(fileOpt);
    expect(fileSub?.textContent).toBe("People/");
    expect(fileIcon).toBeNull();

    view.destroy();
  });

  it("moves cursor to the right of auto-closed ]] when accepting a WikiLink completion", () => {
    const source = createWikiLinkCompletionSource(() => targets);
    const parent = document.createElement("div");
    const view = new EditorView({
      state: EditorState.create({
        doc: "Meet [[Jar]]",
        selection: EditorSelection.cursor(10),
        extensions: [emojiCompletionExtension([source], { addToOptions: wikiLinkAddToOptions })],
      }),
      parent,
    });

    const ctx = new CompletionContext(view.state, 10, true);
    const result = source(ctx) as CompletionResult | null;
    expect(result).not.toBeNull();
    const fileOpt = result!.options[1];
    expect(typeof fileOpt.apply).toBe("function");
    if (typeof fileOpt.apply === "function") {
      fileOpt.apply(view, fileOpt, result!.from, 10);
    }

    expect(view.state.doc.toString()).toBe("Meet [[People/Jarad Duersch]]");
    expect(view.state.selection.main.head).toBe("Meet [[People/Jarad Duersch]]".length);

    view.destroy();
  });
});
