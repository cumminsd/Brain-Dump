import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { App, type SystemGateway } from "./App";

describe("Brain Dump Workspace Shell", () => {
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

  it("surfaces error state in the status bar when gateway.getHealthStatus rejects", async () => {
    const failingGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockRejectedValue(new Error("backend offline")),
    };

    render(<App gateway={failingGateway} />);

    expect(await screen.findByText(/Error: backend offline/i)).toBeInTheDocument();
    expect(screen.getByText(/Unsaved Changes/i)).toBeInTheDocument();
  });

  it("renders detached window banner when windowId query parameter is non-main", async () => {
    window.history.replaceState({}, "", "/?windowId=detached-2");
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0",
        ready: true,
        checkedAt: "2026-11-28T13:15:00Z",
      }),
    };

    render(<App gateway={fakeGateway} />);

    expect(await screen.findByText(/Detached Workspace Window \(detached-2\)/i)).toBeInTheDocument();
    window.history.replaceState({}, "", "/");
  });
});
