import { formatEventDisplayName, normalizeDisplayPath, type TimeFormat } from "../features/dateHelpers";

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
  mruTabIds?: string[];
}

export type SplitDirection = "horizontal" | "vertical";
export type DropZone = "left" | "right" | "top" | "bottom" | "center";

export type SplitNode =
  | { type: "pane"; paneId: string }
  | {
      type: "split";
      splitId: string;
      direction: SplitDirection;
      ratio: number;
      first: SplitNode;
      second: SplitNode;
    };

export interface WorkspaceTabModelState {
  layoutTree: SplitNode;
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
  | { type: "CLOSE_OTHER_TABS"; paneId: string; tabId: string }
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
      direction?: SplitDirection;
      initialUri?: string;
      initialTitle?: string;
    }
  | { type: "REORDER_TAB"; paneId: string; tabId: string; targetIndex: number }
  | {
      type: "MOVE_TAB";
      sourcePaneId: string;
      tabId: string;
      targetPaneId: string;
      targetIndex?: number;
    }
  | {
      type: "SPLIT_AND_MOVE_TAB";
      sourcePaneId: string;
      tabId: string;
      targetPaneId: string;
      newPaneId: string;
      zone: Exclude<DropZone, "center">;
    }
  | { type: "RESIZE_SPLIT"; splitId: string; ratio: number }
  | { type: "RESTORE_STATE"; state: WorkspaceTabModelState }
  | { type: "UNDOCK_PANE"; paneId: string; tabIds?: string[] }
  | { type: "MERGE_REDOCKED_LAYOUT"; panes: PaneTabState[] }
  | { type: "SET_ACTIVE_PANE"; paneId: string };

const DEFAULT_PANE_ID = "pane-main";

function basenameOfPath(uri: string): string {
  if (uri.startsWith("daily://")) {
    return uri.slice("daily://".length);
  }
  if (uri === "todos://board") {
    return "Todos";
  }
  const normalized = normalizeDisplayPath(uri).replace(/\/+$/, "");
  const idx = normalized.lastIndexOf("/");
  return idx >= 0 ? normalized.slice(idx + 1) : normalized;
}

/**
 * Formats a tab title from a file URI or filename by stripping directory paths
 * and the trailing file extension (while preserving virtual URIs like daily://).
 */
export function formatTabTitle(uriOrTitle: string, timeFormat?: TimeFormat): string {
  if (uriOrTitle.startsWith("daily://")) {
    return uriOrTitle.slice("daily://".length);
  }
  if (uriOrTitle === "todos://board") {
    return "Todos";
  }
  const base = basenameOfPath(uriOrTitle);
  const dot = base.lastIndexOf(".");
  const stem = dot > 0 ? base.slice(0, dot) : base;
  return formatEventDisplayName(stem, timeFormat);
}

