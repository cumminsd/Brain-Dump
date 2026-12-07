import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { MindManagerModal } from "./MindManagerModal";

describe("MindManagerModal", () => {
  it("lists minds, supports switching, renaming, deleting, and creating a new mind", () => {
    const onClose = vi.fn();
    const onSwitchMind = vi.fn();
    const onRenameMind = vi.fn();
    const onDeleteMind = vi.fn();
    const onCreateMind = vi.fn((e: React.FormEvent) => e.preventDefault());
    const onChangeNewMindName = vi.fn();

    render(
      <MindManagerModal
        isOpen
        minds={[
          { mindId: "m1", name: "Personal", rootDir: "/tmp/Personal", active: true },
          { mindId: "m2", name: "Work", rootDir: "/tmp/Work", active: false },
        ]}
        activeMindId="m1"
        creatingMind={false}
        newMindName="Research"
        canRename
        canDelete
        canImportObsidian={false}
        onClose={onClose}
        onSwitchMind={onSwitchMind}
        onRenameMind={onRenameMind}
        onDeleteMind={onDeleteMind}
        onCreateMind={onCreateMind}
        onChangeNewMindName={onChangeNewMindName}
        onOpenImportObsidian={vi.fn()}
      />,
    );

    expect(screen.getByRole("dialog", { name: "Minds" })).toBeInTheDocument();
    expect(screen.getByText("Active")).toBeInTheDocument();

    fireEvent.click(screen.getByText("Work"));
    expect(onSwitchMind).toHaveBeenCalledWith("m2");
    expect(onClose).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: "Rename Work" }));
    const renameInput = screen.getByLabelText("Rename Work to");
    fireEvent.change(renameInput, { target: { value: "Work 2027" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(onRenameMind).toHaveBeenCalledWith("m2", "Work 2027");

    fireEvent.click(screen.getByRole("button", { name: "Delete Personal" }));
    fireEvent.click(screen.getByRole("button", { name: "Confirm Delete" }));
    expect(onDeleteMind).toHaveBeenCalledWith("m1");

    fireEvent.click(screen.getByRole("button", { name: "Create Mind" }));
    expect(onCreateMind).toHaveBeenCalledTimes(1);
  });
});
