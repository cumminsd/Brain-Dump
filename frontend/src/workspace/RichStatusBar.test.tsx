import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { RichStatusBar } from "./RichStatusBar";

describe("RichStatusBar — Mind, WAL, Sync Conflict, Recorder, Todo, Trash, Format & Signed Updater", () => {
  it("renders all status indicators and invokes conflict & signed update callbacks", () => {
    const onOpenConflictModal = vi.fn();
    const onApplySignedUpdate = vi.fn();

    render(
      <RichStatusBar
        mindName="Work Mind"
        saveState="saved"
        walActive={true}
        syncStatus={{
          state: "conflict",
          label: "1 Sync Conflict",
          conflictCount: 1,
        }}
        recordingTimer="14:22"
        openTodoCount={4}
        assetTrashSummary="Assets: Clean (2 in 7d trash)"
        formatStatus={{ ok: true, message: "Format OK" }}
        undockedWindowCount={1}
        signedUpdateReady={{ version: "0.2.0", verified: true }}
        onOpenConflictModal={onOpenConflictModal}
        onApplySignedUpdate={onApplySignedUpdate}
      />,
    );

    expect(screen.getByText(/Work Mind/i)).toBeInTheDocument();
    expect(screen.getByText(/Saved \(WAL Active\)/i)).toBeInTheDocument();
    expect(screen.getByText(/14:22/)).toBeInTheDocument();
    expect(screen.getByText(/4 Open Todos/i)).toBeInTheDocument();
    expect(screen.getByText(/Assets: Clean \(2 in 7d trash\)/i)).toBeInTheDocument();
    expect(screen.getByText(/Format OK/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /1 Sync Conflict/i }));
    expect(onOpenConflictModal).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: /Update v0\.2\.0 Ready/i }));
    expect(onApplySignedUpdate).toHaveBeenCalledWith("0.2.0");
  });
});
