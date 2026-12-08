import { useEffect } from "react";
import { ThemeIcon } from "../theme/icons";

export interface ShortcutsModalProps {
  open: boolean;
  onClose: () => void;
}

const SHORTCUT_GROUPS: Array<{
  heading: string;
  items: Array<{ keys: string; description: string }>;
}> = [
  {
    heading: "Navigation & Tabs",
    items: [
      { keys: "Ctrl+P / Ctrl+K", description: "Quick Switcher (notes, events, daily note)" },
      { keys: "Ctrl+Tab / Ctrl+PageDown", description: "Next tab in active pane" },
      { keys: "Ctrl+Shift+Tab / Ctrl+PageUp", description: "Previous tab in active pane" },
      { keys: "Ctrl+1 – Ctrl+9", description: "Jump to tab 1–9 in active pane" },
      { keys: "Ctrl+W", description: "Close active unpinned tab" },
      { keys: "Ctrl+\\", description: "Split active pane horizontally" },
    ],
  },
  {
    heading: "Workspace & Editing",
    items: [
      { keys: "Ctrl+N", description: "Create new note" },
      { keys: "Ctrl+Shift+N", description: "Quick Capture / New Event" },
      { keys: "Ctrl+Shift+F", description: "Search across Mind" },
      { keys: "Ctrl+F", description: "Find & Replace in active note" },
      { keys: "Ctrl+B", description: "Toggle left tool panel" },
      { keys: "Ctrl+,", description: "Open Preferences" },
      { keys: "Ctrl+/", description: "Show keyboard shortcuts" },
    ],
  },
];

export function ShortcutsModal({ open, onClose }: ShortcutsModalProps) {
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [onClose, open]);

  if (!open) {
    return null;
  }

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="Keyboard Shortcuts"
      onClick={onClose}
      style={{
        position: "fixed",
        inset: 0,
        zIndex: 1200,
        background: "rgba(0, 0, 0, 0.48)",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
      }}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        style={{
          width: "min(520px, 92vw)",
          maxHeight: "82vh",
          overflowY: "auto",
          background: "var(--bd-bg-panel, #21252b)",
          border: "1px solid var(--bd-border-strong, #3e4451)",
          borderRadius: "8px",
          boxShadow: "0 16px 40px rgba(0, 0, 0, 0.55)",
          padding: "16px",
          display: "flex",
          flexDirection: "column",
          gap: "14px",
        }}
      >
        <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
          <h2 style={{ margin: 0, fontSize: "15px", fontWeight: 600 }}>Keyboard Shortcuts</h2>
          <button
            type="button"
            aria-label="Close Keyboard Shortcuts"
            onClick={onClose}
            style={{
              background: "transparent",
              border: "none",
              color: "var(--bd-text-muted, #abb2bf)",
              cursor: "pointer",
              padding: "4px",
              display: "inline-flex",
              alignItems: "center",
            }}
          >
            <ThemeIcon name="close" size={14} />
          </button>
        </div>

        {SHORTCUT_GROUPS.map((group) => (
          <div key={group.heading} style={{ display: "flex", flexDirection: "column", gap: "6px" }}>
            <div
              style={{
                fontSize: "11px",
                fontWeight: 600,
                textTransform: "uppercase",
                letterSpacing: "0.04em",
                color: "var(--bd-text-muted, #9da5b4)",
              }}
            >
              {group.heading}
            </div>
            {group.items.map((item) => (
              <div
                key={item.keys}
                style={{
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "center",
                  gap: "12px",
                  fontSize: "12px",
                  padding: "4px 0",
                  borderBottom: "1px solid var(--bd-border, #282c34)",
                }}
              >
                <span style={{ color: "var(--bd-text, #dcdfe4)" }}>{item.description}</span>
                <kbd
                  style={{
                    background: "var(--bd-bg-app, #181a1f)",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    borderRadius: "4px",
                    padding: "2px 6px",
                    fontSize: "11px",
                    fontFamily: "monospace",
                    color: "var(--bd-text-muted, #abb2bf)",
                    whiteSpace: "nowrap",
                  }}
                >
                  {item.keys}
                </kbd>
              </div>
            ))}
          </div>
        ))}
      </div>
    </div>
  );
}