function normalizeRelPath(raw: string): string {
  const normalized = normalizeDisplayPath(raw).replace(/\/+$/, "");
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

function touchMruTabIds(pane: PaneTabState, tabId: string, tabsOverride?: WorkspaceTab[]): string[] {
  const tabs = tabsOverride ?? pane.tabs;
  const existingIds = new Set(tabs.map((t) => t.tabId));
  const base = (pane.mruTabIds ?? tabs.map((t) => t.tabId)).filter((id) => existingIds.has(id));
  return [tabId, ...base.filter((id) => id !== tabId)];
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

function collectPaneOrder(node: SplitNode): string[] {
  if (node.type === "pane") {
    return [node.paneId];
  }
  return [...collectPaneOrder(node.first), ...collectPaneOrder(node.second)];
}

function buildInitialSplitTree(paneIds: string[]): SplitNode {
  if (paneIds.length === 0) {
    return { type: "pane", paneId: DEFAULT_PANE_ID };
  }
  let tree: SplitNode = { type: "pane", paneId: paneIds[0] };
  for (let i = 1; i < paneIds.length; i += 1) {
    tree = {
      type: "split",
      splitId: `split-${paneIds[i]}`,
      direction: "horizontal",
      ratio: 0.5,
      first: tree,
      second: { type: "pane", paneId: paneIds[i] },
    };
  }
  return tree;
}

function splitNodeAtPane(
  node: SplitNode,
  targetPaneId: string,
  newPaneId: string,
  zone: Exclude<DropZone, "center">,
): SplitNode {
  if (node.type === "pane") {
    if (node.paneId !== targetPaneId) {
      return node;
    }
    const direction: SplitDirection =
      zone === "left" || zone === "right" ? "horizontal" : "vertical";
    const newLeaf: SplitNode = { type: "pane", paneId: newPaneId };
    const placeFirst = zone === "left" || zone === "top";
    return {
      type: "split",
      splitId: `split-${newPaneId}`,
      direction,
      ratio: 0.5,
      first: placeFirst ? newLeaf : node,
      second: placeFirst ? node : newLeaf,
    };
  }
  return {
    ...node,
    first: splitNodeAtPane(node.first, targetPaneId, newPaneId, zone),
    second: splitNodeAtPane(node.second, targetPaneId, newPaneId, zone),
  };
}

function removePaneFromTree(node: SplitNode, paneId: string): SplitNode | null {
  if (node.type === "pane") {
    return node.paneId === paneId ? null : node;
  }
  const nextFirst = removePaneFromTree(node.first, paneId);
  const nextSecond = removePaneFromTree(node.second, paneId);
  if (!nextFirst) return nextSecond;
  if (!nextSecond) return nextFirst;
  return { ...node, first: nextFirst, second: nextSecond };
}

function clampSplitRatio(ratio: number): number {
  if (!Number.isFinite(ratio)) return 0.5;
  return Math.min(0.85, Math.max(0.15, ratio));
}

function resizeSplitInTree(node: SplitNode, splitId: string, ratio: number): SplitNode {
  if (node.type === "pane") {
    return node;
  }
  if (node.splitId === splitId) {
    return { ...node, ratio: clampSplitRatio(ratio) };
  }
  return {
    ...node,
    first: resizeSplitInTree(node.first, splitId, ratio),
    second: resizeSplitInTree(node.second, splitId, ratio),
  };
}

function collapsePaneIfEmpty(
  state: WorkspaceTabModelState,
  paneId: string,
): WorkspaceTabModelState {
  const pane = state.panes[paneId];
  if (!pane || pane.tabs.length > 0 || state.paneOrder.length <= 1) {
    return state;
  }
  const nextTree = removePaneFromTree(state.layoutTree, paneId);
  if (!nextTree) {
    return state;
  }
  const nextPanes = { ...state.panes };
  delete nextPanes[paneId];
  const nextOrder = collectPaneOrder(nextTree);
  const nextActive = state.activePaneId === paneId ? nextOrder[0] : state.activePaneId;
  return {
    layoutTree: nextTree,
    paneOrder: nextOrder,
    panes: nextPanes,
    activePaneId: nextActive,
  };
}

function isValidSplitNode(node: unknown): node is SplitNode {
  if (!node || typeof node !== "object") return false;
  const n = node as Partial<SplitNode>;
  if (n.type === "pane") {
    return typeof n.paneId === "string" && n.paneId.length > 0;
  }
  if (n.type === "split") {
    return (
      typeof n.splitId === "string" &&
      (n.direction === "horizontal" || n.direction === "vertical") &&
      typeof n.ratio === "number" &&
      Number.isFinite(n.ratio) &&
      isValidSplitNode(n.first) &&
      isValidSplitNode(n.second)
    );
  }
  return false;
}

export function isValidWorkspaceTabModelState(raw: unknown): raw is WorkspaceTabModelState {
  if (!raw || typeof raw !== "object") return false;
  const candidate = raw as Partial<WorkspaceTabModelState>;
  if (!isValidSplitNode(candidate.layoutTree) || !candidate.panes || !Array.isArray(candidate.paneOrder)) {
    return false;
  }
  if (candidate.paneOrder.length === 0 || !candidate.activePaneId) {
    return false;
  }
  const leaves = collectPaneOrder(candidate.layoutTree);
  return leaves.length > 0 && leaves.every((id) => Boolean(candidate.panes?.[id]));
}

export function createInitialTabModelState(
  initialPanes?: PaneTabState[],
  initialLayout?: unknown,
): WorkspaceTabModelState {
  if (!initialPanes || initialPanes.length === 0) {
    return {
      layoutTree: { type: "pane", paneId: DEFAULT_PANE_ID },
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

  let layoutTree = buildInitialSplitTree(paneOrder);
  let restoredOrder = paneOrder;
  let activePaneId = paneOrder[0];

  if (initialLayout && typeof initialLayout === "object") {
    const candidate = initialLayout as {
      layoutTree?: unknown;
      activePaneId?: unknown;
    };
    if (isValidSplitNode(candidate.layoutTree)) {
      const leaves = collectPaneOrder(candidate.layoutTree);
      const leafSet = new Set(leaves);
      const matchesAllPanes =
        leaves.length === paneOrder.length &&
        leaves.every((id) => Boolean(panes[id])) &&
        paneOrder.every((id) => leafSet.has(id));
      if (matchesAllPanes) {
        layoutTree = candidate.layoutTree;
        restoredOrder = leaves;
      }
    }
    if (typeof candidate.activePaneId === "string" && panes[candidate.activePaneId]) {
      activePaneId = candidate.activePaneId;
    }
  }

  return {
    layoutTree,
    paneOrder: restoredOrder,
    panes,
    activePaneId,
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

  let focusPaneId = targetPaneId;
  let existing = pane.tabs.find((t) => t.uri === payload.uri);
  if (!existing && !payload.paneId) {
    for (const candidateId of Object.keys(state.panes)) {
      const candidate = state.panes[candidateId];
      const match = candidate?.tabs.find((t) => t.uri === payload.uri);
      if (match) {
        focusPaneId = candidateId;
        existing = match;
        break;
      }
    }
  }
  const focusPane = state.panes[focusPaneId];
  if (existing && focusPane) {
    const nextTabs = focusPane.tabs.map((t) => {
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
      activePaneId: focusPaneId,
      panes: {
        ...state.panes,
        [focusPaneId]: {
          ...focusPane,
          tabs: nextTabs,
          mruTabIds: touchMruTabIds(focusPane, existing.tabId, nextTabs),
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
        mruTabIds: touchMruTabIds(pane, created.tabId, ordered),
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
        mruTabIds: touchMruTabIds(pane, tabId),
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
  const remainingIds = new Set(remaining.map((t) => t.tabId));
  let prunedMru = (pane.mruTabIds ?? []).filter((id) => remainingIds.has(id));
  let nextTabs = remaining;
  if (target.isActive && remaining.length > 0) {
    const mruNextId = prunedMru[0];
    const fallbackId = remaining[Math.min(idx, remaining.length - 1)].tabId;
    const nextActiveId = mruNextId ?? fallbackId;
    nextTabs = ensureSingleActiveTab(remaining, nextActiveId);
    prunedMru = [nextActiveId, ...prunedMru.filter((id) => id !== nextActiveId)];
  }

  return collapsePaneIfEmpty(
    {
      ...state,
      panes: {
        ...state.panes,
        [paneId]: {
          ...pane,
          tabs: nextTabs,
          mruTabIds: prunedMru,
        },
      },
    },
    paneId,
  );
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

  return collapsePaneIfEmpty(
    {
      ...state,
      panes: {
        ...state.panes,
        [paneId]: {
          ...pane,
          tabs: nextTabs,
        },
      },
    },
    paneId,
  );
}

export function closeOtherTabs(
  state: WorkspaceTabModelState,
  paneId: string,
  keepTabId: string,
): WorkspaceTabModelState {
  const pane = state.panes[paneId];
  if (!pane) return state;
  const kept = pane.tabs.find((t) => t.tabId === keepTabId);
  if (!kept) return state;
  return {
    ...state,
    activePaneId: paneId,
    panes: {
      ...state.panes,
      [paneId]: {
        ...pane,
        tabs: [{ ...kept, isActive: true }],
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
  direction: SplitDirection = "horizontal",
): WorkspaceTabModelState {
  if (!state.panes[sourcePaneId] || state.panes[newPaneId]) {
    return state;
  }
  const zone: Exclude<DropZone, "center"> = direction === "vertical" ? "bottom" : "right";
  const nextTree = splitNodeAtPane(state.layoutTree, sourcePaneId, newPaneId, zone);
  const nextOrder = collectPaneOrder(nextTree);

  const nextState: WorkspaceTabModelState = {
    layoutTree: nextTree,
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

export function reorderTab(
  state: WorkspaceTabModelState,
  paneId: string,
  tabId: string,
  targetIndex: number,
): WorkspaceTabModelState {
  const pane = state.panes[paneId];
  if (!pane) return state;
  const fromIdx = pane.tabs.findIndex((t) => t.tabId === tabId);
  if (fromIdx < 0) return state;
  const clampedTarget = Math.max(0, Math.min(pane.tabs.length - 1, targetIndex));
  if (fromIdx === clampedTarget) return state;

  const copy = [...pane.tabs];
  const [moved] = copy.splice(fromIdx, 1);
  copy.splice(clampedTarget, 0, moved);
  return {
    ...state,
    panes: {
      ...state.panes,
      [paneId]: {
        ...pane,
        tabs: orderTabsPinnedFirst(copy),
      },
    },
  };
}

export function moveTab(
  state: WorkspaceTabModelState,
  sourcePaneId: string,
  tabId: string,
  targetPaneId: string,
  targetIndex?: number,
): WorkspaceTabModelState {
  if (sourcePaneId === targetPaneId) {
    return targetIndex !== undefined ? reorderTab(state, sourcePaneId, tabId, targetIndex) : state;
  }
  const sourcePane = state.panes[sourcePaneId];
  const targetPane = state.panes[targetPaneId];
  if (!sourcePane || !targetPane) return state;
  const idx = sourcePane.tabs.findIndex((t) => t.tabId === tabId);
  if (idx < 0) return state;

  const movingTab = sourcePane.tabs[idx];
  const remainingSource = sourcePane.tabs.filter((t) => t.tabId !== tabId);
  const nextSourceTabs =
    remainingSource.length > 0 && movingTab.isActive
      ? ensureSingleActiveTab(remainingSource, remainingSource[Math.min(idx, remainingSource.length - 1)].tabId)
      : remainingSource;

  const existingInTarget = targetPane.tabs.find((t) => t.uri === movingTab.uri);
  let nextTargetTabs: WorkspaceTab[];
  if (existingInTarget) {
    nextTargetTabs = ensureSingleActiveTab(
      orderTabsPinnedFirst(
        targetPane.tabs.map((t) =>
          t.tabId === existingInTarget.tabId ? { ...t, pinned: t.pinned || movingTab.pinned } : t,
        ),
      ),
      existingInTarget.tabId,
    );
  } else {
    const inserted = [...targetPane.tabs];
    const insertAt =
      targetIndex !== undefined ? Math.max(0, Math.min(inserted.length, targetIndex)) : inserted.length;
    inserted.splice(insertAt, 0, { ...movingTab, isActive: true });
    nextTargetTabs = ensureSingleActiveTab(orderTabsPinnedFirst(inserted), movingTab.tabId);
  }

  return collapsePaneIfEmpty(
    {
      ...state,
      activePaneId: targetPaneId,
      panes: {
        ...state.panes,
        [sourcePaneId]: { ...sourcePane, tabs: nextSourceTabs },
        [targetPaneId]: { ...targetPane, tabs: nextTargetTabs },
      },
    },
    sourcePaneId,
  );
}

export function splitAndMoveTab(
  state: WorkspaceTabModelState,
  sourcePaneId: string,
  tabId: string,
  targetPaneId: string,
  newPaneId: string,
  zone: Exclude<DropZone, "center">,
): WorkspaceTabModelState {
  const sourcePane = state.panes[sourcePaneId];
  const targetPane = state.panes[targetPaneId];
  if (!sourcePane || !targetPane || state.panes[newPaneId]) return state;
  if (sourcePaneId === targetPaneId && sourcePane.tabs.length <= 1) {
    return state;
  }
  const idx = sourcePane.tabs.findIndex((t) => t.tabId === tabId);
  if (idx < 0) return state;

  const movingTab = sourcePane.tabs[idx];
  const remainingSource = sourcePane.tabs.filter((t) => t.tabId !== tabId);
  const nextSourceTabs =
    remainingSource.length > 0 && movingTab.isActive
      ? ensureSingleActiveTab(remainingSource, remainingSource[Math.min(idx, remainingSource.length - 1)].tabId)
      : remainingSource;

  const nextTree = splitNodeAtPane(state.layoutTree, targetPaneId, newPaneId, zone);
  const nextOrder = collectPaneOrder(nextTree);

  return collapsePaneIfEmpty(
    {
      layoutTree: nextTree,
      paneOrder: nextOrder,
      activePaneId: newPaneId,
      panes: {
        ...state.panes,
        [sourcePaneId]: { ...sourcePane, tabs: nextSourceTabs },
        [newPaneId]: { paneId: newPaneId, tabs: [{ ...movingTab, isActive: true }] },
      },
    },
    sourcePaneId,
  );
}

export function resizeSplit(
  state: WorkspaceTabModelState,
  splitId: string,
  ratio: number,
): WorkspaceTabModelState {
  const nextTree = resizeSplitInTree(state.layoutTree, splitId, ratio);
  return nextTree === state.layoutTree ? state : { ...state, layoutTree: nextTree };
}

export function extractPaneForUndock(
  state: WorkspaceTabModelState,
  paneId: string,
  tabIds?: string[],
): { nextState: WorkspaceTabModelState; extractedTabs: WorkspaceTab[] } {
  const pane = state.panes[paneId];
  if (!pane || pane.tabs.length === 0) {
    return { nextState: state, extractedTabs: [] };
  }
  const hasSubset = Boolean(tabIds && tabIds.length > 0);
  const targetSet = hasSubset ? new Set(tabIds) : null;
  const extractedTabs = (targetSet
    ? pane.tabs.filter((t) => targetSet.has(t.tabId))
    : pane.tabs
  ).map((t) => ({ ...t }));
  if (extractedTabs.length === 0) {
    return { nextState: state, extractedTabs: [] };
  }
  const remainingRaw = targetSet ? pane.tabs.filter((t) => !targetSet.has(t.tabId)) : [];
  const remainingTabs =
    remainingRaw.length > 0
      ? ensureSingleActiveTab(orderTabsPinnedFirst(remainingRaw.map((t) => ({ ...t }))))
      : [];

  if (state.paneOrder.length <= 1) {
    return {
      extractedTabs,
      nextState: {
        ...state,
        panes: {
          ...state.panes,
          [paneId]: { ...pane, tabs: remainingTabs },
        },
      },
    };
  }

  const collapsed = collapsePaneIfEmpty(
    {
      ...state,
      panes: {
        ...state.panes,
        [paneId]: { ...pane, tabs: remainingTabs },
      },
    },
    paneId,
  );

  return {
    extractedTabs,
    nextState: collapsed,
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
    case "CLOSE_OTHER_TABS":
      return closeOtherTabs(state, action.paneId, action.tabId);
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
        action.direction,
      );
    case "REORDER_TAB":
      return reorderTab(state, action.paneId, action.tabId, action.targetIndex);
    case "MOVE_TAB":
      return moveTab(
        state,
        action.sourcePaneId,
        action.tabId,
        action.targetPaneId,
        action.targetIndex,
      );
    case "SPLIT_AND_MOVE_TAB":
      return splitAndMoveTab(
        state,
        action.sourcePaneId,
        action.tabId,
        action.targetPaneId,
        action.newPaneId,
        action.zone,
      );
    case "RESIZE_SPLIT":
      return resizeSplit(state, action.splitId, action.ratio);
    case "RESTORE_STATE":
      return isValidWorkspaceTabModelState(action.state) ? action.state : state;
    case "UNDOCK_PANE":
      return extractPaneForUndock(state, action.paneId, action.tabIds).nextState;
    case "MERGE_REDOCKED_LAYOUT": {
      if (!action.panes || action.panes.length === 0) {
        return state;
      }
      const nextPanes: Record<string, PaneTabState> = { ...state.panes };
      let changed = false;
      for (const incoming of action.panes) {
        const targetId = nextPanes[incoming.paneId] ? incoming.paneId : state.activePaneId;
        const existing = nextPanes[targetId];
        if (!existing) continue;
        const merged =
          targetId === incoming.paneId
            ? incoming.tabs.map((t) => ({ ...t }))
            : [
                ...existing.tabs.map((t) => ({ ...t })),
                ...incoming.tabs
                  .filter((t) => !existing.tabs.some((et) => et.uri === t.uri))
                  .map((t) => ({ ...t })),
              ];
        nextPanes[targetId] = {
          paneId: targetId,
          tabs: ensureSingleActiveTab(orderTabsPinnedFirst(merged)),
        };
        changed = true;
      }
      return changed ? { ...state, panes: nextPanes } : state;
    }
    case "SET_ACTIVE_PANE":
      return state.panes[action.paneId] ? { ...state, activePaneId: action.paneId } : state;
  }
}
