import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { PrintDocumentView } from "./PrintDocumentView";
import type { PrintDocumentTarget } from "./types";

const noteTarget: PrintDocumentTarget = {
  kind: "note",
  path: "Notes/Alpha.md",
  title: "Alpha",
  markdown: "# Alpha\n\nCore specification.",
  sortOrder: "newest",
  linkedEvents: [
    {
      id: "evt-1",
      path: "events/2026-12-09T09-00.md",
      title: "Kickoff",
      createdAt: "2026-12-09T09:00:00",
      category: "online-meeting",
      body: [
        "### Agenda",
        "Discussed **Q1** priorities.",
        ...Array.from({ length: 22 }, (_, i) => `Line ${i + 3}`),
      ].join("\n"),
      todos: [{ id: "t1", text: "Send notes", completed: false }],
    },
    {
      id: "evt-2",
      path: "events/2026-12-10T10-00.md",
      title: "Follow-up",
      createdAt: "2026-12-10T10:00:00",
      category: "Call",
      body: "Quick sync.",
    },
  ],
};

describe("PrintDocumentView", () => {
  it("renders only the note body when noteMode is note-only", () => {
    render(
      <PrintDocumentView
        target={noteTarget}
        noteMode="note-only"
        dailyMode="full-events"
      />,
    );

    expect(screen.getByText("Core specification.")).toBeInTheDocument();
    expect(screen.queryByTestId("print-events-section")).not.toBeInTheDocument();
    expect(screen.queryByText("Kickoff")).not.toBeInTheDocument();
  });

  it("renders event summaries when noteMode is note-event-summaries", () => {
    render(
      <PrintDocumentView
        target={noteTarget}
        noteMode="note-event-summaries"
        dailyMode="full-events"
      />,
    );

    expect(screen.getByTestId("print-events-section")).toBeInTheDocument();
    const summaries = screen.getAllByTestId("print-event-summary");
    expect(summaries).toHaveLength(2);
    // Newest first
    expect(summaries[0]).toHaveTextContent("Follow-up");
    expect(summaries[1]).toHaveTextContent("Kickoff");
    // Rendered as formatted Markdown (heading + bold), not raw ### / ** syntax
    expect(summaries[1].querySelector("h3")).toHaveTextContent("Agenda");
    expect(summaries[1].querySelector(".bd-print-event-body strong")).toHaveTextContent("Q1");
    expect(summaries[1]).not.toHaveTextContent("### Agenda");
    // Truncated at summary line limit (20 lines)
    expect(summaries[1]).not.toHaveTextContent("Line 24");
    expect(summaries[1]).toHaveTextContent("Send notes");
  });

  it("renders full untruncated events when noteMode is note-full-events", () => {
    render(
      <PrintDocumentView
        target={noteTarget}
        noteMode="note-full-events"
        dailyMode="full-events"
      />,
    );

    const fullCards = screen.getAllByTestId("print-event-full");
    expect(fullCards).toHaveLength(2);
    expect(screen.getByText(/Line 24/)).toBeInTheDocument();
  });

  it("renders an event as is with header metadata and full markdown body", () => {
    const eventTarget: PrintDocumentTarget = {
      kind: "event",
      path: "events/2026-12-10T14-30.md",
      title: "2026-12-10T14-30",
      createdAt: "2026-12-10T14:30:00",
      category: "online-meeting",
      markdown: "---\ncreated_at: 2026-12-10T14:30:00\ncategory: online-meeting\n---\n\n# Design Review\n\nApproved architecture.",
    };

    render(
      <PrintDocumentView
        target={eventTarget}
        noteMode="note-only"
        dailyMode="full-events"
      />,
    );

    expect(screen.getByTestId("print-event-header")).toHaveTextContent("Online Meeting");
    expect(screen.getByRole("heading", { level: 1, name: "Design Review" })).toBeInTheDocument();
    expect(screen.getByText("Approved architecture.")).toBeInTheDocument();
  });

  it("renders daily notes in either event-summaries or full-events mode", () => {
    const dailyTarget: PrintDocumentTarget = {
      kind: "daily",
      date: "2026-12-10",
      sortOrder: "oldest",
      events: [
        {
          id: "d1",
          path: "events/2026-12-10T09-00.md",
          title: "Morning Standup",
          createdAt: "2026-12-10T09:00:00",
          category: "online-meeting",
          body: Array.from({ length: 25 }, (_, i) => `Daily line ${i + 1}`).join("\n"),
        },
      ],
    };

    const { rerender } = render(
      <PrintDocumentView
        target={dailyTarget}
        noteMode="note-only"
        dailyMode="event-summaries"
      />,
    );

    expect(screen.getByRole("heading", { level: 1, name: "2026-12-10" })).toBeInTheDocument();
    expect(screen.getAllByTestId("print-event-summary")).toHaveLength(1);
    expect(screen.queryByText(/Daily line 25/)).not.toBeInTheDocument();

    rerender(
      <PrintDocumentView
        target={dailyTarget}
        noteMode="note-only"
        dailyMode="full-events"
      />,
    );

    expect(screen.getAllByTestId("print-event-full")).toHaveLength(1);
    expect(screen.getByText(/Daily line 25/)).toBeInTheDocument();
  });
});
