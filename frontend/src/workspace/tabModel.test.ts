import { describe, expect, it } from "vitest";
import {
  applyFileMove,
  closeAllUnpinnedTabs,
  closeTab,
  createInitialTabModelState,
  formatTabTitle,
  openOrFocusTab,
  pinTab,
  tabReducer,
  unpinTab,
  updateTabViewport,
} from "./tabModel";
import { formatFileDisplayName } from "../features/dateHelpers";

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
    expect(titles).toEqual(["idea", "2026-12-01 12:50", "diagram", "2026-12-01", "Todos"]);
    expect(formatTabTitle("events/2026-12-01T14-50.md", "12h")).toBe("2026-12-01 2:50 PM");
    expect(formatFileDisplayName("./events/2026-12-01T14-50-00Z.md", { timeFormat: "12h" })).toBe(
      "2026-12-01 2:50 PM",
    );
    expect(formatFileDisplayName("events/2024-04-02T00-00-2.md", { timeFormat: "12h" })).toBe(
      "2024-04-02 12:00 AM",
    );
    expect(formatFileDisplayName("events/2024-04-02T00-00-00-2.md", { timeFormat: "12h" })).toBe(
      "2024-04-02 12:00 AM",
    );
    expect(formatFileDisplayName("events/custom-meeting.md", { timeFormat: "12h" })).toBe(
      "custom-meeting",
    );
    // Repeated formatting of an already-12h-formatted title must be idempotent (never append AM AM).
    const once = formatTabTitle("events/2026-12-14T10-15.md", "12h");
    expect(once).toBe("2026-12-14 10:15 AM");
    expect(formatTabTitle(once, "12h")).toBe("2026-12-14 10:15 AM");
    expect(formatTabTitle(formatTabTitle(once, "12h"), "12h")).toBe("2026-12-14 10:15 AM");
    expect(formatTabTitle("2026-12-14 12:30 PM — Sync", "12h")).toBe("2026-12-14 12:30 PM — Sync");
  });

  it("reorders tabs within a pane while keeping pinned tabs to the left", () => {
    let state = createInitialTabModelState();
    const paneId = state.activePaneId;
    state = openOrFocusTab(state, { uri: "a.md" });
    state = openOrFocusTab(state, { uri: "b.md" });
    state = openOrFocusTab(state, { uri: "c.md" });
    state = tabReducer(state, { type: "PIN_TAB", paneId, tabId: state.panes[paneId].tabs[0].tabId });

    // Attempt to move unpinned "c.md" (index 2) to index 0 (before pinned "a.md") -> pinned "a.md" stays first
    const cId = state.panes[paneId].tabs[2].tabId;
    state = tabReducer(state, { type: "REORDER_TAB", paneId, tabId: cId, targetIndex: 0 });
    expect(state.panes[paneId].tabs.map((t) => t.title)).toEqual(["a", "c", "b"]);
  });

  it("moves tabs between panes, splits vertically/horizontally on drop, resizes splits, and closes empty panes", () => {
    let state = createInitialTabModelState();
    const mainPane = state.activePaneId;
    state = openOrFocusTab(state, { uri: "one.md" });
    state = openOrFocusTab(state, { uri: "two.md" });
    state = openOrFocusTab(state, { uri: "three.md" });

    // Split vertically ("bottom") with "three.md"
    const threeId = state.panes[mainPane].tabs[2].tabId;
    state = tabReducer(state, {
      type: "SPLIT_AND_MOVE_TAB",
      sourcePaneId: mainPane,
      tabId: threeId,
      targetPaneId: mainPane,
      newPaneId: "pane-bottom",
      zone: "bottom",
    });

    expect(state.layoutTree.type).toBe("split");
    if (state.layoutTree.type === "split") {
      expect(state.layoutTree.direction).toBe("vertical");
      expect(state.layoutTree.ratio).toBe(0.5);
      // Resize split via mouse
      state = tabReducer(state, {
        type: "RESIZE_SPLIT",
        splitId: state.layoutTree.splitId,
        ratio: 0.7,
      });
    }
    expect(state.layoutTree.type === "split" && state.layoutTree.ratio).toBe(0.7);
    expect(state.panes["pane-bottom"].tabs.map((t) => t.title)).toEqual(["three"]);
    expect(state.panes[mainPane].tabs.map((t) => t.title)).toEqual(["one", "two"]);

    // Closing the last tab in pane-bottom closes pane-bottom and collapses layoutTree back to mainPane
    state = tabReducer(state, { type: "CLOSE_TAB", paneId: "pane-bottom", tabId: threeId });
    expect(state.panes["pane-bottom"]).toBeUndefined();
    expect(state.paneOrder).toEqual([mainPane]);
    expect(state.layoutTree).toEqual({ type: "pane", paneId: mainPane });

    // Split horizontally ("right") with "two.md", then move "two.md" back -> closes "pane-right"
    const twoId = state.panes[mainPane].tabs[1].tabId;
    state = tabReducer(state, {
      type: "SPLIT_AND_MOVE_TAB",
      sourcePaneId: mainPane,
      tabId: twoId,
      targetPaneId: mainPane,
      newPaneId: "pane-right",
      zone: "right",
    });
    expect(state.layoutTree.type === "split" && state.layoutTree.direction).toBe("horizontal");

    state = tabReducer(state, {
      type: "MOVE_TAB",
      sourcePaneId: "pane-right",
      tabId: twoId,
      targetPaneId: mainPane,
    });
    expect(state.panes["pane-right"]).toBeUndefined();
    expect(state.paneOrder).toEqual([mainPane]);
    expect(state.panes[mainPane].tabs.map((t) => t.title)).toEqual(["one", "two"]);
  });

  it("jumps to an already-open tab in another pane instead of opening a duplicate in the active pane", () => {
    let state = createInitialTabModelState();
    const leftPane = state.activePaneId;
    state = openOrFocusTab(state, { uri: "notes/a.md", title: "a" });
    state = openOrFocusTab(state, { uri: "notes/b.md", title: "b" });
    state = tabReducer(state, {
      type: "SPLIT_PANE",
      sourcePaneId: leftPane,
      newPaneId: "pane-right",
      initialUri: "notes/c.md",
      initialTitle: "c",
      direction: "horizontal",
    });

    // Active pane is now pane-right; opening notes/a.md should jump to leftPane and activate it
    expect(state.activePaneId).toBe("pane-right");
    state = openOrFocusTab(state, { uri: "notes/a.md", title: "a" });
    expect(state.activePaneId).toBe(leftPane);
    expect(state.panes[leftPane].tabs.find((t) => t.uri === "notes/a.md")?.isActive).toBe(true);
    expect(state.panes["pane-right"].tabs.some((t) => t.uri === "notes/a.md")).toBe(false);
  });

  it("restores saved split direction, ratios, pane locations, and activePaneId from initialLayout", () => {
    const panes = [
      {
        paneId: "pane-1",
        tabs: [
          {
            tabId: "t1",
            uri: "a.md",
            title: "a",
            pinned: false,
            isActive: true,
            cursor: { line: 1, column: 1 },
            scrollTop: 0,
            foldedRanges: [],
            viewer: {},
          },
        ],
      },
      {
        paneId: "pane-2",
        tabs: [
          {
            tabId: "t2",
            uri: "b.md",
            title: "b",
            pinned: false,
            isActive: true,
            cursor: { line: 1, column: 1 },
            scrollTop: 0,
            foldedRanges: [],
            viewer: {},
          },
        ],
      },
    ];
    const savedLayout = {
      layoutTree: {
        type: "split",
        splitId: "split-pane-2",
        direction: "vertical",
        ratio: 0.72,
        first: { type: "pane", paneId: "pane-2" },
        second: { type: "pane", paneId: "pane-1" },
      },
      activePaneId: "pane-2",
    };

    const restored = createInitialTabModelState(panes, savedLayout);
    expect(restored.layoutTree).toEqual(savedLayout.layoutTree);
    expect(restored.paneOrder).toEqual(["pane-2", "pane-1"]);
    expect(restored.activePaneId).toBe("pane-2");

    // Falls back cleanly if savedLayout has mismatched panes
    const fallback = createInitialTabModelState(panes, {
      layoutTree: { type: "pane", paneId: "missing" },
      activePaneId: "missing",
    });
    expect(fallback.paneOrder).toEqual(["pane-1", "pane-2"]);
    expect(fallback.activePaneId).toBe("pane-1");
  });

  it("removes pinned and unpinned tabs on UNDOCK_PANE and merges tabs on MERGE_REDOCKED_LAYOUT", () => {
    let state = createInitialTabModelState();
    const leftPane = state.activePaneId;
    state = openOrFocusTab(state, { uri: "notes/a.md", title: "a" });
    state = tabReducer(state, {
      type: "SPLIT_PANE",
      sourcePaneId: leftPane,
      newPaneId: "pane-right",
      initialUri: "notes/b.md",
      initialTitle: "b",
      direction: "horizontal",
    });
    const bTabId = state.panes["pane-right"].tabs[0].tabId;
    state = tabReducer(state, { type: "PIN_TAB", paneId: "pane-right", tabId: bTabId });

    // Undocking pane-right must remove even pinned tabs and collapse the split pane
    state = tabReducer(state, { type: "UNDOCK_PANE", paneId: "pane-right" });
    expect(state.panes["pane-right"]).toBeUndefined();
    expect(state.paneOrder).toEqual([leftPane]);

    // Merging redocked layout brings notes/b.md back into leftPane
    state = tabReducer(state, {
      type: "MERGE_REDOCKED_LAYOUT",
      panes: [
        {
          paneId: leftPane,
          tabs: [
            {
              tabId: bTabId,
              uri: "notes/b.md",
              title: "b",
              pinned: true,
              isActive: true,
              cursor: { line: 2, column: 3 },
              scrollTop: 0,
              foldedRanges: [],
              viewer: {},
            },
            ...state.panes[leftPane].tabs.map((t) => ({ ...t, isActive: false })),
          ],
        },
      ],
    });
    expect(state.panes[leftPane].tabs.map((t) => t.uri)).toEqual(["notes/b.md", "notes/a.md"]);
  });

  it("activates the most recently accessed tab when closing the current active tab", () => {
    let state = createInitialTabModelState();
    const paneId = state.activePaneId;
    state = openOrFocusTab(state, { uri: "notes/a.md", title: "a" });
    state = openOrFocusTab(state, { uri: "notes/b.md", title: "b" });
    state = openOrFocusTab(state, { uri: "notes/c.md", title: "c" });

    const tabA = state.panes[paneId].tabs.find((t) => t.uri === "notes/a.md")!;
    const tabB = state.panes[paneId].tabs.find((t) => t.uri === "notes/b.md")!;
    const tabC = state.panes[paneId].tabs.find((t) => t.uri === "notes/c.md")!;

    // Access order: A -> C (so MRU is C, A, B)
    state = tabReducer(state, { type: "ACTIVATE_TAB", paneId, tabId: tabA.tabId });
    state = tabReducer(state, { type: "ACTIVATE_TAB", paneId, tabId: tabC.tabId });

    // Closing C should return to A (not neighbor B)
    state = tabReducer(state, { type: "CLOSE_TAB", paneId, tabId: tabC.tabId });
    expect(state.panes[paneId].tabs.find((t) => t.isActive)?.tabId).toBe(tabA.tabId);

    // Closing A should then return to B
    state = tabReducer(state, { type: "CLOSE_TAB", paneId, tabId: tabA.tabId });
    expect(state.panes[paneId].tabs.find((t) => t.isActive)?.tabId).toBe(tabB.tabId);
  });

  it("closes all other tabs including pinned tabs on CLOSE_OTHER_TABS", () => {
    let state = createInitialTabModelState();
    const paneId = state.activePaneId;
    state = openOrFocusTab(state, { uri: "notes/a.md", title: "a" });
    state = openOrFocusTab(state, { uri: "notes/b.md", title: "b" });
    state = openOrFocusTab(state, { uri: "notes/c.md", title: "c" });

    const tabA = state.panes[paneId].tabs.find((t) => t.uri === "notes/a.md")!;
    const tabB = state.panes[paneId].tabs.find((t) => t.uri === "notes/b.md")!;
    state = tabReducer(state, { type: "PIN_TAB", paneId, tabId: tabA.tabId });

    state = tabReducer(state, { type: "CLOSE_OTHER_TABS", paneId, tabId: tabB.tabId });
    expect(state.panes[paneId].tabs.map((t) => t.uri)).toEqual(["notes/b.md"]);
    expect(state.panes[paneId].tabs[0].isActive).toBe(true);
  });
});
