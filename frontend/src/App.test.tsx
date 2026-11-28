import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { App, type SystemGateway } from "./App";

describe("Brain Dump Phase 0 Workspace Shell", () => {
  it("renders workspace chrome and status bar from injected SystemGateway", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0",
        ready: true,
        checkedAt: "2026-11-28T13:15:00Z",
      }),
    };

    render(<App gateway={fakeGateway} />);

    expect(screen.getByRole("banner")).toHaveTextContent("Brain Dump");
    expect(screen.getByLabelText("Activity Rail")).toBeInTheDocument();
    expect(await screen.findByText(/Status: Ready/i)).toBeInTheDocument();
    expect(fakeGateway.getHealthStatus).toHaveBeenCalledTimes(1);
  });
});
