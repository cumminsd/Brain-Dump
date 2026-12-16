import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { ThemeIcon } from "../theme/icons";
import type { ExplorerItem } from "../workspace/LeftToolPanel";

export interface QuickSwitcherModalProps {
  open: boolean;
  files: ExplorerItem[];
  virtualNotes?: string[];
  todayDateStr?: string;
  onSelectUri: (uri: string, title?: string) => void;
  onOpenLink?: (target: string) => void;
  onClose: () => void;
}

interface SwitcherOption {
  uri: string;
  label: string;
  sublabel: string;
  kind: "note" | "event" | "daily" | "todos" | "virtual" | "open-link";
}

function buildOptions(
  files: ExplorerItem[],
  todayDateStr?: string,
  virtualNotes: string[] = [],
): SwitcherOption[] {
  const options: SwitcherOption[] = [];
  if (todayDateStr) {
    options.push({
      uri: `daily://${todayDateStr}`,
      label: `Daily Note (${todayDateStr})`,
      sublabel: "Today's timeline",
      kind: "daily",
    });
  }
  options.push({
    uri: "todos://all",
    label: "Todos Board",
    sublabel: "All open and completed tasks",
    kind: "todos",
  });
  const seen = new Set<string>();
  for (const item of files) {
    if (item.isDir) continue;
    seen.add(item.path);
    const isEvent = item.path.startsWith("events/");
    options.push({
      uri: item.path,
      label: item.name,
      sublabel: item.path,
      kind: isEvent ? "event" : "note",
    });
  }
  for (const vPath of virtualNotes) {
    if (seen.has(vPath)) continue;
    seen.add(vPath);
    options.push({
      uri: vPath,
      label: vPath.split("/").pop() || vPath,
      sublabel: vPath,
      kind: "virtual",
    });
  }
  return options;
}

