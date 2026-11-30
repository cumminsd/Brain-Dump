import { useEffect, useRef, useState, type FormEvent, type MouseEvent as ReactMouseEvent, type ReactNode } from "react";
import { ThemeIcon, type AppIconName } from "../theme";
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
  aliases?: string[];
}

export interface LeftPanelSearchHit {
  path: string;
  title: string;
  lineNumber: number;
  snippet: string;
}

export interface LeftToolPanelProps {
  mindName: string;
  state: LeftToolPanelState;
  files?: ExplorerItem[];
  openTodoCount?: number;
  isRecording?: boolean;
  onChange: (next: LeftToolPanelState) => void;
  onOpenUri?: (uri: string, title?: string) => void;
  onCreateNote?: (relPath: string) => void | Promise<void>;
  onOpenQuickCapture?: () => void;
  onSearch?: (query: string) => Promise<LeftPanelSearchHit[]>;
  showLineNumbers?: boolean;
  onToggleLineNumbers?: (show: boolean) => void;
  onOpenMigrationWizard?: () => void;
  onOpenSyncSettings?: () => void;
  renderRecorderPanel?: () => ReactNode;
  renderAIPanel?: () => ReactNode;
  renderPluginsPanel?: () => ReactNode;
  pluginRailPanels?: RailPanelExtension[];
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

/** Today's date in the user's local timezone as `YYYY-MM-DD`. */
function localIsoDate(now: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}

interface ToolDefinition {
  id: ActivityToolId;
  label: string;
  icon: AppIconName;
}

const ACTIVITY_TOOLS: readonly ToolDefinition[] = [
  { id: "explorer", label: "Explorer", icon: "explorer" },
  { id: "calendar", label: "Calendar", icon: "calendar" },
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
  state,
  files = [],
  openTodoCount = 0,
  isRecording = false,
  onChange,
  onOpenUri,
  onCreateNote,
  onOpenQuickCapture,
  onSearch,
  showLineNumbers = false,
  onToggleLineNumbers,
  onOpenMigrationWizard,
  onOpenSyncSettings,
  renderRecorderPanel,
  renderAIPanel,
  renderPluginsPanel,
  pluginRailPanels = [],
  todayDate,
}: LeftToolPanelProps) {
  const effectiveWidth = clampDrawerWidth(state.drawerWidth);
  const [creatingNote, setCreatingNote] = useState(false);
  const [newNotePath, setNewNotePath] = useState("");
  const [searchQuery, setSearchQuery] = useState("");
  const [searchHits, setSearchHits] = useState<LeftPanelSearchHit[]>([]);

  const handleCreateNoteSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const trimmed = newNotePath.trim();
    if (!trimmed || !onCreateNote) {
      return;
    }
    const clean = trimmed.replace(/\\/g, "/").replace(/^\/+/, "");
    const parts = clean.split("/");
    if (parts.length > 1) {
      const nextExpanded = new Set(state.expandedFolders);
      for (let i = 1; i < parts.length; i += 1) {
        nextExpanded.add(parts.slice(0, i).join("/"));
      }
      onChange({ ...state, expandedFolders: Array.from(nextExpanded) });
    }
    await onCreateNote(trimmed);
    setNewNotePath("");
    setCreatingNote(false);
  };

  const handleSearchSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!onSearch) {
      return;
    }
    const hits = await onSearch(searchQuery);
    setSearchHits(hits);
  };

  const handleToolClick = (toolId: ActivityToolId) => {
    if (state.activeTool === toolId) {
      onChange({
        ...state,
        drawerWidth: effectiveWidth,
        expanded: !state.expanded,
      });
      return;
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
          background: "#111317",
          borderRight: "1px solid #282c34",
          display: "flex",
          flexDirection: "column",
          alignItems: "center",
          padding: "10px 0",
          gap: "10px",
          flexShrink: 0,
        }}
      >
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
                borderLeft: isActive ? "2px solid #61afef" : "2px solid transparent",
                color:
                  tool.id === "recorder" && isRecording
                    ? "#e06c75"
                    : isActive
                      ? "#ffffff"
                      : "#9da5b4",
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
                borderLeft: isActive ? "2px solid #61afef" : "2px solid transparent",
                color: isActive ? "#ffffff" : "#9da5b4",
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
            background: "#1e2127",
            borderRight: "1px solid #282c34",
            display: "flex",
            position: "relative",
            flexDirection: "column",
            padding: "10px",
            fontSize: "12px",
            overflowY: "auto",
          }}
        >
          <div
            style={{
              fontSize: "11px",
              textTransform: "uppercase",
              color: "#7f848e",
              fontWeight: 600,
              marginBottom: "8px",
              display: "flex",
              justifyContent: "space-between",
            }}
          >
            <span>
              {mindName} — {state.activeTool}
            </span>
            {state.activeTool === "todos" && <span>{openTodoCount} open</span>}
          </div>

          {state.activeTool === "explorer" && (
            <div>
              {(onCreateNote || onOpenQuickCapture) && (
                <div style={{ display: "flex", gap: "6px", marginBottom: "8px", flexWrap: "wrap" }}>
                  {onCreateNote && (
                    <button
                      type="button"
                      onClick={() => setCreatingNote((prev) => !prev)}
                      style={{
                        background: "#2c313c",
                        color: "#dcdfe4",
                        border: "1px solid #3e4451",
                        padding: "4px 8px",
                        borderRadius: "4px",
                        cursor: "pointer",
                        fontSize: "11px",
                      }}
                    >
                      + New Note
                    </button>
                  )}
                  {onOpenQuickCapture && (
                    <button
                      type="button"
                      onClick={onOpenQuickCapture}
                      style={{
                        background: "#2c313c",
                        color: "#61afef",
                        border: "1px solid #3e4451",
                        padding: "4px 8px",
                        borderRadius: "4px",
                        cursor: "pointer",
                        fontSize: "11px",
                      }}
                    >
                      <span style={{ display: "inline-flex", alignItems: "center", gap: "5px" }}>
                        <ThemeIcon name="calendar" size={12} /> New Event
                      </span>
                    </button>
                  )}
                </div>
              )}
              {creatingNote && (
                <form
                  onSubmit={handleCreateNoteSubmit}
                  style={{ display: "flex", gap: "4px", marginBottom: "8px" }}
                >
                  <input
                    aria-label="Note path"
                    type="text"
                    placeholder="notes/idea.md"
                    value={newNotePath}
                    onChange={(e) => setNewNotePath(e.target.value)}
                    style={{
                      flex: 1,
                      minWidth: 0,
                      background: "#181a1f",
                      color: "#dcdfe4",
                      border: "1px solid #3e4451",
                      borderRadius: "4px",
                      padding: "4px 6px",
                      fontSize: "12px",
                    }}
                  />
                  <button
                    type="submit"
                    style={{
                      background: "#61afef",
                      color: "#181a1f",
                      border: "none",
                      borderRadius: "4px",
                      padding: "4px 8px",
                      fontWeight: 600,
                      cursor: "pointer",
                      fontSize: "11px",
                    }}
                  >
                    Create
                  </button>
                </form>
              )}
              <ul style={{ listStyle: "none", padding: 0, margin: 0 }}>
              {buildVisibleExplorerTree(files, state.expandedFolders).map(({ item, depth }) => {
                const indentPx = 6 + depth * 14;
                if (item.isProtectedEvents) {
                  const isOpen = state.expandedFolders.includes(item.path);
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
                          color: "#7f848e",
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
                  const isOpen = state.expandedFolders.includes(item.path);
                  return (
                    <li key={item.path}>
                      <button
                        type="button"
                        onClick={() => toggleFolder(item.path)}
                        style={{
                          width: "100%",
                          textAlign: "left",
                          background: "transparent",
                          border: "none",
                          color: "#abb2bf",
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
                      onClick={() => onOpenUri?.(item.path, item.name)}
                      style={{
                        width: "100%",
                        textAlign: "left",
                        background: "transparent",
                        border: "none",
                        color: "#dcdfe4",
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
            </div>
          )}

          {state.activeTool === "calendar" && (
            <div>
              <button
                type="button"
                onClick={() => {
                  // Resolved at click time so an app left open past midnight still opens the right day.
                  const today = todayDate ?? localIsoDate(new Date());
                  onOpenUri?.(`daily://${today}`, today);
                }}
                style={{
                  background: "#2c313c",
                  color: "#61afef",
                  border: "none",
                  padding: "6px 10px",
                  borderRadius: "4px",
                  cursor: "pointer",
                }}
              >
                Open Today&apos;s Virtual Daily Note
              </button>
            </div>
          )}

          {state.activeTool === "todos" && (
            <div>
              <button
                type="button"
                onClick={() => onOpenUri?.("todos://board", "Todo Board")}
                style={{
                  background: "#2c313c",
                  color: "#61afef",
                  border: "none",
                  padding: "6px 10px",
                  borderRadius: "4px",
                  cursor: "pointer",
                }}
              >
                Open Todo Board
              </button>
            </div>
          )}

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
                    background: "#181a1f",
                    color: "#dcdfe4",
                    border: "1px solid #3e4451",
                    borderRadius: "4px",
                    padding: "4px 6px",
                    fontSize: "12px",
                  }}
                />
                <button
                  type="submit"
                  style={{
                    background: "#2c313c",
                    color: "#dcdfe4",
                    border: "1px solid #3e4451",
                    borderRadius: "4px",
                    padding: "4px 8px",
                    cursor: "pointer",
                    fontSize: "11px",
                  }}
                >
                  Go
                </button>
              </form>
              <ul style={{ listStyle: "none", padding: 0, margin: 0 }}>
                {searchHits.map((hit) => (
                  <li key={`${hit.path}:${hit.lineNumber}`} style={{ marginBottom: "4px" }}>
                    <button
                      type="button"
                      onClick={() => onOpenUri?.(hit.path, hit.title)}
                      style={{
                        width: "100%",
                        textAlign: "left",
                        background: "transparent",
                        border: "none",
                        color: "#dcdfe4",
                        padding: "4px 6px",
                        cursor: "pointer",
                      }}
                    >
                      <div style={{ fontWeight: 600 }}>{hit.path}</div>
                      <div style={{ fontSize: "11px", color: "#7f848e" }}>{hit.snippet}</div>
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}

          {state.activeTool === "settings" && (
            <div style={{ display: "flex", flexDirection: "column", gap: "10px", color: "#dcdfe4" }}>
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
                    background: "#2c313c",
                    color: "#61afef",
                    border: "1px solid #3e4451",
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
                    background: "#2c313c",
                    color: "#98c379",
                    border: "1px solid #3e4451",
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

          {state.activeTool !== "explorer" &&
            state.activeTool !== "calendar" &&
            state.activeTool !== "todos" &&
            state.activeTool !== "search" &&
            state.activeTool !== "settings" &&
            !(state.activeTool === "recorder" && renderRecorderPanel) &&
            !(state.activeTool === "ai" && renderAIPanel) &&
            !pluginRailPanels.some((p) => state.activeTool === `plugin:${p.id}`) && (
              <div style={{ color: "#9da5b4" }}>
                Active tool: <strong>{state.activeTool}</strong>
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
    </div>
  );
}
