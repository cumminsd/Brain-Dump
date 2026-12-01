export interface CursorPosition {
  line: number;
  column: number;
}

export interface LineRange {
  startLine: number;
  endLine: number;
}

export interface ViewerState {
  pdfPage?: number;
  zoom?: number;
  activeSheet?: string;
}

export interface WorkspaceTab {
  tabId: string;
  uri: string;
  title: string;
  pinned: boolean;
  isActive: boolean;
  cursor: CursorPosition;
  scrollTop: number;
  foldedRanges: LineRange[];
  viewer: ViewerState;
}

export interface PaneTabState {
  paneId: string;
  tabs: WorkspaceTab[];
}

export interface WorkspaceTabModelState {
  paneOrder: string[];
  panes: Record<string, PaneTabState>;
  activePaneId: string;
}

export interface OpenTabPayload {
  paneId?: string;
  uri: string;
  title?: string;
  tabId?: string;
  cursor?: CursorPosition;
  viewer?: ViewerState;
}

export type TabModelAction =
  | { type: "OPEN_OR_FOCUS_URI"; payload: OpenTabPayload }
  | { type: "ACTIVATE_TAB"; paneId: string; tabId: string }
  | { type: "PIN_TAB"; paneId: string; tabId: string }
  | { type: "UNPIN_TAB"; paneId: string; tabId: string }
  | { type: "CLOSE_TAB"; paneId: string; tabId: string; force?: boolean }
  | { type: "CLOSE_ALL_UNPINNED"; paneId: string }
  | {
      type: "UPDATE_VIEWPORT";
      paneId: string;
      tabId: string;
      patch: Partial<Pick<WorkspaceTab, "cursor" | "scrollTop" | "foldedRanges" | "viewer">>;
    }
  | { type: "APPLY_FILE_MOVE"; oldPath: string; newPath: string }
  | {
      type: "SPLIT_PANE";
      sourcePaneId: string;
      newPaneId: string;
      initialUri?: string;
      initialTitle?: string;
    }
  | { type: "SET_ACTIVE_PANE"; paneId: string };

const DEFAULT_PANE_ID = "pane-main";

function basenameOfPath(uri: string): string {
  if (uri.startsWith("daily://")) {
    return uri.slice("daily://".length);
  }
  if (uri === "todos://board") {
    return "Todos";
  }
  const normalized = uri.replace(/\\/g, "/").replace(/\/+$/, "");
  const idx = normalized.lastIndexOf("/");
  return idx >= 0 ? normalized.slice(idx + 1) : normalized;
}

/**
 * Formats a tab title from a file URI or filename by stripping directory paths
 * and the trailing file extension (while preserving virtual URIs like daily://).
 */
export function formatTabTitle(uriOrTitle: string): string {
  if (uriOrTitle.startsWith("daily://")) {
    return uriOrTitle.slice("daily://".length);
  }
  if (uriOrTitle === "todos://board") {
    return "Todos";
  }
  const base = basenameOfPath(uriOrTitle);
  const dot = base.lastIndexOf(".");
  return dot > 0 ? base.slice(0, dot) : base;
}

function normalizeRelPath(raw: string): string {
  const normalized = raw.trim().replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
  if (!normalized) {
    return "";
  }
  const parts = normalized.split("/");
  const stack: string[] = [];
  for (const part of parts) {
    if (!part || part === ".") {
      continue;
    }
    if (part === "..") {
      if (stack.length === 0) {
        return "";
      }
      stack.pop();
    } else {
      stack.push(part);
    }
  }
  return stack.join("/");
}

export function orderTabsPinnedFirst(tabs: WorkspaceTab[]): WorkspaceTab[] {
  const pinned: WorkspaceTab[] = [];
  const unpinned: WorkspaceTab[] = [];
  for (const tab of tabs) {
    if (tab.pinned) {
      pinned.push(tab);
    } else {
      unpinned.push(tab);
    }
  }
  return [...pinned, ...unpinned];
}

function ensureSingleActiveTab(tabs: WorkspaceTab[], preferredTabId?: string): WorkspaceTab[] {
  if (tabs.length === 0) {
    return [];
  }
  let activeId = preferredTabId;
  if (!activeId || !tabs.some((t) => t.tabId === activeId)) {
    const existing = tabs.find((t) => t.isActive);
    activeId = existing ? existing.tabId : tabs[0].tabId;
  }
  return tabs.map((t) => ({
    ...t,
    isActive: t.tabId === activeId,
  }));
}