export function QuickSwitcherModal({
  open,
  files,
  virtualNotes = [],
  todayDateStr,
  onSelectUri,
  onOpenLink,
  onClose,
}: QuickSwitcherModalProps) {
  const [query, setQuery] = useState("");
  const [selectedIndex, setSelectedIndex] = useState(0);
  const inputRef = useRef<HTMLInputElement | null>(null);

  const allOptions = useMemo(
    () => buildOptions(files, todayDateStr, virtualNotes),
    [files, todayDateStr, virtualNotes],
  );

  const filteredOptions = useMemo(() => {
    const trimmed = query.trim();
    const q = trimmed.toLowerCase();
    if (!q) {
      return allOptions.slice(0, 50);
    }
    const matches = allOptions
      .filter(
        (opt) =>
          opt.label.toLowerCase().includes(q) || opt.sublabel.toLowerCase().includes(q),
      )
      .slice(0, 50);
    if (onOpenLink) {
      const normalized = q.endsWith(".md") ? q : `${q}.md`;
      const hasExact = matches.some(
        (m) => m.uri.toLowerCase() === normalized || m.label.toLowerCase() === q,
      );
      if (!hasExact) {
        matches.push({
          uri: trimmed,
          label: `Open "${trimmed}"`,
          sublabel: "Open or create virtual note",
          kind: "open-link",
        });
      }
    }
    return matches;
  }, [allOptions, onOpenLink, query]);

  useEffect(() => {
    if (!open) return;
    setQuery("");
    setSelectedIndex(0);
    inputRef.current?.focus({ preventScroll: true });
    if (typeof window !== "undefined" && typeof window.requestAnimationFrame === "function") {
      const rafId = window.requestAnimationFrame(() => {
        inputRef.current?.focus({ preventScroll: true });
      });
      return () => window.cancelAnimationFrame(rafId);
    }
    return undefined;
  }, [open]);

  useEffect(() => {
    if (selectedIndex >= filteredOptions.length) {
      setSelectedIndex(0);
    }
  }, [filteredOptions.length, selectedIndex]);

  if (!open) {
    return null;
  }

  const selectOption = (opt: SwitcherOption | undefined) => {
    if (!opt) return;
    if (opt.kind === "open-link" && onOpenLink) {
      onOpenLink(opt.uri);
      onClose();
      return;
    }
    onSelectUri(opt.uri, opt.label);
    onClose();
  };

  const handleKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      onClose();
      return;
    }
    if (e.key === "ArrowDown") {
      e.preventDefault();
      if (filteredOptions.length > 0) {
        setSelectedIndex((prev) => (prev + 1) % filteredOptions.length);
      }
      return;
    }
    if (e.key === "ArrowUp") {
      e.preventDefault();
      if (filteredOptions.length > 0) {
        setSelectedIndex((prev) => (prev - 1 + filteredOptions.length) % filteredOptions.length);
      }
      return;
    }
    if (e.key === "Enter") {
      e.preventDefault();
      selectOption(filteredOptions[selectedIndex] ?? filteredOptions[0]);
    }
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="Quick Switcher"
      onClick={onClose}
      style={{
        position: "fixed",
        inset: 0,
        zIndex: 1200,
        background: "rgba(0, 0, 0, 0.48)",
        display: "flex",
        alignItems: "flex-start",
        justifyContent: "center",
        paddingTop: "12vh",
      }}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        style={{
          width: "min(540px, 90vw)",
          background: "var(--bd-bg-panel, #21252b)",
          border: "1px solid var(--bd-border-strong, #3e4451)",
          borderRadius: "8px",
          boxShadow: "0 16px 40px rgba(0, 0, 0, 0.55)",
          overflow: "hidden",
          display: "flex",
          flexDirection: "column",
        }}
      >
        <div
          style={{
            display: "flex",
            alignItems: "center",
            gap: "8px",
            padding: "10px 12px",
            borderBottom: "1px solid var(--bd-border, #282c34)",
          }}
        >
          <ThemeIcon name="search" size={14} />
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setSelectedIndex(0);
            }}
            onKeyDown={handleKeyDown}
            placeholder="Jump to note, event, or view..."
            aria-label="Quick Switcher Query"
            style={{
              flex: 1,
              background: "transparent",
              border: "none",
              outline: "none",
              color: "var(--bd-text, #dcdfe4)",
              fontSize: "13px",
            }}
          />
          <span style={{ fontSize: "11px", color: "var(--bd-text-faint, #5c6370)" }}>Esc</span>
        </div>

        <div
          role="listbox"
          aria-label="Matching items"
          style={{
            maxHeight: "340px",
            overflowY: "auto",
            padding: "4px",
            display: "flex",
            flexDirection: "column",
            gap: "2px",
          }}
        >
          {filteredOptions.length === 0 ? (
            <div
              style={{
                padding: "14px 12px",
                color: "var(--bd-text-faint, #5c6370)",
                fontSize: "12px",
                textAlign: "center",
              }}
            >
              No matching notes or views.
            </div>
          ) : (
            filteredOptions.map((opt, idx) => {
              const active = idx === selectedIndex;
              const iconName =
                opt.kind === "daily" || opt.kind === "event"
                  ? "calendar"
                  : opt.kind === "todos"
                    ? "todos"
                    : opt.kind === "open-link"
                      ? "link"
                      : "fileNote";
              return (
                <button
                  key={opt.uri}
                  type="button"
                  role="option"
                  aria-selected={active}
                  onMouseEnter={() => setSelectedIndex(idx)}
                  onClick={() => selectOption(opt)}
                  style={{
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "space-between",
                    gap: "10px",
                    padding: "7px 10px",
                    border: "none",
                    borderRadius: "5px",
                    cursor: "pointer",
                    textAlign: "left",
                    background: active ? "var(--bd-bg-hover, #2c313c)" : "transparent",
                    color: "var(--bd-text, #dcdfe4)",
                    fontSize: "12px",
                  }}
                >
                  <span style={{ display: "inline-flex", alignItems: "center", gap: "8px", minWidth: 0 }}>
                    <ThemeIcon name={iconName} size={13} />
                    <span
                      style={{
                        overflow: "hidden",
                        textOverflow: "ellipsis",
                        whiteSpace: "nowrap",
                        fontWeight: 500,
                      }}
                    >
                      {opt.label}
                    </span>
                    {opt.kind === "virtual" && (
                      <span
                        style={{
                          fontSize: "10px",
                          padding: "1px 5px",
                          borderRadius: "4px",
                          border: "1px solid var(--bd-border-strong, #3e4451)",
                          color: "var(--bd-text-muted, #9da5b4)",
                          flexShrink: 0,
                        }}
                      >
                        Virtual
                      </span>
                    )}
                  </span>
                  <span
                    style={{
                      fontSize: "11px",
                      color: "var(--bd-text-faint, #5c6370)",
                      overflow: "hidden",
                      textOverflow: "ellipsis",
                      whiteSpace: "nowrap",
                      maxWidth: "45%",
                    }}
                  >
                    {opt.sublabel}
                  </span>
                </button>
              );
            })
          )}
        </div>
      </div>
    </div>
  );
}
