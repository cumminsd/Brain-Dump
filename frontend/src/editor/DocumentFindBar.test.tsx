import { fireEvent, render, screen } from "@testing-library/react";
import { createRef } from "react";
import { describe, expect, it, vi } from "vitest";
import { DocumentFindBar, type DocumentFindBarProps } from "./DocumentFindBar";

function buildProps(overrides: Partial<DocumentFindBarProps> = {}): DocumentFindBarProps {
  return {
    findInputRef: createRef<HTMLInputElement>(),
    findQuery: "note",
    replaceQuery: "memo",
    replaceOpen: false,
    caseSensitive: false,
    totalMatches: 3,
    clampedMatchIdx: 0,
    noteMatchCount: 2,
    readOnly: false,
    onFindQueryChange: vi.fn(),
    onReplaceQueryChange: vi.fn(),
    onToggleReplace: vi.fn(),
    onToggleCaseSensitive: vi.fn(),
    onStepMatch: vi.fn(),
    onReplaceCurrent: vi.fn(),
    onReplaceAll: vi.fn(),
    onClose: vi.fn(),
    ...overrides,
  };
}

describe("DocumentFindBar", () => {
  it("displays match count and handles find input Enter, Shift+Enter, and Escape", () => {
    const props = buildProps();
    render(<DocumentFindBar {...props} />);

    expect(screen.getByTestId("doc-find-count")).toHaveTextContent("1 / 3");
    const input = screen.getByLabelText("Find in document");

    fireEvent.keyDown(input, { key: "Enter" });
    expect(props.onStepMatch).toHaveBeenCalledWith(1);

    fireEvent.keyDown(input, { key: "Enter", shiftKey: true });
    expect(props.onStepMatch).toHaveBeenCalledWith(-1);

    fireEvent.keyDown(input, { key: "Escape" });
    expect(props.onClose).toHaveBeenCalledTimes(1);
  });

  it("shows 0 / 0 and disables step buttons when there are no matches", () => {
    const props = buildProps({ totalMatches: 0, noteMatchCount: 0 });
    render(<DocumentFindBar {...props} />);

    expect(screen.getByTestId("doc-find-count")).toHaveTextContent("0 / 0");
    expect(screen.getByLabelText("Previous match")).toBeDisabled();
    expect(screen.getByLabelText("Next match")).toBeDisabled();
  });

  it("renders replace row and enforces readOnly / noteMatchCount guards", () => {
    const props = buildProps({ replaceOpen: true, readOnly: false, noteMatchCount: 2 });
    const { rerender } = render(<DocumentFindBar {...props} />);

    const replaceBtn = screen.getByRole("button", { name: "Replace" });
    const replaceAllBtn = screen.getByRole("button", { name: "Replace All" });
    expect(replaceBtn).toBeEnabled();
    expect(replaceAllBtn).toBeEnabled();

    fireEvent.click(replaceBtn);
    expect(props.onReplaceCurrent).toHaveBeenCalledTimes(1);
    fireEvent.click(replaceAllBtn);
    expect(props.onReplaceAll).toHaveBeenCalledTimes(1);

    rerender(<DocumentFindBar {...props} readOnly={true} />);
    expect(screen.queryByRole("button", { name: "Replace" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Replace All" })).toBeNull();

    rerender(<DocumentFindBar {...props} readOnly={false} noteMatchCount={0} />);
    expect(screen.getByRole("button", { name: "Replace" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Replace All" })).toBeDisabled();
  });
});
