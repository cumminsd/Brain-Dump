import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import {
  MigrationWizardModal,
  type MigrationExecutionResult,
  type MigrationPreviewReport,
} from "./MigrationWizardModal";

function makePreviewReport(overrides: Partial<MigrationPreviewReport> = {}): MigrationPreviewReport {
  return {
    sourceRoot: "/Users/alice/ObsidianVault",
    targetMindName: "WorkMind",
    dailyNotesScanned: 12,
    notesScanned: 48,
    plannedEventsCount: 31,
    plannedNotesCount: 45,
    plannedAssetsCount: 9,
    unreferencedAssets: ["attachments/old-diagram.png"],
    scratchItems: [
      {
        id: "scratch-1",
        sourcePath: "Daily/2026-03-10.md",
        date: "2026-03-10",
        heading: "Unstructured thoughts",
        preview: "Need to revisit Q2 architecture doc...",
        defaultAction: "keep_as_note",
      },
      {
        id: "scratch-2",
        sourcePath: "Daily/2026-03-11.md",
        date: "2026-03-11",
        heading: "14:00 Quick sync",
        preview: "Talked with Sam about deployment",
        defaultAction: "convert_to_event",
      },
    ],
    warnings: ["Skipped 1 malformed frontmatter block in Archive/legacy.md"],
    ...overrides,
  };
}

function makeExecutionResult(
  overrides: Partial<MigrationExecutionResult> = {},
): MigrationExecutionResult {
  return {
    mindName: "WorkMind",
    mindRoot: "/Users/alice/Minds/WorkMind",
    eventsWritten: 32,
    notesWritten: 44,
    assetsCopied: 9,
    verification: {
      passed: true,
      checkedFiles: 76,
      verifiedAssets: 9,
      preservedTodos: 18,
      brokenLinks: [],
      checksumMismatches: [],
    },
    ...overrides,
  };
}

