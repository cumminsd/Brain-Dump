import { EditorSelection, EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { fireEvent } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { wikiLinkExtension } from "./wikiLinkExtension";

describe("wikiLinkExtension — Create-on-Click WikiLinks, Embeds & External Web Links", () => {
  it("renders [[Target]] and [[Target|Alias]] as clickable chips and invokes onOpenOrCreateWikiLink ONLY on click (never mid-typing)", () => {
    const onOpenOrCreateWikiLink = vi.fn();
    const parent = document.createElement("div");

    const view = new EditorView({
      state: EditorState.create({
        doc: "Line 1 active\nSee [[Projects/Project-Alpha]] and [[People/Sarah-Chen|Sarah]].",
        selection: EditorSelection.cursor(0),
        extensions: [
          wikiLinkExtension({
            onOpenOrCreateWikiLink,
          }),
        ],
      }),
      parent,
    });

    // Simulate typing a brand-new unresolved [[Coworkers/New-Person]] mid-typing on line 1
    const typedLink = " [[Coworkers/New-Person]]";
    for (const ch of typedLink) {
      const pos = view.state.selection.main.head;
      view.dispatch({
        changes: { from: pos, to: pos, insert: ch },
        selection: EditorSelection.cursor(pos + 1),
      });
    }

    // Move cursor to end of line 2 and back to line 1 — still ZERO file creation calls!
    expect(onOpenOrCreateWikiLink).not.toHaveBeenCalled();

    // Check rendered chips on inactive line 2 (folder prefix hidden when not editing)
    const chips = parent.querySelectorAll(".cm-bd-wikilink");
    expect(chips.length).toBe(2);
    expect(chips[0].textContent).toBe("Project-Alpha");
    expect(chips[1].textContent).toBe("Sarah");

    // Clicking the chip invokes onOpenOrCreateWikiLink(target, { newTab: true })
    fireEvent.click(chips[0]);
    expect(onOpenOrCreateWikiLink).toHaveBeenCalledTimes(1);
    expect(onOpenOrCreateWikiLink).toHaveBeenLastCalledWith("Projects/Project-Alpha", {
      newTab: true,
    });

    fireEvent.click(chips[1]);
    expect(onOpenOrCreateWikiLink).toHaveBeenCalledTimes(2);
    expect(onOpenOrCreateWikiLink).toHaveBeenLastCalledWith("People/Sarah-Chen", {
      newTab: true,
    });

    // Moving cursor onto line 2 reveals raw [[Projects/Project-Alpha]] and [[People/Sarah-Chen|Sarah]]
    const line2Pos = view.state.doc.line(2).from + 2;
    view.dispatch({ selection: EditorSelection.cursor(line2Pos) });
    const lines = parent.querySelectorAll(".cm-line");
    expect(lines[1].textContent).toBe(
      "See [[Projects/Project-Alpha]] and [[People/Sarah-Chen|Sarah]].",
    );

    view.destroy();
  });

  it("mounts ![[assets/...]] and ![Title](https://...) via injected renderEmbedWidget callback", () => {
    const renderEmbedWidget = vi.fn((embed) => {
      const el = document.createElement("div");
      el.setAttribute("data-testid", `custom-embed-${embed.kind}`);
      el.textContent = `${embed.kind}:${embed.target}:${embed.title ?? ""}:${embed.width ?? ""}`;
      return el;
    });

    const parent = document.createElement("div");
    const doc = [
      "Cursor here",
      "![[assets/pdfs/alpha-overview.pdf]]",
      "![[assets/images/diagram.png|420]]",
      "![Go Cloud Development Kit](https://gocloud.dev)",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [
          wikiLinkExtension({
            renderEmbedWidget,
          }),
        ],
      }),
      parent,
    });

    expect(renderEmbedWidget).toHaveBeenCalledTimes(3);
    const internalEmbeds = parent.querySelectorAll('[data-testid="custom-embed-internal-asset"]');
    expect(internalEmbeds.length).toBe(2);
    expect(internalEmbeds[0].textContent).toBe(
      "internal-asset:assets/pdfs/alpha-overview.pdf::",
    );
    expect(internalEmbeds[1].textContent).toBe(
      "internal-asset:assets/images/diagram.png::420",
    );

    const bookmarkEmbed = parent.querySelector('[data-testid="custom-embed-web-bookmark"]');
    expect(bookmarkEmbed).not.toBeNull();
    expect(bookmarkEmbed?.textContent).toBe(
      "web-bookmark:https://gocloud.dev:Go Cloud Development Kit:",
    );

    // Moving cursor onto line 2 reveals raw ![[assets/pdfs/alpha-overview.pdf]]
    view.dispatch({ selection: EditorSelection.cursor(view.state.doc.line(2).from + 1) });
    expect(parent.querySelectorAll(".cm-line")[1].textContent).toBe(
      "![[assets/pdfs/alpha-overview.pdf]]",
    );

    view.destroy();
  });

  it("renders standard external [Title](https://...) links and safely opens only http/https URLs", () => {
    const onOpenExternalUrl = vi.fn();
    const parent = document.createElement("div");
    const doc = [
      "Cursor line",
      "Read [Go CDK Docs](https://gocloud.dev/howto/blob/) and ignore [Bad](javascript:alert(1)).",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [wikiLinkExtension({ onOpenExternalUrl })],
      }),
      parent,
    });

    const links = parent.querySelectorAll(".cm-bd-external-link");
    expect(links.length).toBe(1);
    expect(links[0].textContent).toContain("Go CDK Docs");

    fireEvent.click(links[0]);
    expect(onOpenExternalUrl).toHaveBeenCalledTimes(1);
    expect(onOpenExternalUrl).toHaveBeenCalledWith("https://gocloud.dev/howto/blob/");

    view.destroy();
  });

  it("formats event WikiLink labels as separate date and time in 12h or 24h without altering target", () => {
    const onOpenOrCreateWikiLink = vi.fn();
    const parent = document.createElement("div");

    const view = new EditorView({
      state: EditorState.create({
        doc: "Line 1 active\nSee [[events/2026-12-01T14-30-00]] and [[events/2026-12-01T09-05|2026-12-01 09:05 — Standup]].",
        selection: EditorSelection.cursor(0),
        extensions: [
          wikiLinkExtension({
            onOpenOrCreateWikiLink,
            getTimeFormat: () => "12h",
          }),
        ],
      }),
      parent,
    });

    const chips = parent.querySelectorAll(".cm-bd-wikilink");
    expect(chips.length).toBe(2);
    expect(chips[0].textContent).toBe("2026-12-01 2:30 PM");
    expect(chips[1].textContent).toBe("2026-12-01 9:05 AM — Standup");

    fireEvent.click(chips[0]);
    expect(onOpenOrCreateWikiLink).toHaveBeenCalledWith("events/2026-12-01T14-30-00", {
      newTab: true,
    });

    view.destroy();
  });

  it("renders bare http/https URLs as clickable external links while ignoring inline code and trailing punctuation", () => {
    const onOpenExternalUrl = vi.fn();
    const parent = document.createElement("div");
    const doc = [
      "Cursor line",
      "Visit https://example.com/docs?q=1&x=2, or http://localhost:8080. Ignore `https://code.example.com`.",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [wikiLinkExtension({ onOpenExternalUrl })],
      }),
      parent,
    });

    const links = parent.querySelectorAll(".cm-bd-external-link");
    expect(links.length).toBe(2);
    expect(links[0].textContent).toBe("https://example.com/docs?q=1&x=2");
    expect(links[1].textContent).toBe("http://localhost:8080");

    fireEvent.click(links[0]);
    expect(onOpenExternalUrl).toHaveBeenNthCalledWith(1, "https://example.com/docs?q=1&x=2");

    fireEvent.click(links[1]);
    expect(onOpenExternalUrl).toHaveBeenNthCalledWith(2, "http://localhost:8080");

    view.destroy();
  });

  it("renders markdown links even when the target inside () has spaces, missing scheme, or garbage", () => {
    const onOpenExternalUrl = vi.fn();
    const parent = document.createElement("div");
    const doc = [
      "Cursor line",
      "Check [Spaced Link](https://example.com/path with spaces?a=1) and [Rough](example.com/garbage<>#%).",
    ].join("\n");

    const view = new EditorView({
      state: EditorState.create({
        doc,
        selection: EditorSelection.cursor(0),
        extensions: [wikiLinkExtension({ onOpenExternalUrl })],
      }),
      parent,
    });

    const links = parent.querySelectorAll(".cm-bd-external-link");
    expect(links.length).toBe(2);
    expect(links[0].textContent).toBe("Spaced Link");
    expect(links[1].textContent).toBe("Rough");

    fireEvent.click(links[0]);
    expect(onOpenExternalUrl).toHaveBeenNthCalledWith(
      1,
      "https://example.com/path with spaces?a=1",
    );

    fireEvent.click(links[1]);
    expect(onOpenExternalUrl).toHaveBeenNthCalledWith(2, "example.com/garbage<>#%");

    view.destroy();
  });
});
