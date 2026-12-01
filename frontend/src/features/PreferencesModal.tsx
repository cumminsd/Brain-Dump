import { useEffect } from "react";
import { ThemeIcon } from "../theme";

export type EventTimeRoundingMinutes = 0 | 5 | 10 | 15 | 30 | 60;

export function roundDateToMinutes(date: Date, minutes: EventTimeRoundingMinutes): Date {
  if (minutes <= 0) {
    return new Date(date.getTime());
  }
  const intervalMs = minutes * 60_000;
  return new Date(Math.round(date.getTime() / intervalMs) * intervalMs);
}

export interface PreferencesModalProps {
  isOpen: boolean;
  eventTimeRounding: EventTimeRoundingMinutes;
  showLineNumbers: boolean;
  onChangeEventTimeRounding: (minutes: EventTimeRoundingMinutes) => void;
  onToggleLineNumbers: (show: boolean) => void;
  onClose: () => void;
}

export function PreferencesModal({
  isOpen,
  eventTimeRounding,
  showLineNumbers,
  onChangeEventTimeRounding,
  onToggleLineNumbers,
  onClose,
}: PreferencesModalProps) {
  useEffect(() => {
    if (!isOpen) return undefined;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        onClose();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [isOpen, onClose]);

  if (!isOpen) {
    return null;
  }

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="Preferences"
      style={{
        position: "fixed",
        inset: 0,
        background: "rgba(0, 0, 0, 0.55)",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        zIndex: 1000,
      }}
      onClick={onClose}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        style={{
          width: "min(460px, 92vw)",
          background: "#21252b",
          border: "1px solid #3e4451",
          borderRadius: "8px",
          padding: "16px",
          color: "#dcdfe4",
          display: "flex",
          flexDirection: "column",
          gap: "14px",
        }}
      >
        <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
          <h2 style={{ margin: 0, fontSize: "15px", fontWeight: 600, display: "flex", alignItems: "center", gap: "8px" }}>
            <ThemeIcon name="settings" size={16} />
            Preferences
          </h2>
          <button
            type="button"
            aria-label="Close Preferences"
            onClick={onClose}
            style={{
              background: "transparent",
              border: "none",
              color: "#9da5b4",
              cursor: "pointer",
              display: "inline-flex",
              alignItems: "center",
            }}
          >
            <ThemeIcon name="close" size={16} />
          </button>
        </div>

        <label style={{ display: "flex", flexDirection: "column", gap: "6px", fontSize: "13px" }}>
          <span style={{ fontWeight: 600 }}>Event start time rounding</span>
          <select
            aria-label="Event start time rounding"
            value={eventTimeRounding}
            onChange={(e) =>
              onChangeEventTimeRounding(Number(e.target.value) as EventTimeRoundingMinutes)
            }
            style={{
              background: "#181a1f",
              color: "#dcdfe4",
              border: "1px solid #3e4451",
              borderRadius: "4px",
              padding: "6px 8px",
              fontSize: "13px",
            }}
          >
            <option value={0}>Exact current time (no rounding)</option>
            <option value={5}>Nearest 5 minutes</option>
            <option value={10}>Nearest 10 minutes</option>
            <option value={15}>Quarter-hour (15 minutes)</option>
            <option value={30}>Half-hour (30 minutes)</option>
            <option value={60}>Hour (60 minutes)</option>
          </select>
          <span style={{ fontSize: "11px", color: "#9da5b4" }}>
            Rounds newly created event timestamps to the selected interval.
          </span>
        </label>

        <label
          style={{
            display: "flex",
            alignItems: "center",
            gap: "8px",
            cursor: "pointer",
            fontSize: "13px",
          }}
        >
          <input
            type="checkbox"
            checked={showLineNumbers}
            onChange={(e) => onToggleLineNumbers(e.target.checked)}
          />
          <span>Show editor line numbers</span>
        </label>

        <div style={{ display: "flex", justifyContent: "flex-end", marginTop: "4px" }}>
          <button
            type="button"
            onClick={onClose}
            style={{
              background: "#2c313c",
              color: "#dcdfe4",
              border: "1px solid #3e4451",
              borderRadius: "4px",
              padding: "6px 14px",
              cursor: "pointer",
              fontSize: "12px",
            }}
          >
            Done
          </button>
        </div>
      </div>
    </div>
  );
}
