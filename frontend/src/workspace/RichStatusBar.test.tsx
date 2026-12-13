import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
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
        appVersion="0.1.1-dev"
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
    const footer = screen.getByRole("contentinfo", { name: "Workspace Status Bar" });
    expect(footer.children[0]).toHaveTextContent(/Work Mind/i);
    expect(footer.children[1]).toHaveTextContent(/Saved \(WAL Active\)/i);
    expect(footer.children[1]).toHaveTextContent(/1 Sync Conflict/i);
    expect(footer.children[1]).toHaveTextContent(/Assets: Clean \(2 in 7d trash\)/i);
    expect(footer.children[2]).toHaveTextContent(/4 Open Todos/i);
    expect(screen.getByText(/Format OK/i)).toBeInTheDocument();
    expect(screen.getByTestId("status-app-version")).toHaveTextContent("v0.1.1-dev");

    fireEvent.click(screen.getByRole("button", { name: /1 Sync Conflict/i }));
    expect(onOpenConflictModal).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: /Update v0\.2\.0 Ready/i }));
    expect(onApplySignedUpdate).toHaveBeenCalledWith("0.2.0");
  });

  it.each([
    ["error", "Sync failed"],
    ["offline", "Offline"],
  ] as const)("renders %s sync state with distinct alert styling", (state, label) => {
    render(
      <RichStatusBar
        mindName="M"
        saveState="saved"
        syncStatus={{ state, label }}
        openTodoCount={0}
        assetTrashSummary="Assets"
        formatStatus={{ ok: true, message: "OK" }}
      />,
    );
    const indicator = screen.getByTestId(`sync-status-${state}`);
    expect(indicator).toHaveTextContent(label);
    expect(indicator).toHaveAttribute("data-sync-alert", "true");
  });

  it("keeps the footer compact when errorMessage is present", () => {
    render(
      <RichStatusBar
        mindName="M"
        saveState="saved"
        syncStatus={{
          state: "error",
          label: "Sync Error",
          errorMessage: "operation error S3: PutObject, context deadline exceeded",
        }}
        openTodoCount={0}
        assetTrashSummary="Assets"
        formatStatus={{ ok: true, message: "OK" }}
      />,
    );
    const indicator = screen.getByTestId("sync-status-error");
    expect(indicator).toHaveTextContent(/^Sync Error$/);
    expect(indicator).not.toHaveTextContent(/context deadline exceeded/i);
  });

  it("highlights active syncing state with distinct info badge styling", () => {
    render(
      <RichStatusBar
        mindName="M"
        saveState="saved"
        syncStatus={{ state: "syncing", label: "Syncing..." }}
        openTodoCount={0}
        assetTrashSummary="Assets"
        formatStatus={{ ok: true, message: "OK" }}
        onTriggerSync={vi.fn()}
      />,
    );
    const syncingBtn = screen.getByTestId("sync-status-syncing");
    expect(syncingBtn).toHaveTextContent("Syncing...");
    expect(syncingBtn).toBeDisabled();
    expect(syncingBtn.style.color).toContain("--bd-info-text");
  });

  it("does not flag healthy sync states as alerts", () => {
    render(
      <RichStatusBar
        mindName="M"
        saveState="saved"
        syncStatus={{ state: "synced", label: "Synced" }}
        openTodoCount={0}
        assetTrashSummary="Assets"
        formatStatus={{ ok: true, message: "OK" }}
      />,
    );
    expect(screen.queryByTestId("sync-status-error")).toBeNull();
    expect(screen.queryByTestId("sync-status-offline")).toBeNull();
  });

  it("renders plugin status bar items and handles clicks safely", () => {
    const onClick = vi.fn();
    render(
      <RichStatusBar
        mindName="M"
        saveState="saved"
        syncStatus={{ state: "synced", label: "Synced" }}
        openTodoCount={0}
        assetTrashSummary="Assets"
        formatStatus={{ ok: true, message: "OK" }}
        pluginItems={[{ id: "wc", label: "420 words", title: "Word count", onClick }]}
      />,
    );

    const btn = screen.getByRole("button", { name: "420 words" });
    fireEvent.click(btn);
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("renders Indexing and Indexed semantic index status in the footer bar", () => {
    const { rerender } = render(
      <RichStatusBar
        mindName="M"
        saveState="saved"
        syncStatus={{ state: "disabled", label: "Sync: Off" }}
        openTodoCount={0}
        assetTrashSummary="Assets"
        formatStatus={{ ok: true, message: "OK" }}
        semanticIndexState="indexing"
      />,
    );
    expect(screen.getByTestId("status-semantic-index")).toHaveTextContent("Indexing");

    rerender(
      <RichStatusBar
        mindName="M"
        saveState="saved"
        syncStatus={{ state: "disabled", label: "Sync: Off" }}
        openTodoCount={0}
        assetTrashSummary="Assets"
        formatStatus={{ ok: true, message: "OK" }}
        semanticIndexState="indexed"
      />,
    );
    expect(screen.getByTestId("status-semantic-index")).toHaveTextContent("Indexed");
  });

  it("renders Indexing (completed/total) when semanticIndexProgress has total > 0", () => {
    const { rerender } = render(
      <RichStatusBar
        mindName="M"
        saveState="saved"
        syncStatus={{ state: "disabled", label: "Sync: Off" }}
        openTodoCount={0}
        assetTrashSummary="Assets"
        formatStatus={{ ok: true, message: "OK" }}
        semanticIndexState="indexing"
        semanticIndexProgress={{ completed: 12, total: 40 }}
      />,
    );
    expect(screen.getByTestId("status-semantic-index")).toHaveTextContent("Indexing (12/40)");

    rerender(
      <RichStatusBar
        mindName="M"
        saveState="saved"
        syncStatus={{ state: "disabled", label: "Sync: Off" }}
        openTodoCount={0}
        assetTrashSummary="Assets"
        formatStatus={{ ok: true, message: "OK" }}
        semanticIndexState="indexing"
        semanticIndexProgress={{ completed: 0, total: 0 }}
      />,
    );
    expect(screen.getByTestId("status-semantic-index")).toHaveTextContent(/^Indexing$/);
  });

  it("renders a minimal Secondary Window footer when isDetachedWindow is true", () => {
    render(
      <RichStatusBar
        mindName="Work Mind"
        isDetachedWindow={true}
        saveState="saved"
        syncStatus={{ state: "synced", label: "Synced" }}
        openTodoCount={7}
        assetTrashSummary="Assets: 2 trashed"
        formatStatus={{ ok: true, message: "Format OK" }}
        appVersion="0.2.2"
      />,
    );

    expect(screen.getByTestId("secondary-window-status")).toHaveTextContent("Secondary Window • Work Mind");
    expect(screen.queryByText(/7 Todos/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Assets: 2 trashed/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Format OK/i)).not.toBeInTheDocument();
    expect(screen.getByTestId("status-app-version")).toHaveTextContent("v0.2.2");
  });

  it("renders downloading and reloading indicators for signed updates", () => {
    const { rerender } = render(
      <RichStatusBar
        mindName="Work Mind"
        saveState="saved"
        syncStatus={{ state: "synced", label: "Synced" }}
        openTodoCount={0}
        assetTrashSummary="Assets: Clean"
        formatStatus={{ ok: true, message: "Format OK" }}
        signedUpdateStatus={{ state: "downloading", version: "0.2.0" }}
      />,
    );

    expect(screen.getByTestId("status-update-progress")).toHaveTextContent(
      /Downloading v0\.2\.0/i,
    );

    rerender(
      <RichStatusBar
        mindName="Work Mind"
        saveState="saved"
        syncStatus={{ state: "synced", label: "Synced" }}
        openTodoCount={0}
        assetTrashSummary="Assets: Clean"
        formatStatus={{ ok: true, message: "Format OK" }}
        signedUpdateStatus={{ state: "reloading", version: "0.2.0" }}
      />,
    );

    expect(screen.getByTestId("status-update-progress")).toHaveTextContent(
      /Reloading v0\.2\.0/i,
    );
  });

  it("renders Index Error indicator when semanticIndexState is error", () => {
    render(
      <RichStatusBar
        mindName="Work Mind"
        saveState="saved"
        syncStatus={{ state: "synced", label: "Synced" }}
        openTodoCount={0}
        assetTrashSummary="Assets: Clean"
        semanticIndexState="error"
      />,
    );

    expect(screen.getByTestId("status-semantic-index")).toHaveTextContent(/Index Error/i);
  });

  it("reports async plugin status bar item click rejections to onPluginError", async () => {
    const onPluginError = vi.fn();
    render(
      <RichStatusBar
        mindName="Work Mind"
        saveState="saved"
        syncStatus={{ state: "synced", label: "Synced" }}
        openTodoCount={0}
        assetTrashSummary="Assets: Clean"
        pluginItems={[
          {
            id: "my-plugin:btn",
            label: "Run Plugin",
            onClick: () => Promise.reject(new Error("plugin boom")),
          },
        ]}
        onPluginError={onPluginError}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: "Run Plugin" }));
    await waitFor(() => expect(onPluginError).toHaveBeenCalledWith("my-plugin:btn", expect.any(Error)));
  });
});
