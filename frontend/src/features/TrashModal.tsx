import { useEffect } from "react";
import { ThemeIcon } from "../theme/icons";

export interface TrashItemEntry {
  id: string;
  originalPath: string;
  kind: string;
  sizeBytes: number;
  deletedAt: string;
  purgeAfter: string;
}

export interface TrashModalProps {
  open: boolean;
  loading?: boolean;
  items: TrashItemEntry[];
  onRestore: (trashId: string) => void;
  onClose: () => void;
}

export function TrashModal({
  open,
  loading = false,
  items,
  onRestore,
  onClose,
}: TrashModalProps) {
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
      aria-label="Trash"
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
          width: "min(560px, 92vw)",
          maxHeight: "82vh",
          overflowY: "auto",
          background: "var(--bd-bg-panel, #21252b)",
          border: "1px solid var(--bd-border-strong, #3e4451)",
          borderRadius: "8px",
          boxShadow: "0 16px 40px rgba(0, 0, 0, 0.55)",
          padding: "16px",
          display: "flex",
          flexDirection: "column",
          gap: "12px",
        }}
      >
        <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
          <h2 style={{ margin: 0, fontSize: "15px", fontWeight: 600, display: "inline-flex", alignItems: "center", gap: "8px" }}>
            <ThemeIcon name="trash" size={15} /> Trash
          </h2>
          <button
            type="button"
            aria-label="Close Trash"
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

        {loading ? (
          <div style={{ padding: "16px", textAlign: "center", color: "var(--bd-text-muted, #9da5b4)", fontSize: "12px" }}>
            Loading trash...
          </div>
        ) : items.length === 0 ? (
          <div style={{ padding: "16px", textAlign: "center", color: "var(--bd-text-faint, #5c6370)", fontSize: "12px" }}>
            Trash is empty.
          </div>
        ) : (
          <div style={{ display: "flex", flexDirection: "column", gap: "6px" }}>
            {items.map((item) => (
              <div
                key={item.id}
                style={{
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "center",
                  gap: "12px",
                  padding: "8px 10px",
                  borderRadius: "6px",
                  background: "var(--bd-bg-app, #181a1f)",
                  border: "1px solid var(--bd-border, #282c34)",
                  fontSize: "12px",
                }}
              >
                <div style={{ minWidth: 0 }}>
                  <div
                    style={{
                      fontWeight: 500,
                      color: "var(--bd-text, #dcdfe4)",
                      overflow: "hidden",
                      textOverflow: "ellipsis",
                      whiteSpace: "nowrap",
                    }}
                  >
                    {item.originalPath}
                  </div>
                  <div style={{ fontSize: "11px", color: "var(--bd-text-faint, #5c6370)" }}>
                    {item.sizeBytes} bytes • Deleted {item.deletedAt.slice(0, 10)}
                  </div>
                </div>
                <button
                  type="button"
                  onClick={() => onRestore(item.id)}
                  style={{
                    background: "var(--bd-bg-panel, #21252b)",
                    color: "var(--bd-text, #dcdfe4)",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    borderRadius: "4px",
                    padding: "4px 10px",
                    cursor: "pointer",
                    fontSize: "12px",
                    flexShrink: 0,
                  }}
                >
                  Restore
                </button>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
