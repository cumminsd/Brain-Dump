import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { SheetView, SHEET_PAGE_SIZE } from "./SheetView";

function sheetWithRows(count: number) {
  return {
    name: "Big",
    rows: [["id", "label"], ...Array.from({ length: count }, (_, i) => [`r${i + 1}`, `label ${i + 1}`])],
  };
}

function renderSheet(rows: number, search = "") {
  const onSearchChange = vi.fn();
  render(
    <SheetView
      sheets={[sheetWithRows(rows)]}
      activeSheet="Big"
      search={search}
      onSelectSheet={vi.fn()}
      onSearchChange={onSearchChange}
    />,
  );
}

describe("SheetView pagination", () => {
  it("mounts at most one page of rows for a 10k-row sheet", () => {
    renderSheet(10_000);
    expect(screen.getAllByRole("row")).toHaveLength(SHEET_PAGE_SIZE + 1); // + header row
    expect(screen.getByText(/Rows 1–200 of 10000/)).toBeInTheDocument();
  });

  it("pages forward and back, disabling the controls at either end", () => {
    renderSheet(450);
    const prev = screen.getByRole("button", { name: /previous page/i });
    const next = screen.getByRole("button", { name: /next page/i });
    expect(prev).toBeDisabled();
    fireEvent.click(next);
    expect(screen.getByText("r201")).toBeInTheDocument();
    expect(screen.queryByText("r200")).toBeNull();
    fireEvent.click(next);
    expect(screen.getByText(/Rows 401–450 of 450/)).toBeInTheDocument();
    expect(screen.getAllByRole("row")).toHaveLength(51);
    expect(next).toBeDisabled();
    fireEvent.click(prev);
    expect(screen.getByText("r201")).toBeInTheDocument();
  });

  it("hides the pager when everything fits on one page", () => {
    renderSheet(SHEET_PAGE_SIZE);
    expect(screen.queryByRole("button", { name: /next page/i })).toBeNull();
  });

  it("returns to the first page when the search text changes", () => {
    const { rerender } = render(
      <SheetView sheets={[sheetWithRows(450)]} activeSheet="Big" search="" onSelectSheet={vi.fn()} onSearchChange={vi.fn()} />,
    );
    fireEvent.click(screen.getByRole("button", { name: /next page/i }));
    expect(screen.getByText("r201")).toBeInTheDocument();
    rerender(
      <SheetView sheets={[sheetWithRows(450)]} activeSheet="Big" search="label" onSelectSheet={vi.fn()} onSearchChange={vi.fn()} />,
    );
    expect(screen.getByText("r1")).toBeInTheDocument();
  });
});
