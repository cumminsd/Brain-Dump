import { useState } from "react";
import { normalizeDisplayPath } from "../../features/dateHelpers";
import { ThemeIcon } from "../../theme";
import type { ExplorerItem, ItemContextMenuTarget } from "./types";

interface TreeRow {
  item: ExplorerItem;
  depth: number;
}

function buildVisibleExplorerTree(files: ExplorerItem[], expandedFolders: string[]): TreeRow[] {
  const byPath = new Map<string, ExplorerItem>();
  for (const item of files) {
    const clean = normalizeDisplayPath(item.path).replace(/\/+$/, "");
    if (!clean) continue;
    if (item.isProtectedEvents || clean === "events" || clean.startsWith("events/")) {
      continue;
    }
    byPath.set(clean, { ...item, path: clean });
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
    const clean = normalizeDisplayPath(item.path).replace(/\/+$/, "");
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

export interface ExplorerPanelProps {
  files: ExplorerItem[];
  expandedFolders: string[];
  activeUri?: string | null;
  onToggleFolder: (folderPath: string) => void;
  onOpenUri?: (uri: string, title?: string) => void;
  onNewFolder?: (parentDir: string) => void;
  onMoveFile?: (oldPath: string, newPath: string) => void;
  onOpenItemContextMenu: (target: ItemContextMenuTarget) => void;
}

export function ExplorerPanel({
  files,
  expandedFolders,
  activeUri,
  onToggleFolder,
  onOpenUri,
  onNewFolder,
  onMoveFile,
  onOpenItemContextMenu,
}: ExplorerPanelProps) {
  const [explorerFilter, setExplorerFilter] = useState("");
  const [draggedExplorerItem, setDraggedExplorerItem] = useState<{ path: string; isDir: boolean } | null>(null);
  const [dropTargetFolder, setDropTargetFolder] = useState<string | null>(null);

  const { filtered, forcedExpanded } = filterExplorerFiles(files, explorerFilter);
  const effectiveExpanded =
    forcedExpanded.length > 0
      ? Array.from(new Set([...expandedFolders, ...forcedExpanded]))
      : expandedFolders;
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
                    onClick={() => onToggleFolder(item.path)}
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
                    onClick={() => onToggleFolder(item.path)}
                    onContextMenu={(ev) => {
                      ev.preventDefault();
                      ev.stopPropagation();
                      onOpenItemContextMenu({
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
            const isSelected = Boolean(activeUri && activeUri === item.path);
            return (
              <li key={item.path}>
                <button
                  type="button"
                  aria-current={isSelected ? "true" : undefined}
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
                    onOpenItemContextMenu({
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
                    background: isSelected ? "rgba(97, 175, 239, 0.18)" : "transparent",
                    border: "none",
                    borderLeft: isSelected
                      ? "2px solid var(--bd-link-color, #61afef)"
                      : "2px solid transparent",
                    color: isSelected
                      ? "var(--bd-text-strong, #ffffff)"
                      : "var(--bd-text, #dcdfe4)",
                    fontWeight: isSelected ? 600 : undefined,
                    padding: `4px 8px 4px ${Math.max(0, indentPx - 2)}px`,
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
}
