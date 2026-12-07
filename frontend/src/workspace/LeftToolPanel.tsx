import { useCallback, useEffect, useRef, useState, type FormEvent, type MouseEvent as ReactMouseEvent, type ReactNode } from "react";
import { ThemeIcon, type AppIconName } from "../theme";
import { formatFileDisplayName, formatTimePart, type TimeFormat } from "../features/dateHelpers";
import type { RailPanelExtension } from "../plugins";

export type ActivityToolId =
  | "explorer"
  | "calendar"
  | "todos"
  | "search"
  | "history"
  | "recorder"
  | "ai"
  | "settings"
  | `plugin:${string}`;

export const MIN_DRAWER_WIDTH = 240;
export const MAX_DRAWER_WIDTH = 400;
export const DEFAULT_DRAWER_WIDTH = 260;

export interface TodoFilterState {
  groupBy?: string;
  filterMode?: string;
  category?: string;
  searchQuery?: string;
}

export interface LeftToolPanelState {
  expanded: boolean;
  drawerWidth: number;
  activeTool: ActivityToolId;
  expandedFolders: string[];
  todoFilterState: TodoFilterState;
  backlinksDrawerOpen: boolean;
  historyDrawerOpen: boolean;
}

export interface ExplorerItem {
  path: string;
  name: string;
  isDir?: boolean;
  isProtectedEvents?: boolean;
  title?: string;
  aliases?: string[];
}

export interface LeftPanelSearchHit {
  path: string;
  title: string;
  lineNumber: number;
  snippet: string;
  matchType?: string;
  similarity?: number;
}

export interface LeftToolPanelProps {
  mindName: string;
  onOpenMindManager?: () => void;
  state: LeftToolPanelState;
  files?: ExplorerItem[];
  openTodoCount?: number;
  isRecording?: boolean;
  timeFormat?: TimeFormat;
  onChange: (next: LeftToolPanelState) => void;
  onOpenUri?: (uri: string, title?: string) => void;
  onDeleteFile?: (uri: string, title?: string) => void;
  onNewFolder?: (initialParentFolder?: string) => void;
  onDeleteFolder?: (folderPath: string) => void;
  onMoveFile?: (oldPath: string, newPath: string) => void;
  onRequestMoveOrRename?: (path: string, isDir: boolean) => void;
  onRequestRename?: (path: string, isDir: boolean) => void;
  onSearch?: (query: string) => Promise<LeftPanelSearchHit[]>;
  showLineNumbers?: boolean;
  onToggleLineNumbers?: (show: boolean) => void;
  onOpenPreferences?: () => void;
  onOpenMigrationWizard?: () => void;
  onOpenSyncSettings?: () => void;
  onNewNote?: (initialFolder?: string) => void;
  onNewEvent?: () => void;
  renderTodosPanel?: () => ReactNode;
  renderRecorderPanel?: () => ReactNode;
  renderAIPanel?: () => ReactNode;
  renderPluginsPanel?: () => ReactNode;
  pluginRailPanels?: RailPanelExtension[];
  onRefreshCalendar?: () => void;
  semanticIndexState?: "disabled" | "indexing" | "indexed";
  semanticIndexProgress?: { completed: number; total: number } | null;
  /** Local `YYYY-MM-DD` used by the calendar shortcut. Defaults to the current local date. */
  todayDate?: string;
}

interface TreeRow {
  item: ExplorerItem;
  depth: number;
}

function buildVisibleExplorerTree(files: ExplorerItem[], expandedFolders: string[]): TreeRow[] {
  const byPath = new Map<string, ExplorerItem>();
  for (const item of files) {
    const clean = item.path.replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
    if (!clean) continue;
    if (item.isProtectedEvents || clean === "events" || clean.startsWith("events/")) {
      continue;
    }
    byPath.set(clean, { ...item, path: clean });
    // Synthesize any missing parent folders so nested files always attach to a folder node.
    const parts = clean.split("/");
    for (let i = 1; i < parts.length; i += 1) {
      const parentPath = parts.slice(0, i).join("/");
      if (!byPath.has(parentPath)) {
        byPath.set(parentPath, {
          path: parentPath,
          name: parts[i - 1],
          isDir: true,
        });
      }
    }
  }

  const childrenByParent = new Map<string, ExplorerItem[]>();
  for (const item of byPath.values()) {
    const idx = item.path.lastIndexOf("/");
    const parent = idx === -1 ? "" : item.path.slice(0, idx);
    const list = childrenByParent.get(parent) ?? [];
    list.push(item);
    childrenByParent.set(parent, list);
  }

  for (const list of childrenByParent.values()) {
    list.sort((a, b) => {
      const aDir = Boolean(a.isDir);
      const bDir = Boolean(b.isDir);
      if (aDir !== bDir) return aDir ? -1 : 1;
      return a.name.localeCompare(b.name);
    });
  }

  const rows: TreeRow[] = [];
  const expandedSet = new Set(expandedFolders);
  const visit = (parent: string, depth: number) => {
    const list = childrenByParent.get(parent) ?? [];
    for (const item of list) {
      rows.push({ item, depth });
      if (item.isDir && expandedSet.has(item.path)) {
        visit(item.path, depth + 1);
      }
    }
  };
  visit("", 0);
  return rows;
}

function filterExplorerFiles(
  files: ExplorerItem[],
  query: string,
): { filtered: ExplorerItem[]; forcedExpanded: string[] } {
  const q = query.trim().toLowerCase();
  if (!q) {
    return { filtered: files, forcedExpanded: [] };
  }
  const matched: ExplorerItem[] = [];
  const forcedSet = new Set<string>();
  for (const item of files) {
    const clean = item.path.replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
    if (!clean || item.isProtectedEvents || clean === "events" || clean.startsWith("events/")) {
      continue;
    }
    if (item.name.toLowerCase().includes(q) || clean.toLowerCase().includes(q)) {
      matched.push({ ...item, path: clean });
      const parts = clean.split("/");
      for (let i = 1; i < parts.length; i += 1) {
        forcedSet.add(parts.slice(0, i).join("/"));
      }
      if (item.isDir) {
        forcedSet.add(clean);
      }
    }
  }
  return { filtered: matched, forcedExpanded: Array.from(forcedSet) };
}

/** Today's date in the user's local timezone as `YYYY-MM-DD`. */
function localIsoDate(now: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}

interface CalendarEventEntry {
  date: string;
  time: string;
  title: string;
  name: string;
  path: string;
}

const EVENT_PATH_RE = /^events\/(\d{4}-\d{2}-\d{2})T(\d{2})-(\d{2})(?:-(\d{2}))?(?:-[^/]+)?\.md$/i;
const MONTH_NAMES = [
  "January",
  "February",
  "March",
  "April",
  "May",
  "June",
  "July",
  "August",
  "September",
  "October",
  "November",
  "December",
] as const;
const WEEKDAY_LABELS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"] as const;

