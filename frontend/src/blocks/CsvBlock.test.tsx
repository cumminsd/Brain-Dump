import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { CsvBlock } from "./CsvBlock";

describe("CsvBlock", () => {
  it("renders CSV data as a styled HTML table and triggers onEditSource on click", () => {
    const onEditSource = vi.fn();
    const csv = ["Name,Score", "Alice,95", "Bob,88"].join("\n");

    render(<CsvBlock code={csv} language="csv" onEditSource={onEditSource} />);

    expect(screen.getByRole("columnheader", { name: "Name" })).toBeInTheDocument();
    expect(screen.getByRole("columnheader", { name: "Score" })).toBeInTheDocument();
    expect(screen.getByRole("cell", { name: "Alice" })).toBeInTheDocument();
    expect(screen.getByRole("cell", { name: "88" })).toBeInTheDocument();

    fireEvent.click(screen.getByTestId("csv-block"));
    expect(onEditSource).toHaveBeenCalledTimes(1);
  });

  it("renders TSV data when language is tsv", () => {
    const tsv = ["ColA\tColB", "1\t2"].join("\n");
    render(<CsvBlock code={tsv} language="tsv" />);

    expect(screen.getByRole("columnheader", { name: "ColA" })).toBeInTheDocument();
    expect(screen.getByRole("cell", { name: "2" })).toBeInTheDocument();
  });

  it("renders an empty-state message when input is blank", () => {
    render(<CsvBlock code="   " language="csv" />);
    expect(screen.getByText(/No CSV rows/i)).toBeInTheDocument();
  });
});
