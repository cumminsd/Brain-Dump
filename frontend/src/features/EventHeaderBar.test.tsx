import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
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
});
