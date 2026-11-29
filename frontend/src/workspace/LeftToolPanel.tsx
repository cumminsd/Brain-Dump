import { useEffect, useRef, type MouseEvent as ReactMouseEvent } from "react";

export type ActivityToolId =
  | "explorer"
  | "calendar"
  | "todos"
  | "search"
  | "history"
  | "recorder"
  | "ai"
  | "settings";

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
}

export interface LeftToolPanelProps {
  mindName: string;
  state: LeftToolPanelState;
  files?: ExplorerItem[];
  openTodoCount?: number;
  isRecording?: boolean;
  onChange: (next: LeftToolPanelState) => void;
  onOpenUri?: (uri: string, title?: string) => void;
  /** Local `YYYY-MM-DD` used by the calendar shortcut. Defaults to the current local date. */
  todayDate?: string;
}

/** Today's date in the user's local timezone as `YYYY-MM-DD`. */
function localIsoDate(now: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}

interface ToolDefinition {
  id: ActivityToolId;
  label: string;
  icon: string;
}

const ACTIVITY_TOOLS: readonly ToolDefinition[] = [
  { id: "explorer", label: "Explorer", icon: "📁" },
  { id: "calendar", label: "Calendar", icon: "📅" },
  { id: "todos", label: "Todos", icon: "☑️" },
  { id: "search", label: "Search", icon: "🔍" },
  { id: "history", label: "History", icon: "🕒" },
  { id: "recorder", label: "Recorder", icon: "🎙️" },
  { id: "ai", label: "AI", icon: "✨" },
  { id: "settings", label: "Settings", icon: "⚙️" },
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
  todayDate,
}: LeftToolPanelProps) {
  const effectiveWidth = clampDrawerWidth(state.drawerWidth);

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
              <span>{tool.icon}</span>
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
            <ul style={{ listStyle: "none", padding: 0, margin: 0 }}>
              {files.map((item) => {
                if (item.isProtectedEvents) {
                  return (
                    <li
                      key={item.path}
                      title="Protected Lockbox Directory"
                      style={{ padding: "4px 6px", color: "#7f848e" }}
                    >
                      🔒 {item.name}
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
                          padding: "4px 6px",
                          cursor: "pointer",
                        }}
                      >
                        {isOpen ? "▾ 📂 " : "▸ 📂 "}
                        {item.name}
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
                        padding: "4px 8px",
                        borderRadius: "4px",
                        cursor: "pointer",
                      }}
                    >
                      <span aria-hidden="true">📄 </span>
                      <span>{item.name}</span>
                    </button>
                  </li>
                );
              })}
            </ul>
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

          {state.activeTool !== "explorer" && state.activeTool !== "calendar" && (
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