function parseEventFileMetadata(item: ExplorerItem): CalendarEventEntry | null {
  if (item.isDir) return null;
  const clean = item.path.replace(/\\/g, "/").replace(/^\/+/, "");
  const match = EVENT_PATH_RE.exec(clean);
  if (!match) return null;
  const [, date, hh, mm] = match;
  const fallbackTitle = item.name.replace(/\.md$/i, "");
  return {
    date,
    time: `${hh}:${mm}`,
    title: item.title?.trim() || fallbackTitle,
    name: clean.split("/").pop() || item.name,
    path: clean,
  };
}

function parseIsoDateParts(iso: string): { year: number; month: number; day: number } {
  const [y, m, d] = iso.split("-").map((n) => Number.parseInt(n, 10));
  if (!Number.isFinite(y) || !Number.isFinite(m) || !Number.isFinite(d)) {
    const now = new Date();
    return { year: now.getFullYear(), month: now.getMonth(), day: now.getDate() };
  }
  return { year: y, month: m - 1, day: d };
}

function buildCalendarMonthGrid(
  year: number,
  monthZeroBased: number,
): Array<{ date: string; day: number; inMonth: boolean }> {
  const firstOfMonth = new Date(year, monthZeroBased, 1);
  const startWeekday = firstOfMonth.getDay(); // 0 = Sun
  const gridStart = new Date(year, monthZeroBased, 1 - startWeekday);
  const cells: Array<{ date: string; day: number; inMonth: boolean }> = [];
  for (let i = 0; i < 42; i += 1) {
    const cellDate = new Date(gridStart.getFullYear(), gridStart.getMonth(), gridStart.getDate() + i);
    cells.push({
      date: localIsoDate(cellDate),
      day: cellDate.getDate(),
      inMonth: cellDate.getMonth() === monthZeroBased && cellDate.getFullYear() === year,
    });
  }
  return cells;
}

const MONTH_SHORT_NAMES = [
  "Jan",
  "Feb",
  "Mar",
  "Apr",
  "May",
  "Jun",
  "Jul",
  "Aug",
  "Sep",
  "Oct",
  "Nov",
  "Dec",
] as const;

interface ToolDefinition {
  id: ActivityToolId;
  label: string;
  icon: AppIconName;
}

const ACTIVITY_TOOLS: readonly ToolDefinition[] = [
  { id: "calendar", label: "Calendar", icon: "calendar" },
  { id: "explorer", label: "Explorer", icon: "explorer" },
  { id: "todos", label: "Todos", icon: "todos" },
  { id: "search", label: "Search", icon: "search" },
  { id: "history", label: "History", icon: "history" },
  { id: "recorder", label: "Recorder", icon: "recorder" },
  { id: "ai", label: "AI", icon: "ai" },
  { id: "settings", label: "Settings", icon: "settings" },
];

export function clampDrawerWidth(width: number): number {
  if (!Number.isFinite(width) || width <= 0) {
    return DEFAULT_DRAWER_WIDTH;
  }
  if (width < MIN_DRAWER_WIDTH) {
    return MIN_DRAWER_WIDTH;
  }
  if (width > MAX_DRAWER_WIDTH) {
    return MAX_DRAWER_WIDTH;
  }
  return Math.round(width);
}

