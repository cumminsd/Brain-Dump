import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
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

  it("routes daily:// and todos://board tabs to DailyNoteView and TodoBoardView", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0",
        ready: true,
        checkedAt: "2026-11-28T13:15:00Z",
      }),
    };

    const { container } = render(<App gateway={fakeGateway} />);
    expect(await screen.findByText(/Format Verified/i)).toBeInTheDocument();

    // Open Today's Virtual Daily Note via Activity Rail Calendar -> Open Today's Virtual Daily Note
    const calendarBtn = screen.getByRole("button", { name: "Calendar" });
    fireEvent.click(calendarBtn);
    const openTodayBtn = await screen.findByRole("button", { name: /Open Today's Virtual Daily Note/i });
    fireEvent.click(openTodayBtn);
    expect(await screen.findByText("Read-Only")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: /^Daily Note /i })).toBeInTheDocument();

    // Open Todos board tab via initialPanes and verify TodoBoardView renders
    render(
      <App
        gateway={fakeGateway}
        initialPanes={[
          {
            paneId: "pane-1",
            tabs: [
              {
                tabId: "tab-todos",
                uri: "todos://board",
                title: "Todos",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );
    expect(await screen.findByText(/Work Mind Todos/i)).toBeInTheDocument();
    expect(container).toBeTruthy();
  });
});
