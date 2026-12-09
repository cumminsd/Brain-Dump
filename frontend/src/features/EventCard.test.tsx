import { EditorView } from "@codemirror/view";
import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { EventCard } from "./EventCard";
import type { DailyEventEntry } from "./types";

function makeEvent(overrides: Partial<DailyEventEntry> = {}): DailyEventEntry {
  return {
    id: "evt-1",
    path: "events/2026-11-28T09-30-00.md",
    title: "Morning Standup",
    createdAt: "2026-11-28T09:30:00",
    body: "Discussed roadmap and blockers.",
    links: ["[[Project-Alpha]]"],
    todos: [
      {
        id: "todo-1",
        text: "Send notes",
        completed: false,
        category: "work",
        due: "2026-11-29",
      },
    ],
    ...overrides,
  };
}

describe("EventCard", () => {
  it("renders title, timestamp, body, links, and todos with callbacks", () => {
    const onOpenEvent = vi.fn();
    const onToggleTodo = vi.fn();
    const event = makeEvent();

    render(
      <EventCard
        event={event}
        isCompleted={(_id, initial) => initial}
        onToggleTodo={onToggleTodo}
        onOpenEvent={onOpenEvent}
      />,
    );

    expect(screen.getByText("Morning Standup")).toBeInTheDocument();
    expect(screen.getByText("Discussed roadmap and blockers.")).toBeInTheDocument();
    expect(screen.getByText("[[Project-Alpha]]")).toBeInTheDocument();
    expect(screen.getByText("Send notes")).toBeInTheDocument();
    expect(screen.getByText("work")).toBeInTheDocument();
    expect(screen.getByText("due: 2026-11-29")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Morning Standup" }));
    fireEvent.click(screen.getByRole("button", { name: "Open Event Tab" }));
    expect(onOpenEvent).toHaveBeenCalledTimes(2);
    expect(onOpenEvent).toHaveBeenCalledWith(event.path);

    const checkbox = screen.getByRole("checkbox", { name: "Toggle todo Send notes" });
    expect(checkbox).not.toBeChecked();
    fireEvent.click(checkbox);
    expect(onToggleTodo).toHaveBeenCalledWith("todo-1", true);
  });

  it("formats timestamp with date when showDate is true and reflects isCompleted override", () => {
    const event = makeEvent();
    const { container } = render(
      <EventCard
        event={event}
        showDate
        testId="linked-event-card"
        isCompleted={() => true}
        onToggleTodo={() => undefined}
        onOpenEvent={() => undefined}
      />,
    );

    expect(screen.getByTestId("linked-event-card")).toBeInTheDocument();
    expect(container.querySelector(".bd-pill")?.textContent).toBe("2026-11-28 09:30");
    expect(screen.getByRole("checkbox", { name: "Toggle todo Send notes" })).toBeChecked();
    expect(container.querySelector(".bd-todo-row--completed")).not.toBeNull();
  });

  it("truncates long bodies until clicked to expand and collapses on second click or blur", () => {
    const longLines = Array.from({ length: 70 }, (_, i) => `Line ${i + 1}`).join("\n");
    const event = makeEvent({ body: longLines, todos: [], links: [] });
    const { container } = render(
      <EventCard
        event={event}
        isCompleted={(_id, initial) => initial}
        onToggleTodo={() => undefined}
        onOpenEvent={() => undefined}
      />,
    );

    const bodyEl = container.querySelector(".bd-event-card-body") as HTMLElement;
    expect(bodyEl).toHaveStyle({ overflowY: "hidden" });
    const getBodyDoc = () => EditorView.findFromDOM(bodyEl.querySelector(".cm-content")!)!.state.doc.toString();
    expect(getBodyDoc()).toContain("Line 60");
    expect(getBodyDoc()).not.toContain("Line 61");

    // Expand on click
    fireEvent.click(bodyEl);
    expect(bodyEl).toHaveStyle({ overflowY: "auto" });
    expect(getBodyDoc()).toContain("Line 70");

    // Collapse on second click
    fireEvent.click(bodyEl);
    expect(bodyEl).toHaveStyle({ overflowY: "hidden" });
    expect(getBodyDoc()).not.toContain("Line 70");

    // Re-expand and collapse on blur leaving the body container
    fireEvent.click(bodyEl);
    expect(bodyEl).toHaveStyle({ overflowY: "auto" });
    fireEvent.blur(bodyEl, { relatedTarget: document.body });
    expect(bodyEl).toHaveStyle({ overflowY: "hidden" });
  });

  it("does not toggle body expansion when clicking interactive elements inside the body", () => {
    const event = makeEvent({ body: "Short body" });
    const { container } = render(
      <EventCard
        event={event}
        isCompleted={(_id, initial) => initial}
        onToggleTodo={() => undefined}
        onOpenEvent={() => undefined}
      />,
    );

    const bodyEl = container.querySelector(".bd-event-card-body") as HTMLElement;
    fireEvent.click(screen.getByRole("checkbox", { name: "Toggle todo Send notes" }));
    expect(bodyEl).toHaveStyle({ overflowY: "hidden" });
  });

  it("highlights search matches in title and body and marks active match", () => {
    const event = makeEvent({
      title: "Alpha Review",
      body: "Review alpha notes and alpha tasks",
    });
    const { container } = render(
      <EventCard
        event={event}
        isCompleted={(_id, initial) => initial}
        onToggleTodo={() => undefined}
        onOpenEvent={() => undefined}
        searchQuery="alpha"
        searchCaseSensitive={false}
        activeSearchMatchInCard={1}
      />,
    );

    const marks = Array.from(container.querySelectorAll(".bd-search-match"));
    expect(marks).toHaveLength(3);
    expect(marks[0]).not.toHaveClass("bd-search-match-active");
    expect(marks[1]).toHaveClass("bd-search-match-active");
    expect(marks[2]).not.toHaveClass("bd-search-match-active");
  });

  it("renders event body using read-only live-preview editor instead of raw markdown text", () => {
    const event = makeEvent({
      body: "# Standup Heading\n\nFollow up with **Alex**",
      todos: [],
      links: [],
    });
    const { container } = render(
      <EventCard
        event={event}
        isCompleted={(_id, initial) => initial}
        onToggleTodo={() => undefined}
        onOpenEvent={() => undefined}
      />,
    );

    const cmEditor = container.querySelector(".bd-event-card-body .cm-editor");
    expect(cmEditor).not.toBeNull();
    const contentEl = cmEditor?.querySelector(".cm-content");
    expect(contentEl?.getAttribute("contenteditable")).toBe("false");
    // Live preview hides raw markdown tokens even on line 1 when read-only
    expect(container.querySelector(".cm-bd-h1")?.textContent).toBe("Standup Heading");
    expect(contentEl?.textContent).toContain("Follow up with Alex");
    expect(contentEl?.textContent).not.toContain("**Alex**");
  });

  it("auto-enables scrolling when activeSearchMatchInCard is set and re-locks it when cleared", () => {
    const event = makeEvent({ body: "Match here", todos: [], links: [] });
    const { container, rerender } = render(
      <EventCard
        event={event}
        isCompleted={(_id, initial) => initial}
        onToggleTodo={() => undefined}
        onOpenEvent={() => undefined}
        searchQuery="Match"
        activeSearchMatchInCard={null}
      />,
    );

    const bodyEl = container.querySelector(".bd-event-card-body") as HTMLElement;
    expect(bodyEl).toHaveStyle({ overflowY: "hidden" });

    rerender(
      <EventCard
        event={event}
        isCompleted={(_id, initial) => initial}
        onToggleTodo={() => undefined}
        onOpenEvent={() => undefined}
        searchQuery="Match"
        activeSearchMatchInCard={0}
      />,
    );
    expect(bodyEl).toHaveStyle({ overflowY: "auto" });

    rerender(
      <EventCard
        event={event}
        isCompleted={(_id, initial) => initial}
        onToggleTodo={() => undefined}
        onOpenEvent={() => undefined}
        searchQuery=""
        activeSearchMatchInCard={null}
      />,
    );
    expect(bodyEl).toHaveStyle({ overflowY: "hidden" });
  });

  it("renders event category icon with accessible label", () => {
    const event = makeEvent({ category: "doctor-medical" });
    render(
      <EventCard
        event={event}
        isCompleted={(_id, initial) => initial}
        onToggleTodo={() => undefined}
        onOpenEvent={() => undefined}
      />,
    );

    const icon = screen.getByTestId("event-category-icon");
    expect(icon).toHaveAttribute("aria-label", "Category: Doctor / Medical");
    expect(icon).toHaveStyle({ color: "var(--bd-link-color, #61afef)" });
  });
});