export function createInitialTabModelState(initialPanes?: PaneTabState[]): WorkspaceTabModelState {
  if (!initialPanes || initialPanes.length === 0) {
    return {
      paneOrder: [DEFAULT_PANE_ID],
      panes: {
        [DEFAULT_PANE_ID]: { paneId: DEFAULT_PANE_ID, tabs: [] },
      },
      activePaneId: DEFAULT_PANE_ID,
    };
  }
  const paneOrder: string[] = [];
  const panes: Record<string, PaneTabState> = {};
  for (const pane of initialPanes) {
    paneOrder.push(pane.paneId);
    panes[pane.paneId] = {
      paneId: pane.paneId,
      tabs: ensureSingleActiveTab(orderTabsPinnedFirst(pane.tabs.map((t) => ({ ...t })))),
    };
  }
  return {
    paneOrder,
    panes,
    activePaneId: paneOrder[0],
  };
}

export function openOrFocusTab(
  state: WorkspaceTabModelState,
  payload: OpenTabPayload,
): WorkspaceTabModelState {
  const targetPaneId =
    payload.paneId && state.panes[payload.paneId] ? payload.paneId : state.activePaneId;
  const pane = state.panes[targetPaneId];
  if (!pane) {
    return state;
  }

  const existing = pane.tabs.find((t) => t.uri === payload.uri);
  if (existing) {
    const nextTabs = pane.tabs.map((t) => {
      if (t.tabId !== existing.tabId) {
        return { ...t, isActive: false };
      }
      return {
        ...t,
        isActive: true,
        cursor: payload.cursor ?? t.cursor,
        viewer: payload.viewer ? { ...t.viewer, ...payload.viewer } : t.viewer,
      };
    });
    return {
      ...state,
      activePaneId: targetPaneId,
      panes: {
        ...state.panes,
        [targetPaneId]: {
          ...pane,
          tabs: nextTabs,
        },
      },
    };
  }

  const nextId =
    payload.tabId ?? `tab-${targetPaneId}-${pane.tabs.length + 1}-${basenameOfPath(payload.uri)}`;
  const created: WorkspaceTab = {
    tabId: nextId,
    uri: payload.uri,
    title: formatTabTitle(payload.title ?? payload.uri),
    pinned: false,
    isActive: true,
    cursor: payload.cursor ?? { line: 1, column: 1 },
    scrollTop: 0,
    foldedRanges: [],
    viewer: payload.viewer ?? {},
  };

  const deactivated = pane.tabs.map((t) => ({ ...t, isActive: false }));
  const ordered = orderTabsPinnedFirst([...deactivated, created]);

  return {
    ...state,
    activePaneId: targetPaneId,
    panes: {
      ...state.panes,
      [targetPaneId]: {
        ...pane,
        tabs: ordered,
      },
    },
  };
}

export function activateTab(
  state: WorkspaceTabModelState,
  paneId: string,
  tabId: string,
): WorkspaceTabModelState {
  const pane = state.panes[paneId];
  if (!pane || !pane.tabs.some((t) => t.tabId === tabId)) {
    return state;
  }
  return {
    ...state,
    activePaneId: paneId,
    panes: {
      ...state.panes,
      [paneId]: {
        ...pane,
        tabs: pane.tabs.map((t) => ({ ...t, isActive: t.tabId === tabId })),
      },
    },
  };
}

export function pinTab(
  state: WorkspaceTabModelState,
  paneId: string,
  tabId: string,
): WorkspaceTabModelState {
  const pane = state.panes[paneId];
  if (!pane) {
    return state;
  }
  const target = pane.tabs.find((t) => t.tabId === tabId);
  if (!target || target.pinned) {
    return state;
  }
  const updated = pane.tabs.map((t) => (t.tabId === tabId ? { ...t, pinned: true } : t));
  return {
    ...state,
    panes: {
      ...state.panes,
      [paneId]: {
        ...pane,
        tabs: orderTabsPinnedFirst(updated),
      },
    },
  };
}

export function unpinTab(
  state: WorkspaceTabModelState,
  paneId: string,
  tabId: string,
): WorkspaceTabModelState {
  const pane = state.panes[paneId];
  if (!pane) {
    return state;
  }
  const target = pane.tabs.find((t) => t.tabId === tabId);
  if (!target || !target.pinned) {
    return state;
  }

  const remainingPinned: WorkspaceTab[] = [];
  const unpinned: WorkspaceTab[] = [];
  let unpinnedTarget: WorkspaceTab | null = null;

  for (const t of pane.tabs) {
    if (t.tabId === tabId) {
      unpinnedTarget = { ...t, pinned: false };
    } else if (t.pinned) {
      remainingPinned.push(t);
    } else {
      unpinned.push(t);
    }
  }

  const nextTabs = unpinnedTarget
    ? [...remainingPinned, unpinnedTarget, ...unpinned]
    : [...remainingPinned, ...unpinned];

  return {
    ...state,
    panes: {
      ...state.panes,
      [paneId]: {
        ...pane,
        tabs: nextTabs,
      },
    },
  };
}

