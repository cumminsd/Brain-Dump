import { useState, type FormEvent, type KeyboardEvent } from "react";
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
      return { text: "✓ Auto-saved", color: "#98c379" };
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
  const [draftDatetime, setDraftDatetime] = useState(() => toDatetimeLocalValue(createdAt));
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [rescheduleError, setRescheduleError] = useState<string | null>(null);

  const startEditing = () => {
    setDraftDatetime(toDatetimeLocalValue(createdAt));
    setRescheduleError(null);
    setIsEditing(true);
  };

  const cancelEditing = () => {
    setIsEditing(false);
    setRescheduleError(null);
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!draftDatetime) {
      return;
    }
    setIsSubmitting(true);
    setRescheduleError(null);
    try {
      await onRescheduleEvent(eventPath, fromDatetimeLocalValue(draftDatetime));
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
              type="datetime-local"
              aria-label="New event date and time"
              className="bd-input"
              value={draftDatetime}
              onChange={(e) => setDraftDatetime(e.target.value)}
              onKeyDown={handleKeyDown}
              disabled={isSubmitting}
              autoFocus
            />
            <button
              type="submit"
              className="bd-btn bd-btn-primary"
              disabled={isSubmitting || !draftDatetime}
            >
              Reschedule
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
            {formatDisplayTimestamp(createdAt)} ✎
          </button>
        )}

        {rescheduleError ? (
          <span role="alert" className="bd-alert-error">
            {rescheduleError}
          </span>
        ) : null}
      </div>

      {statusInfo ? (
        <span style={{ color: statusInfo.color, fontSize: "11px" }}>{statusInfo.text}</span>
      ) : null}
    </div>
  );
}