describe("MigrationWizardModal", () => {
  it("renders nothing when closed", () => {
    render(
      <MigrationWizardModal
        isOpen={false}
        onClose={vi.fn()}
        onPreview={vi.fn()}
        onExecute={vi.fn()}
      />,
    );

    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("populates Obsidian Vault Path via onBrowseDirectory folder picker", async () => {
    const onBrowseDirectory = vi.fn().mockResolvedValue("/Users/alice/MyVault");
    render(
      <MigrationWizardModal
        isOpen
        onClose={vi.fn()}
        onPreview={vi.fn()}
        onExecute={vi.fn()}
        onBrowseDirectory={onBrowseDirectory}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /Browse/i }));
    await waitFor(() => {
      expect(onBrowseDirectory).toHaveBeenCalledTimes(1);
    });
    expect(screen.getByLabelText(/Obsidian Vault Path/i)).toHaveValue("/Users/alice/MyVault");
  });

  it("handles null slices from Go JSON responses without crashing", async () => {
    const onPreview = vi.fn().mockResolvedValue({
      ...makePreviewReport(),
      unreferencedAssets: null,
      scratchItems: null,
      warnings: null,
    });
    const onExecute = vi.fn().mockResolvedValue({
      ...makeExecutionResult(),
      verification: {
        ...makeExecutionResult().verification,
        brokenLinks: null,
        checksumMismatches: null,
        failureReasons: null,
      },
    });

    render(
      <MigrationWizardModal
        isOpen
        onClose={vi.fn()}
        onPreview={onPreview}
        onExecute={onExecute}
      />,
    );

    fireEvent.change(screen.getByLabelText(/Obsidian Vault Path/i), {
      target: { value: "/Users/alice/ObsidianVault" },
    });
    fireEvent.change(screen.getByLabelText(/New Mind Name/i), {
      target: { value: "WorkMind" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Scan Vault \(Dry Run\)/i }));

    expect(await screen.findByText(/Daily Notes Scanned/i)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Import to New Mind/i }));
    expect(await screen.findByText(/Verification Summary/i)).toBeInTheDocument();
    expect(screen.getByText(/Passed/i)).toBeInTheDocument();
  });

  it("validates non-empty inputs fail-fast and handles preview errors", async () => {
    const onPreview = vi.fn().mockRejectedValueOnce(new Error("Vault directory does not exist"));

    render(
      <MigrationWizardModal
        isOpen
        onClose={vi.fn()}
        onPreview={onPreview}
        onExecute={vi.fn()}
      />,
    );

    expect(screen.getByRole("dialog", { name: /Import Obsidian Vault/i })).toBeInTheDocument();
    const dialog = screen.getByRole("dialog", { name: /Import Obsidian Vault/i });
    expect(dialog.style.resize).toBe("both");
    expect(dialog.style.width).toContain("960px");

    fireEvent.click(screen.getByRole("button", { name: /Scan Vault \(Dry Run\)/i }));
    expect(onPreview).not.toHaveBeenCalled();
    expect(screen.getByRole("alert")).toHaveTextContent(/Obsidian Vault Path is required/i);

    fireEvent.change(screen.getByLabelText(/Obsidian Vault Path/i), {
      target: { value: "  /Users/alice/ObsidianVault  " },
    });
    fireEvent.click(screen.getByRole("button", { name: /Scan Vault \(Dry Run\)/i }));
    expect(onPreview).not.toHaveBeenCalled();
    expect(screen.getByRole("alert")).toHaveTextContent(/New Mind Name is required/i);

    fireEvent.change(screen.getByLabelText(/New Mind Name/i), {
      target: { value: "  WorkMind  " },
    });
    fireEvent.click(screen.getByRole("button", { name: /Scan Vault \(Dry Run\)/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent(/Vault directory does not exist/i);
    expect(onPreview).toHaveBeenCalledWith("/Users/alice/ObsidianVault", "WorkMind");
  });

  it("shows loading state while scanning and renders dry-run preview with back navigation", async () => {
    let resolvePreview!: (report: MigrationPreviewReport) => void;
    const onPreview = vi.fn(
      () =>
        new Promise<MigrationPreviewReport>((resolve) => {
          resolvePreview = resolve;
        }),
    );

    render(
      <MigrationWizardModal
        isOpen
        onClose={vi.fn()}
        onPreview={onPreview}
        onExecute={vi.fn()}
      />,
    );

    fireEvent.change(screen.getByLabelText(/Obsidian Vault Path/i), {
      target: { value: "/Users/alice/ObsidianVault" },
    });
    fireEvent.change(screen.getByLabelText(/New Mind Name/i), {
      target: { value: "WorkMind" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Scan Vault \(Dry Run\)/i }));

    expect(screen.getByRole("button", { name: /Scanning/i })).toBeDisabled();

    resolvePreview(makePreviewReport());

    expect(await screen.findByText(/Daily Notes Scanned/i)).toBeInTheDocument();
    expect(screen.getByText("12")).toBeInTheDocument();
    expect(screen.getByText("48")).toBeInTheDocument();
    expect(screen.getByText("31")).toBeInTheDocument();
    expect(screen.getByText("45")).toBeInTheDocument();
    expect(screen.getByText("9")).toBeInTheDocument();
    expect(screen.getByText("attachments/old-diagram.png")).toBeInTheDocument();
    expect(
      screen.getByText(/Skipped 1 malformed frontmatter block in Archive\/legacy\.md/i),
    ).toBeInTheDocument();

    const firstSelect = screen.getByLabelText(/Action for Unstructured thoughts/i) as HTMLSelectElement;
    const secondSelect = screen.getByLabelText(/Action for 14:00 Quick sync/i) as HTMLSelectElement;
    expect(firstSelect.value).toBe("keep_as_note");
    expect(secondSelect.value).toBe("convert_to_event");

    const dialog = screen.getByRole("dialog", { name: /Import Obsidian Vault/i });
    expect(dialog.style.display).toBe("flex");
    expect(dialog.style.flexDirection).toBe("column");
    const scratchList = screen.getByTestId("migration-scratch-list");
    expect(scratchList.style.flexGrow).toBe("1");
    expect(scratchList.style.maxHeight).toBe("");

    fireEvent.click(screen.getByRole("button", { name: /^Back$/i }));
    expect(screen.getByLabelText(/Obsidian Vault Path/i)).toHaveValue("/Users/alice/ObsidianVault");
    expect(screen.getByLabelText(/New Mind Name/i)).toHaveValue("WorkMind");
  });

  it("submits scratch decisions, handles execute errors, and displays verification summary", async () => {
    const onPreview = vi.fn().mockResolvedValue(makePreviewReport());
    const onExecute = vi
      .fn()
      .mockRejectedValueOnce(new Error("Target mind already exists"))
      .mockResolvedValueOnce(makeExecutionResult());
    const onOpenMind = vi.fn();
    const onClose = vi.fn();

    render(
      <MigrationWizardModal
        isOpen
        onClose={onClose}
        onPreview={onPreview}
        onExecute={onExecute}
        onOpenMind={onOpenMind}
      />,
    );

    fireEvent.change(screen.getByLabelText(/Obsidian Vault Path/i), {
      target: { value: "/Users/alice/ObsidianVault" },
    });
    fireEvent.change(screen.getByLabelText(/New Mind Name/i), {
      target: { value: "WorkMind" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Scan Vault \(Dry Run\)/i }));

    const firstSelect = await screen.findByLabelText(/Action for Unstructured thoughts/i);
    fireEvent.change(firstSelect, { target: { value: "convert_to_event" } });

    fireEvent.click(screen.getByRole("button", { name: /Import to New Mind/i }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/Target mind already exists/i);

    fireEvent.click(screen.getByRole("button", { name: /Import to New Mind/i }));

    await waitFor(() => {
      expect(onExecute).toHaveBeenLastCalledWith("/Users/alice/ObsidianVault", "WorkMind", {
        "scratch-1": "convert_to_event",
        "scratch-2": "convert_to_event",
      });
    });

    expect(await screen.findByText(/^Verification Summary$/i)).toBeInTheDocument();
    expect(screen.getByText("Passed")).toBeInTheDocument();
    expect(screen.getByText("32")).toBeInTheDocument();
    expect(screen.getByText("44")).toBeInTheDocument();
    expect(screen.getByText("18")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Open Mind/i }));
    await waitFor(() => {
      expect(onOpenMind).toHaveBeenCalledWith("WorkMind");
      expect(screen.getByRole("button", { name: /^Close$/i })).not.toBeDisabled();
    });

    fireEvent.click(screen.getByRole("button", { name: /^Close$/i }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("displays Failed status and broken/checksum counts when verification fails", async () => {
    const onPreview = vi.fn().mockResolvedValue(
      makePreviewReport({
        unreferencedAssets: [],
        scratchItems: [],
        warnings: [],
      }),
    );
    const onExecute = vi.fn().mockResolvedValue(
      makeExecutionResult({
        verification: {
          passed: false,
          checkedFiles: 20,
          verifiedAssets: 4,
          preservedTodos: 5,
          brokenLinks: ["Notes/Missing.md"],
          checksumMismatches: ["assets/images/pic.png", "assets/pdfs/doc.pdf"],
        },
      }),
    );

    render(
      <MigrationWizardModal
        isOpen
        onClose={vi.fn()}
        onPreview={onPreview}
        onExecute={onExecute}
      />,
    );

    fireEvent.change(screen.getByLabelText(/Obsidian Vault Path/i), {
      target: { value: "/vault" },
    });
    fireEvent.change(screen.getByLabelText(/New Mind Name/i), {
      target: { value: "WorkMind" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Scan Vault \(Dry Run\)/i }));
    fireEvent.click(await screen.findByRole("button", { name: /Import to New Mind/i }));

    expect(await screen.findByText("Failed")).toBeInTheDocument();
    expect(screen.getByText(/^Broken Links$/i).parentElement).toHaveTextContent("1");
    expect(screen.getByText(/^Checksum Mismatches$/i).parentElement).toHaveTextContent("2");
  });

  it("closes on Escape and resets to step 1 when reopened", async () => {
    const onClose = vi.fn();
    const onPreview = vi.fn().mockResolvedValue(makePreviewReport({ scratchItems: [] }));

    const { rerender } = render(
      <MigrationWizardModal
        isOpen
        onClose={onClose}
        onPreview={onPreview}
        onExecute={vi.fn()}
      />,
    );

    fireEvent.change(screen.getByLabelText(/Obsidian Vault Path/i), {
      target: { value: "/vault" },
    });
    fireEvent.change(screen.getByLabelText(/New Mind Name/i), {
      target: { value: "WorkMind" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Scan Vault \(Dry Run\)/i }));
    await screen.findByText(/Daily Notes Scanned/i);

    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);

    rerender(
      <MigrationWizardModal
        isOpen={false}
        onClose={onClose}
        onPreview={onPreview}
        onExecute={vi.fn()}
      />,
    );
    rerender(
      <MigrationWizardModal
        isOpen
        onClose={onClose}
        onPreview={onPreview}
        onExecute={vi.fn()}
      />,
    );

    expect(screen.getByLabelText(/Obsidian Vault Path/i)).toHaveValue("");
    expect(screen.getByLabelText(/New Mind Name/i)).toHaveValue("");
  });

  it("blocks Escape and close button while busy, renders failureReasons/expectedTodos, and catches onOpenMind rejections", async () => {
    const onClose = vi.fn();
    let resolvePreview!: (value: MigrationPreviewReport) => void;
    const onPreview = vi.fn().mockImplementation(
      () =>
        new Promise<MigrationPreviewReport>((resolve) => {
          resolvePreview = resolve;
        }),
    );
    const onExecute = vi.fn().mockResolvedValue(
      makeExecutionResult({
        verification: {
          passed: false,
          checkedFiles: 3,
          verifiedAssets: 1,
          preservedTodos: 2,
          expectedTodos: 4,
          brokenLinks: [],
          checksumMismatches: [],
          failureReasons: ["todo count mismatch: preserved 2 of 4 expected"],
        },
      }),
    );
    const onOpenMind = vi.fn().mockRejectedValue(new Error("failed to switch mind"));

    render(
      <MigrationWizardModal
        isOpen
        onClose={onClose}
        onPreview={onPreview}
        onExecute={onExecute}
        onOpenMind={onOpenMind}
      />,
    );

    fireEvent.change(screen.getByLabelText(/Obsidian Vault Path/i), {
      target: { value: "/vault" },
    });
    fireEvent.change(screen.getByLabelText(/New Mind Name/i), {
      target: { value: "WorkMind" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Scan Vault \(Dry Run\)/i }));

    // Busy: Escape and close X must not close the modal.
    expect(screen.getByRole("button", { name: /Close Import Obsidian Vault/i })).toBeDisabled();
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(onClose).not.toHaveBeenCalled();

    resolvePreview(makePreviewReport({ scratchItems: [] }));
    fireEvent.click(await screen.findByRole("button", { name: /Import to New Mind/i }));

    expect(await screen.findByText(/Todo preservation mismatch: preserved 2 of 4 expected/i)).toBeInTheDocument();
    expect(screen.getByText(/todo count mismatch: preserved 2 of 4 expected/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Open Mind/i }));
    expect(await screen.findByText(/failed to switch mind/i)).toBeInTheDocument();
  });

  it("shows a progress bar during import execution", async () => {
    let resolveExecute!: (value: MigrationExecutionResult) => void;
    const onPreview = vi.fn().mockResolvedValue(makePreviewReport({ scratchItems: [] }));
    const onExecute = vi.fn().mockImplementation(
      () =>
        new Promise<MigrationExecutionResult>((resolve) => {
          resolveExecute = resolve;
        }),
    );

    render(
      <MigrationWizardModal
        isOpen
        onClose={vi.fn()}
        onPreview={onPreview}
        onExecute={onExecute}
        progress={{
          phase: "events",
          message: "Writing events (5/10)...",
          completed: 5,
          total: 10,
          percent: 50,
        }}
      />,
    );

    fireEvent.change(screen.getByLabelText(/Obsidian Vault Path/i), {
      target: { value: "/vault" },
    });
    fireEvent.change(screen.getByLabelText(/New Mind Name/i), {
      target: { value: "WorkMind" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Scan Vault \(Dry Run\)/i }));

    fireEvent.click(await screen.findByRole("button", { name: /Import to New Mind/i }));

    const bar = await screen.findByRole("progressbar");
    expect(bar).toHaveAttribute("aria-valuenow", "50");
    expect(screen.getByText(/Writing events \(5\/10\)\.\.\./i)).toBeInTheDocument();
    expect(screen.getByText(/50%/i)).toBeInTheDocument();

    resolveExecute(makeExecutionResult());
    expect(await screen.findByText(/Verification Summary/i)).toBeInTheDocument();
  });

  it("renders warnings in a bounded scroll container and keeps footer action buttons pinned", async () => {
    const warnings = Array.from({ length: 40 }, (_, i) => `Warning item ${i + 1}`);
    const unreferencedAssets = Array.from({ length: 10 }, (_, i) => `orphan-${i + 1}.png`);
    const onPreview = vi.fn().mockResolvedValue(
      makePreviewReport({ warnings, unreferencedAssets, scratchItems: [] }),
    );

    render(
      <MigrationWizardModal
        isOpen
        onClose={vi.fn()}
        onPreview={onPreview}
        onExecute={vi.fn()}
      />,
    );

    fireEvent.change(screen.getByLabelText(/Obsidian Vault Path/i), {
      target: { value: "/vault" },
    });
    fireEvent.change(screen.getByLabelText(/New Mind Name/i), {
      target: { value: "WorkMind" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Scan Vault \(Dry Run\)/i }));

    const warningsList = await screen.findByTestId("migration-warnings-list");
    expect(warningsList.style.overflowY).toBe("auto");
    expect(warningsList.style.maxHeight).toBeTruthy();
    expect(warningsList.style.resize).toBe("vertical");

    const assetsList = screen.getByTestId("migration-unreferenced-assets-list");
    expect(assetsList.style.overflowY).toBe("auto");
    expect(assetsList.style.resize).toBe("vertical");

    const scrollBody = screen.getByTestId("migration-step2-scroll-body");
    expect(scrollBody.style.overflowY).toBe("auto");
    expect(screen.getByRole("button", { name: /Import to New Mind/i })).toBeInTheDocument();
  });
});
