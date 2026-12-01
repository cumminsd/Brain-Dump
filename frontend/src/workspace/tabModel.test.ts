import { describe, expect, it } from "vitest";
import {
  applyFileMove,
  closeAllUnpinnedTabs,
  closeTab,
  createInitialTabModelState,
  openOrFocusTab,
  pinTab,
  tabReducer,
  unpinTab,
  updateTabViewport,
} from "./tabModel";

describe("Workspace Tab Model & Strict VS Code Tab Rules", () => {
  it("opens each distinct URI in a brand-new tab without overwriting the active tab, and focuses existing tab if already open", () => {
    let state = createInitialTabModelState();
    state = openOrFocusTab(state, { uri: "Projects/Alpha.md", title: "Alpha.md" });
    state = updateTabViewport(state, state.activePaneId, state.panes[state.activePaneId].tabs[0].tabId, {
      cursor: { line: 25, column: 6 },
      scrollTop: 420,
    });

    // Opening Beta.md creates a second tab and never overwrites Alpha.md
    state = openOrFocusTab(state, { uri: "Projects/Beta.md", title: "Beta.md" });
    const pane = state.panes[state.activePaneId];
    expect(pane.tabs).toHaveLength(2);
    expect(pane.tabs[0].uri).toBe("Projects/Alpha.md");
    expect(pane.tabs[0].isActive).toBe(false);
    expect(pane.tabs[1].uri).toBe("Projects/Beta.md");
    expect(pane.tabs[1].isActive).toBe(true);

    // Clicking Alpha.md again focuses existing tab and preserves its scrollTop + cursor
    state = openOrFocusTab(state, { uri: "Projects/Alpha.md" });
    const focusedPane = state.panes[state.activePaneId];
    expect(focusedPane.tabs).toHaveLength(2);
    expect(focusedPane.tabs[0].isActive).toBe(true);
    expect(focusedPane.tabs[0].scrollTop).toBe(420);
    expect(focusedPane.tabs[0].cursor).toEqual({ line: 25, column: 6 });
  });

  it("moves pinned tabs to the left of unpinned tabs, blocks accidental close, and skips pinned tabs on closeAllUnpinnedTabs", () => {
    let state = createInitialTabModelState();
    state = openOrFocusTab(state, { uri: "Notes/One.md", tabId: "t1" });
    state = openOrFocusTab(state, { uri: "Notes/Two.md", tabId: "t2" });
    state = openOrFocusTab(state, { uri: "Notes/Three.md", tabId: "t3" });

    const paneId = state.activePaneId;
    state = pinTab(state, paneId, "t3");

    // t3 is now pinned and moved to index 0 (left of unpinned t1 and t2)
    expect(state.panes[paneId].tabs.map((t) => t.tabId)).toEqual(["t3", "t1", "t2"]);
    expect(state.panes[paneId].tabs[0].pinned).toBe(true);

    // Accidental close on pinned tab is blocked
    state = closeTab(state, paneId, "t3");
    expect(state.panes[paneId].tabs.map((t) => t.tabId)).toEqual(["t3", "t1", "t2"]);

    // Pinning t2 places it right after t3, still left of unpinned t1
    state = pinTab(state, paneId, "t2");
    expect(state.panes[paneId].tabs.map((t) => t.tabId)).toEqual(["t3", "t2", "t1"]);

    // Unpinning t3 moves it to the left edge of unpinned tabs (after pinned t2, before unpinned t1)
    state = unpinTab(state, paneId, "t3");
    expect(state.panes[paneId].tabs.map((t) => t.tabId)).toEqual(["t2", "t3", "t1"]);
    expect(state.panes[paneId].tabs[1].pinned).toBe(false);

    // closeAllUnpinnedTabs closes t3 and t1 while keeping pinned t2 intact and active
    state = closeAllUnpinnedTabs(state, paneId);
    expect(state.panes[paneId].tabs.map((t) => t.tabId)).toEqual(["t2"]);
    expect(state.panes[paneId].tabs[0].isActive).toBe(true);
  });

  it("applyFileMove updates file and directory paths live while preserving pinned, active, scrollTop, and cursor", () => {
    let state = createInitialTabModelState();
    state = openOrFocusTab(state, { uri: "People/Sara.md", title: "Sara.md", tabId: "t-sara" });
    const paneId = state.activePaneId;
    state = pinTab(state, paneId, "t-sara");
    state = updateTabViewport(state, paneId, "t-sara", {
      cursor: { line: 48, column: 11 },
      scrollTop: 775,
    });
    state = openOrFocusTab(state, { uri: "PeopleArchive/KeepMe.md", title: "KeepMe.md", tabId: "t-keep" });
    state = tabReducer(state, { type: "ACTIVATE_TAB", paneId, tabId: "t-sara" });

    // Folder move People -> Coworkers
    state = applyFileMove(state, "People", "Coworkers");
    const movedSara = state.panes[paneId].tabs[0];
    expect(movedSara.uri).toBe("Coworkers/Sara.md");
    expect(movedSara.pinned).toBe(true);
    expect(movedSara.isActive).toBe(true);
    expect(movedSara.scrollTop).toBe(775);
    expect(movedSara.cursor).toEqual({ line: 48, column: 11 });

    // Prefix lookalike PeopleArchive/KeepMe.md untouched
    expect(state.panes[paneId].tabs[1].uri).toBe("PeopleArchive/KeepMe.md");

    // Direct file rename Coworkers/Sara.md -> Coworkers/Sara-Chen.md updates title too
    state = applyFileMove(state, "Coworkers/Sara.md", "Coworkers/Sara-Chen.md");
    expect(state.panes[paneId].tabs[0].uri).toBe("Coworkers/Sara-Chen.md");
    expect(state.panes[paneId].tabs[0].title).toBe("Sara-Chen");
  });

  it("derives tab titles as filename without path or extension", () => {
    let state = createInitialTabModelState();
    state = openOrFocusTab(state, { uri: "notes/deep/idea.md" });
    state = openOrFocusTab(state, { uri: "events/2026-12-01T12-50.md" });
    state = openOrFocusTab(state, { uri: "assets/images/diagram.png" });
    state = openOrFocusTab(state, { uri: "daily://2026-12-01" });
    state = openOrFocusTab(state, { uri: "todos://board", title: "Todos" });

    const titles = state.panes[state.activePaneId].tabs.map((t) => t.title);
    expect(titles).toEqual(["idea", "2026-12-01T12-50", "diagram", "2026-12-01", "Todos"]);
  });
});
