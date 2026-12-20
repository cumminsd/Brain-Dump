import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { CalendarPanel } from "./CalendarPanel";

describe("CalendarPanel", () => {
  it("renders month grid, event dots, selected-day events, and opens daily note", () => {
    const onOpenUri = vi.fn();
    const onContextMenu = vi.fn();

    render(
      <CalendarPanel
        todayDate="2026-12-07"
        timeFormat="24h"
        files={[
          {
            path: "events/2026-12-07T09-30-00.md",
            name: "2026-12-07T09-30-00.md",
            title: "Standup",
          },
          {
            path: "events/2026-12-07T14-00-00.md",
            name: "2026-12-07T14-00-00.md",
            title: "Design Sync",
          },
        ]}
        onOpenUri={onOpenUri}
        onOpenItemContextMenu={onContextMenu}
      />,
    );

    expect(screen.getByTestId("calendar-dot-2026-12-07")).toBeInTheDocument();
    expect(screen.getByText("Events · 2026-12-07")).toBeInTheDocument();
    expect(screen.getByText("Standup")).toBeInTheDocument();
    expect(screen.getByText("Design Sync")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Open Daily Note (2026-12-07)" }));
    expect(onOpenUri).toHaveBeenCalledWith("daily://2026-12-07", "2026-12-07");

    fireEvent.click(screen.getByText("Standup"));
    expect(onOpenUri).toHaveBeenCalledWith(
      "events/2026-12-07T09-30-00.md",
      "2026-12-07T09-30-00.md",
    );
  });

  it("disables the Open Daily Note button when the selected day has no events", () => {
    const onOpenUri = vi.fn();

    render(
      <CalendarPanel
        todayDate="2026-12-07"
        timeFormat="24h"
        files={[]}
        onOpenUri={onOpenUri}
        onOpenItemContextMenu={vi.fn()}
      />,
    );

    const btn = screen.getByRole("button", { name: "Open Daily Note (2026-12-07)" });
    expect(btn).toBeDisabled();
    fireEvent.click(btn);
    expect(onOpenUri).not.toHaveBeenCalled();
  });

  it("renders event category icon on calendar event items", () => {
    render(
      <CalendarPanel
        todayDate="2026-12-07"
        timeFormat="24h"
        files={[
          {
            path: "events/2026-12-07T09-30-00.md",
            name: "2026-12-07T09-30-00.md",
            title: "Incident Review",
            category: "incident",
          },
        ]}
        onOpenUri={vi.fn()}
        onOpenItemContextMenu={vi.fn()}
      />,
    );

    const icon = screen.getByTestId("calendar-event-category-icon");
    expect(icon).toHaveAttribute(
      "aria-label",
      "Category: Incident",
    );
    expect(icon).toHaveStyle({ color: "var(--bd-link-color, #61afef)" });
  });

  it("prefers backend-provided eventDate and eventTime over filename regex", () => {
    render(
      <CalendarPanel
        todayDate="2026-12-07"
        timeFormat="24h"
        files={[
          {
            path: "events/custom-slug.md",
            name: "custom-slug.md",
            title: "Backend Dated Event",
            eventDate: "2026-12-07",
            eventTime: "16:45",
          },
        ]}
        onOpenUri={vi.fn()}
        onOpenItemContextMenu={vi.fn()}
      />,
    );

    expect(screen.getByText("Backend Dated Event")).toBeInTheDocument();
    expect(screen.getByText("16:45")).toBeInTheDocument();
  });
});
