import { useCallback, useEffect, useLayoutEffect, useMemo, useReducer, useRef, useState, type FormEvent, type MutableRefObject, type ReactNode } from "react";
import { ThemeIcon } from "../theme";
import {
  createInitialTabModelState,
  extractPaneForUndock,
  tabReducer,
  type CursorPosition,
  type DropZone,
  type PaneTabState,
  type SplitNode,
  type WorkspaceTab,
  type WorkspaceTabModelState,
} from "./tabModel";
import {
  DEFAULT_DRAWER_WIDTH,
  LeftToolPanel,
  clampDrawerWidth,
  type ExplorerItem,
  type LeftPanelSearchHit,
  type LeftToolPanelState,
  type TodoFilterState,
} from "./LeftToolPanel";
import type { RailPanelExtension } from "../plugins";
import {
  BacklinksHistoryDrawer,
  type FileHistorySnapshot,
  type NoteBacklinkItem,
} from "./BacklinksHistoryDrawer";
import { RichStatusBar, type RichStatusBarProps } from "./RichStatusBar";
import {
  formatFileDisplayName,
  fromDatetimeLocalValue,
  normalizeDisplayPath,
  type TimeFormat,
} from "../features/dateHelpers";
import { QuickSwitcherModal } from "../features/QuickSwitcherModal";
import { ShortcutsModal } from "../features/ShortcutsModal";
import { useModalFocusGuard } from "../features/useModalFocusGuard";

export interface RefactorMovedPayload {
  oldPath: string;
  newPath: string;
}

export interface PersistedMindWorkspacePayload {
  windowId: string;
  mindPath: string;
  dockviewLayout: unknown;
  panes: PaneTabState[];
  toolPanel: LeftToolPanelState;
}

export interface OpenWindowSummary {
  windowId: string;
  isPrimary: boolean;
  activeTabTitle: string;
  tabCount: number;
}

export interface WorkspaceSessionGateway {
  undockPaneToNewWindow: (params: {
    sourceWindowId: string;
    sourcePaneId: string;
    tabs: WorkspaceTab[];
  }) => Promise<{ windowId: string }>;
  redockWindowToMain: (undockedWindowId: string) => Promise<void>;
  mergeWindows?: (sourceWindowId: string, targetWindowId: string) => Promise<void>;
  moveTabToWindow?: (
    sourceWindowId: string,
    sourcePaneId: string,
    tabId: string,
    targetWindowId: string,
  ) => Promise<void>;
  listOpenWindows?: () => Promise<OpenWindowSummary[]>;
  saveWorkspaceSession?: (payload: PersistedMindWorkspacePayload) => Promise<void>;
  subscribeRefactorMoved?: (handler: (event: RefactorMovedPayload) => void) => () => void;
  subscribeWindowRedocked?: (
    handler: (ev: {
      closedWindowId: string;
      targetWindowId?: string;
      mainLayout: { windowId: string; panes: PaneTabState[] };
    }) => void,
  ) => () => void;
  subscribeWindowsChanged?: (handler: (windows: OpenWindowSummary[]) => void) => () => void;
}

export interface WorkspaceLayoutProps {
  windowId?: string;
  isDetachedWindow?: boolean;
  mindName: string;
  onOpenMindManager?: () => void;
  mindPath: string;
  files?: ExplorerItem[];
  virtualNotes?: string[];
  initialPanes?: PaneTabState[];
  initialLayout?: unknown;
  initialToolPanel?: Partial<LeftToolPanelState>;
  backlinksByUri?: Record<string, NoteBacklinkItem[]>;
  historyByUri?: Record<string, FileHistorySnapshot[]>;
  statusBar: Omit<RichStatusBarProps, "mindName">;
  gateway?: WorkspaceSessionGateway;
  onOpenBacklinkLocation?: (uri: string, lineNumber: number) => void;
  onRestoreHistorySnapshot?: (uri: string, snapshotId: string) => void;
  onCreateNote?: (relPath: string) => void | Promise<void>;
  onCreateFolder?: (relDir: string) => void | Promise<void>;
  onDeleteFolder?: (relDir: string) => void | Promise<void>;
  onRenameFile?: (oldPath: string, newPath: string) => void | Promise<void>;
  onRescheduleEvent?: (eventPath: string, newIsoTimestamp: string) => void | Promise<void>;
  onDeleteFile?: (uri: string) => void | Promise<void>;
  onMergeFile?: (sourcePath: string, targetPath: string) => void | Promise<void>;
  onOpenLink?: (target: string) => void | Promise<void>;
  onOpenQuickCapture?: () => void;
  onSearch?: (query: string) => Promise<LeftPanelSearchHit[]>;
  showLineNumbers?: boolean;
  timeFormat?: TimeFormat;
  onToggleLineNumbers?: (show: boolean) => void;
  onOpenPreferences?: () => void;
  onOpenTrash?: () => void;
  onOpenMindHealth?: () => void;
  onOpenMigrationWizard?: () => void;
  onOpenSyncSettings?: () => void;
  onRefreshCalendar?: () => void;
  renderTodosPanel?: (
    todoFilterState: TodoFilterState,
    onChangeTodoFilterState: (next: TodoFilterState) => void,
  ) => ReactNode;
  hasHighPriorityTodos?: boolean;
  renderRecorderPanel?: () => ReactNode;
  renderAIPanel?: () => ReactNode;
  renderPluginsPanel?: () => ReactNode;
  pluginRailPanels?: RailPanelExtension[];
  requestOpenUri?: { uri: string; title?: string; seq: number } | null;
  requestRenameTab?: { oldPath: string; newPath: string; seq: number } | null;
  onOpenTabsChange?: (uris: string[]) => void;
  onTabClosed?: (uri: string) => void;
  renderTabContent?: (
    tab: WorkspaceTab,
    helpers?: {
      openUri: (uri: string, title?: string) => void;
      initialCursor?: CursorPosition;
      onCursorChange?: (cursor: CursorPosition) => void;
    },
  ) => ReactNode;
}

function buildInitialToolPanel(partial?: Partial<LeftToolPanelState>): LeftToolPanelState {
  return {
    expanded: partial?.expanded ?? true,
    drawerWidth: clampDrawerWidth(partial?.drawerWidth ?? DEFAULT_DRAWER_WIDTH),
    activeTool: partial?.activeTool ?? "calendar",
    expandedFolders: partial?.expandedFolders ?? [],
    todoFilterState: partial?.todoFilterState ?? { groupBy: "category", filterMode: "open" },
    backlinksDrawerOpen: partial?.backlinksDrawerOpen ?? false,
    historyDrawerOpen: partial?.historyDrawerOpen ?? false,
  };
}

function computeDropZone(rect: DOMRect, clientX: number, clientY: number): DropZone {
  if (rect.width <= 0 || rect.height <= 0) return "center";
  const relX = (clientX - rect.left) / rect.width;
  const relY = (clientY - rect.top) / rect.height;
  if (relX < 0.25) return "left";
  if (relX > 0.75) return "right";
  if (relY < 0.25) return "top";
  if (relY > 0.75) return "bottom";
  return "center";
}

function loadSavedToolPanelState(
  _windowId: string,
  _mindPath: string,
  initialToolPanel?: Partial<LeftToolPanelState>,
): LeftToolPanelState {
  return buildInitialToolPanel(initialToolPanel);
}

function loadSavedWorkspaceTabState(
  _windowId: string,
  _mindPath: string,
  initialPanes?: PaneTabState[],
  initialLayout?: unknown,
): WorkspaceTabModelState {
  return createInitialTabModelState(initialPanes, initialLayout);
}

/**
 * Scrollable pane body that remembers and restores scrollTop per active tab,
 * including when async content (such as linked event cards) expands scrollHeight.
 */
function PaneBody({
  paneId,
  activeTabId,
  scrollPositionsRef,
  onScrollRecorded,
  disablePointerEvents,
  children,
}: {
  paneId: string;
  activeTabId: string | null;
  scrollPositionsRef: MutableRefObject<Record<string, number>>;
  onScrollRecorded?: () => void;
  disablePointerEvents?: boolean;
  children: ReactNode;
}) {
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const restoringTabRef = useRef<string | null>(null);
  const userScrolledRef = useRef(false);

  useLayoutEffect(() => {
    const el = scrollRef.current;
    if (!el || !activeTabId) return;
    const savedTop = scrollPositionsRef.current[activeTabId] ?? 0;
    userScrolledRef.current = false;
    restoringTabRef.current = savedTop > 0 ? activeTabId : null;
    el.scrollTop = savedTop;

    if (savedTop <= 0 || typeof ResizeObserver === "undefined") {
      return;
    }

    const contentEl = el.firstElementChild;
    if (!contentEl) return;

    const observer = new ResizeObserver(() => {
      if (userScrolledRef.current || restoringTabRef.current !== activeTabId) {
        observer.disconnect();
        return;
      }
      el.scrollTop = savedTop;
      if (el.scrollTop >= savedTop) {
        restoringTabRef.current = null;
        observer.disconnect();
      }
    });
    observer.observe(contentEl);
    return () => {
      observer.disconnect();
    };
  }, [activeTabId, scrollPositionsRef]);

  return (
    <div
      ref={scrollRef}
      tabIndex={-1}
      data-testid={`workspace-pane-body-${paneId}`}
      onScroll={(ev) => {
        if (!activeTabId) return;
        const currentTop = ev.currentTarget.scrollTop;
        if (restoringTabRef.current === activeTabId) {
          const savedTop = scrollPositionsRef.current[activeTabId] ?? 0;
          if (
            currentTop < savedTop &&
            ev.currentTarget.scrollHeight - ev.currentTarget.clientHeight < savedTop
          ) {
            return;
          }
          userScrolledRef.current = true;
          restoringTabRef.current = null;
        }
        scrollPositionsRef.current[activeTabId] = currentTop;
        onScrollRecorded?.();
      }}
      style={{
        flex: 1,
        padding: "4px 0 0 0",
        overflowY: "auto",
        minHeight: 0,
        outline: "none",
        pointerEvents: disablePointerEvents ? "none" : undefined,
      }}
    >
      {children}
    </div>
  );
}