export function closeTab(
  state: WorkspaceTabModelState,
  paneId: string,
  tabId: string,
  options?: { force?: boolean },
): WorkspaceTabModelState {
  const pane = state.panes[paneId];
  if (!pane) {
    return state;
  }
  const idx = pane.tabs.findIndex((t) => t.tabId === tabId);
  if (idx < 0) {
    return state;
  }
  const target = pane.tabs[idx];
  if (target.pinned && !options?.force) {
    return state;
  }

  const remaining = pane.tabs.filter((t) => t.tabId !== tabId);
  let nextTabs = remaining;
  if (target.isActive && remaining.length > 0) {
    const neighborIdx = Math.min(idx, remaining.length - 1);
    nextTabs = ensureSingleActiveTab(remaining, remaining[neighborIdx].tabId);
  }

  return {
    ...state,
    panes: {
      ...state.panes,
      [paneId]: {
        ...pane,
        tabs: nextTabs,
      },
    },
  };
}

export function closeAllUnpinnedTabs(
  state: WorkspaceTabModelState,
  paneId: string,
): WorkspaceTabModelState {
  const pane = state.panes[paneId];
  if (!pane) {
    return state;
  }
  const pinnedOnly = pane.tabs.filter((t) => t.pinned).map((t) => ({ ...t }));
  const activePinned = pinnedOnly.find((t) => t.isActive);
  const nextTabs =
    pinnedOnly.length > 0
      ? ensureSingleActiveTab(
          pinnedOnly,
          activePinned ? activePinned.tabId : pinnedOnly[pinnedOnly.length - 1].tabId,
        )
      : [];

  return {
    ...state,
    panes: {
      ...state.panes,
      [paneId]: {
        ...pane,
        tabs: nextTabs,
      },
    },
  };
}

export function updateTabViewport(
  state: WorkspaceTabModelState,
  paneId: string,
  tabId: string,
  patch: Partial<Pick<WorkspaceTab, "cursor" | "scrollTop" | "foldedRanges" | "viewer">>,
): WorkspaceTabModelState {
  const pane = state.panes[paneId];
  if (!pane || !pane.tabs.some((t) => t.tabId === tabId)) {
    return state;
  }
  return {
    ...state,
    panes: {
      ...state.panes,
      [paneId]: {
        ...pane,
        tabs: pane.tabs.map((t) => {
          if (t.tabId !== tabId) {
            return t;
          }
          return {
            ...t,
            cursor: patch.cursor ?? t.cursor,
            scrollTop: patch.scrollTop ?? t.scrollTop,
            foldedRanges: patch.foldedRanges ?? t.foldedRanges,
            viewer: patch.viewer ? { ...t.viewer, ...patch.viewer } : t.viewer,
          };
        }),
      },
    },
  };
}

function rewriteMovedTabUri(
  uri: string,
  title: string,
  oldPath: string,
  newPath: string,
): { uri: string; title: string; changed: boolean } {
  if (uri.includes("://")) {
    return { uri, title, changed: false };
  }
  const cleanOld = normalizeRelPath(oldPath);
  const cleanNew = normalizeRelPath(newPath);
  const cleanUri = normalizeRelPath(uri);

  if (!cleanOld || !cleanNew || !cleanUri || cleanOld === cleanNew) {
    return { uri, title, changed: false };
  }

  if (cleanUri === cleanOld) {
    const oldBase = basenameOfPath(cleanOld);
    const oldStem = formatTabTitle(cleanOld);
    const nextTitle =
      !title || title === oldBase || title === oldStem || title === cleanOld
        ? formatTabTitle(cleanNew)
        : formatTabTitle(title);
    return { uri: cleanNew, title: nextTitle, changed: true };
  }

  if (cleanUri.startsWith(`${cleanOld}/`)) {
    const suffix = cleanUri.slice(cleanOld.length);
    const rewritten = `${cleanNew}${suffix}`;
    const nextTitle =
      !title || title === cleanUri ? formatTabTitle(rewritten) : formatTabTitle(title);
    return { uri: rewritten, title: nextTitle, changed: true };
  }

  return { uri, title, changed: false };
}

export function applyFileMove(
  state: WorkspaceTabModelState,
  oldPath: string,
  newPath: string,
): WorkspaceTabModelState {
  let anyChanged = false;
  const nextPanes: Record<string, PaneTabState> = {};

  for (const paneId of state.paneOrder) {
    const pane = state.panes[paneId];
    if (!pane) {
      continue;
    }
    let paneChanged = false;
    const nextTabs = pane.tabs.map((tab) => {
      const res = rewriteMovedTabUri(tab.uri, tab.title, oldPath, newPath);
      if (!res.changed) {
        return tab;
      }
      paneChanged = true;
      anyChanged = true;
      return {
        ...tab,
        uri: res.uri,
        title: res.title,
      };
    });
    nextPanes[paneId] = paneChanged ? { ...pane, tabs: nextTabs } : pane;
  }

  return anyChanged ? { ...state, panes: nextPanes } : state;
}

