import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { TimelineBlock } from "./TimelineBlock";

describe("TimelineBlock", () => {
  it("renders timeline title, dates, entries, wiki links, and triggers onEditSource on click", () => {
    const onEditSource = vi.fn();
    const onOpenWikiLink = vi.fn();
    const code = [
      "title: Release History",
      "- 2026-11-01 | Kickoff | Started [[Projects/Core]]",
      "- 2026-12-01 | Launch | Live in production",
    ].join("\n");

    render(
      <TimelineBlock
        code={code}
        language="timeline"
        onEditSource={onEditSource}
        onOpenWikiLink={onOpenWikiLink}
      />,
    );

    expect(screen.getByText("Release History")).toBeInTheDocument();
    expect(screen.getByText("2026-11-01")).toBeInTheDocument();
    expect(screen.getByText("Kickoff")).toBeInTheDocument();
    expect(screen.getByText("Launch")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Projects/Core" }));
    expect(onOpenWikiLink).toHaveBeenCalledWith("Projects/Core");
    expect(onEditSource).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId("timeline-block"));
    expect(onEditSource).toHaveBeenCalledTimes(1);
  });

  it("renders an empty state when no timeline entries are present", () => {
    render(<TimelineBlock code="   " language="timeline" />);
    expect(screen.getByText(/No timeline entries/i)).toBeInTheDocument();
  });

  it("renders horizontal orientation and nested sub-milestones", () => {
    const code = [
      "orientation: horizontal",
      "- 2026-11-01 | Phase 1",
      "  - 2026-11-05 | Subtask A | Details",
      "- 2026-12-01 | Phase 2",
    ].join("\n");

    const { container } = render(<TimelineBlock code={code} language="timeline" />);
    expect(container.querySelector(".bd-timeline-list-horizontal")).not.toBeNull();
    expect(container.querySelector(".bd-timeline-sublist")).not.toBeNull();
    expect(screen.getByText("Subtask A")).toBeInTheDocument();
  });
});