export function WorkspaceLayout({
  windowId = "main",
  isDetachedWindow = windowId !== "main",
  mindName,
  onOpenMindManager,
  mindPath,
  files = [],
  virtualNotes = [],
  initialPanes,
  initialLayout,
  initialToolPanel,
  backlinksByUri = {},
  historyByUri = {},
  statusBar,
  gateway,
  onOpenBacklinkLocation,
  onRestoreHistorySnapshot,
  onCreateNote,
  onCreateFolder,
  onDeleteFolder,
  onRenameFile,
  onRescheduleEvent,
  onDeleteFile,
  onMergeFile,
  onOpenLink,
  onOpenQuickCapture,
  onSearch,
  showLineNumbers,
  timeFormat,
  onToggleLineNumbers,
  onOpenPreferences,
  onOpenTrash,
  onOpenMindHealth,
  onOpenMigrationWizard,
  onOpenSyncSettings,
  onRefreshCalendar,
  renderTodosPanel,
  hasHighPriorityTodos = false,
  renderRecorderPanel,
  renderAIPanel,
  renderPluginsPanel,
  pluginRailPanels,
  requestOpenUri,
  requestRenameTab,
  onOpenTabsChange,
  onTabClosed,
  renderTabContent,
}: WorkspaceLayoutProps) {
  const [tabState, dispatch] = useReducer(tabReducer, undefined, () =>
    loadSavedWorkspaceTabState(windowId, mindPath, initialPanes, initialLayout),
  );
  useModalFocusGuard();
  const [toolPanel, setToolPanel] = useState<LeftToolPanelState>(() =>
    loadSavedToolPanelState(windowId, mindPath, initialToolPanel),
  );
  const [splitCounter, setSplitCounter] = useState(() => {
    let maxNum = 0;
    for (const id of tabState.paneOrder) {
      const m = /(\d+)$/.exec(id);
      if (m) {
        maxNum = Math.max(maxNum, Number(m[1]));
      }
    }
    return maxNum + 1;
  });
  const allocateNextSplitPaneId = () => {
    let candidate = splitCounter;
    while (tabState.panes[`pane-split-${candidate}`]) {
      candidate += 1;
    }
    setSplitCounter(candidate + 1);
    return `pane-split-${candidate}`;
  };
  const [isDraggingTab, setIsDraggingTab] = useState(false);
  const [operationError, setOperationError] = useState<string | null>(null);
  const [creatingNote, setCreatingNote] = useState(false);
  const [newNotePath, setNewNotePath] = useState("");
  const [newNoteError, setNewNoteError] = useState<string | null>(null);
  const [creatingFolder, setCreatingFolder] = useState(false);
  const [newFolderPath, setNewFolderPath] = useState("");
  const [newFolderError, setNewFolderError] = useState<string | null>(null);
  const [pendingDeleteFolder, setPendingDeleteFolder] = useState<string | null>(null);
  const [deletingFolder, setDeletingFolder] = useState(false);
  const [deleteFolderError, setDeleteFolderError] = useState<string | null>(null);
  const [pendingMoveItem, setPendingMoveItem] = useState<{
    uri: string;
    title: string;
    isDir: boolean;
  } | null>(null);
  const [selectedMoveFolder, setSelectedMoveFolder] = useState("");
  const [moveFolderFilter, setMoveFolderFilter] = useState("");
  const [movingItem, setMovingItem] = useState(false);
  const [moveItemError, setMoveItemError] = useState<string | null>(null);
  const draggedTabRef = useRef<{ paneId: string; tabId: string } | null>(null);
  const paneTabScrollTopRef = useRef<Record<string, number>>({});
  const tabCursorRef = useRef<Record<string, CursorPosition>>({});
  const scrollSeededRef = useRef(false);
  if (!scrollSeededRef.current) {
    scrollSeededRef.current = true;
    for (const pane of Object.values(tabState.panes)) {
      for (const tab of pane.tabs) {
        if (tab.scrollTop > 0) {
          paneTabScrollTopRef.current[tab.tabId] = tab.scrollTop;
        }
        if (tab.cursor && (tab.cursor.line > 1 || tab.cursor.column > 1)) {
          tabCursorRef.current[tab.tabId] = tab.cursor;
        }
      }
    }
  }
  const [dropPreview, setDropPreview] = useState<{ paneId: string; zone: DropZone } | null>(null);
  const [quickSwitcherOpen, setQuickSwitcherOpen] = useState(false);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [focusSearchPending, setFocusSearchPending] = useState(false);
  const [openWindows, setOpenWindows] = useState<OpenWindowSummary[]>([]);
  const [mergeMenuOpen, setMergeMenuOpen] = useState(false);
  const mergeMenuRef = useRef<HTMLDivElement | null>(null);
  const tabContextMenuRef = useRef<HTMLDivElement | null>(null);
  const [tabContextMenu, setTabContextMenu] = useState<{
    paneId: string;
    tab: WorkspaceTab;
    x: number;
    y: number;
  } | null>(null);
  const [pendingDeleteFile, setPendingDeleteFile] = useState<{
    uri: string;
    title: string;
  } | null>(null);
  const [deletingFile, setDeletingFile] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [pendingRenameFile, setPendingRenameFile] = useState<{
    uri: string;
    title: string;
    isDir?: boolean;
  } | null>(null);
  const [renamePathInput, setRenamePathInput] = useState("");
  const [renamingFile, setRenamingFile] = useState(false);
  const [renameError, setRenameError] = useState<string | null>(null);
  const [pendingRenameEvent, setPendingRenameEvent] = useState<{
    uri: string;
    date: string;
    time: string;
  } | null>(null);
  const [reschedulingEvent, setReschedulingEvent] = useState(false);
  const [rescheduleEventError, setRescheduleEventError] = useState<string | null>(null);
  const [pendingMergeSource, setPendingMergeSource] = useState<string | null>(null);
  const [mergeTargetFilter, setMergeTargetFilter] = useState("");
  const [selectedMergeTarget, setSelectedMergeTarget] = useState("");
  const [mergeError, setMergeError] = useState<string | null>(null);
  const [mergeBusy, setMergeBusy] = useState(false);
  const renameInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (!pendingRenameFile) return;
    const input = renameInputRef.current;
    if (!input) return;
    input.focus();
    const len = input.value.length;
    input.setSelectionRange(len, len);
  }, [pendingRenameFile]);
  const reportFailure = (action: string, err: unknown) => {
    setOperationError(`Could not ${action}: ${err instanceof Error ? err.message : String(err)}`);
  };

  useEffect(() => {
    if (!tabContextMenu && !mergeMenuOpen) return;
    const onPointerDown = (ev: Event) => {
      const target = ev.target as Node;
      if (tabContextMenu && !tabContextMenuRef.current?.contains(target)) {
        setTabContextMenu(null);
      }
      if (mergeMenuOpen && !mergeMenuRef.current?.contains(target)) {
        setMergeMenuOpen(false);
      }
    };
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === "Escape") {
        setTabContextMenu(null);
        setMergeMenuOpen(false);
      }
    };
    window.addEventListener("pointerdown", onPointerDown, true);
    window.addEventListener("mousedown", onPointerDown, true);
    window.addEventListener("keydown", onKeyDown);
    return () => {
      window.removeEventListener("pointerdown", onPointerDown, true);
      window.removeEventListener("mousedown", onPointerDown, true);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [tabContextMenu, mergeMenuOpen]);

  const listOpenWindowsFn = gateway?.listOpenWindows;
  const subscribeWindowsChangedFn = gateway?.subscribeWindowsChanged;
  useEffect(() => {
    let active = true;
    if (listOpenWindowsFn) {
      void listOpenWindowsFn()
        .then((wins) => {
          if (active && Array.isArray(wins)) {
            setOpenWindows(wins);
          }
        })
        .catch(() => {
          // Non-fatal: window picker simply stays empty if unavailable.
        });
    }
    const unsub = subscribeWindowsChangedFn?.((wins) => {
      if (Array.isArray(wins)) {
        setOpenWindows(wins);
      }
    });
    return () => {
      active = false;
      unsub?.();
    };
  }, [listOpenWindowsFn, subscribeWindowsChangedFn]);

  const handleCreateNoteSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const trimmed = newNotePath.trim();
    if (!trimmed || !onCreateNote) {
      return;
    }
    const clean = trimmed.replace(/\\/g, "/").replace(/^\/+/, "");
    const parts = clean.split("/");
    if (parts.length > 1) {
      const nextExpanded = new Set(toolPanel.expandedFolders);
      for (let i = 1; i < parts.length; i += 1) {
        nextExpanded.add(parts.slice(0, i).join("/"));
      }
      setToolPanel((prev) => ({ ...prev, expandedFolders: Array.from(nextExpanded) }));
    }
    setNewNoteError(null);
    try {
      await onCreateNote(trimmed);
      setNewNotePath("");
      setCreatingNote(false);
    } catch (err: unknown) {
      setNewNoteError(err instanceof Error ? err.message : String(err));
    }
  };

  const handleCreateFolderSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const trimmed = newFolderPath.trim().replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
    if (!trimmed || !onCreateFolder) {
      return;
    }
    setNewFolderError(null);
    try {
      await onCreateFolder(trimmed);
      const parts = trimmed.split("/");
      const nextExpanded = new Set(toolPanel.expandedFolders);
      for (let i = 1; i < parts.length; i += 1) {
        nextExpanded.add(parts.slice(0, i).join("/"));
      }
      setToolPanel((prev) => ({ ...prev, expandedFolders: Array.from(nextExpanded) }));
      setNewFolderPath("");
      setCreatingFolder(false);
    } catch (err: unknown) {
      setNewFolderError(err instanceof Error ? err.message : String(err));
    }
  };

  useEffect(() => {
    if (requestOpenUri) {
      dispatch({
        type: "OPEN_OR_FOCUS_URI",
        payload: { uri: requestOpenUri.uri, title: requestOpenUri.title },
      });
    }
  }, [requestOpenUri]);

  useEffect(() => {
    if (requestRenameTab) {
      dispatch({
        type: "APPLY_FILE_MOVE",
        oldPath: requestRenameTab.oldPath,
        newPath: requestRenameTab.newPath,
      });
    }
  }, [requestRenameTab]);

  useEffect(() => {
    if (!onOpenTabsChange) return;
    const uris: string[] = [];
    for (const pane of Object.values(tabState.panes)) {
      for (const t of pane.tabs) {
        if (!uris.includes(t.uri)) {
          uris.push(t.uri);
        }
      }
    }
    onOpenTabsChange(uris);
  }, [onOpenTabsChange, tabState.panes]);

  // Subscribe to live workspace.window.redocked events for this window.
  const subscribeWindowRedocked = gateway?.subscribeWindowRedocked;
  useEffect(() => {
    if (!subscribeWindowRedocked) {
      return undefined;
    }
    return subscribeWindowRedocked((ev) => {
      const targetId = ev?.targetWindowId || ev?.mainLayout?.windowId || "main";
      if (targetId !== windowId) {
        return;
      }
      if (ev?.mainLayout?.panes) {
        for (const pane of ev.mainLayout.panes) {
          for (const tab of pane.tabs) {
            if (tab.scrollTop > 0) {
              paneTabScrollTopRef.current[tab.tabId] = tab.scrollTop;
            }
            if (tab.cursor && (tab.cursor.line > 1 || tab.cursor.column > 1)) {
              tabCursorRef.current[tab.tabId] = tab.cursor;
            }
          }
        }
        dispatch({ type: "MERGE_REDOCKED_LAYOUT", panes: ev.mainLayout.panes });
      }
    });
  }, [subscribeWindowRedocked, windowId]);

  // Subscribe to live refactor.moved events over WorkspaceSessionGateway.
  const subscribeRefactorMoved = gateway?.subscribeRefactorMoved;
  useEffect(() => {
    if (!subscribeRefactorMoved) {
      return undefined;
    }
    return subscribeRefactorMoved(({ oldPath, newPath }) => {
      dispatch({ type: "APPLY_FILE_MOVE", oldPath, newPath });
    });
  }, [subscribeRefactorMoved]);

  const pendingSaveTimerRef = useRef<number | null>(null);
  const latestPayloadRef = useRef<PersistedMindWorkspacePayload | null>(null);
  const saveFnRef = useRef(gateway?.saveWorkspaceSession);
  saveFnRef.current = gateway?.saveWorkspaceSession;

  const buildCurrentSessionPayload = (): PersistedMindWorkspacePayload => {
    const panes: PaneTabState[] = tabState.paneOrder
      .map((id) => tabState.panes[id])
      .filter((p): p is PaneTabState => Boolean(p))
      .map((pane) => ({
        ...pane,
        tabs: pane.tabs.map((tab) => ({
          ...tab,
          scrollTop: paneTabScrollTopRef.current[tab.tabId] ?? tab.scrollTop,
          cursor: tabCursorRef.current[tab.tabId] ?? tab.cursor,
        })),
      }));
    return {
      windowId,
      mindPath,
      dockviewLayout: {
        layoutTree: tabState.layoutTree,
        paneOrder: tabState.paneOrder,
        activePaneId: tabState.activePaneId,
      },
      panes,
      toolPanel,
    };
  };

  latestPayloadRef.current = mindPath.trim() ? buildCurrentSessionPayload() : null;

  const flushPendingSessionSave = useCallback(async () => {
    if (pendingSaveTimerRef.current === null) {
      return;
    }
    window.clearTimeout(pendingSaveTimerRef.current);
    pendingSaveTimerRef.current = null;
    const saveFn = saveFnRef.current;
    const payload = latestPayloadRef.current;
    if (saveFn && payload) {
      await saveFn(payload).catch((err: unknown) => reportFailure("save the workspace session", err));
    }
  }, []);

  const scheduleDebouncedSessionSave = () => {
    const saveFn = saveFnRef.current;
    if (!saveFn || !mindPath.trim()) {
      return;
    }
    latestPayloadRef.current = buildCurrentSessionPayload();
    if (pendingSaveTimerRef.current !== null) {
      window.clearTimeout(pendingSaveTimerRef.current);
    }
    pendingSaveTimerRef.current = window.setTimeout(() => {
      pendingSaveTimerRef.current = null;
      const payload = latestPayloadRef.current;
      const fn = saveFnRef.current;
      if (fn && payload) {
        void fn(payload).catch((err: unknown) => reportFailure("save the workspace session", err));
      }
    }, 300);
  };

  // Register beforeunload/unmount flush before the debounce effect so its cleanup runs first on unmount.
  useEffect(() => {
    const onBeforeUnload = () => {
      if (pendingSaveTimerRef.current !== null) {
        flushPendingSessionSave();
      }
    };
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => {
      window.removeEventListener("beforeunload", onBeforeUnload);
      if (pendingSaveTimerRef.current !== null) {
        flushPendingSessionSave();
      }
    };
  }, [flushPendingSessionSave]);

  // Debounced (300ms) session persistence whenever tabs or tool panel state changes.
  useEffect(() => {
    const saveFn = gateway?.saveWorkspaceSession;
    if (!saveFn || !mindPath.trim()) {
      return undefined;
    }
    if (pendingSaveTimerRef.current !== null) {
      window.clearTimeout(pendingSaveTimerRef.current);
    }
    pendingSaveTimerRef.current = window.setTimeout(() => {
      pendingSaveTimerRef.current = null;
      const payload = latestPayloadRef.current;
      if (payload) {
        void saveFn(payload).catch((err: unknown) => reportFailure("save the workspace session", err));
      }
    }, 300);

    return () => {
      if (pendingSaveTimerRef.current !== null) {
        window.clearTimeout(pendingSaveTimerRef.current);
        pendingSaveTimerRef.current = null;
      }
    };
  }, [gateway, mindPath, tabState, toolPanel, windowId]);

  const activePane = tabState.panes[tabState.activePaneId];
  const activeTab = activePane?.tabs.find((t) => t.isActive) ?? null;
  const activeUri = activeTab?.uri ?? null;
  const activeTabId = activeTab?.tabId ?? null;

  const focusPaneContent = useCallback((paneId: string) => {
    if (document.querySelector('[role="dialog"]')) return;
    const paneBody = document.querySelector<HTMLElement>(`[data-testid="workspace-pane-body-${paneId}"]`);
    if (!paneBody) return;
    const editorEl = paneBody.querySelector<HTMLElement>('.cm-content[contenteditable="true"], [contenteditable="true"]');
    if (editorEl) {
      editorEl.focus({ preventScroll: true });
      return;
    }
    paneBody.focus({ preventScroll: true });
  }, []);

  useEffect(() => {
    if (!activeTabId) return;
    focusPaneContent(tabState.activePaneId);
  }, [activeTabId, focusPaneContent, tabState.activePaneId]);
  const fileTitleByPath = useMemo(() => {
    const map = new Map<string, string>();
    for (const f of files) {
      if (!f.isDir && f.title?.trim()) {
        map.set(normalizeDisplayPath(f.path), f.title.trim());
      }
    }
    return map;
  }, [files]);
  const getDisplayTabTitle = (tab: WorkspaceTab): string =>
    formatFileDisplayName(tab.uri, { title: tab.title, timeFormat });
  const getTabTooltip = (tab: WorkspaceTab): string => {
    const clean = normalizeDisplayPath(tab.uri);
    if (clean.startsWith("events/")) {
      const eventTitle = fileTitleByPath.get(clean);
      if (eventTitle) {
        return eventTitle;
      }
    }
    return getDisplayTabTitle(tab);
  };

  const handleUndockPane = async (paneId: string, tabIds?: string[]) => {
    const pane = tabState.panes[paneId];
    if (!pane || pane.tabs.length === 0 || !gateway) {
      return;
    }
    const { extractedTabs } = extractPaneForUndock(tabState, paneId, tabIds);
    if (extractedTabs.length === 0) {
      return;
    }
    if (pendingSaveTimerRef.current !== null && saveFnRef.current && latestPayloadRef.current) {
      await flushPendingSessionSave();
    }
    try {
      await gateway.undockPaneToNewWindow({
        sourceWindowId: windowId,
        sourcePaneId: paneId,
        tabs: extractedTabs,
      });
    } catch (err) {
      // Keep the tabs where they are: the new window never opened.
      reportFailure("undock the pane to a new window", err);
      return;
    }
    dispatch({ type: "UNDOCK_PANE", paneId, tabIds });
  };

  const handleRedock = async () => {
    if (pendingSaveTimerRef.current !== null && saveFnRef.current && latestPayloadRef.current) {
      await flushPendingSessionSave();
    }
    try {
      await gateway?.redockWindowToMain(windowId);
    } catch (err) {
      reportFailure("dock the window back to the main window", err);
    }
  };

  const handleMergeWindow = async (targetWindowId: string) => {
    setMergeMenuOpen(false);
    if (!gateway?.mergeWindows) {
      return;
    }
    if (pendingSaveTimerRef.current !== null && saveFnRef.current && latestPayloadRef.current) {
      await flushPendingSessionSave();
    }
    try {
      await gateway.mergeWindows(windowId, targetWindowId);
    } catch (err) {
      reportFailure("merge the window into the target window", err);
    }
  };

  const handleMoveTabToWindow = async (paneId: string, tabId: string, targetWindowId: string) => {
    if (!gateway?.moveTabToWindow) {
      return;
    }
    if (pendingSaveTimerRef.current !== null && saveFnRef.current && latestPayloadRef.current) {
      await flushPendingSessionSave();
    }
    try {
      await gateway.moveTabToWindow(windowId, paneId, tabId, targetWindowId);
    } catch (err) {
      reportFailure("move the tab to the target window", err);
      return;
    }
    dispatch({ type: "CLOSE_TAB", paneId, tabId });
  };

  const totalTabCount = Object.values(tabState.panes).reduce((sum, p) => sum + p.tabs.length, 0);
  const otherSecondaryWindows = openWindows.filter((w) => !w.isPrimary && w.windowId !== windowId);

  const handleSplitPane = (paneId: string, direction: "horizontal" | "vertical" = "horizontal") => {
    const nextId = allocateNextSplitPaneId();
    const pane = tabState.panes[paneId];
    const paneActiveTab = pane?.tabs.find((t) => t.isActive) ?? pane?.tabs[pane.tabs.length - 1];
    if (pane && pane.tabs.length > 1 && paneActiveTab) {
      dispatch({
        type: "SPLIT_AND_MOVE_TAB",
        sourcePaneId: paneId,
        tabId: paneActiveTab.tabId,
        targetPaneId: paneId,
        newPaneId: nextId,
        zone: direction === "vertical" ? "bottom" : "right",
      });
      return;
    }
    dispatch({
      type: "SPLIT_PANE",
      sourcePaneId: paneId,
      newPaneId: nextId,
      direction,
    });
  };

  const cycleActivePaneTabRef = useRef<(direction: 1 | -1) => void>(() => {});
  cycleActivePaneTabRef.current = (direction: 1 | -1) => {
    if (!activePane || activePane.tabs.length <= 1) return;
    const idx = activePane.tabs.findIndex((t) => t.isActive);
    const currentIdx = idx >= 0 ? idx : 0;
    const nextIdx = (currentIdx + direction + activePane.tabs.length) % activePane.tabs.length;
    const nextTab = activePane.tabs[nextIdx];
    if (nextTab) {
      dispatch({ type: "ACTIVATE_TAB", paneId: activePane.paneId, tabId: nextTab.tabId });
    }
  };

  useEffect(() => {
    const winObj = window as unknown as { __braindumpCycleTab?: (direction: number) => void };
    winObj.__braindumpCycleTab = (direction: number) => {
      cycleActivePaneTabRef.current(direction < 0 ? -1 : 1);
    };
    return () => {
      delete winObj.__braindumpCycleTab;
    };
  }, []);

  const shortcutHandlerRef = useRef<(e: KeyboardEvent) => void>(() => {});
  shortcutHandlerRef.current = (e: KeyboardEvent) => {
    const mod = e.ctrlKey || e.metaKey;
    if (!mod || e.altKey) {
      return;
    }
    const lower = e.key.toLowerCase();
    if ((lower === "p" || lower === "k") && !e.shiftKey) {
      e.preventDefault();
      setQuickSwitcherOpen((prev) => !prev);
      return;
    }
    if ((e.key === "/" || e.key === "?") && !e.shiftKey) {
      e.preventDefault();
      setShortcutsOpen((prev) => !prev);
      return;
    }
    if (!e.shiftKey && e.key >= "1" && e.key <= "9") {
      const targetIdx = Number(e.key) - 1;
      if (!activePane || targetIdx >= activePane.tabs.length) return;
      e.preventDefault();
      const targetTab = activePane.tabs[targetIdx];
      if (targetTab) {
        dispatch({ type: "ACTIVATE_TAB", paneId: activePane.paneId, tabId: targetTab.tabId });
      }
      return;
    }
    const isTabCycle =
      e.key === "Tab" ||
      e.key === "ISO_Left_Tab" ||
      e.code === "Tab" ||
      ((e.key === "PageDown" || e.key === "PageUp") && !e.shiftKey);
    if (isTabCycle) {
      if (!activePane || activePane.tabs.length <= 1) return;
      e.preventDefault();
      e.stopPropagation();
      const backward = e.shiftKey || e.key === "ISO_Left_Tab" || e.key === "PageUp";
      cycleActivePaneTabRef.current(backward ? -1 : 1);
      return;
    }
    if (lower === "w" && !e.shiftKey) {
      if (!activePane || !activeTab || activeTab.pinned) return;
      e.preventDefault();
      dispatch({ type: "CLOSE_TAB", paneId: activePane.paneId, tabId: activeTab.tabId });
      onTabClosed?.(activeTab.uri);
      return;
    }
    if (e.key === "\\" && !e.shiftKey) {
      if (!activePane) return;
      e.preventDefault();
      handleSplitPane(activePane.paneId, "horizontal");
      return;
    }
    if ((lower === "f" || lower === "h") && !e.shiftKey) {
      if (!activePane) return;
      e.preventDefault();
      e.stopPropagation();
      const paneEl =
        document.querySelector<HTMLElement>(
          `[data-testid="workspace-pane-body-${activePane.paneId}"]`,
        ) ??
        document.querySelector<HTMLElement>(
          `[data-testid="workspace-pane-${activePane.paneId}"]`,
        );
      paneEl?.dispatchEvent(
        new CustomEvent("braindump:open-find", { detail: { withReplace: lower === "h" } }),
      );
      return;
    }
    if (isDetachedWindow) {
      return;
    }
    if (lower === "f" && e.shiftKey) {
      e.preventDefault();
      setToolPanel((prev) => ({ ...prev, expanded: true, activeTool: "search" }));
      setFocusSearchPending(true);
      return;
    }
    if (lower === "n" && e.shiftKey && onOpenQuickCapture) {
      e.preventDefault();
      onOpenQuickCapture();
      return;
    }
    if (lower === "n" && !e.shiftKey) {
      e.preventDefault();
      setNewNotePath("");
      setNewNoteError(null);
      setCreatingNote(true);
      return;
    }
    if (lower === "b" && !e.shiftKey) {
      e.preventDefault();
      setToolPanel((prev) => ({ ...prev, expanded: !prev.expanded }));
      return;
    }
    if (e.key === "," && !e.shiftKey && onOpenPreferences) {
      e.preventDefault();
      onOpenPreferences();
    }
  };

  useEffect(() => {
    if (!focusSearchPending) return;
    setFocusSearchPending(false);
    const input = document.querySelector<HTMLInputElement>('input[aria-label="Search notes"]');
    input?.focus();
  }, [focusSearchPending, toolPanel.activeTool, toolPanel.expanded]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => shortcutHandlerRef.current(e);
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, []);

  const startSplitResize = (
    splitId: string,
    direction: "horizontal" | "vertical",
    containerEl: HTMLElement | null,
  ) => {
    if (!containerEl) return;
    const onMouseMove = (ev: MouseEvent) => {
      const rect = containerEl.getBoundingClientRect();
      const rawRatio =
        direction === "horizontal"
          ? (ev.clientX - rect.left) / rect.width
          : (ev.clientY - rect.top) / rect.height;
      dispatch({ type: "RESIZE_SPLIT", splitId, ratio: rawRatio });
    };
    const onMouseUp = () => {
      window.removeEventListener("mousemove", onMouseMove);
      window.removeEventListener("mouseup", onMouseUp);
    };
    window.addEventListener("mousemove", onMouseMove);
    window.addEventListener("mouseup", onMouseUp);
  };

  const renderPane = (paneId: string) => {
    const pane = tabState.panes[paneId];
    if (!pane) {
      return null;
    }
    const paneActiveTab = pane.tabs.find((t) => t.isActive) ?? null;
    const activeDrop = dropPreview?.paneId === paneId ? dropPreview.zone : null;

    return (
      <section
        key={paneId}
        data-testid={`workspace-pane-${paneId}`}
        aria-label={`Pane ${paneId}`}
        onClick={() => dispatch({ type: "SET_ACTIVE_PANE", paneId })}
        style={{
          flex: 1,
          display: "flex",
          flexDirection: "column",
          borderRight: "1px solid var(--bd-border, #282c34)",
          minWidth: 0,
          minHeight: 0,
        }}
      >
        <div
          role="tablist"
          aria-label={`Tabs in ${paneId}`}
          onDragOver={(ev) => {
            if (draggedTabRef.current) {
              ev.preventDefault();
            }
          }}
          onDrop={(ev) => {
            ev.preventDefault();
            const dragged = draggedTabRef.current;
            if (!dragged) return;
            dispatch({
              type: "MOVE_TAB",
              sourcePaneId: dragged.paneId,
              tabId: dragged.tabId,
              targetPaneId: paneId,
            });
            draggedTabRef.current = null;
            setDropPreview(null);
          }}
          style={{
            background: "var(--bd-bg-surface, #14161a)",
            display: "flex",
            alignItems: "center",
            borderBottom: "1px solid var(--bd-border, #282c34)",
            fontSize: "var(--bd-font-size-tabs, 12px)",
            overflow: "hidden",
            minWidth: 0,
          }}
        >
          {pane.tabs.map((tab, tabIdx) => (
            <div
              key={tab.tabId}
              role="tab"
              aria-selected={tab.isActive}
              data-testid={`workspace-tab-${tab.uri}`}
              onClick={(ev) => {
                ev.stopPropagation();
                dispatch({ type: "ACTIVATE_TAB", paneId, tabId: tab.tabId });
                requestAnimationFrame(() => focusPaneContent(paneId));
              }}
              onContextMenu={(ev) => {
                ev.preventDefault();
                ev.stopPropagation();
                setTabContextMenu({
                  paneId,
                  tab,
                  x: ev.clientX,
                  y: ev.clientY,
                });
              }}
              draggable={true}
              onDragStart={(ev) => {
                draggedTabRef.current = { paneId, tabId: tab.tabId };
                setIsDraggingTab(true);
                if (ev.dataTransfer) {
                  ev.dataTransfer.effectAllowed = "move";
                  ev.dataTransfer.setData("application/x-braindump-tab", tab.tabId);
                }
              }}
              onDragEnd={() => {
                draggedTabRef.current = null;
                setIsDraggingTab(false);
                setDropPreview(null);
              }}
              onDragOver={(ev) => {
                if (draggedTabRef.current) {
                  ev.preventDefault();
                  ev.stopPropagation();
                }
              }}
              onDrop={(ev) => {
                ev.preventDefault();
                ev.stopPropagation();
                const dragged = draggedTabRef.current;
                if (!dragged) return;
                if (dragged.paneId === paneId) {
                  dispatch({
                    type: "REORDER_TAB",
                    paneId,
                    tabId: dragged.tabId,
                    targetIndex: tabIdx,
                  });
                } else {
                  dispatch({
                    type: "MOVE_TAB",
                    sourcePaneId: dragged.paneId,
                    tabId: dragged.tabId,
                    targetPaneId: paneId,
                    targetIndex: tabIdx,
                  });
                }
                draggedTabRef.current = null;
                setIsDraggingTab(false);
                setDropPreview(null);
              }}
              style={{
                display: "flex",
                alignItems: "center",
                gap: "6px",
                padding: "6px 8px",
                flex: "1 1 0%",
                minWidth: "48px",
                maxWidth: "180px",
                overflow: "hidden",
                background: tab.isActive
                  ? "var(--bd-bg-app, #181a1f)"
                  : "var(--bd-bg-surface, #14161a)",
                color: tab.isActive
                  ? "var(--bd-text, #ffffff)"
                  : "var(--bd-text-muted, #9da5b4)",
                borderTop: tab.isActive
                  ? "2px solid var(--bd-link-color, #61afef)"
                  : "2px solid transparent",
                borderRight: "1px solid var(--bd-border, #282c34)",
                cursor: "pointer",
              }}
            >
              <button
                type="button"
                title={getTabTooltip(tab)}
                onClick={(ev) => {
                  ev.stopPropagation();
                  dispatch({ type: "ACTIVATE_TAB", paneId, tabId: tab.tabId });
                  requestAnimationFrame(() => focusPaneContent(paneId));
                }}
                style={{
                  background: "transparent",
                  border: "none",
                  color: "inherit",
                  cursor: "pointer",
                  fontSize: "var(--bd-font-size-tabs, 12px)",
                  flex: 1,
                  minWidth: 0,
                  overflow: "hidden",
                  textOverflow: "ellipsis",
                  whiteSpace: "nowrap",
                  textAlign: "left",
                  padding: 0,
                }}
              >
                {getDisplayTabTitle(tab)}
              </button>

              {tab.pinned ? (
                <button
                  type="button"
                  aria-label={`Unpin ${tab.title}`}
                  title={`Unpin ${tab.title}`}
                  onClick={(ev) => {
                    ev.stopPropagation();
                    dispatch({
                      type: "UNPIN_TAB",
                      paneId,
                      tabId: tab.tabId,
                    });
                  }}
                  style={{
                    background: "transparent",
                    border: "none",
                    color: "var(--bd-pill-text, #e5c07b)",
                    cursor: "pointer",
                    display: "inline-flex",
                    alignItems: "center",
                    padding: "2px",
                    flexShrink: 0,
                  }}
                >
                  <ThemeIcon name="pin" size={12} />
                </button>
              ) : (
                <button
                  type="button"
                  aria-label={`Close ${tab.title}`}
                  title={`Close ${tab.title}`}
                  onClick={(ev) => {
                    ev.stopPropagation();
                    dispatch({ type: "CLOSE_TAB", paneId, tabId: tab.tabId });
                    onTabClosed?.(tab.uri);
                  }}
                  style={{
                    background: "transparent",
                    border: "none",
                    color: "var(--bd-text-faint, #7f848e)",
                    cursor: "pointer",
                    display: "inline-flex",
                    alignItems: "center",
                    padding: "2px",
                    flexShrink: 0,
                  }}
                >
                  <ThemeIcon name="close" size={12} />
                </button>
              )}
            </div>
          ))}
        </div>

        <div
          data-testid={`pane-drop-target-${paneId}`}
          onDragOver={(ev) => {
            if (!draggedTabRef.current) return;
            ev.preventDefault();
            const zone = computeDropZone(ev.currentTarget.getBoundingClientRect(), ev.clientX, ev.clientY);
            setDropPreview((prev) =>
              prev?.paneId === paneId && prev.zone === zone ? prev : { paneId, zone },
            );
          }}
          onDragLeave={(ev) => {
            const related = ev.relatedTarget as Node | null;
            if (related) {
              if (!ev.currentTarget.contains(related)) {
                setDropPreview((prev) => (prev?.paneId === paneId ? null : prev));
              }
              return;
            }
            // WebKitGTK/Chromium often sends relatedTarget === null across child boundaries;
            // only clear the preview when the pointer actually leaves the drop target bounds.
            if (ev.clientX !== 0 || ev.clientY !== 0) {
              const rect = ev.currentTarget.getBoundingClientRect();
              const inside =
                ev.clientX >= rect.left &&
                ev.clientX <= rect.right &&
                ev.clientY >= rect.top &&
                ev.clientY <= rect.bottom;
              if (inside) {
                return;
              }
            }
            setDropPreview((prev) => (prev?.paneId === paneId ? null : prev));
          }}
          onDrop={(ev) => {
            ev.preventDefault();
            const dragged = draggedTabRef.current;
            if (!dragged) return;
            const zone = computeDropZone(ev.currentTarget.getBoundingClientRect(), ev.clientX, ev.clientY);
            if (zone === "center") {
              dispatch({
                type: "MOVE_TAB",
                sourcePaneId: dragged.paneId,
                tabId: dragged.tabId,
                targetPaneId: paneId,
              });
            } else {
              const nextSplitId = allocateNextSplitPaneId();
              dispatch({
                type: "SPLIT_AND_MOVE_TAB",
                sourcePaneId: dragged.paneId,
                tabId: dragged.tabId,
                targetPaneId: paneId,
                newPaneId: nextSplitId,
                zone,
              });
            }
            draggedTabRef.current = null;
            setIsDraggingTab(false);
            setDropPreview(null);
          }}
          style={{ flex: 1, display: "flex", flexDirection: "column", position: "relative", minHeight: 0 }}
        >
          {activeDrop && (
            <div
              data-testid="pane-drop-overlay"
              data-drop-zone={activeDrop}
              style={{
                position: "absolute",
                pointerEvents: "none",
                background: "rgba(97, 175, 239, 0.22)",
                border: "2px dashed var(--bd-link-color, #61afef)",
                zIndex: 20,
                top: activeDrop === "bottom" ? "50%" : 0,
                bottom: activeDrop === "top" ? "50%" : 0,
                left: activeDrop === "right" ? "50%" : 0,
                right: activeDrop === "left" ? "50%" : 0,
              }}
            />
          )}
          <PaneBody
            paneId={paneId}
            activeTabId={paneActiveTab?.tabId ?? null}
            scrollPositionsRef={paneTabScrollTopRef}
            onScrollRecorded={scheduleDebouncedSessionSave}
            disablePointerEvents={isDraggingTab}
          >
            {paneActiveTab ? (
              renderTabContent ? (
                renderTabContent(paneActiveTab, {
                  openUri: (uri, title) =>
                    dispatch({ type: "OPEN_OR_FOCUS_URI", payload: { uri, title } }),
                  initialCursor: tabCursorRef.current[paneActiveTab.tabId] ?? paneActiveTab.cursor,
                  onCursorChange: (nextCursor) => {
                    tabCursorRef.current[paneActiveTab.tabId] = nextCursor;
                    scheduleDebouncedSessionSave();
                  },
                })
              ) : (
                <div data-testid={`active-editor-${paneActiveTab.uri}`}>
                  <h2 style={{ fontSize: "16px", color: "var(--bd-pill-text, #e5c07b)", marginBottom: "6px" }}>
                    {paneActiveTab.title}
                  </h2>
                  <div style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
                    URI: {paneActiveTab.uri} • Ln {paneActiveTab.cursor.line}, Col{" "}
                    {paneActiveTab.cursor.column}
                  </div>
                </div>
              )
            ) : (
              <div style={{ color: "var(--bd-text-faint, #5c6370)", fontSize: "13px" }}>
                Select a Note, Event, or Daily Note to open a tab.
              </div>
            )}
          </PaneBody>
        </div>
      </section>
    );
  };

  const renderSplitTree = (node: SplitNode): ReactNode => {
    if (node.type === "pane") {
      return renderPane(node.paneId);
    }
    const isHorizontal = node.direction === "horizontal";
    return (
      <div
        key={node.splitId}
        data-split-direction={node.direction}
        style={{
          display: "flex",
          flexDirection: isHorizontal ? "row" : "column",
          flex: 1,
          minWidth: 0,
          minHeight: 0,
        }}
      >
        <div
          style={{
            flex: `${node.ratio} 1 0%`,
            display: "flex",
            minWidth: 0,
            minHeight: 0,
          }}
        >
          {renderSplitTree(node.first)}
        </div>
        <div
          role="separator"
          aria-orientation={isHorizontal ? "vertical" : "horizontal"}
          aria-label={`Resize split ${node.splitId}`}
          onMouseDown={(ev) => {
            ev.preventDefault();
            startSplitResize(node.splitId, node.direction, ev.currentTarget.parentElement);
          }}
          style={{
            width: isHorizontal ? "5px" : "100%",
            height: isHorizontal ? "100%" : "5px",
            background: "var(--bd-border, #282c34)",
            cursor: isHorizontal ? "col-resize" : "row-resize",
            flexShrink: 0,
          }}
        />
        <div
          style={{
            flex: `${1 - node.ratio} 1 0%`,
            display: "flex",
            minWidth: 0,
            minHeight: 0,
          }}
        >
          {renderSplitTree(node.second)}
        </div>
      </div>
    );
  };

  return (
    <div
      className="bd-shell"
      data-testid={`workspace-window-${windowId}`}
      style={{
        display: "flex",
        flexDirection: "column",
        height: "100vh",
        width: "100vw",
        background: "var(--bd-bg-app, #181a1f)",
        color: "var(--bd-text, #dcdfe4)",
        overflow: "hidden",
      }}
    >
      {operationError && (
        <div
          role="alertdialog"
          aria-modal="true"
          aria-label="Error"
          style={{
            position: "fixed",
            inset: 0,
            zIndex: 1200,
            background: "rgba(0, 0, 0, 0.45)",
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
            padding: "16px",
          }}
        >
          <div
            style={{
              width: "100%",
              maxWidth: "380px",
              background: "var(--bd-bg-panel, #21252b)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-danger-border, #e06c75)",
              borderRadius: "8px",
              padding: "14px 16px",
              boxShadow: "0 10px 28px rgba(0, 0, 0, 0.45)",
              display: "flex",
              flexDirection: "column",
              gap: "12px",
              fontSize: "var(--bd-font-size-system, 13px)",
            }}
          >
            <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
              <strong style={{ color: "var(--bd-danger-text, #e06c75)" }}>Error</strong>
              <button
                type="button"
                aria-label="Dismiss error"
                onClick={() => setOperationError(null)}
                style={{
                  background: "transparent",
                  border: "none",
                  color: "var(--bd-text-muted, #9da5b4)",
                  cursor: "pointer",
                }}
              >
                <ThemeIcon name="close" size={14} />
              </button>
            </div>
            <div style={{ lineHeight: 1.45 }}>{operationError}</div>
            <div style={{ display: "flex", justifyContent: "flex-end" }}>
              <button
                type="button"
                onClick={() => setOperationError(null)}
                style={{
                  background: "var(--bd-bg-control, #2c313c)",
                  color: "var(--bd-text, #dcdfe4)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "4px",
                  padding: "5px 12px",
                  cursor: "pointer",
                  fontSize: "inherit",
                }}
              >
                OK
              </button>
            </div>
          </div>
        </div>
      )}

      {isDetachedWindow && (
        <div
          role="region"
          aria-label="Detached Window Controls"
          data-testid="secondary-window-banner"
          style={{
            background: "var(--bd-bg-elevated, #21252b)",
            borderBottom: "1px solid var(--bd-border, #282c34)",
            padding: "5px 12px",
            display: "flex",
            justifyContent: "space-between",
            alignItems: "center",
            fontSize: "12px",
          }}
        >
          <span style={{ display: "inline-flex", alignItems: "center", gap: "6px", fontWeight: 600 }}>
            <ThemeIcon name="appWindow" size={13} /> Secondary Window — {mindName} ({windowId})
          </span>
          <div style={{ display: "inline-flex", alignItems: "center", gap: "4px", position: "relative" }}>
            {otherSecondaryWindows.length > 0 && gateway?.mergeWindows && (
              <div ref={mergeMenuRef} style={{ position: "relative", display: "inline-flex" }}>
                <button
                  type="button"
                  aria-label="Merge into Window"
                  title="Merge into Window"
                  onClick={() => setMergeMenuOpen((open) => !open)}
                  style={{
                    background: mergeMenuOpen ? "var(--bd-bg-hover, #2c313c)" : "transparent",
                    color: "var(--bd-text-muted, #abb2bf)",
                    border: "none",
                    borderRadius: "4px",
                    padding: "4px",
                    display: "inline-flex",
                    alignItems: "center",
                    justifyContent: "center",
                    cursor: "pointer",
                  }}
                >
                  <ThemeIcon name="mergeWindows" size={14} />
                </button>
                {mergeMenuOpen && (
                  <div
                    role="menu"
                    aria-label="Merge into window"
                    style={{
                      position: "absolute",
                      right: 0,
                      top: "100%",
                      marginTop: "4px",
                      zIndex: 1000,
                      minWidth: "180px",
                      background: "var(--bd-bg-panel, #21252b)",
                      border: "1px solid var(--bd-border-strong, #3e4451)",
                      borderRadius: "6px",
                      boxShadow: "0 8px 24px rgba(0, 0, 0, 0.4)",
                      padding: "4px",
                      display: "flex",
                      flexDirection: "column",
                      gap: "2px",
                      fontSize: "var(--bd-font-size-system, 12px)",
                    }}
                  >
                    {otherSecondaryWindows.map((win) => (
                      <button
                        key={win.windowId}
                        type="button"
                        role="menuitem"
                        onClick={() => void handleMergeWindow(win.windowId)}
                        style={{
                          background: "transparent",
                          color: "var(--bd-text, #dcdfe4)",
                          border: "none",
                          borderRadius: "4px",
                          padding: "6px 10px",
                          textAlign: "left",
                          cursor: "pointer",
                          fontSize: "inherit",
                        }}
                      >
                        {win.activeTabTitle || win.windowId}
                      </button>
                    ))}
                  </div>
                )}
              </div>
            )}
            <button
              type="button"
              aria-label="Move to Main Window"
              title="Move to Main Window"
              onClick={() => void handleRedock()}
              style={{
                background: "transparent",
                color: "var(--bd-text-muted, #abb2bf)",
                border: "none",
                borderRadius: "4px",
                padding: "4px",
                display: "inline-flex",
                alignItems: "center",
                justifyContent: "center",
                cursor: "pointer",
              }}
            >
              <ThemeIcon name="redock" size={14} />
            </button>
          </div>
        </div>
      )}

      <div style={{ display: "flex", flex: 1, minHeight: 0 }}>
        {!isDetachedWindow && (
          <LeftToolPanel
            mindName={mindName}
            onOpenMindManager={onOpenMindManager}
            state={toolPanel}
            files={files}
            activeUri={activeUri}
            openTodoCount={statusBar.openTodoCount}
            semanticIndexState={statusBar.semanticIndexState}
            semanticIndexProgress={statusBar.semanticIndexProgress}
            isRecording={Boolean(statusBar.recordingTimer)}
            timeFormat={timeFormat}
            onChange={setToolPanel}
            onOpenUri={(uri, title) =>
              dispatch({ type: "OPEN_OR_FOCUS_URI", payload: { uri, title } })
            }
            onDeleteFile={
              onDeleteFile
                ? (uri, title) => {
                    setDeleteError(null);
                    setPendingDeleteFile({
                      uri,
                      title: title ?? uri.split("/").pop() ?? uri,
                    });
                  }
                : undefined
            }
            onNewFolder={
              onCreateFolder
                ? (initialParentFolder) => {
                    const prefix = initialParentFolder
                      ? `${initialParentFolder.replace(/\/+$/, "")}/`
                      : "";
                    setNewFolderPath(prefix);
                    setNewFolderError(null);
                    setCreatingFolder(true);
                  }
                : undefined
            }
            onDeleteFolder={
              onDeleteFolder
                ? (folderPath) => {
                    setDeleteFolderError(null);
                    setPendingDeleteFolder(folderPath);
                  }
                : undefined
            }
            onMoveFile={
              onRenameFile
                ? (oldPath, newPath) => {
                    void Promise.resolve(onRenameFile(oldPath, newPath)).catch((err: unknown) =>
                      reportFailure("move item", err),
                    );
                  }
                : undefined
            }
            onRequestMoveOrRename={
              onRenameFile
                ? (targetPath, isDir) => {
                    const clean = targetPath.replace(/\/+$/, "");
                    const idx = clean.lastIndexOf("/");
                    const parentDir = idx === -1 ? "" : clean.slice(0, idx);
                    setMoveItemError(null);
                    setMoveFolderFilter("");
                    setSelectedMoveFolder(parentDir);
                    setPendingMoveItem({
                      uri: clean,
                      title: clean.split("/").pop() ?? clean,
                      isDir,
                    });
                  }
                : undefined
            }
            onRequestRename={
              onRenameFile
                ? (targetPath, isDir) => {
                    const clean = targetPath.replace(/\/+$/, "");
                    setRenameError(null);
                    setRenamePathInput(clean);
                    setPendingRenameFile({
                      uri: clean,
                      title: clean.split("/").pop() ?? clean,
                      isDir,
                    });
                  }
                : undefined
            }
            onSearch={onSearch}
            showLineNumbers={showLineNumbers}
            onToggleLineNumbers={onToggleLineNumbers}
            onOpenPreferences={onOpenPreferences}
            onOpenTrash={onOpenTrash}
            onOpenMindHealth={onOpenMindHealth}
            onOpenMigrationWizard={onOpenMigrationWizard}
            onOpenSyncSettings={onOpenSyncSettings}
            onRefreshCalendar={onRefreshCalendar}
            onNewNote={
              onCreateNote
                ? (initialFolder) => {
                    const prefix = initialFolder ? `${initialFolder.replace(/\/+$/, "")}/` : "";
                    setNewNotePath(prefix);
                    setNewNoteError(null);
                    setCreatingNote(true);
                  }
                : undefined
            }
            onNewEvent={onOpenQuickCapture}
            onOpenLink={() => setQuickSwitcherOpen(true)}
            onRequestMergeFile={
              onMergeFile
                ? (sourcePath) => {
                    setPendingMergeSource(sourcePath);
                    setMergeTargetFilter("");
                    setSelectedMergeTarget("");
                    setMergeError(null);
                  }
                : undefined
            }
            renderTodosPanel={renderTodosPanel}
            hasHighPriorityTodos={hasHighPriorityTodos}
            renderRecorderPanel={renderRecorderPanel}
            renderAIPanel={renderAIPanel}
            renderPluginsPanel={renderPluginsPanel}
            pluginRailPanels={pluginRailPanels}
          />
        )}

        <main
          aria-label="Multi-Pane Workspace Grid"
          style={{
            flex: 1,
            display: "flex",
            flexDirection: "column",
            minWidth: 0,
            position: "relative",
          }}
        >
          <div style={{ display: "flex", flex: 1, minHeight: 0 }}>
            {renderSplitTree(tabState.layoutTree)}
          </div>
        </main>

        <BacklinksHistoryDrawer
          activeUri={activeUri}
          backlinksOpen={toolPanel.backlinksDrawerOpen}
          historyOpen={toolPanel.historyDrawerOpen}
          backlinks={activeUri ? (backlinksByUri[activeUri] ?? []) : []}
          snapshots={activeUri ? (historyByUri[activeUri] ?? []) : []}
          onOpenBacklink={(sourcePath, lineNumber) => {
            dispatch({
              type: "OPEN_OR_FOCUS_URI",
              payload: { uri: sourcePath, cursor: { line: lineNumber, column: 1 } },
            });
            onOpenBacklinkLocation?.(sourcePath, lineNumber);
          }}
          onRestoreSnapshot={(snapshotId) => {
            if (activeUri) {
              onRestoreHistorySnapshot?.(activeUri, snapshotId);
            }
          }}
          onClose={() =>
            setToolPanel((prev) => ({
              ...prev,
              backlinksDrawerOpen: false,
              historyDrawerOpen: false,
            }))
          }
        />
      </div>

      <RichStatusBar
        mindName={mindName}
        isDetachedWindow={isDetachedWindow}
        onOpenMindManager={onOpenMindManager}
        {...statusBar}
        onOpenTodos={() => {
          setToolPanel((prev) => ({
            ...prev,
            expanded: true,
            activeTool: "todos",
          }));
          statusBar.onOpenTodos?.();
        }}
      />

      <QuickSwitcherModal
        open={quickSwitcherOpen}
        files={files}
        virtualNotes={virtualNotes}
        todayDateStr={new Date().toISOString().slice(0, 10)}
        onSelectUri={(uri, title) => {
          dispatch({ type: "OPEN_OR_FOCUS_URI", payload: { uri, title } });
        }}
        onOpenLink={onOpenLink}
        onClose={() => setQuickSwitcherOpen(false)}
      />

      <ShortcutsModal open={shortcutsOpen} onClose={() => setShortcutsOpen(false)} />

      {tabContextMenu && (
        <div
          ref={tabContextMenuRef}
          role="menu"
          aria-label="Tab actions"
          onClick={(ev) => ev.stopPropagation()}
          style={{
            position: "fixed",
            left: `${tabContextMenu.x}px`,
            top: `${tabContextMenu.y}px`,
            zIndex: 1000,
            minWidth: "140px",
            background: "var(--bd-bg-panel, #21252b)",
            border: "1px solid var(--bd-border-strong, #3e4451)",
            borderRadius: "6px",
            boxShadow: "0 8px 24px rgba(0, 0, 0, 0.4)",
            padding: "4px",
            display: "flex",
            flexDirection: "column",
            gap: "2px",
            fontSize: "var(--bd-font-size-system, 12px)",
          }}
        >
          <button
            type="button"
            role="menuitem"
            onClick={() => {
              const target = tabContextMenu;
              setTabContextMenu(null);
              dispatch({
                type: target.tab.pinned ? "UNPIN_TAB" : "PIN_TAB",
                paneId: target.paneId,
                tabId: target.tab.tabId,
              });
            }}
            style={{
              background: "transparent",
              color: "var(--bd-text, #dcdfe4)",
              border: "none",
              borderRadius: "4px",
              padding: "6px 10px",
              textAlign: "left",
              cursor: "pointer",
              fontSize: "inherit",
            }}
          >
            {tabContextMenu.tab.pinned ? "Unpin" : "Pin"}
          </button>
          <button
            type="button"
            role="menuitem"
            onClick={() => {
              const target = tabContextMenu;
              setTabContextMenu(null);
              dispatch({ type: "CLOSE_ALL_UNPINNED", paneId: target.paneId });
            }}
            style={{
              background: "transparent",
              color: "var(--bd-text, #dcdfe4)",
              border: "none",
              borderRadius: "4px",
              padding: "6px 10px",
              textAlign: "left",
              cursor: "pointer",
              fontSize: "inherit",
            }}
          >
            Close Unpinned Tabs
          </button>
          <button
            type="button"
            role="menuitem"
            onClick={() => {
              const target = tabContextMenu;
              setTabContextMenu(null);
              const otherTabs = tabState.panes[target.paneId]?.tabs.filter(
                (t) => t.tabId !== target.tab.tabId,
              ) ?? [];
              dispatch({
                type: "CLOSE_OTHER_TABS",
                paneId: target.paneId,
                tabId: target.tab.tabId,
              });
              for (const closed of otherTabs) {
                onTabClosed?.(closed.uri);
              }
              requestAnimationFrame(() => focusPaneContent(target.paneId));
            }}
            style={{
              background: "transparent",
              color: "var(--bd-text, #dcdfe4)",
              border: "none",
              borderRadius: "4px",
              padding: "6px 10px",
              textAlign: "left",
              cursor: "pointer",
              fontSize: "inherit",
            }}
          >
            Close All But This
          </button>
          <div
            role="separator"
            style={{
              height: "1px",
              background: "var(--bd-border, #282c34)",
              margin: "2px 4px",
            }}
          />
          <button
            type="button"
            role="menuitem"
            onClick={() => {
              const target = tabContextMenu;
              setTabContextMenu(null);
              handleSplitPane(target.paneId, "horizontal");
            }}
            style={{
              background: "transparent",
              color: "var(--bd-text, #dcdfe4)",
              border: "none",
              borderRadius: "4px",
              padding: "6px 10px",
              textAlign: "left",
              cursor: "pointer",
              fontSize: "inherit",
            }}
          >
            Split Right
          </button>
          <button
            type="button"
            role="menuitem"
            onClick={() => {
              const target = tabContextMenu;
              setTabContextMenu(null);
              handleSplitPane(target.paneId, "vertical");
            }}
            style={{
              background: "transparent",
              color: "var(--bd-text, #dcdfe4)",
              border: "none",
              borderRadius: "4px",
              padding: "6px 10px",
              textAlign: "left",
              cursor: "pointer",
              fontSize: "inherit",
            }}
          >
            Split Down
          </button>
          {(!isDetachedWindow || totalTabCount > 1) && (
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                const target = tabContextMenu;
                setTabContextMenu(null);
                void handleUndockPane(target.paneId, [target.tab.tabId]);
              }}
              style={{
                background: "transparent",
                color: "var(--bd-text, #dcdfe4)",
                border: "none",
                borderRadius: "4px",
                padding: "6px 10px",
                textAlign: "left",
                cursor: "pointer",
                fontSize: "inherit",
              }}
            >
              Undock to New Window
            </button>
          )}
          {gateway?.moveTabToWindow && (isDetachedWindow || otherSecondaryWindows.length > 0) && (
            <>
              <div
                role="separator"
                style={{
                  height: "1px",
                  background: "var(--bd-border, #282c34)",
                  margin: "2px 4px",
                }}
              />
              {isDetachedWindow && (
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    const target = tabContextMenu;
                    setTabContextMenu(null);
                    void handleMoveTabToWindow(target.paneId, target.tab.tabId, "main");
                  }}
                  style={{
                    background: "transparent",
                    color: "var(--bd-text, #dcdfe4)",
                    border: "none",
                    borderRadius: "4px",
                    padding: "6px 10px",
                    textAlign: "left",
                    cursor: "pointer",
                    fontSize: "inherit",
                  }}
                >
                  Move to Main Window
                </button>
              )}
              {otherSecondaryWindows.map((win) => (
                <button
                  key={win.windowId}
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    const target = tabContextMenu;
                    setTabContextMenu(null);
                    void handleMoveTabToWindow(target.paneId, target.tab.tabId, win.windowId);
                  }}
                  style={{
                    background: "transparent",
                    color: "var(--bd-text, #dcdfe4)",
                    border: "none",
                    borderRadius: "4px",
                    padding: "6px 10px",
                    textAlign: "left",
                    cursor: "pointer",
                    fontSize: "inherit",
                  }}
                >
                  Move to {win.activeTabTitle || win.windowId}
                </button>
              ))}
            </>
          )}
          <div
            role="separator"
            style={{
              height: "1px",
              background: "var(--bd-border, #282c34)",
              margin: "2px 4px",
            }}
          />
          <button
            type="button"
            role="menuitem"
            onClick={() => {
              setTabContextMenu(null);
              setToolPanel((prev) => ({
                ...prev,
                backlinksDrawerOpen: !prev.backlinksDrawerOpen,
              }));
            }}
            style={{
              background: "transparent",
              color: "var(--bd-text, #dcdfe4)",
              border: "none",
              borderRadius: "4px",
              padding: "6px 10px",
              textAlign: "left",
              cursor: "pointer",
              fontSize: "inherit",
            }}
          >
            {toolPanel.backlinksDrawerOpen ? "Hide Backlinks Drawer" : "Toggle Backlinks Drawer"}
          </button>
          <button
            type="button"
            role="menuitem"
            onClick={() => {
              setTabContextMenu(null);
              setToolPanel((prev) => ({
                ...prev,
                historyDrawerOpen: !prev.historyDrawerOpen,
              }));
            }}
            style={{
              background: "transparent",
              color: "var(--bd-text, #dcdfe4)",
              border: "none",
              borderRadius: "4px",
              padding: "6px 10px",
              textAlign: "left",
              cursor: "pointer",
              fontSize: "inherit",
            }}
          >
            {toolPanel.historyDrawerOpen ? "Hide History Drawer" : "Toggle History Drawer"}
          </button>
          {((!tabContextMenu.tab.uri.startsWith("events/") && onRenameFile) ||
            (tabContextMenu.tab.uri.startsWith("events/") && onRescheduleEvent)) &&
            !tabContextMenu.tab.uri.startsWith("daily://") &&
            !tabContextMenu.tab.uri.startsWith("todos://") && (
              <div
                role="separator"
                style={{
                  height: "1px",
                  background: "var(--bd-border, #282c34)",
                  margin: "2px 4px",
                }}
              />
            )}
          {((!tabContextMenu.tab.uri.startsWith("events/") && onRenameFile) ||
            (tabContextMenu.tab.uri.startsWith("events/") && onRescheduleEvent)) &&
            !tabContextMenu.tab.uri.startsWith("daily://") &&
            !tabContextMenu.tab.uri.startsWith("todos://") && (
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = tabContextMenu;
                  setTabContextMenu(null);
                  if (target.tab.uri.startsWith("events/")) {
                    const match = target.tab.uri.match(
                      /^events\/(\d{4}-\d{2}-\d{2})T(\d{2})-(\d{2})/,
                    );
                    setRescheduleEventError(null);
                    setPendingRenameEvent({
                      uri: target.tab.uri,
                      date: match?.[1] ?? "",
                      time: match ? `${match[2]}:${match[3]}` : "00:00",
                    });
                    return;
                  }
                  setRenameError(null);
                  setRenamePathInput(target.tab.uri);
                  setPendingRenameFile({ uri: target.tab.uri, title: target.tab.title });
                }}
                style={{
                  background: "transparent",
                  color: "var(--bd-text, #dcdfe4)",
                  border: "none",
                  borderRadius: "4px",
                  padding: "6px 10px",
                  textAlign: "left",
                  cursor: "pointer",
                  fontSize: "inherit",
                }}
              >
                Rename
              </button>
            )}
          {onDeleteFile &&
            !tabContextMenu.tab.uri.startsWith("daily://") &&
            !tabContextMenu.tab.uri.startsWith("todos://") && (
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = tabContextMenu;
                  setTabContextMenu(null);
                  setDeleteError(null);
                  setPendingDeleteFile({ uri: target.tab.uri, title: target.tab.title });
                }}
                style={{
                  background: "transparent",
                  color: "var(--bd-danger-text, #e06c75)",
                  border: "none",
                  borderRadius: "4px",
                  padding: "6px 10px",
                  textAlign: "left",
                  cursor: "pointer",
                  fontSize: "inherit",
                }}
              >
                Delete
              </button>
            )}
        </div>
      )}

      {pendingRenameFile && (
        <div
          role="dialog"
          aria-modal="true"
          aria-label="Rename File"
          style={{
            position: "fixed",
            inset: 0,
            zIndex: 1100,
            background: "rgba(0, 0, 0, 0.55)",
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
            padding: "16px",
          }}
        >
          <form
            onSubmit={async (ev) => {
              ev.preventDefault();
              if (!onRenameFile) return;
              let nextPath = renamePathInput.trim();
              if (!nextPath) {
                setRenameError("File path cannot be empty");
                return;
              }
              if (
                pendingRenameFile.uri.toLowerCase().endsWith(".md") &&
                !nextPath.toLowerCase().endsWith(".md")
              ) {
                nextPath = `${nextPath}.md`;
              }
              if (nextPath === pendingRenameFile.uri) {
                setPendingRenameFile(null);
                return;
              }
              setRenamingFile(true);
              setRenameError(null);
              try {
                const oldPath = pendingRenameFile.isDir
                  ? `${pendingRenameFile.uri.replace(/\/+$/, "")}/`
                  : pendingRenameFile.uri;
                const destPath = pendingRenameFile.isDir
                  ? `${nextPath.replace(/\/+$/, "")}/`
                  : nextPath;
                await onRenameFile(oldPath, destPath);
                dispatch({ type: "APPLY_FILE_MOVE", oldPath, newPath: destPath });
                setPendingRenameFile(null);
              } catch (err: unknown) {
                setRenameError(err instanceof Error ? err.message : String(err));
              } finally {
                setRenamingFile(false);
              }
            }}
            style={{
              width: "100%",
              maxWidth: "400px",
              background: "var(--bd-bg-panel, #21252b)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "8px",
              padding: "16px",
              display: "flex",
              flexDirection: "column",
              gap: "12px",
              fontSize: "var(--bd-font-size-system, 13px)",
            }}
          >
            <h3 style={{ margin: 0, fontSize: "1.05em", color: "var(--bd-text-strong, #ffffff)" }}>
              Rename File
            </h3>
            <label style={{ display: "flex", flexDirection: "column", gap: "6px" }}>
              <span style={{ color: "var(--bd-text-muted, #abb2bf)", fontSize: "0.9em" }}>
                New file path
              </span>
              <input
                ref={renameInputRef}
                aria-label="New file path"
                type="text"
                value={renamePathInput}
                onChange={(e) => setRenamePathInput(e.target.value)}
                disabled={renamingFile}
                style={{
                  background: "var(--bd-bg-app, #181a1f)",
                  color: "var(--bd-text, #dcdfe4)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "4px",
                  padding: "6px 8px",
                  fontSize: "inherit",
                }}
              />
            </label>
            {renameError && (
              <div role="alert" style={{ color: "var(--bd-danger-text, #e06c75)", fontSize: "0.9em" }}>
                {renameError}
              </div>
            )}
            <div style={{ display: "flex", justifyContent: "flex-end", gap: "8px" }}>
              <button
                type="button"
                disabled={renamingFile}
                onClick={() => {
                  setPendingRenameFile(null);
                  setRenameError(null);
                }}
                style={{
                  background: "var(--bd-bg-control, #2c313c)",
                  color: "var(--bd-text, #dcdfe4)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "4px",
                  padding: "6px 12px",
                  cursor: "pointer",
                  fontSize: "inherit",
                }}
              >
                Cancel
              </button>
              <button
                type="submit"
                disabled={renamingFile}
                style={{
                  background: "var(--bd-link-color, #61afef)",
                  color: "var(--bd-btn-primary-text, #111317)",
                  border: "none",
                  borderRadius: "4px",
                  padding: "6px 12px",
                  cursor: "pointer",
                  fontWeight: 600,
                  fontSize: "inherit",
                }}
              >
                {renamingFile ? "Renaming..." : "Rename"}
              </button>
            </div>
          </form>
        </div>
      )}

      {pendingRenameEvent && (
        <div
          role="dialog"
          aria-modal="true"
          aria-label="Rename Event"
          style={{
            position: "fixed",
            inset: 0,
            zIndex: 1100,
            background: "rgba(0, 0, 0, 0.55)",
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
            padding: "16px",
          }}
        >
          <form
            onSubmit={async (ev) => {
              ev.preventDefault();
              if (!onRescheduleEvent || !pendingRenameEvent.date || !pendingRenameEvent.time) {
                return;
              }
              setReschedulingEvent(true);
              setRescheduleEventError(null);
              try {
                await onRescheduleEvent(
                  pendingRenameEvent.uri,
                  fromDatetimeLocalValue(`${pendingRenameEvent.date}T${pendingRenameEvent.time}`),
                );
                setPendingRenameEvent(null);
              } catch (err: unknown) {
                setRescheduleEventError(err instanceof Error ? err.message : String(err));
              } finally {
                setReschedulingEvent(false);
              }
            }}
            style={{
              width: "100%",
              maxWidth: "380px",
              background: "var(--bd-bg-panel, #21252b)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "8px",
              padding: "16px",
              display: "flex",
              flexDirection: "column",
              gap: "12px",
              fontSize: "var(--bd-font-size-system, 13px)",
            }}
          >
            <h3 style={{ margin: 0, fontSize: "1.05em", color: "var(--bd-text-strong, #ffffff)" }}>
              Rename Event
            </h3>
            <div style={{ display: "flex", gap: "8px" }}>
              <label style={{ display: "flex", flexDirection: "column", gap: "6px", flex: 1 }}>
                <span style={{ color: "var(--bd-text-muted, #abb2bf)", fontSize: "0.9em" }}>
                  New event date
                </span>
                <input
                  aria-label="New event date"
                  type="date"
                  value={pendingRenameEvent.date}
                  onChange={(e) =>
                    setPendingRenameEvent((prev) =>
                      prev ? { ...prev, date: e.target.value } : prev,
                    )
                  }
                  disabled={reschedulingEvent}
                  autoFocus
                  style={{
                    background: "var(--bd-bg-app, #181a1f)",
                    color: "var(--bd-text, #dcdfe4)",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    borderRadius: "4px",
                    padding: "6px 8px",
                    fontSize: "inherit",
                  }}
                />
              </label>
              <label style={{ display: "flex", flexDirection: "column", gap: "6px", flex: 1 }}>
                <span style={{ color: "var(--bd-text-muted, #abb2bf)", fontSize: "0.9em" }}>
                  New event time
                </span>
                <input
                  aria-label="New event time"
                  type="time"
                  step="60"
                  value={pendingRenameEvent.time}
                  onChange={(e) =>
                    setPendingRenameEvent((prev) =>
                      prev ? { ...prev, time: e.target.value } : prev,
                    )
                  }
                  disabled={reschedulingEvent}
                  style={{
                    background: "var(--bd-bg-app, #181a1f)",
                    color: "var(--bd-text, #dcdfe4)",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    borderRadius: "4px",
                    padding: "6px 8px",
                    fontSize: "inherit",
                  }}
                />
              </label>
            </div>
            {rescheduleEventError && (
              <div role="alert" style={{ color: "var(--bd-danger-text, #e06c75)", fontSize: "0.9em" }}>
                {rescheduleEventError}
              </div>
            )}
            <div style={{ display: "flex", justifyContent: "flex-end", gap: "8px" }}>
              <button
                type="button"
                disabled={reschedulingEvent}
                onClick={() => {
                  setPendingRenameEvent(null);
                  setRescheduleEventError(null);
                }}
                style={{
                  background: "var(--bd-bg-control, #2c313c)",
                  color: "var(--bd-text, #dcdfe4)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "4px",
                  padding: "6px 12px",
                  cursor: "pointer",
                  fontSize: "inherit",
                }}
              >
                Cancel
              </button>
              <button
                type="submit"
                disabled={reschedulingEvent || !pendingRenameEvent.date || !pendingRenameEvent.time}
                style={{
                  background: "var(--bd-link-color, #61afef)",
                  color: "var(--bd-btn-primary-text, #111317)",
                  border: "none",
                  borderRadius: "4px",
                  padding: "6px 12px",
                  cursor: "pointer",
                  fontWeight: 600,
                  fontSize: "inherit",
                }}
              >
                {reschedulingEvent ? "Renaming..." : "Rename"}
              </button>
            </div>
          </form>
        </div>
      )}

      {onMergeFile && pendingMergeSource && (
        <div
          className="bd-modal-backdrop"
          onClick={() => {
            if (!mergeBusy) {
              setPendingMergeSource(null);
              setMergeError(null);
            }
          }}
          onKeyDown={(ev) => {
            if (ev.key === "Escape" && !mergeBusy) {
              setPendingMergeSource(null);
              setMergeError(null);
            }
          }}
        >
          <div
            role="dialog"
            aria-modal="true"
            aria-label="Merge Note"
            className="bd-modal-dialog"
            style={{ width: "440px", maxWidth: "92vw" }}
            onClick={(ev) => ev.stopPropagation()}
          >
            <div className="bd-daily-card-header">
              <span style={{ fontWeight: 600, fontSize: "14px", color: "var(--bd-pill-text, #e5c07b)" }}>
                Merge Note Into...
              </span>
              <button
                type="button"
                className="bd-btn"
                aria-label="Close Merge Note"
                disabled={mergeBusy}
                onClick={() => {
                  setPendingMergeSource(null);
                  setMergeError(null);
                }}
              >
                ×
              </button>
            </div>
            <div style={{ display: "flex", flexDirection: "column", gap: "8px", padding: "12px" }}>
              <div style={{ fontSize: "12px", color: "var(--bd-text-muted, #abb2bf)" }}>
                Merge <strong>{pendingMergeSource}</strong> into another note. Its body will be appended to the destination, all incoming links will be rewritten, and the source file will be deleted.
              </div>
              <input
                type="text"
                autoFocus
                placeholder="Filter destination notes..."
                value={mergeTargetFilter}
                onChange={(ev) => setMergeTargetFilter(ev.target.value)}
                style={{
                  background: "var(--bd-bg-input, #1e222a)",
                  color: "var(--bd-text, #dcdfe4)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "4px",
                  padding: "6px 8px",
                  fontSize: "inherit",
                }}
              />
              <div
                style={{
                  maxHeight: "220px",
                  overflowY: "auto",
                  border: "1px solid var(--bd-border-subtle, #2b303a)",
                  borderRadius: "4px",
                  display: "flex",
                  flexDirection: "column",
                }}
              >
                {(() => {
                  const needle = mergeTargetFilter.trim().toLowerCase();
                  const candidates = files
                    .filter(
                      (f) =>
                        !f.isDir &&
                        f.path.toLowerCase().endsWith(".md") &&
                        !f.path.startsWith("events/") &&
                        f.path !== pendingMergeSource &&
                        (needle === "" || f.path.toLowerCase().includes(needle)),
                    )
                    .sort((a, b) => a.path.localeCompare(b.path));
                  if (candidates.length === 0) {
                    return (
                      <div style={{ padding: "10px", fontSize: "12px", color: "var(--bd-text-dim, #6c7380)" }}>
                        No matching destination notes.
                      </div>
                    );
                  }
                  return candidates.map((candidate) => {
                    const selected = selectedMergeTarget === candidate.path;
                    return (
                      <button
                        key={candidate.path}
                        type="button"
                        onClick={() => setSelectedMergeTarget(candidate.path)}
                        style={{
                          textAlign: "left",
                          padding: "6px 10px",
                          background: selected ? "var(--bd-bg-hover, #2c313c)" : "transparent",
                          color: selected ? "var(--bd-link-color, #61afef)" : "var(--bd-text, #dcdfe4)",
                          border: "none",
                          borderBottom: "1px solid var(--bd-border-subtle, #2b303a)",
                          cursor: "pointer",
                          fontSize: "12px",
                          fontWeight: selected ? 600 : 400,
                        }}
                      >
                        {candidate.path}
                      </button>
                    );
                  });
                })()}
              </div>
              {mergeError && (
                <div role="alert" style={{ color: "var(--bd-danger, #e06c75)", fontSize: "12px" }}>
                  {mergeError}
                </div>
              )}
              <div style={{ display: "flex", justifyContent: "flex-end", gap: "8px", marginTop: "4px" }}>
                <button
                  type="button"
                  disabled={mergeBusy}
                  onClick={() => {
                    setPendingMergeSource(null);
                    setMergeError(null);
                  }}
                  style={{
                    background: "var(--bd-bg-control, #2c313c)",
                    color: "var(--bd-text, #dcdfe4)",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    borderRadius: "4px",
                    padding: "6px 12px",
                    cursor: "pointer",
                    fontSize: "inherit",
                  }}
                >
                  Cancel
                </button>
                <button
                  type="button"
                  disabled={mergeBusy || !selectedMergeTarget}
                  onClick={() => {
                    if (!pendingMergeSource || !selectedMergeTarget || mergeBusy) return;
                    setMergeBusy(true);
                    setMergeError(null);
                    void Promise.resolve(onMergeFile(pendingMergeSource, selectedMergeTarget))
                      .then(() => {
                        setPendingMergeSource(null);
                        setSelectedMergeTarget("");
                        setMergeTargetFilter("");
                      })
                      .catch((err) => {
                        setMergeError(err instanceof Error ? err.message : String(err));
                      })
                      .finally(() => {
                        setMergeBusy(false);
                      });
                  }}
                  style={{
                    background: "var(--bd-link-color, #61afef)",
                    color: "var(--bd-btn-primary-text, #111317)",
                    border: "none",
                    borderRadius: "4px",
                    padding: "6px 12px",
                    cursor: mergeBusy || !selectedMergeTarget ? "not-allowed" : "pointer",
                    fontWeight: 600,
                    fontSize: "inherit",
                    opacity: mergeBusy || !selectedMergeTarget ? 0.6 : 1,
                  }}
                >
                  {mergeBusy ? "Merging..." : "Merge"}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}

      {onCreateNote && creatingNote && (
        <div
          className="bd-modal-backdrop"
          onClick={() => {
            setCreatingNote(false);
            setNewNoteError(null);
          }}
          onKeyDown={(ev) => {
            if (ev.key === "Escape") {
              setCreatingNote(false);
              setNewNoteError(null);
            }
          }}
        >
          <div
            role="dialog"
            aria-modal="true"
            aria-label="New Note"
            className="bd-modal-dialog"
            onClick={(ev) => ev.stopPropagation()}
          >
            <div className="bd-daily-card-header">
              <span style={{ fontWeight: 600, fontSize: "14px", color: "var(--bd-pill-text, #e5c07b)" }}>
                New Note
              </span>
              <button
                type="button"
                className="bd-btn"
                aria-label="Close New Note"
                onClick={() => {
                  setCreatingNote(false);
                  setNewNoteError(null);
                }}
              >
                <ThemeIcon name="close" size={14} />
              </button>
            </div>
            <form onSubmit={handleCreateNoteSubmit} className="bd-todo-group" style={{ gap: "10px" }}>
              <input
                aria-label="Note path"
                type="text"
                className="bd-input"
                placeholder="notes/idea.md"
                autoFocus
                value={newNotePath}
                onChange={(e) => setNewNotePath(e.target.value)}
              />
              {newNoteError && (
                <div role="alert" style={{ color: "var(--bd-danger-text, #e06c75)", fontSize: "0.9em" }}>
                  {newNoteError}
                </div>
              )}
              <div style={{ display: "flex", justifyContent: "flex-end", gap: "8px" }}>
                <button
                  type="button"
                  className="bd-btn"
                  onClick={() => {
                    setCreatingNote(false);
                    setNewNoteError(null);
                  }}
                >
                  Cancel
                </button>
                <button type="submit" className="bd-btn bd-btn-primary">
                  Create
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {onCreateFolder && creatingFolder && (
        <div
          className="bd-modal-backdrop"
          onClick={() => {
            setCreatingFolder(false);
            setNewFolderError(null);
          }}
          onKeyDown={(ev) => {
            if (ev.key === "Escape") {
              setCreatingFolder(false);
              setNewFolderError(null);
            }
          }}
        >
          <div
            role="dialog"
            aria-modal="true"
            aria-label="New Folder"
            className="bd-modal-dialog"
            onClick={(ev) => ev.stopPropagation()}
          >
            <div className="bd-daily-card-header">
              <span style={{ fontWeight: 600, fontSize: "14px", color: "var(--bd-pill-text, #e5c07b)" }}>
                New Folder
              </span>
              <button
                type="button"
                className="bd-btn"
                aria-label="Close New Folder"
                onClick={() => {
                  setCreatingFolder(false);
                  setNewFolderError(null);
                }}
              >
                <ThemeIcon name="close" size={14} />
              </button>
            </div>
            <form onSubmit={handleCreateFolderSubmit} className="bd-todo-group" style={{ gap: "10px" }}>
              <input
                aria-label="Folder path"
                type="text"
                className="bd-input"
                placeholder="Projects/Archive"
                autoFocus
                value={newFolderPath}
                onChange={(e) => setNewFolderPath(e.target.value)}
              />
              {newFolderError && (
                <div role="alert" style={{ color: "var(--bd-danger-text, #e06c75)", fontSize: "0.9em" }}>
                  {newFolderError}
                </div>
              )}
              <div style={{ display: "flex", justifyContent: "flex-end", gap: "8px" }}>
                <button
                  type="button"
                  className="bd-btn"
                  onClick={() => {
                    setCreatingFolder(false);
                    setNewFolderError(null);
                  }}
                >
                  Cancel
                </button>
                <button type="submit" className="bd-btn bd-btn-primary">
                  Create
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {pendingDeleteFolder && (
        <div
          role="dialog"
          aria-modal="true"
          aria-label="Delete Folder"
          style={{
            position: "fixed",
            inset: 0,
            zIndex: 110,
            background: "rgba(0, 0, 0, 0.55)",
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
          }}
        >
          <div
            style={{
              width: "min(400px, 92vw)",
              background: "var(--bd-bg-surface, #1e222a)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "8px",
              padding: "16px",
              display: "flex",
              flexDirection: "column",
              gap: "12px",
              color: "var(--bd-text, #dcdfe4)",
              fontSize: "var(--bd-font-size-system, 13px)",
            }}
          >
            <h3 style={{ margin: 0, fontSize: "1.1em" }}>Delete Folder</h3>
            <p style={{ margin: 0, color: "var(--bd-text-muted, #abb2bf)", lineHeight: 1.5 }}>
              Delete folder <strong>{pendingDeleteFolder}</strong> and all files inside it?
            </p>
            {deleteFolderError && (
              <div role="alert" style={{ color: "var(--bd-danger-text, #e06c75)", fontSize: "0.9em" }}>
                {deleteFolderError}
              </div>
            )}
            <div style={{ display: "flex", justifyContent: "flex-end", gap: "8px" }}>
              <button
                type="button"
                className="bd-btn"
                disabled={deletingFolder}
                onClick={() => {
                  setPendingDeleteFolder(null);
                  setDeleteFolderError(null);
                }}
              >
                Cancel
              </button>
              <button
                type="button"
                disabled={deletingFolder}
                onClick={async () => {
                  if (!onDeleteFolder) return;
                  setDeletingFolder(true);
                  setDeleteFolderError(null);
                  try {
                    const folderToDelete = pendingDeleteFolder;
                    await onDeleteFolder(folderToDelete);
                    const prefix = `${folderToDelete.replace(/\/+$/, "")}/`;
                    for (const [paneId, pane] of Object.entries(tabState.panes)) {
                      for (const t of pane.tabs) {
                        if (t.uri.startsWith(prefix)) {
                          dispatch({ type: "CLOSE_TAB", paneId, tabId: t.tabId });
                        }
                      }
                    }
                    setPendingDeleteFolder(null);
                  } catch (err: unknown) {
                    setDeleteFolderError(err instanceof Error ? err.message : String(err));
                  } finally {
                    setDeletingFolder(false);
                  }
                }}
                style={{
                  background: "#e06c75",
                  color: "#ffffff",
                  border: "none",
                  borderRadius: "4px",
                  padding: "6px 12px",
                  cursor: "pointer",
                  fontWeight: 600,
                  fontSize: "inherit",
                }}
              >
                {deletingFolder ? "Deleting..." : "Delete"}
              </button>
            </div>
          </div>
        </div>
      )}

      {pendingMoveItem && (() => {
        const folderSet = new Set<string>();
        for (const f of files) {
          const clean = f.path.replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
          if (!clean || f.isProtectedEvents || clean === "events" || clean.startsWith("events/")) {
            continue;
          }
          if (f.isDir) {
            folderSet.add(clean);
          }
          const parts = clean.split("/");
          for (let i = 1; i < parts.length; i += 1) {
            folderSet.add(parts.slice(0, i).join("/"));
          }
        }
        const excludeDir = pendingMoveItem.isDir ? pendingMoveItem.uri : null;
        const availableFolders = Array.from(folderSet)
          .filter((dir) => !excludeDir || (dir !== excludeDir && !dir.startsWith(`${excludeDir}/`)))
          .sort((a, b) => a.localeCompare(b));
        const q = moveFolderFilter.trim().toLowerCase();
        const filteredFolders = availableFolders.filter((dir) => !q || dir.toLowerCase().includes(q));
        const showRoot = !q || "root".includes(q) || "/".includes(q);

        const handleConfirmMove = async () => {
          if (!onRenameFile) return;
          const base = pendingMoveItem.uri.split("/").pop() ?? pendingMoveItem.uri;
          const destBase = selectedMoveFolder ? `${selectedMoveFolder}/${base}` : base;
          if (destBase === pendingMoveItem.uri) {
            setPendingMoveItem(null);
            return;
          }
          setMovingItem(true);
          setMoveItemError(null);
          try {
            const oldPath = pendingMoveItem.isDir ? `${pendingMoveItem.uri}/` : pendingMoveItem.uri;
            const destPath = pendingMoveItem.isDir ? `${destBase}/` : destBase;
            await onRenameFile(oldPath, destPath);
            dispatch({ type: "APPLY_FILE_MOVE", oldPath, newPath: destPath });
            setPendingMoveItem(null);
          } catch (err: unknown) {
            setMoveItemError(err instanceof Error ? err.message : String(err));
          } finally {
            setMovingItem(false);
          }
        };

        return (
          <div
            className="bd-modal-backdrop"
            onClick={() => {
              if (!movingItem) {
                setPendingMoveItem(null);
                setMoveItemError(null);
              }
            }}
            onKeyDown={(ev) => {
              if (ev.key === "Escape" && !movingItem) {
                setPendingMoveItem(null);
                setMoveItemError(null);
              }
            }}
          >
            <div
              role="dialog"
              aria-modal="true"
              aria-label="Move to Folder"
              className="bd-modal-dialog"
              onClick={(ev) => ev.stopPropagation()}
            >
              <div className="bd-daily-card-header">
                <span style={{ fontWeight: 600, fontSize: "14px", color: "var(--bd-pill-text, #e5c07b)" }}>
                  Move "{pendingMoveItem.title}" to Folder
                </span>
                <button
                  type="button"
                  className="bd-btn"
                  aria-label="Close Move to Folder"
                  disabled={movingItem}
                  onClick={() => {
                    setPendingMoveItem(null);
                    setMoveItemError(null);
                  }}
                >
                  <ThemeIcon name="close" size={14} />
                </button>
              </div>
              <input
                type="search"
                aria-label="Filter destination folders"
                placeholder="Filter folders..."
                className="bd-input"
                value={moveFolderFilter}
                onChange={(e) => setMoveFolderFilter(e.target.value)}
              />
              <div
                style={{
                  maxHeight: "220px",
                  overflowY: "auto",
                  border: "1px solid var(--bd-border, #282c34)",
                  borderRadius: "6px",
                  padding: "4px",
                  display: "flex",
                  flexDirection: "column",
                  gap: "2px",
                  background: "var(--bd-bg-app, #111317)",
                }}
              >
                {showRoot && (
                  <button
                    type="button"
                    onClick={() => setSelectedMoveFolder("")}
                    style={{
                      textAlign: "left",
                      padding: "6px 8px",
                      borderRadius: "4px",
                      border: "none",
                      cursor: "pointer",
                      background: selectedMoveFolder === "" ? "rgba(97, 175, 239, 0.22)" : "transparent",
                      color: selectedMoveFolder === "" ? "var(--bd-text-strong, #ffffff)" : "var(--bd-text, #dcdfe4)",
                      fontWeight: selectedMoveFolder === "" ? 600 : 400,
                    }}
                  >
                    / (Root)
                  </button>
                )}
                {filteredFolders.map((dir) => {
                  const selected = selectedMoveFolder === dir;
                  return (
                    <button
                      key={dir}
                      type="button"
                      onClick={() => setSelectedMoveFolder(dir)}
                      style={{
                        textAlign: "left",
                        padding: "6px 8px",
                        borderRadius: "4px",
                        border: "none",
                        cursor: "pointer",
                        background: selected ? "rgba(97, 175, 239, 0.22)" : "transparent",
                        color: selected ? "var(--bd-text-strong, #ffffff)" : "var(--bd-text, #dcdfe4)",
                        fontWeight: selected ? 600 : 400,
                      }}
                    >
                      {dir}
                    </button>
                  );
                })}
                {!showRoot && filteredFolders.length === 0 && (
                  <div style={{ padding: "8px", color: "var(--bd-text-faint, #7f848e)", fontSize: "12px" }}>
                    No matching folders.
                  </div>
                )}
              </div>
              {moveItemError && (
                <div role="alert" style={{ color: "var(--bd-danger-text, #e06c75)", fontSize: "0.9em" }}>
                  {moveItemError}
                </div>
              )}
              <div style={{ display: "flex", justifyContent: "flex-end", gap: "8px" }}>
                <button
                  type="button"
                  className="bd-btn"
                  disabled={movingItem}
                  onClick={() => {
                    setPendingMoveItem(null);
                    setMoveItemError(null);
                  }}
                >
                  Cancel
                </button>
                <button
                  type="button"
                  className="bd-btn bd-btn-primary"
                  disabled={movingItem}
                  onClick={() => void handleConfirmMove()}
                >
                  {movingItem ? "Moving..." : "Move"}
                </button>
              </div>
            </div>
          </div>
        );
      })()}

      {pendingDeleteFile && (
        <div
          role="dialog"
          aria-modal="true"
          aria-label="Confirm Delete"
          style={{
            position: "fixed",
            inset: 0,
            zIndex: 1100,
            background: "rgba(0, 0, 0, 0.55)",
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
            padding: "16px",
          }}
        >
          <div
            style={{
              width: "100%",
              maxWidth: "400px",
              background: "var(--bd-bg-panel, #21252b)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "8px",
              padding: "16px",
              display: "flex",
              flexDirection: "column",
              gap: "12px",
              fontSize: "var(--bd-font-size-system, 13px)",
            }}
          >
            <h3 style={{ margin: 0, fontSize: "1.05em", color: "var(--bd-text-strong, #ffffff)" }}>
              Delete File
            </h3>
            <p style={{ margin: 0, lineHeight: 1.45, color: "var(--bd-text-muted, #abb2bf)" }}>
              Delete <strong>{pendingDeleteFile.title}</strong> ({pendingDeleteFile.uri})? This
              will permanently delete the file and remove any links pointing to it.
            </p>
            {deleteError && (
              <div role="alert" style={{ color: "var(--bd-danger-text, #e06c75)", fontSize: "0.9em" }}>
                {deleteError}
              </div>
            )}
            <div style={{ display: "flex", justifyContent: "flex-end", gap: "8px" }}>
              <button
                type="button"
                disabled={deletingFile}
                onClick={() => {
                  setPendingDeleteFile(null);
                  setDeleteError(null);
                }}
                style={{
                  background: "var(--bd-bg-control, #2c313c)",
                  color: "var(--bd-text, #dcdfe4)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "4px",
                  padding: "6px 12px",
                  cursor: "pointer",
                  fontSize: "inherit",
                }}
              >
                Cancel
              </button>
              <button
                type="button"
                disabled={deletingFile}
                onClick={async () => {
                  if (!onDeleteFile) return;
                  setDeletingFile(true);
                  setDeleteError(null);
                  try {
                    const uriToDelete = pendingDeleteFile.uri;
                    await onDeleteFile(uriToDelete);
                    for (const [paneId, pane] of Object.entries(tabState.panes)) {
                      for (const t of pane.tabs) {
                        if (t.uri === uriToDelete) {
                          dispatch({ type: "CLOSE_TAB", paneId, tabId: t.tabId, force: true });
                        }
                      }
                    }
                    setPendingDeleteFile(null);
                  } catch (err: unknown) {
                    setDeleteError(err instanceof Error ? err.message : String(err));
                  } finally {
                    setDeletingFile(false);
                  }
                }}
                style={{
                  background: "#e06c75",
                  color: "#ffffff",
                  border: "none",
                  borderRadius: "4px",
                  padding: "6px 12px",
                  cursor: "pointer",
                  fontWeight: 600,
                  fontSize: "inherit",
                }}
              >
                {deletingFile ? "Deleting..." : "Delete"}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