export function LeftToolPanel({
  mindName,
  onOpenMindManager,
  state,
  files = [],
  openTodoCount = 0,
  isRecording = false,
  timeFormat,
  onChange,
  onOpenUri,
  onDeleteFile,
  onNewFolder,
  onDeleteFolder,
  onMoveFile,
  onRequestMoveOrRename,
  onRequestRename,
  onSearch,
  showLineNumbers = false,
  onToggleLineNumbers,
  onOpenPreferences,
  onOpenMigrationWizard,
  onOpenSyncSettings,
  onNewNote,
  onNewEvent,
  renderTodosPanel,
  renderRecorderPanel,
  renderAIPanel,
  renderPluginsPanel,
  pluginRailPanels = [],
  onRefreshCalendar,
  semanticIndexState,
  semanticIndexProgress,
  todayDate,
}: LeftToolPanelProps) {
  const effectiveWidth = clampDrawerWidth(state.drawerWidth);
  const [searchQuery, setSearchQuery] = useState("");
  const [searchHits, setSearchHits] = useState<LeftPanelSearchHit[]>([]);
  const [isSearching, setIsSearching] = useState(false);
  const [hasSearched, setHasSearched] = useState(false);
  const searchSeqRef = useRef(0);
  const searchDebounceRef = useRef<number | null>(null);
  const [explorerFilter, setExplorerFilter] = useState("");
  const [draggedExplorerItem, setDraggedExplorerItem] = useState<{ path: string; isDir: boolean } | null>(null);
  const [dropTargetFolder, setDropTargetFolder] = useState<string | null>(null);
  const [itemContextMenu, setItemContextMenu] = useState<{
    path: string;
    title: string;
    openTitle: string;
    isDir?: boolean;
    x: number;
    y: number;
  } | null>(null);

  useEffect(() => {
    if (!itemContextMenu) return;
    const closeMenu = () => setItemContextMenu(null);
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === "Escape") closeMenu();
    };
    window.addEventListener("click", closeMenu);
    window.addEventListener("keydown", onKeyDown);
    return () => {
      window.removeEventListener("click", closeMenu);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [itemContextMenu]);
  const resolvedToday = todayDate ?? localIsoDate(new Date());
  const [selectedDate, setSelectedDate] = useState<string>(resolvedToday);
  const [viewMonth, setViewMonth] = useState<{ year: number; month: number }>(() => {
    const parts = parseIsoDateParts(resolvedToday);
    return { year: parts.year, month: parts.month };
  });

  useEffect(() => {
    if (!todayDate) return;
    setSelectedDate(todayDate);
    const parts = parseIsoDateParts(todayDate);
    setViewMonth({ year: parts.year, month: parts.month });
  }, [todayDate]);

  const eventsByDate = new Map<string, CalendarEventEntry[]>();
  for (const item of files) {
    const parsed = parseEventFileMetadata(item);
    if (!parsed) continue;
    const list = eventsByDate.get(parsed.date) ?? [];
    list.push(parsed);
    eventsByDate.set(parsed.date, list);
  }
  for (const list of eventsByDate.values()) {
    list.sort((a, b) => a.time.localeCompare(b.time) || a.path.localeCompare(b.path));
  }
  const selectedDayEvents = eventsByDate.get(selectedDate) ?? [];
  const calendarCells = buildCalendarMonthGrid(viewMonth.year, viewMonth.month);
  const baseYear = parseIsoDateParts(resolvedToday).year;
  let minYear = Math.min(baseYear - 15, viewMonth.year);
  let maxYear = Math.max(baseYear + 5, viewMonth.year);
  for (const dateKey of eventsByDate.keys()) {
    const yr = Number(dateKey.slice(0, 4));
    if (Number.isFinite(yr)) {
      if (yr < minYear) minYear = yr;
      if (yr > maxYear) maxYear = yr;
    }
  }
  const calendarYears: number[] = [];
  for (let y = minYear; y <= maxYear; y++) {
    calendarYears.push(y);
  }

  const runSearch = useCallback(
    async (rawQuery: string) => {
      const trimmed = rawQuery.trim();
      const seq = ++searchSeqRef.current;
      if (!trimmed || !onSearch) {
        setSearchHits([]);
        setIsSearching(false);
        setHasSearched(false);
        return;
      }
      setIsSearching(true);
      try {
        const hits = await onSearch(trimmed);
        if (searchSeqRef.current === seq) {
          setSearchHits(hits);
          setHasSearched(true);
        }
      } finally {
        if (searchSeqRef.current === seq) {
          setIsSearching(false);
        }
      }
    },
    [onSearch],
  );

  useEffect(() => {
    if (searchDebounceRef.current !== null) {
      window.clearTimeout(searchDebounceRef.current);
      searchDebounceRef.current = null;
    }
    if (state.activeTool !== "search" || !onSearch) {
      return;
    }
    if (!searchQuery.trim()) {
      searchSeqRef.current++;
      setSearchHits([]);
      setIsSearching(false);
      setHasSearched(false);
      return;
    }
    searchDebounceRef.current = window.setTimeout(() => {
      searchDebounceRef.current = null;
      void runSearch(searchQuery);
    }, 300);
    return () => {
      if (searchDebounceRef.current !== null) {
        window.clearTimeout(searchDebounceRef.current);
        searchDebounceRef.current = null;
      }
    };
  }, [onSearch, runSearch, searchQuery, state.activeTool]);

  const handleSearchSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (searchDebounceRef.current !== null) {
      window.clearTimeout(searchDebounceRef.current);
      searchDebounceRef.current = null;
    }
    await runSearch(searchQuery);
  };

  const handleToolClick = (toolId: ActivityToolId) => {
    if (toolId === "settings" && onOpenPreferences) {
      onOpenPreferences();
      return;
    }
    if (state.activeTool === toolId) {
      const nextExpanded = !state.expanded;
      if (toolId === "calendar" && nextExpanded) {
        onRefreshCalendar?.();
      }
      onChange({
        ...state,
        drawerWidth: effectiveWidth,
        expanded: nextExpanded,
      });
      return;
    }
    if (toolId === "calendar") {
      onRefreshCalendar?.();
    }
    onChange({
      ...state,
      drawerWidth: effectiveWidth,
      activeTool: toolId,
      expanded: true,
    });
  };

  const toggleFolder = (folderPath: string) => {
    const isExpanded = state.expandedFolders.includes(folderPath);
    const nextFolders = isExpanded
      ? state.expandedFolders.filter((f) => f !== folderPath)
      : [...state.expandedFolders, folderPath];
    onChange({
      ...state,
      expandedFolders: nextFolders,
    });
  };

  // Removes an in-progress drag's window listeners; also run on unmount.
  const stopDragRef = useRef<(() => void) | null>(null);
  useEffect(() => () => stopDragRef.current?.(), []);

  const handleResizeStart = (ev: ReactMouseEvent<HTMLDivElement>) => {
    ev.preventDefault();
    const startX = ev.clientX;
    const startWidth = effectiveWidth;

    const onMove = (moveEv: MouseEvent) => {
      const delta = moveEv.clientX - startX;
      onChange({
        ...state,
        drawerWidth: clampDrawerWidth(startWidth + delta),
      });
    };
    const stop = () => {
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", stop);
      stopDragRef.current = null;
    };
    stopDragRef.current?.();
    stopDragRef.current = stop;
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", stop);
  };

  return (
    <div style={{ display: "flex", height: "100%", flexShrink: 0 }}>
      <nav
        aria-label="Activity Rail"
        style={{
          width: "44px",
          background: "var(--bd-bg-rail, #111317)",
          borderRight: "1px solid var(--bd-border, #282c34)",
          display: "flex",
          flexDirection: "column",
          alignItems: "center",
          padding: "10px 0",
          gap: "10px",
          flexShrink: 0,
        }}
      >
        {(onNewNote || onNewEvent) && (
          <>
            {onNewEvent && (
              <button
                type="button"
                aria-label="New Event"
                title="New Event"
                onClick={onNewEvent}
                style={{
                  width: "100%",
                  height: "34px",
                  background: "transparent",
                  border: "none",
                  borderLeft: "2px solid transparent",
                  color: "var(--bd-text-muted, #9da5b4)",
                  cursor: "pointer",
                  fontSize: "16px",
                }}
              >
                <span>
                  <ThemeIcon name="calendarPlus" size={17} />
                </span>
              </button>
            )}
            {onNewNote && (
              <button
                type="button"
                aria-label="New Note"
                title="New Note"
                onClick={() => onNewNote()}
                style={{
                  width: "100%",
                  height: "34px",
                  background: "transparent",
                  border: "none",
                  borderLeft: "2px solid transparent",
                  color: "var(--bd-text-muted, #9da5b4)",
                  cursor: "pointer",
                  fontSize: "16px",
                }}
              >
                <span>
                  <ThemeIcon name="filePlus" size={17} />
                </span>
              </button>
            )}
            <div
              data-testid="rail-actions-spacer"
              style={{
                width: "22px",
                height: "1px",
                background: "var(--bd-border, #282c34)",
                margin: "2px 0",
              }}
            />
          </>
        )}
        {ACTIVITY_TOOLS.map((tool) => {
          const isActive = state.activeTool === tool.id && state.expanded;
          const isBottomSettings = tool.id === "settings";
          return (
            <button
              key={tool.id}
              type="button"
              aria-label={tool.label}
              aria-pressed={isActive}
              title={tool.label}
              onClick={() => handleToolClick(tool.id)}
              style={{
                width: "100%",
                height: "34px",
                marginTop: isBottomSettings ? "auto" : undefined,
                background: "transparent",
                border: "none",
                borderLeft: isActive ? "2px solid var(--bd-link-color, #61afef)" : "2px solid transparent",
                color:
                  tool.id === "recorder" && isRecording
                    ? "var(--bd-danger-text, #e06c75)"
                    : isActive
                      ? "var(--bd-text-strong, #ffffff)"
                      : "var(--bd-text-muted, #9da5b4)",
                cursor: "pointer",
                fontSize: "16px",
              }}
            >
              <span>
                <ThemeIcon name={tool.icon} size={17} />
              </span>
            </button>
          );
        })}
        {pluginRailPanels.map((panel) => {
          const toolId: ActivityToolId = `plugin:${panel.id}`;
          const isActive = state.activeTool === toolId && state.expanded;
          return (
            <button
              key={toolId}
              type="button"
              aria-label={panel.label}
              aria-pressed={isActive}
              title={panel.label}
              onClick={() => handleToolClick(toolId)}
              style={{
                width: "100%",
                height: "34px",
                background: "transparent",
                border: "none",
                borderLeft: isActive ? "2px solid var(--bd-link-color, #61afef)" : "2px solid transparent",
                color: isActive ? "var(--bd-text-strong, #ffffff)" : "var(--bd-text-muted, #9da5b4)",
                cursor: "pointer",
                fontSize: "14px",
              }}
            >
              <span>
                <ThemeIcon name={(panel.iconName as AppIconName) ?? "ai"} size={17} />
              </span>
            </button>
          );
        })}
      </nav>

      {state.expanded && (
        <aside
          data-testid="left-tool-drawer"
          aria-label={`${state.activeTool} panel`}
          style={{
            width: `${effectiveWidth}px`,
            background: "var(--bd-bg-surface, #1e2127)",
            borderRight: "1px solid var(--bd-border, #282c34)",
            color: "var(--bd-text, #dcdfe4)",
            display: "flex",
            position: "relative",
            flexDirection: "column",
            padding: "10px 0 0 10px",
            fontSize: "var(--bd-font-size-system, 12px)",
            overflow: "hidden",
            minHeight: 0,
          }}
        >
          <div
            style={{
              flexShrink: 0,
              fontSize: "11px",
              textTransform: "uppercase",
              color: "var(--bd-text-faint, #7f848e)",
              fontWeight: 600,
              marginBottom: "8px",
              paddingRight: "10px",
              display: "flex",
              justifyContent: "space-between",
              alignItems: "center",
              gap: "6px",
            }}
          >
            <span style={{ display: "inline-flex", alignItems: "center", gap: "4px", minWidth: 0 }}>
              {onOpenMindManager ? (
                <button
                  type="button"
                  onClick={onOpenMindManager}
                  title="Switch or create Mind"
                  style={{
                    background: "transparent",
                    border: "none",
                    padding: 0,
                    color: "inherit",
                    font: "inherit",
                    textTransform: "inherit",
                    cursor: "pointer",
                  }}
                >
                  {mindName}
                </button>
              ) : (
                <span>{mindName}</span>
              )}
              <span>— {state.activeTool}</span>
            </span>
            {state.activeTool === "todos" && <span>{openTodoCount} open</span>}
          </div>

          {state.activeTool === "explorer" && (() => {
            const { filtered, forcedExpanded } = filterExplorerFiles(files, explorerFilter);
            const effectiveExpanded =
              forcedExpanded.length > 0
                ? Array.from(new Set([...state.expandedFolders, ...forcedExpanded]))
                : state.expandedFolders;
            const visibleRows = buildVisibleExplorerTree(filtered, effectiveExpanded);

            const handleDropIntoFolder = (targetDir: string) => {
              const dragged = draggedExplorerItem;
              setDraggedExplorerItem(null);
              setDropTargetFolder(null);
              if (!dragged || !onMoveFile) return;
              const cleanSrc = dragged.path.replace(/\/+$/, "");
              const base = cleanSrc.split("/").pop() ?? cleanSrc;
              const destBase = targetDir ? `${targetDir}/${base}` : base;
              if (destBase === cleanSrc) return;
              if (dragged.isDir && (targetDir === cleanSrc || targetDir.startsWith(`${cleanSrc}/`))) {
                return;
              }
              onMoveFile(
                dragged.isDir ? `${cleanSrc}/` : cleanSrc,
                dragged.isDir ? `${destBase}/` : destBase,
              );
            };

            return (
              <div
                onDragOver={(ev) => {
                  if (!draggedExplorerItem || !onMoveFile) return;
                  ev.preventDefault();
                  setDropTargetFolder("");
                }}
                onDrop={(ev) => {
                  if (!draggedExplorerItem || !onMoveFile) return;
                  ev.preventDefault();
                  handleDropIntoFolder("");
                }}
                style={{
                  display: "flex",
                  flexDirection: "column",
                  gap: "6px",
                  flex: 1,
                  minHeight: 0,
                  overflow: "hidden",
                  outline: dropTargetFolder === "" ? "1px dashed var(--bd-link-color, #61afef)" : "none",
                }}
              >
                <div style={{ display: "flex", alignItems: "center", gap: "4px", flexShrink: 0, paddingRight: "10px" }}>
                  <div style={{ position: "relative", flex: 1, minWidth: 0 }}>
                    <input
                      type="search"
                      aria-label="Filter files"
                      placeholder="Filter files..."
                      value={explorerFilter}
                      onChange={(e) => setExplorerFilter(e.target.value)}
                      style={{
                        width: "100%",
                        boxSizing: "border-box",
                        background: "var(--bd-bg-app, #111317)",
                        color: "var(--bd-text, #dcdfe4)",
                        border: "1px solid var(--bd-border-strong, #3e4451)",
                        borderRadius: "4px",
                        padding: explorerFilter ? "4px 22px 4px 7px" : "4px 7px",
                        fontSize: "12px",
                      }}
                    />
                    {explorerFilter && (
                      <button
                        type="button"
                        aria-label="Clear file filter"
                        title="Clear file filter"
                        onClick={() => setExplorerFilter("")}
                        style={{
                          position: "absolute",
                          right: "4px",
                          top: "50%",
                          transform: "translateY(-50%)",
                          background: "transparent",
                          border: "none",
                          color: "var(--bd-text-muted, #9da5b4)",
                          cursor: "pointer",
                          padding: "1px 3px",
                          display: "inline-flex",
                          alignItems: "center",
                        }}
                      >
                        <ThemeIcon name="close" size={12} />
                      </button>
                    )}
                  </div>
                  {onNewFolder && (
                    <button
                      type="button"
                      aria-label="New Folder"
                      title="New Folder"
                      onClick={() => onNewFolder("")}
                      style={{
                        background: "var(--bd-bg-control, #2c313c)",
                        color: "var(--bd-text, #dcdfe4)",
                        border: "1px solid var(--bd-border-strong, #3e4451)",
                        borderRadius: "4px",
                        padding: "4px 6px",
                        cursor: "pointer",
                        fontSize: "11px",
                        flexShrink: 0,
                      }}
                    >
                      + Folder
                    </button>
                  )}
                </div>

                {visibleRows.length === 0 && explorerFilter.trim() ? (
                  <div style={{ color: "var(--bd-text-faint, #7f848e)", fontSize: "12px", padding: "6px 4px" }}>
                    No matching files.
                  </div>
                ) : (
                  <ul style={{ listStyle: "none", padding: "0 16px 10px 0", margin: 0, flex: 1, minHeight: 0, overflowY: "auto" }}>
                  {visibleRows.map(({ item, depth }) => {
                    const indentPx = 6 + depth * 14;
                    if (item.isProtectedEvents) {
                      const isOpen = effectiveExpanded.includes(item.path);
                      return (
                        <li key={item.path} title="Protected Lockbox Directory">
                          <button
                            type="button"
                            onClick={() => toggleFolder(item.path)}
                            style={{
                              width: "100%",
                              textAlign: "left",
                              background: "transparent",
                              border: "none",
                              color: "var(--bd-text-faint, #7f848e)",
                              padding: `4px 6px 4px ${indentPx}px`,
                              cursor: "pointer",
                            }}
                          >
                            <span
                              aria-hidden="true"
                              style={{ display: "inline-flex", alignItems: "center", gap: "4px", marginRight: "5px" }}
                            >
                              <ThemeIcon name={isOpen ? "chevronDown" : "chevronRight"} size={12} />
                              <ThemeIcon name="folderLocked" size={13} />
                            </span>
                            <span>{item.name}</span>
                          </button>
                        </li>
                      );
                    }
                    if (item.isDir) {
                      const isOpen = effectiveExpanded.includes(item.path);
                      const isDropOver = dropTargetFolder === item.path;
                      return (
                        <li key={item.path}>
                          <button
                            type="button"
                            draggable={Boolean(onMoveFile)}
                            onDragStart={(ev) => {
                              ev.stopPropagation();
                              setDraggedExplorerItem({ path: item.path, isDir: true });
                            }}
                            onDragEnd={() => {
                              setDraggedExplorerItem(null);
                              setDropTargetFolder(null);
                            }}
                            onDragOver={(ev) => {
                              if (!draggedExplorerItem || !onMoveFile) return;
                              ev.preventDefault();
                              ev.stopPropagation();
                              setDropTargetFolder(item.path);
                            }}
                            onDragLeave={(ev) => {
                              ev.stopPropagation();
                              setDropTargetFolder((prev) => (prev === item.path ? null : prev));
                            }}
                            onDrop={(ev) => {
                              if (!draggedExplorerItem || !onMoveFile) return;
                              ev.preventDefault();
                              ev.stopPropagation();
                              handleDropIntoFolder(item.path);
                            }}
                            onClick={() => toggleFolder(item.path)}
                            onContextMenu={(ev) => {
                              ev.preventDefault();
                              ev.stopPropagation();
                              setItemContextMenu({
                                path: item.path,
                                title: item.name,
                                openTitle: item.name,
                                isDir: true,
                                x: ev.clientX,
                                y: ev.clientY,
                              });
                            }}
                            style={{
                              width: "100%",
                              textAlign: "left",
                              background: isDropOver ? "rgba(97, 175, 239, 0.18)" : "transparent",
                              border: isDropOver ? "1px dashed var(--bd-link-color, #61afef)" : "none",
                              borderRadius: "4px",
                              color: "var(--bd-text-muted, #abb2bf)",
                              padding: `4px 6px 4px ${indentPx}px`,
                              cursor: "pointer",
                            }}
                          >
                            <span
                              aria-hidden="true"
                              style={{ display: "inline-flex", alignItems: "center", gap: "4px", marginRight: "5px" }}
                            >
                              <ThemeIcon name={isOpen ? "chevronDown" : "chevronRight"} size={12} />
                              <ThemeIcon name={isOpen ? "folderOpen" : "folderClosed"} size={13} />
                            </span>
                            <span>{item.name}</span>
                          </button>
                        </li>
                      );
                    }
                    return (
                      <li key={item.path}>
                        <button
                          type="button"
                          draggable={Boolean(onMoveFile)}
                          onDragStart={(ev) => {
                            ev.stopPropagation();
                            setDraggedExplorerItem({ path: item.path, isDir: false });
                          }}
                          onDragEnd={() => {
                            setDraggedExplorerItem(null);
                            setDropTargetFolder(null);
                          }}
                          onClick={() => onOpenUri?.(item.path, item.name)}
                          onContextMenu={(ev) => {
                            ev.preventDefault();
                            ev.stopPropagation();
                            setItemContextMenu({
                              path: item.path,
                              title: item.name,
                              openTitle: item.name,
                              isDir: false,
                              x: ev.clientX,
                              y: ev.clientY,
                            });
                          }}
                          style={{
                            width: "100%",
                            textAlign: "left",
                            background: "transparent",
                            border: "none",
                            color: "var(--bd-text, #dcdfe4)",
                            padding: `4px 8px 4px ${indentPx}px`,
                            borderRadius: "4px",
                            cursor: "pointer",
                          }}
                        >
                          <span
                            aria-hidden="true"
                            style={{ display: "inline-flex", alignItems: "center", marginRight: "6px" }}
                          >
                            <ThemeIcon name="fileNote" size={13} />
                          </span>
                          <span>{item.name}</span>
                        </button>
                      </li>
                    );
                  })}
                  </ul>
                )}
              </div>
            );
          })()}

          {state.activeTool !== "explorer" && (
            <div
              style={{
                flex: 1,
                minHeight: 0,
                overflowY:
                  state.activeTool === "todos" || state.activeTool === "calendar" ? "hidden" : "auto",
                paddingRight:
                  state.activeTool === "todos" || state.activeTool === "calendar" ? 0 : "16px",
                paddingBottom:
                  state.activeTool === "todos" || state.activeTool === "calendar" ? 0 : "10px",
                display: "flex",
                flexDirection: "column",
              }}
            >
          {state.activeTool === "calendar" && (
            <div
              style={{
                display: "flex",
                flexDirection: "column",
                gap: "10px",
                flex: 1,
                minHeight: 0,
                overflow: "hidden",
              }}
            >
              <div
                style={{
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "space-between",
                  gap: "4px",
                  paddingRight: "10px",
                }}
              >
                <button
                  type="button"
                  aria-label="Previous month"
                  onClick={() =>
                    setViewMonth((prev) =>
                      prev.month === 0 ? { year: prev.year - 1, month: 11 } : { year: prev.year, month: prev.month - 1 },
                    )
                  }
                  style={{
                    background: "transparent",
                    color: "var(--bd-text-muted, #9da5b4)",
                    border: "1px solid var(--bd-border, #282c34)",
                    borderRadius: "4px",
                    padding: "2px 7px",
                    cursor: "pointer",
                    fontSize: "inherit",
                  }}
                >
                  ‹
                </button>
                <div style={{ display: "flex", alignItems: "center", gap: "4px", minWidth: 0 }}>
                  <select
                    aria-label="Select month"
                    className="bd-select"
                    value={viewMonth.month}
                    onChange={(e) =>
                      setViewMonth((prev) => ({ ...prev, month: Number(e.target.value) }))
                    }
                    style={{ fontSize: "0.85em", fontWeight: 600, padding: "2px 4px" }}
                  >
                    {MONTH_SHORT_NAMES.map((label, idx) => (
                      <option key={label} value={idx} title={MONTH_NAMES[idx]}>
                        {label}
                      </option>
                    ))}
                  </select>
                  <select
                    aria-label="Select year"
                    className="bd-select"
                    value={viewMonth.year}
                    onChange={(e) =>
                      setViewMonth((prev) => ({ ...prev, year: Number(e.target.value) }))
                    }
                    style={{ fontSize: "0.85em", fontWeight: 600, padding: "2px 4px" }}
                  >
                    {calendarYears.map((yr) => (
                      <option key={yr} value={yr}>
                        {yr}
                      </option>
                    ))}
                  </select>
                </div>
                <div style={{ display: "flex", alignItems: "center", gap: "4px" }}>
                  <button
                    type="button"
                    aria-label="Jump to today"
                    onClick={() => {
                      const today = todayDate ?? localIsoDate(new Date());
                      setSelectedDate(today);
                      const parts = parseIsoDateParts(today);
                      setViewMonth({ year: parts.year, month: parts.month });
                    }}
                    style={{
                      background: "transparent",
                      color: "var(--bd-link-color, #61afef)",
                      border: "1px solid var(--bd-border, #282c34)",
                      borderRadius: "4px",
                      padding: "2px 6px",
                      cursor: "pointer",
                      fontSize: "0.85em",
                    }}
                  >
                    Today
                  </button>
                  <button
                    type="button"
                    aria-label="Next month"
                    onClick={() =>
                      setViewMonth((prev) =>
                        prev.month === 11 ? { year: prev.year + 1, month: 0 } : { year: prev.year, month: prev.month + 1 },
                      )
                    }
                    style={{
                      background: "transparent",
                      color: "var(--bd-text-muted, #9da5b4)",
                      border: "1px solid var(--bd-border, #282c34)",
                      borderRadius: "4px",
                      padding: "2px 7px",
                      cursor: "pointer",
                      fontSize: "inherit",
                    }}
                  >
                    ›
                  </button>
                </div>
              </div>

              <div
                style={{
                  display: "grid",
                  gridTemplateColumns: "repeat(7, minmax(0, 1fr))",
                  gap: "2px",
                  textAlign: "center",
                  paddingRight: "10px",
                }}
              >
                {WEEKDAY_LABELS.map((wd) => (
                  <div
                    key={wd}
                    style={{
                      fontSize: "0.78em",
                      color: "var(--bd-text-muted, #7f848e)",
                      padding: "2px 0",
                      fontWeight: 600,
                    }}
                  >
                    {wd}
                  </div>
                ))}
                {calendarCells.map((cell) => {
                  const isSelected = cell.date === selectedDate;
                  const isToday = cell.date === resolvedToday;
                  const dayEventCount = eventsByDate.get(cell.date)?.length ?? 0;
                  const dotCount =
                    dayEventCount === 0 ? 0 : dayEventCount <= 2 ? 1 : dayEventCount <= 5 ? 2 : 3;
                  return (
                    <button
                      key={cell.date}
                      type="button"
                      data-testid={`calendar-day-${cell.date}`}
                      aria-pressed={isSelected}
                      title={dayEventCount > 0 ? `${dayEventCount} event${dayEventCount === 1 ? "" : "s"}` : undefined}
                      onClick={() => {
                        setSelectedDate(cell.date);
                        if (!cell.inMonth) {
                          const parts = parseIsoDateParts(cell.date);
                          setViewMonth({ year: parts.year, month: parts.month });
                        }
                      }}
                      style={{
                        display: "flex",
                        flexDirection: "column",
                        alignItems: "center",
                        justifyContent: "center",
                        padding: "4px 0",
                        minHeight: "28px",
                        borderRadius: "4px",
                        cursor: "pointer",
                        background: isSelected ? "var(--bd-bg-active, #2c313c)" : "transparent",
                        color: isSelected
                          ? "var(--bd-link-color, #61afef)"
                          : cell.inMonth
                            ? "var(--bd-text, #d7dae0)"
                            : "var(--bd-text-muted, #7f848e)",
                        opacity: cell.inMonth ? 1 : 0.55,
                        border: isToday
                          ? "1px solid var(--bd-link-color, #61afef)"
                          : "1px solid transparent",
                        fontWeight: isSelected || isToday ? 700 : 600,
                        fontSize: "1em",
                      }}
                    >
                      <span>{cell.day}</span>
                      {dotCount > 0 ? (
                        <span
                          data-testid={`calendar-dot-${cell.date}`}
                          style={{
                            display: "flex",
                            justifyContent: "center",
                            alignItems: "center",
                            gap: "2px",
                            height: "6px",
                            marginTop: "2px",
                          }}
                        >
                          {Array.from({ length: dotCount }, (_, dotIdx) => (
                            <span
                              key={dotIdx}
                              data-testid={`calendar-dot-item-${cell.date}`}
                              style={{
                                width: "3.5px",
                                height: "3.5px",
                                borderRadius: "50%",
                                background: "var(--bd-link-color, #61afef)",
                              }}
                            />
                          ))}
                        </span>
                      ) : (
                        <span style={{ height: "6px", marginTop: "2px" }} />
                      )}
                    </button>
                  );
                })}
              </div>

              <div
                style={{
                  borderTop: "1px solid var(--bd-border, #282c34)",
                  paddingTop: "8px",
                  display: "flex",
                  flexDirection: "column",
                  gap: "6px",
                  flex: 1,
                  minHeight: 0,
                  overflow: "hidden",
                }}
              >
                <div
                  style={{
                    fontSize: "0.85em",
                    fontWeight: 600,
                    color: "var(--bd-text-muted, #9da5b4)",
                    flexShrink: 0,
                  }}
                >
                  {selectedDayEvents.length > 0 ? `Events · ${selectedDate}` : `No events · ${selectedDate}`}
                </div>
                <button
                  type="button"
                  onClick={() => {
                    onOpenUri?.(`daily://${selectedDate}`, selectedDate);
                  }}
                  style={{
                    flexShrink: 0,
                    marginRight: "16px",
                    background: "var(--bd-bg-active, #2c313c)",
                    color: "var(--bd-link-color, #61afef)",
                    border: "1px solid var(--bd-border, #282c34)",
                    padding: "6px 10px",
                    borderRadius: "4px",
                    cursor: "pointer",
                    fontSize: "inherit",
                  }}
                >
                  Open Daily Note ({selectedDate})
                </button>
                <div
                  style={{
                    flex: 1,
                    minHeight: 0,
                    overflowY: "auto",
                    paddingRight: "16px",
                    paddingBottom: "10px",
                    display: "flex",
                    flexDirection: "column",
                    gap: "6px",
                  }}
                >
                {selectedDayEvents.map((ev) => (
                  <button
                    key={ev.path}
                    type="button"
                    data-testid="calendar-event-item"
                    onClick={() => onOpenUri?.(ev.path, ev.name)}
                    onContextMenu={(e) => {
                      e.preventDefault();
                      e.stopPropagation();
                      setItemContextMenu({
                        path: ev.path,
                        title: ev.title,
                        openTitle: ev.name,
                        x: e.clientX,
                        y: e.clientY,
                      });
                    }}
                    style={{
                      display: "flex",
                      alignItems: "baseline",
                      gap: "8px",
                      width: "100%",
                      textAlign: "left",
                      background: "var(--bd-bg-hover, #252932)",
                      color: "var(--bd-text, #d7dae0)",
                      border: "1px solid var(--bd-border, #282c34)",
                      borderRadius: "4px",
                      padding: "6px 8px",
                      cursor: "pointer",
                      fontSize: "inherit",
                    }}
                  >
                    <span
                      style={{
                        color: "var(--bd-link-color, #61afef)",
                        fontVariantNumeric: "tabular-nums",
                        fontSize: "0.85em",
                        flexShrink: 0,
                      }}
                    >
                      {formatTimePart(ev.time, timeFormat)}
                    </span>
                    <span
                      style={{
                        overflow: "hidden",
                        textOverflow: "ellipsis",
                        whiteSpace: "nowrap",
                      }}
                    >
                      {ev.title}
                    </span>
                  </button>
                ))}
                </div>
              </div>
            </div>
          )}

          {state.activeTool === "todos" && (renderTodosPanel ? renderTodosPanel() : null)}

          {state.activeTool === "search" && (
            <div>
              <form onSubmit={handleSearchSubmit} style={{ display: "flex", gap: "4px", marginBottom: "8px" }}>
                <input
                  aria-label="Search notes"
                  type="text"
                  placeholder="Search notes..."
                  value={searchQuery}
                  onChange={(e) => setSearchQuery(e.target.value)}
                  style={{
                    flex: 1,
                    minWidth: 0,
                    background: "var(--bd-bg-app, #181a1f)",
                    color: "var(--bd-text, #dcdfe4)",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    borderRadius: "4px",
                    padding: "4px 6px",
                    fontSize: "12px",
                  }}
                />
              </form>
              {semanticIndexState === "indexing" && (
                <div
                  data-testid="search-semantic-indexing"
                  style={{
                    fontSize: "11px",
                    color: "var(--bd-warning-text, #e5c07b)",
                    background: "var(--bd-warning-bg, #2c251d)",
                    border: "1px solid var(--bd-warning-border, #5c4729)",
                    borderRadius: "4px",
                    padding: "6px 8px",
                    marginBottom: "8px",
                    display: "flex",
                    flexDirection: "column",
                    gap: "5px",
                  }}
                >
                  <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: "6px" }}>
                    <span style={{ display: "inline-flex", alignItems: "center", gap: "5px" }}>
                      <ThemeIcon name="search" size={12} />
                      <span>
                        {semanticIndexProgress && semanticIndexProgress.total > 0
                          ? `Indexing semantic search... (${semanticIndexProgress.completed} / ${semanticIndexProgress.total})`
                          : "Indexing semantic search..."}
                      </span>
                    </span>
                    {semanticIndexProgress && semanticIndexProgress.total > 0 ? (
                      <span style={{ fontVariantNumeric: "tabular-nums", fontWeight: 600 }}>
                        {Math.min(
                          100,
                          Math.floor((semanticIndexProgress.completed / semanticIndexProgress.total) * 100),
                        )}
                        %
                      </span>
                    ) : null}
                  </div>
                  {semanticIndexProgress && semanticIndexProgress.total > 0 ? (
                    <div
                      role="progressbar"
                      aria-label="Semantic indexing progress"
                      aria-valuemin={0}
                      aria-valuemax={semanticIndexProgress.total}
                      aria-valuenow={semanticIndexProgress.completed}
                      style={{
                        width: "100%",
                        height: "5px",
                        borderRadius: "999px",
                        background: "var(--bd-bg-control, #2c313c)",
                        overflow: "hidden",
                      }}
                    >
                      <div
                        style={{
                          width: `${Math.min(
                            100,
                            Math.floor((semanticIndexProgress.completed / semanticIndexProgress.total) * 100),
                          )}%`,
                          height: "100%",
                          background: "var(--bd-warning-text, #e5c07b)",
                          transition: "width 150ms ease",
                        }}
                      />
                    </div>
                  ) : null}
                </div>
              )}
              {isSearching && (
                <div style={{ fontSize: "11px", color: "var(--bd-text-muted, #7f848e)", padding: "4px 2px" }}>
                  Searching...
                </div>
              )}
              {!isSearching && hasSearched && searchHits.length === 0 && (
                <div style={{ fontSize: "11px", color: "var(--bd-text-muted, #7f848e)", padding: "4px 2px" }}>
                  No results found.
                </div>
              )}
              <ul style={{ listStyle: "none", padding: 0, margin: 0 }}>
                {searchHits.map((hit) => {
                  const normalizedPath = hit.path.replace(/\\/g, "/").replace(/^(?:\.\/|\/)+/, "");
                  const isEventHit = normalizedPath.startsWith("events/");
                  const displayLabel = isEventHit
                    ? formatFileDisplayName(normalizedPath, {
                        title: hit.title,
                        includeSubject: true,
                        timeFormat,
                      })
                    : hit.path;
                  const openTitle = isEventHit
                    ? formatFileDisplayName(normalizedPath, { timeFormat })
                    : hit.title;
                  return (
                  <li key={`${hit.path}:${hit.lineNumber}`} style={{ marginBottom: "4px" }}>
                    <button
                      type="button"
                      onClick={() => onOpenUri?.(normalizedPath, openTitle)}
                      style={{
                        width: "100%",
                        textAlign: "left",
                        background: "transparent",
                        border: "none",
                        color: "var(--bd-text, #dcdfe4)",
                        padding: "4px 6px",
                        cursor: "pointer",
                      }}
                    >
                      <div style={{ fontWeight: 600 }}>{displayLabel}</div>
                      {(hit.matchType || typeof hit.similarity === "number") && (
                        <div style={{ fontSize: "10px", color: "var(--bd-link-color, #61afef)", marginTop: "2px" }}>
                          {hit.matchType === "hybrid"
                            ? `Keyword + Semantic${typeof hit.similarity === "number" && hit.similarity > 0 ? ` (${Math.round(hit.similarity * 100)}%)` : ""}`
                            : hit.matchType === "semantic"
                              ? `Semantic match${typeof hit.similarity === "number" && hit.similarity > 0 ? ` (${Math.round(hit.similarity * 100)}%)` : ""}`
                              : "Keyword match"}
                        </div>
                      )}
                      <div style={{ fontSize: "11px", color: "var(--bd-text-muted, #7f848e)" }}>
                        {hit.snippet.replaceAll("<mark>", "").replaceAll("</mark>", "")}
                      </div>
                    </button>
                  </li>
                  );
                })}
              </ul>
            </div>
          )}

          {state.activeTool === "settings" && (
            <div style={{ display: "flex", flexDirection: "column", gap: "10px", color: "var(--bd-text, #dcdfe4)" }}>
              {onOpenPreferences && (
                <button
                  type="button"
                  onClick={onOpenPreferences}
                  style={{
                    background: "var(--bd-bg-control, #2c313c)",
                    color: "var(--bd-text, #dcdfe4)",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    padding: "6px 10px",
                    borderRadius: "4px",
                    cursor: "pointer",
                    fontSize: "12px",
                    textAlign: "left",
                    display: "inline-flex",
                    alignItems: "center",
                    gap: "6px",
                  }}
                >
                  <ThemeIcon name="settings" size={13} />
                  Preferences...
                </button>
              )}
              <label
                style={{
                  display: "flex",
                  alignItems: "center",
                  gap: "8px",
                  cursor: "pointer",
                  fontSize: "12px",
                }}
              >
                <input
                  type="checkbox"
                  checked={showLineNumbers}
                  onChange={(e) => onToggleLineNumbers?.(e.target.checked)}
                />
                <span>Show editor line numbers</span>
              </label>
              {onOpenMigrationWizard && (
                <button
                  type="button"
                  onClick={onOpenMigrationWizard}
                  style={{
                    background: "var(--bd-bg-control, #2c313c)",
                    color: "var(--bd-link-color, #61afef)",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    padding: "6px 10px",
                    borderRadius: "4px",
                    cursor: "pointer",
                    fontSize: "12px",
                    textAlign: "left",
                  }}
                >
                  Import Obsidian Vault...
                </button>
              )}
              {onOpenSyncSettings && (
                <button
                  type="button"
                  onClick={onOpenSyncSettings}
                  style={{
                    background: "var(--bd-bg-control, #2c313c)",
                    color: "var(--bd-success-text, #98c379)",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    padding: "6px 10px",
                    borderRadius: "4px",
                    cursor: "pointer",
                    fontSize: "12px",
                    textAlign: "left",
                  }}
                >
                  Cloud Sync & E2EE...
                </button>
              )}
              {renderPluginsPanel ? renderPluginsPanel() : null}
            </div>
          )}

          {state.activeTool === "recorder" && renderRecorderPanel ? renderRecorderPanel() : null}

          {state.activeTool === "ai" && renderAIPanel ? renderAIPanel() : null}

          {pluginRailPanels.map((panel) =>
            state.activeTool === `plugin:${panel.id}` ? (
              <div key={panel.id}>{panel.render()}</div>
            ) : null,
          )}

          {state.activeTool !== "calendar" &&
            state.activeTool !== "todos" &&
            state.activeTool !== "search" &&
            state.activeTool !== "settings" &&
            !(state.activeTool === "recorder" && renderRecorderPanel) &&
            !(state.activeTool === "ai" && renderAIPanel) &&
            !pluginRailPanels.some((p) => state.activeTool === `plugin:${p.id}`) && (
              <div style={{ color: "var(--bd-text-muted, #9da5b4)" }}>
                Active tool: <strong>{state.activeTool}</strong>
              </div>
            )}
            </div>
          )}

          <div
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize Left Drawer"
            onMouseDown={handleResizeStart}
            style={{
              position: "absolute",
              top: 0,
              right: 0,
              width: "4px",
              height: "100%",
              cursor: "col-resize",
            }}
          />
        </aside>
      )}

      {itemContextMenu && (
        <div
          role="menu"
          aria-label="File actions"
          onClick={(ev) => ev.stopPropagation()}
          style={{
            position: "fixed",
            left: `${itemContextMenu.x}px`,
            top: `${itemContextMenu.y}px`,
            zIndex: 1000,
            minWidth: "130px",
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
          {itemContextMenu.isDir ? (
            <>
              {onNewNote && (
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    const target = itemContextMenu;
                    setItemContextMenu(null);
                    onNewNote(target.path);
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
                  New Note Here...
                </button>
              )}
              {onNewFolder && (
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    const target = itemContextMenu;
                    setItemContextMenu(null);
                    onNewFolder(target.path);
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
                  New Folder Here...
                </button>
              )}
              {onRequestMoveOrRename && (
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    const target = itemContextMenu;
                    setItemContextMenu(null);
                    onRequestMoveOrRename(target.path, true);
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
                  Move...
                </button>
              )}
              {onRequestRename && (
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    const target = itemContextMenu;
                    setItemContextMenu(null);
                    onRequestRename(target.path, true);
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
                  Rename...
                </button>
              )}
              {onDeleteFolder && (
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    const target = itemContextMenu;
                    setItemContextMenu(null);
                    onDeleteFolder(target.path);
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
                  Delete Folder
                </button>
              )}
            </>
          ) : (
            <>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = itemContextMenu;
                  setItemContextMenu(null);
                  onOpenUri?.(target.path, target.openTitle);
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
                Open
              </button>
              {onRequestMoveOrRename && !itemContextMenu.path.startsWith("events/") && (
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    const target = itemContextMenu;
                    setItemContextMenu(null);
                    onRequestMoveOrRename(target.path, false);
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
                  Move...
                </button>
              )}
              {onRequestRename && !itemContextMenu.path.startsWith("events/") && (
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    const target = itemContextMenu;
                    setItemContextMenu(null);
                    onRequestRename(target.path, false);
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
                  Rename...
                </button>
              )}
              {onDeleteFile && (
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    const target = itemContextMenu;
                    setItemContextMenu(null);
                    onDeleteFile(target.path, target.title);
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
            </>
          )}
        </div>
      )}
    </div>
  );
}
