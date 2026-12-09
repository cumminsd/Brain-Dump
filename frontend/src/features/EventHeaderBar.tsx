import { ThemeIcon } from "../theme";
import { formatDisplayTimestamp } from "./dateHelpers";
import { EventCategorySelect } from "./EventCategorySelect";
import type { EventHeaderBarProps } from "./types";

function renderSaveStatusLabel(
  saveStatus: EventHeaderBarProps["saveStatus"],
  errorMessage?: string,
): { text: string; color: string } | null {
  switch (saveStatus) {
    case "saved":
      return { text: "Auto-saved", color: "var(--bd-success-text, #98c379)" };
    case "saving":
      return { text: "Saving...", color: "var(--bd-warning-text, #e5c07b)" };
    case "unsaved":
      return { text: "Unsaved changes", color: "var(--bd-warning-text, #e5c07b)" };
    case "error":
      return { text: errorMessage || "Save error", color: "var(--bd-danger-text, #e06c75)" };
    default:
      return null;
  }
}

export function EventHeaderBar({
  createdAt,
  category,
  onChangeCategory,
  saveStatus = "saved",
  errorMessage,
}: EventHeaderBarProps) {
  const statusInfo = renderSaveStatusLabel(saveStatus, errorMessage);

  return (
    <div className="bd-event-header-bar">
      <div className="bd-feature-controls" style={{ gap: "10px" }}>
        <span style={{ color: "var(--bd-text-strong, #ffffff)", fontWeight: 600 }}>
          {formatDisplayTimestamp(createdAt)}
        </span>

        <EventCategorySelect category={category} onChange={onChangeCategory} />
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
