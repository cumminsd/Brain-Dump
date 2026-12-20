import { useEffect, useRef, useState, type MouseEvent as ReactMouseEvent, type ReactNode } from "react";
import { ThemeIcon, type AppIconName } from "../theme";
import type { TimeFormat } from "../features/dateHelpers";
import type { RailPanelExtension } from "../plugins";
import { CalendarPanel } from "./panels/CalendarPanel";
import { ExplorerPanel } from "./panels/ExplorerPanel";
import { SearchPanel, type LeftPanelSearchHit } from "./panels/SearchPanel";
import type { ExplorerItem, ItemContextMenuTarget } from "./panels/types";
export type { ExplorerItem, LeftPanelSearchHit };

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

export interface LeftToolPanelProps {
  mindName: string;
  onOpenMindManager?: () => void;
  state: LeftToolPanelState;
  files?: ExplorerItem[];
  activeUri?: string | null;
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
  onRequestMergeFile?: (path: string) => void;
  onSearch?: (query: string) => Promise<LeftPanelSearchHit[]>;
  showLineNumbers?: boolean;
  onToggleLineNumbers?: (show: boolean) => void;
  onOpenPreferences?: () => void;
  onOpenTrash?: () => void;
  onOpenMindHealth?: () => void;
  onOpenMigrationWizard?: () => void;
  onOpenSyncSettings?: () => void;
  onNewNote?: (initialFolder?: string) => void;
  onNewEvent?: () => void;
  onOpenLink?: () => void;
  renderTodosPanel?: (
    todoFilterState: TodoFilterState,
    onChangeTodoFilterState: (next: TodoFilterState) => void,
  ) => ReactNode;
  hasHighPriorityTodos?: boolean;
  renderRecorderPanel?: () => ReactNode;
  renderAIPanel?: () => ReactNode;
  renderPluginsPanel?: () => ReactNode;
  pluginRailPanels?: RailPanelExtension[];
  onRefreshCalendar?: () => void;
  semanticIndexState?: "disabled" | "indexing" | "indexed" | "error";
  semanticIndexProgress?: { completed: number; total: number } | null;
  /** Local `YYYY-MM-DD` used by the calendar shortcut. Defaults to the current local date. */
  todayDate?: string;
}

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
  onRequestMergeFile,
  onSearch,
  showLineNumbers = false,
  onToggleLineNumbers,
  onOpenPreferences,
  onOpenTrash,
  onOpenMindHealth,
  onOpenMigrationWizard,
  onOpenSyncSettings,
  onNewNote,
  onNewEvent,
  onOpenLink,
  renderTodosPanel,
  hasHighPriorityTodos = false,
  renderRecorderPanel,
  renderAIPanel,
  renderPluginsPanel,
  pluginRailPanels = [],
  onRefreshCalendar,
  semanticIndexState,
  semanticIndexProgress,
  todayDate,
  activeUri,
}: LeftToolPanelProps) {
  const effectiveWidth = clampDrawerWidth(state.drawerWidth);
  const [itemContextMenu, setItemContextMenu] = useState<ItemContextMenuTarget | null>(null);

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
        {(onNewNote || onNewEvent || onOpenLink) && (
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
                  color: "var(--bd-link-color, #61afef)",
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
                  color: "var(--bd-link-color, #61afef)",
                  cursor: "pointer",
                  fontSize: "16px",
                }}
              >
                <span>
                  <ThemeIcon name="filePlus" size={17} />
                </span>
              </button>
            )}
            {onOpenLink && (
              <button
                type="button"
                aria-label="Open Link"
                title="Open Link"
                onClick={onOpenLink}
                style={{
                  width: "100%",
                  height: "34px",
                  background: "transparent",
                  border: "none",
                  borderLeft: "2px solid transparent",
                  color: "var(--bd-link-color, #61afef)",
                  cursor: "pointer",
                  fontSize: "16px",
                }}
              >
                <span>
                  <ThemeIcon name="link" size={17} />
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
            <div
              key={tool.id}
              style={{
                width: "100%",
                marginTop: isBottomSettings ? "auto" : undefined,
                display: "flex",
                flexDirection: "column",
                alignItems: "center",
                gap: "10px",
              }}
            >
              {isBottomSettings && onOpenMindHealth && (
                <button
                  type="button"
                  aria-label="Mind Health"
                  title="Mind Health Checks"
                  onClick={onOpenMindHealth}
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
                    <ThemeIcon name="mindHealth" size={17} />
                  </span>
                </button>
              )}
              {isBottomSettings && onOpenTrash && (
                <button
                  type="button"
                  aria-label="Trash"
                  title="Trash"
                  onClick={onOpenTrash}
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
                    <ThemeIcon name="trash" size={17} />
                  </span>
                </button>
              )}
              <button
                type="button"
                aria-label={tool.label}
                aria-pressed={isActive}
                title={
                  tool.id === "search" && semanticIndexState === "indexing"
                    ? "Search (Indexing semantic search...)"
                    : tool.label
                }
                onClick={() => handleToolClick(tool.id)}
                style={{
                  width: "100%",
                  height: "34px",
                  background: "transparent",
                  border: "none",
                  borderLeft: isActive ? "2px solid var(--bd-link-color, #61afef)" : "2px solid transparent",
                  color:
                    tool.id === "recorder" && isRecording
                      ? "var(--bd-danger-text, #e06c75)"
                      : tool.id === "todos" && hasHighPriorityTodos
                        ? "var(--bd-danger-border, #e06c75)"
                        : tool.id === "search" && semanticIndexState === "indexing"
                          ? "var(--bd-warning-text, #e5c07b)"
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
            </div>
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

          {state.activeTool === "explorer" && (
            <ExplorerPanel
              files={files}
              expandedFolders={state.expandedFolders}
              activeUri={activeUri}
              onToggleFolder={toggleFolder}
              onOpenUri={onOpenUri}
              onNewFolder={onNewFolder}
              onMoveFile={onMoveFile}
              onOpenItemContextMenu={setItemContextMenu}
            />
          )}

          {state.activeTool !== "explorer" && (
            <div
              style={{
                flex: 1,
                minHeight: 0,
                overflowY:
                  state.activeTool === "todos" ||
                  state.activeTool === "calendar" ||
                  state.activeTool === "search"
                    ? "hidden"
                    : "auto",
                paddingRight:
                  state.activeTool === "todos" ||
                  state.activeTool === "calendar" ||
                  state.activeTool === "search"
                    ? 0
                    : "16px",
                paddingBottom:
                  state.activeTool === "todos" ||
                  state.activeTool === "calendar" ||
                  state.activeTool === "search"
                    ? 0
                    : "10px",
                display: "flex",
                flexDirection: "column",
              }}
            >
          {state.activeTool === "calendar" && (
            <CalendarPanel
              files={files}
              todayDate={todayDate}
              timeFormat={timeFormat}
              onOpenUri={onOpenUri}
              onOpenItemContextMenu={setItemContextMenu}
            />
          )}

          {state.activeTool === "todos" &&
            (renderTodosPanel
              ? renderTodosPanel(state.todoFilterState, (nextFilter) =>
                  onChange({ ...state, todoFilterState: nextFilter }),
                )
              : null)}

          {state.activeTool === "search" && (
            <SearchPanel
              onSearch={onSearch}
              onOpenUri={onOpenUri}
              timeFormat={timeFormat}
              semanticIndexState={semanticIndexState}
              semanticIndexProgress={semanticIndexProgress}
            />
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
              {onRequestMergeFile &&
                !itemContextMenu.path.startsWith("events/") &&
                itemContextMenu.path.toLowerCase().endsWith(".md") && (
                  <button
                    type="button"
                    role="menuitem"
                    onClick={() => {
                      const target = itemContextMenu;
                      setItemContextMenu(null);
                      onRequestMergeFile(target.path);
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
                    Merge Into...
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
