import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { App, type SystemGateway } from "./App";

describe("Brain Dump Phase 1 Workspace Shell", () => {
  it("renders Dockview workspace, collapsible rail, and status bar from injected SystemGateway", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0",
        ready: true,
        checkedAt: "2026-11-28T13:15:00Z",
      }),
    };

    render(<App gateway={fakeGateway} />);

    expect(screen.getByTestId("status-mind-name")).toHaveTextContent("Work Mind");
    expect(screen.getByLabelText("Activity Rail")).toBeInTheDocument();
    expect(await screen.findByText(/Format Verified/i)).toBeInTheDocument();
    expect(fakeGateway.getHealthStatus).toHaveBeenCalledTimes(1);
  });
});
