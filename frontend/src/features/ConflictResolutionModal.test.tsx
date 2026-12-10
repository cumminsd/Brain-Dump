import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { ConflictResolutionModal, type SyncConflictItem } from "./ConflictResolutionModal";

const SAMPLE_CONFLICTS: SyncConflictItem[] = [
  {
    path: "notes/architecture.md",
    localUpdatedAt: "2026-11-29T10:00:00Z",
    remoteUpdatedAt: "2026-11-29T10:05:00Z",
    localPreview: "# Local Architecture\nUpdated locally.",
    remotePreview: "# Remote Architecture\nUpdated remotely.",
  },
  {
    path: "events/2026-11-29T09-00-00.md",
    localUpdatedAt: "2026-11-29T09:10:00Z",
    remoteUpdatedAt: "2026-11-29T09:15:00Z",
    localPreview: "Local standup notes",
    remotePreview: "Remote standup notes",
  },
];

describe("ConflictResolutionModal", () => {
  it("renders nothing when closed", () => {
    render(
      <ConflictResolutionModal
        isOpen={false}
        conflicts={SAMPLE_CONFLICTS}
        onResolve={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("renders side-by-side local vs remote previews, timestamps, and per-file selectors", () => {
    render(
      <ConflictResolutionModal
        isOpen
        conflicts={SAMPLE_CONFLICTS}
        onResolve={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getByRole("dialog", { name: /Resolve Sync Conflicts/i })).toBeInTheDocument();
    expect(screen.getByText("notes/architecture.md")).toBeInTheDocument();
    expect(screen.getByText("events/2026-11-29T09-00-00.md")).toBeInTheDocument();

    expect(screen.getByText("2026-11-29T10:00:00Z")).toBeInTheDocument();
    expect(screen.getByText("2026-11-29T10:05:00Z")).toBeInTheDocument();
    expect(screen.getByText(/# Local Architecture/)).toBeInTheDocument();
    expect(screen.getByText(/# Remote Architecture/)).toBeInTheDocument();

    const firstSelect = screen.getByLabelText("Resolution for notes/architecture.md");
    const secondSelect = screen.getByLabelText("Resolution for events/2026-11-29T09-00-00.md");
    expect(firstSelect).toBeInTheDocument();
    expect(secondSelect).toBeInTheDocument();
  });

  it("submits selected per-file resolutions and closes on success", async () => {
    const onResolve = vi.fn().mockResolvedValue(undefined);
    const onClose = vi.fn();

    render(
      <ConflictResolutionModal
        isOpen
        conflicts={SAMPLE_CONFLICTS}
        onResolve={onResolve}
        onClose={onClose}
      />,
    );

    fireEvent.change(screen.getByLabelText("Resolution for notes/architecture.md"), {
      target: { value: "keep_remote" },
    });
    fireEvent.change(screen.getByLabelText("Resolution for events/2026-11-29T09-00-00.md"), {
      target: { value: "keep_both" },
    });

    fireEvent.click(screen.getByRole("button", { name: /Apply Resolutions/i }));

    await waitFor(() => {
      expect(onResolve).toHaveBeenCalledWith({
        "notes/architecture.md": "keep_remote",
        "events/2026-11-29T09-00-00.md": "keep_both",
      });
    });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("displays an alert error and stays open when onResolve rejects", async () => {
    const onResolve = vi.fn().mockRejectedValue(new Error("Disk write failed"));
    const onClose = vi.fn();

    render(
      <ConflictResolutionModal
        isOpen
        conflicts={SAMPLE_CONFLICTS}
        onResolve={onResolve}
        onClose={onClose}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /Apply Resolutions/i }));

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Disk write failed");
    expect(onClose).not.toHaveBeenCalled();
  });

  it("guards Escape and close button while busy, and allows closing when idle", async () => {
    let resolvePromise: (() => void) | undefined;
    const onResolve = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          resolvePromise = resolve;
        }),
    );
    const onClose = vi.fn();

    render(
      <ConflictResolutionModal
        isOpen
        conflicts={SAMPLE_CONFLICTS}
        onResolve={onResolve}
        onClose={onClose}
      />,
    );

    // Idle: Escape closes
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);

    // Trigger busy state
    fireEvent.click(screen.getByRole("button", { name: /Apply Resolutions/i }));

    const closeBtn = screen.getByRole("button", { name: /Close Resolve Sync Conflicts/i });
    expect(closeBtn).toBeDisabled();

    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    fireEvent.click(closeBtn);
    expect(onClose).toHaveBeenCalledTimes(1);

    resolvePromise?.();
    await waitFor(() => {
      expect(onClose).toHaveBeenCalledTimes(2);
    });
  });

  it("supports interactive manual merge with conflict-marker guard and Keep Both Sections helper", async () => {
    const onResolve = vi.fn().mockResolvedValue(undefined);
    const onClose = vi.fn();
    const mergeConflict: SyncConflictItem[] = [
      {
        path: "notes/shared.md",
        localUpdatedAt: "2026-12-05T10:00:00Z",
        remoteUpdatedAt: "2026-12-05T10:05:00Z",
        localPreview: "Local line",
        remotePreview: "Remote line",
        localContent: "# Shared\n\nLocal line\n",
        remoteContent: "# Shared\n\nRemote line\n",
        mergedPreview: "# Shared\n\n<<<<<<< Local\nLocal line\n=======\nRemote line\n>>>>>>> Remote\n",
      },
    ];

    render(
      <ConflictResolutionModal
        isOpen
        conflicts={mergeConflict}
        onResolve={onResolve}
        onClose={onClose}
      />,
    );

    fireEvent.change(screen.getByLabelText("Resolution for notes/shared.md"), {
      target: { value: "use_merged" },
    });

    const editor = screen.getByLabelText("Merged result for notes/shared.md") as HTMLTextAreaElement;
    expect(editor.value).toContain("<<<<<<< Local");
    expect(screen.getByRole("button", { name: /Apply Resolutions/i })).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: /Keep Both Sections/i }));
    expect(editor.value).not.toContain("<<<<<<< Local");
    expect(editor.value).toContain("Local line");
    expect(editor.value).toContain("Remote line");
    expect(screen.getByRole("button", { name: /Apply Resolutions/i })).toBeEnabled();

    fireEvent.click(screen.getByRole("button", { name: /Apply Resolutions/i }));
    await waitFor(() => {
      expect(onResolve).toHaveBeenCalledWith(
        { "notes/shared.md": "use_merged" },
        { "notes/shared.md": editor.value },
      );
    });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("supports Keep All Remote bulk action and closes on resolve", async () => {
    const onResolve = vi.fn().mockResolvedValue(undefined);
    const onClose = vi.fn();

    render(
      <ConflictResolutionModal
        isOpen
        conflicts={SAMPLE_CONFLICTS}
        onResolve={onResolve}
        onClose={onClose}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: "Keep All Remote" }));
    fireEvent.click(screen.getByRole("button", { name: /Apply Resolutions/i }));

    await waitFor(() => {
      expect(onResolve).toHaveBeenCalledWith({
        "notes/architecture.md": "keep_remote",
        "events/2026-11-29T09-00-00.md": "keep_remote",
      });
    });
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
