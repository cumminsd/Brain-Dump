import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { PrintDocumentModal } from "./PrintDocumentModal";
import type { PrintDocumentTarget } from "./types";

const noteTarget: PrintDocumentTarget = {
  kind: "note",
  path: "Notes/Alpha.md",
  title: "Alpha",
  markdown: "# Alpha\n\nBody text.",
  sortOrder: "newest",
  linkedEvents: [
    {
      id: "e1",
      path: "events/2026-12-10T09-00.md",
      title: "Sync",
      createdAt: "2026-12-10T09:00:00",
      body: "Line 1\nLine 2\nLine 3\nLine 4\nLine 5 full",
    },
  ],
};

describe("PrintDocumentModal", () => {
  it("lets the user switch Note print options and triggers onPrint", () => {
    const onPrint = vi.fn();
    const onClose = vi.fn();

    render(
      <PrintDocumentModal
        open={true}
        target={noteTarget}
        onClose={onClose}
        onPrint={onPrint}
      />,
    );

    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(screen.getByLabelText("Just the note")).toBeInTheDocument();
    expect(screen.getByLabelText("Note + event summaries")).toBeInTheDocument();
    expect(screen.getByLabelText("Note + full events")).toBeInTheDocument();

    // Default for Notes is note-event-summaries
    expect(screen.getByLabelText("Note + event summaries")).toBeChecked();

    fireEvent.click(screen.getByLabelText("Just the note"));
    expect(screen.queryByTestId("print-events-section")).not.toBeInTheDocument();

    fireEvent.click(screen.getByLabelText("Note + full events"));
    expect(screen.getAllByText(/Line 5 full/).length).toBeGreaterThanOrEqual(1);

    fireEvent.click(screen.getByRole("button", { name: /Print \/ Save as PDF/i }));
    expect(onPrint).toHaveBeenCalledTimes(1);
  });

  it("shows summary vs full event options for Daily Notes", () => {
    const dailyTarget: PrintDocumentTarget = {
      kind: "daily",
      date: "2026-12-10",
      sortOrder: "oldest",
      events: [
        {
          id: "e1",
          path: "events/2026-12-10T09-00.md",
          title: "Standup",
          createdAt: "2026-12-10T09:00:00",
          body: "Hello",
        },
      ],
    };

    render(
      <PrintDocumentModal
        open={true}
        target={dailyTarget}
        onClose={vi.fn()}
        onPrint={vi.fn()}
      />,
    );

    expect(screen.getByLabelText("Event summaries")).toBeInTheDocument();
    expect(screen.getByLabelText("Full events")).toBeInTheDocument();
    expect(screen.getByLabelText("Full events")).toBeChecked();
  });

  it("sets document.title to the formatted filename during window.print() and restores it on afterprint", () => {
    const prevTitle = document.title;
    document.title = "Brain Dump";
    let titleDuringPrint = "";
    const printSpy = vi.spyOn(window, "print").mockImplementation(() => {
      titleDuringPrint = document.title;
    });

    try {
      render(
        <PrintDocumentModal
          open={true}
          target={noteTarget}
          onClose={vi.fn()}
        />,
      );

      fireEvent.click(screen.getByRole("button", { name: /Print \/ Save as PDF/i }));
      expect(printSpy).toHaveBeenCalledTimes(1);
      expect(titleDuringPrint).toBe("Alpha");

      fireEvent(window, new Event("afterprint"));
      expect(document.title).toBe("Brain Dump");
    } finally {
      printSpy.mockRestore();
      document.title = prevTitle;
    }
  });

  it("calls onExportPDF with <formatted>.pdf, remembers last directory, and closes on success", async () => {
    window.localStorage.removeItem("braindump.lastPdfExportDir");
    const onExportPDF = vi
      .fn()
      .mockResolvedValueOnce(null)
      .mockResolvedValueOnce("/tmp/exports/Alpha.pdf")
      .mockResolvedValueOnce("/tmp/exports/Alpha2.pdf");
    const onClose = vi.fn();

    render(
      <PrintDocumentModal
        open={true}
        target={noteTarget}
        onClose={onClose}
        onExportPDF={onExportPDF}
      />,
    );

    const btn = screen.getByRole("button", { name: /Save as PDF/i });
    fireEvent.click(btn);
    await vi.waitFor(() => {
      expect(onExportPDF).toHaveBeenCalledWith("Alpha.pdf", "");
    });
    expect(onClose).not.toHaveBeenCalled();

    await vi.waitFor(() => {
      expect(btn).not.toBeDisabled();
    });
    fireEvent.click(btn);
    await vi.waitFor(() => {
      expect(onClose).toHaveBeenCalledTimes(1);
    });

    await vi.waitFor(() => {
      expect(btn).not.toBeDisabled();
    });
    fireEvent.click(btn);
    await vi.waitFor(() => {
      expect(onExportPDF).toHaveBeenLastCalledWith("Alpha.pdf", "/tmp/exports");
    });
  });
});