export function splitPane(
  state: WorkspaceTabModelState,
  sourcePaneId: string,
  newPaneId: string,
  initialUri?: string,
  initialTitle?: string,
): WorkspaceTabModelState {
  if (!state.panes[sourcePaneId] || state.panes[newPaneId]) {
    return state;
  }
  const srcIndex = state.paneOrder.indexOf(sourcePaneId);
  const nextOrder = [...state.paneOrder];
  nextOrder.splice(srcIndex + 1, 0, newPaneId);

  const nextState: WorkspaceTabModelState = {
    paneOrder: nextOrder,
    panes: {
      ...state.panes,
      [newPaneId]: { paneId: newPaneId, tabs: [] },
    },
    activePaneId: newPaneId,
  };

  if (initialUri) {
    return openOrFocusTab(nextState, {
      paneId: newPaneId,
      uri: initialUri,
      title: initialTitle,
    });
  }
  return nextState;
}

export function extractPaneForUndock(
  state: WorkspaceTabModelState,
  paneId: string,
): { nextState: WorkspaceTabModelState; extractedTabs: WorkspaceTab[] } {
  const pane = state.panes[paneId];
  if (!pane || pane.tabs.length === 0) {
    return { nextState: state, extractedTabs: [] };
  }
  const extractedTabs = pane.tabs.map((t) => ({ ...t }));
  if (state.paneOrder.length <= 1) {
    return {
      extractedTabs,
      nextState: {
        ...state,
        panes: {
          ...state.panes,
          [paneId]: { ...pane, tabs: [] },
        },
      },
    };
  }

  const nextOrder = state.paneOrder.filter((id) => id !== paneId);
  const nextPanes = { ...state.panes };
  delete nextPanes[paneId];
  const nextActive = state.activePaneId === paneId ? nextOrder[0] : state.activePaneId;

  return {
    extractedTabs,
    nextState: {
      paneOrder: nextOrder,
      panes: nextPanes,
      activePaneId: nextActive,
    },
  };
}

export function mergeRedockedTabs(
  state: WorkspaceTabModelState,
  targetPaneId: string,
  incomingTabs: WorkspaceTab[],
): WorkspaceTabModelState {
  const pane = state.panes[targetPaneId] ?? state.panes[state.activePaneId];
  if (!pane || incomingTabs.length === 0) {
    return state;
  }

  const byUri = new Map<string, WorkspaceTab>();
  for (const t of pane.tabs) {
    byUri.set(t.uri, { ...t });
  }
  let preferredActiveId: string | undefined;
  for (const inc of incomingTabs) {
    const existing = byUri.get(inc.uri);
    if (existing) {
      if (inc.pinned) {
        existing.pinned = true;
      }
      if (inc.isActive) {
        preferredActiveId = existing.tabId;
      }
    } else {
      const cloned = { ...inc };
      byUri.set(cloned.uri, cloned);
      if (cloned.isActive) {
        preferredActiveId = cloned.tabId;
      }
    }
  }

  const merged = ensureSingleActiveTab(
    orderTabsPinnedFirst(Array.from(byUri.values())),
    preferredActiveId,
  );

  return {
    ...state,
    activePaneId: pane.paneId,
    panes: {
      ...state.panes,
      [pane.paneId]: {
        ...pane,
        tabs: merged,
      },
    },
  };
}

export function tabReducer(
  state: WorkspaceTabModelState,
  action: TabModelAction,
): WorkspaceTabModelState {
  switch (action.type) {
    case "OPEN_OR_FOCUS_URI":
      return openOrFocusTab(state, action.payload);
    case "ACTIVATE_TAB":
      return activateTab(state, action.paneId, action.tabId);
    case "PIN_TAB":
      return pinTab(state, action.paneId, action.tabId);
    case "UNPIN_TAB":
      return unpinTab(state, action.paneId, action.tabId);
    case "CLOSE_TAB":
      return closeTab(state, action.paneId, action.tabId, { force: action.force });
    case "CLOSE_ALL_UNPINNED":
      return closeAllUnpinnedTabs(state, action.paneId);
    case "UPDATE_VIEWPORT":
      return updateTabViewport(state, action.paneId, action.tabId, action.patch);
    case "APPLY_FILE_MOVE":
      return applyFileMove(state, action.oldPath, action.newPath);
    case "SPLIT_PANE":
      return splitPane(
        state,
        action.sourcePaneId,
        action.newPaneId,
        action.initialUri,
        action.initialTitle,
      );
    case "SET_ACTIVE_PANE":
      return state.panes[action.paneId] ? { ...state, activePaneId: action.paneId } : state;
  }
}
