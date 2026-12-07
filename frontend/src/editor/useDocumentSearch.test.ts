import { EditorSelection, EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { protectedEventsFooterSpanField } from "./eventsFooterParser";
import { docSearchHighlightField, useDocumentSearch } from "./useDocumentSearch";

function createTestView(doc: string): { view: EditorView; parent: HTMLDivElement } {
  const parent = document.createElement("div");
  document.body.appendChild(parent);
  const view = new EditorView({
    parent,
    state: EditorState.create({
      doc,
      extensions: [protectedEventsFooterSpanField, docSearchHighlightField],
    }),
  });
  return { view, parent };
}

describe("useDocumentSearch", () => {
  const cleanups: Array<() => void> = [];

  afterEach(() => {
    while (cleanups.length > 0) {
      cleanups.pop()?.();
    }
  });

  it("opens with selected text, counts note + event matches, and steps with wraparound", () => {
    const doc = [
      "---",
      "title: Okta Plan",
      "---",
      "Okta rollout and Okta review.",
      "",
      "<!-- braindump:events:start -->",
      "## Events",
      "- [[events/2026-12-06T09-00-00.md]]",
      "<!-- braindump:events:end -->",
    ].join("\n");
    const { view, parent } = createTestView(doc);
    cleanups.push(() => {
      view.destroy();
      parent.remove();
    });

    const oktaIdx = doc.indexOf("Okta rollout");
    view.dispatch({ selection: EditorSelection.range(oktaIdx, oktaIdx + 4) });
    const viewRef = { current: view };

    const { result } = renderHook(() =>
      useDocumentSearch({
        viewRef,
        isSourceMode: false,
        isEvent: false,
        footerEvents: [
          {
            id: "events/2026-12-06T09-00-00.md",
            path: "events/2026-12-06T09-00-00.md",
            title: "Okta Sync",
            createdAt: "2026-12-06T09:00:00",
            body: "Check Okta status",
          },
        ],
      }),
    );

    act(() => {
      result.current.openFindBar(false);
    });

    expect(result.current.findOpen).toBe(true);
    expect(result.current.findQuery).toBe("Okta");
    // 2 in note body (frontmatter excluded) + 2 in event card (title + body)
    expect(result.current.noteMatches).toHaveLength(2);
    expect(result.current.totalMatches).toBe(4);
    expect(result.current.clampedMatchIdx).toBe(0);

    act(() => {
      result.current.stepMatch(-1);
    });
    expect(result.current.clampedMatchIdx).toBe(3);
    expect(result.current.searchHighlight?.activeEventId).toBe("events/2026-12-06T09-00-00.md");
    expect(result.current.searchHighlight?.activeMatchInCard).toBe(1);

    act(() => {
      result.current.closeFindBar();
    });
    expect(result.current.findOpen).toBe(false);
    expect(result.current.searchHighlight).toBeUndefined();
  });

  it("supports case-sensitive toggle, replace current, and replace all", () => {
    const doc = "Alpha alpha Alpha";
    const { view, parent } = createTestView(doc);
    cleanups.push(() => {
      view.destroy();
      parent.remove();
    });
    const viewRef = { current: view };

    const { result } = renderHook(() =>
      useDocumentSearch({
        viewRef,
        isSourceMode: true,
        isEvent: false,
        footerEvents: [],
      }),
    );

    act(() => {
      result.current.openFindBar(true);
      result.current.setFindQuery("Alpha");
      result.current.setReplaceQuery("Beta");
    });
    expect(result.current.replaceOpen).toBe(true);
    expect(result.current.totalMatches).toBe(3);

    act(() => {
      result.current.toggleCaseSensitive();
    });
    expect(result.current.caseSensitive).toBe(true);
    expect(result.current.totalMatches).toBe(2);

    act(() => {
      result.current.handleReplaceCurrent();
      result.current.bumpDocVersion();
    });
    expect(view.state.doc.toString()).toBe("Beta alpha Alpha");
    expect(result.current.totalMatches).toBe(1);

    act(() => {
      result.current.handleReplaceAll();
      result.current.bumpDocVersion();
    });
    expect(view.state.doc.toString()).toBe("Beta alpha Beta");
    expect(result.current.totalMatches).toBe(0);
  });

  it("invokes onBeforeSearchScroll when matches exist", () => {
    const { view, parent } = createTestView("Hello world");
    cleanups.push(() => {
      view.destroy();
      parent.remove();
    });
    const onBeforeSearchScroll = vi.fn();
    const viewRef = { current: view };

    const { result } = renderHook(() =>
      useDocumentSearch({
        viewRef,
        isSourceMode: true,
        isEvent: false,
        footerEvents: [],
        onBeforeSearchScroll,
      }),
    );

    act(() => {
      result.current.openFindBar(false);
      result.current.setFindQuery("Hello");
    });

    expect(onBeforeSearchScroll).toHaveBeenCalled();
  });
});
