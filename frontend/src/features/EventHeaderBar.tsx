import { useState, type FormEvent, type KeyboardEvent } from "react";
import { ThemeIcon } from "../theme";
import {
  formatDisplayTimestamp,
  fromDatetimeLocalValue,
  toDatetimeLocalValue,
} from "./dateHelpers";
import type { EventHeaderBarProps } from "./types";

function renderSaveStatusLabel(
  saveStatus: EventHeaderBarProps["saveStatus"],
  errorMessage?: string,
): { text: string; color: string } | null {
  switch (saveStatus) {
    case "saved":
      return { text: "Auto-saved", color: "#98c379" };
    case "saving":
      return { text: "Saving...", color: "#e5c07b" };
    case "unsaved":
      return { text: "Unsaved changes", color: "#e5c07b" };
    case "error":
      return { text: errorMessage || "Save error", color: "#e06c75" };
    default:
      return null;
  }
}

export function EventHeaderBar({
  eventPath,
  createdAt,
  onRescheduleEvent,
  saveStatus = "saved",
  errorMessage,
}: EventHeaderBarProps) {
  const [isEditing, setIsEditing] = useState(false);
  const initialLocal = toDatetimeLocalValue(createdAt);
  const [draftDate, setDraftDate] = useState(() => initialLocal.slice(0, 10));
  const [draftTime, setDraftTime] = useState(() => initialLocal.slice(11, 16) || "00:00");
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [rescheduleError, setRescheduleError] = useState<string | null>(null);

  const startEditing = () => {
    const localVal = toDatetimeLocalValue(createdAt);
    setDraftDate(localVal.slice(0, 10));
    setDraftTime(localVal.slice(11, 16) || "00:00");
    setRescheduleError(null);
    setIsEditing(true);
  };

  const cancelEditing = () => {
    setIsEditing(false);
    setRescheduleError(null);
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!draftDate || !draftTime) {
      return;
    }
    setIsSubmitting(true);
    setRescheduleError(null);
    try {
      await onRescheduleEvent(eventPath, fromDatetimeLocalValue(`${draftDate}T${draftTime}`));
      setIsEditing(false);
    } catch (err) {
      setRescheduleError(err instanceof Error ? err.message : "Failed to reschedule event");
    } finally {
      setIsSubmitting(false);
    }
  };

  const handleKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Escape") {
      e.preventDefault();
      cancelEditing();
    }
  };

  const statusInfo = renderSaveStatusLabel(saveStatus, errorMessage);

  return (
    <div className="bd-event-header-bar">
      <div className="bd-feature-controls">
        {isEditing ? (
          <form onSubmit={(e) => void handleSubmit(e)} className="bd-feature-controls">
            <input
              type="date"
              aria-label="New event date"
              className="bd-input"
              value={draftDate}
              onChange={(e) => setDraftDate(e.target.value)}
              onKeyDown={handleKeyDown}
              disabled={isSubmitting}
              autoFocus
            />
            <input
              type="time"
              step="60"
              aria-label="New event time"
              className="bd-input"
              value={draftTime}
              onChange={(e) => setDraftTime(e.target.value)}
              onKeyDown={handleKeyDown}
              disabled={isSubmitting}
            />
            <button
              type="submit"
              className="bd-btn bd-btn-primary"
              disabled={isSubmitting || !draftDate || !draftTime}
            >
              Rename
            </button>
            <button
              type="button"
              className="bd-btn"
              onClick={cancelEditing}
              disabled={isSubmitting}
            >
              Cancel
            </button>
          </form>
        ) : (
          <button
            type="button"
            className="bd-btn-link"
            title="Click to reschedule Event & update all links"
            onClick={startEditing}
          >
            <span style={{ display: "inline-flex", alignItems: "center", gap: "5px" }}>
              {formatDisplayTimestamp(createdAt)} <ThemeIcon name="edit" size={12} />
            </span>
          </button>
        )}

        {rescheduleError ? (
          <span role="alert" className="bd-alert-error">
            {rescheduleError}
          </span>
        ) : null}
      </div>

      {statusInfo ? (
        <span style={{ color: statusInfo.color, fontSize: "11px", display: "inline-flex", alignItems: "center", gap: "4px" }}>
          {saveStatus === "saved" ? <ThemeIcon name="check" size={12} /> : null}
          {statusInfo.text}
        </span>
      ) : null}
    </div>
  );
}
