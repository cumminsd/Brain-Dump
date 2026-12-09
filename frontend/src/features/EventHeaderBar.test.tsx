import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { EventHeaderBar } from "./EventHeaderBar";

describe("EventHeaderBar", () => {
  it("displays event timestamp and auto-save status without an inline rename button", () => {
    render(
      <EventHeaderBar
        eventPath="events/2026-11-28T10-45-00.md"
        createdAt="2026-11-28T10:45:00"
        saveStatus="saved"
      />,
    );

    expect(screen.getByText(/2026-11-28 10:45/i)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /2026-11-28 10:45/i })).not.toBeInTheDocument();
    expect(screen.getByText(/Auto-saved/i)).toBeInTheDocument();
  });

  it("renders grouped category selector and notifies on category change", () => {
    const onChangeCategory = vi.fn();
    render(
      <EventHeaderBar
        eventPath="events/2026-11-28T10-45-00.md"
        createdAt="2026-11-28T10:45:00"
        category="phone-call"
        onChangeCategory={onChangeCategory}
      />,
    );

    const trigger = screen.getByRole("button", { name: "Event category" });
    expect(trigger).toHaveTextContent("Phone Call");

    fireEvent.click(trigger);

    const groups = screen.getAllByRole("group");
    expect(groups).toHaveLength(3);
    expect(groups.map((g) => g.getAttribute("aria-label"))).toEqual([
      "Meetings",
      "Work & Technical",
      "Capture & Personal",
    ]);
    expect(screen.getAllByRole("option")).toHaveLength(15);

    fireEvent.click(screen.getByRole("option", { name: "Incident" }));
    expect(onChangeCategory).toHaveBeenCalledWith("incident");
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });
});
