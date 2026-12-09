import { useEffect, useRef, useState } from "react";
import { ThemeIcon } from "../theme";
import { EVENT_CATEGORY_GROUPS, getEventCategoryMeta } from "./eventCategories";

export interface EventCategorySelectProps {
  category?: string | null;
  onChange?: (category: string) => void;
  compact?: boolean;
}

/** Custom grouped event category dropdown with Lucide icons (avoids WebKitGTK optgroup bugs). */
export function EventCategorySelect({
  category,
  onChange,
  compact = false,
}: EventCategorySelectProps) {
  const categoryMeta = getEventCategoryMeta(category);
  const [open, setOpen] = useState(false);
  const containerRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const handlePointerDown = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setOpen(false);
      }
    };
    document.addEventListener("mousedown", handlePointerDown);
    document.addEventListener("keydown", handleKeyDown);
    return () => {
      document.removeEventListener("mousedown", handlePointerDown);
      document.removeEventListener("keydown", handleKeyDown);
    };
  }, [open]);

  return (
    <div
      ref={containerRef}
      style={{
        position: "relative",
        display: "inline-flex",
        alignItems: "center",
      }}
    >
      <button
        type="button"
        aria-label="Event category"
        aria-haspopup="listbox"
        aria-expanded={open}
        disabled={!onChange}
        onClick={() => setOpen((prev) => !prev)}
        style={{
          display: "inline-flex",
          alignItems: "center",
          gap: "5px",
          background: "var(--bd-bg-panel, #21252b)",
          color: "var(--bd-text-primary, #d7dae0)",
          border: "1px solid var(--bd-border, #3b4048)",
          borderRadius: "4px",
          padding: compact ? "2px 6px" : "3px 8px",
          fontSize: compact ? "11px" : "12px",
          lineHeight: 1.2,
          cursor: onChange ? "pointer" : "default",
        }}
      >
        <span style={{ display: "inline-flex", color: "var(--bd-link-color, #61afef)" }}>
          <ThemeIcon name={categoryMeta.icon} size={compact ? 12 : 13} />
        </span>
        <span style={{ color: "var(--bd-link-color, #61afef)" }}>{categoryMeta.label}</span>
        <ThemeIcon name="chevronDown" size={11} />
      </button>

      {open && (
        <div
          role="listbox"
          aria-label="Event categories"
          style={{
            position: "absolute",
            top: "calc(100% + 4px)",
            right: 0,
            zIndex: 1000,
            minWidth: "200px",
            maxHeight: "320px",
            overflowY: "auto",
            background: "var(--bd-bg-panel, #21252b)",
            border: "1px solid var(--bd-border, #3b4048)",
            borderRadius: "6px",
            boxShadow: "0 8px 24px rgba(0, 0, 0, 0.35)",
            padding: "4px",
            display: "flex",
            flexDirection: "column",
            gap: "4px",
          }}
        >
          {EVENT_CATEGORY_GROUPS.map((group, idx) => (
            <div
              key={group.id}
              role="group"
              aria-label={group.label}
              style={{
                borderTop: idx > 0 ? "1px solid var(--bd-border, #282c34)" : undefined,
                paddingTop: idx > 0 ? "4px" : undefined,
                display: "flex",
                flexDirection: "column",
                gap: "1px",
              }}
            >
              <div
                style={{
                  fontSize: "10px",
                  fontWeight: 700,
                  textTransform: "uppercase",
                  letterSpacing: "0.04em",
                  color: "var(--bd-text-muted, #9da5b4)",
                  padding: "3px 8px 2px",
                  userSelect: "none",
                }}
              >
                {group.label}
              </div>
              {group.items.map((item) => {
                const selected = item.id === categoryMeta.id;
                return (
                  <button
                    key={item.id}
                    type="button"
                    role="option"
                    aria-selected={selected}
                    onClick={() => {
                      setOpen(false);
                      onChange?.(item.id);
                    }}
                    style={{
                      display: "flex",
                      alignItems: "center",
                      gap: "8px",
                      width: "100%",
                      textAlign: "left",
                      background: selected ? "var(--bd-bg-hover, #2c313c)" : "transparent",
                      color: selected
                        ? "var(--bd-text-strong, #ffffff)"
                        : "var(--bd-text-primary, #d7dae0)",
                      border: "none",
                      borderRadius: "4px",
                      padding: "5px 8px",
                      fontSize: "12px",
                      cursor: "pointer",
                    }}
                  >
                    <span style={{ display: "inline-flex", color: "var(--bd-link-color, #61afef)" }}>
                      <ThemeIcon name={item.icon} size={13} />
                    </span>
                    <span style={{ flex: 1 }}>{item.label}</span>
                    {selected && <ThemeIcon name="check" size={12} />}
                  </button>
                );
              })}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
