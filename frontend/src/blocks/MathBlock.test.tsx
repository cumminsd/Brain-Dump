import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { MathBlock } from "./MathBlock";

describe("MathBlock", () => {
  it("renders only trailing => outputs without header or action buttons and edits on click", () => {
    const onEditSource = vi.fn();
    const code = [
      "a = 10",
      "b = 25",
      "sum = a + b =>",
    ].join("\n");

    render(<MathBlock code={code} language="math" onEditSource={onEditSource} />);

    expect(screen.getByText("sum")).toBeInTheDocument();
    expect(screen.getByText("35")).toBeInTheDocument();
    expect(screen.queryByText(/a = 10/)).toBeNull();
    expect(screen.queryByRole("button", { name: /Edit Source/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /Copy/i })).toBeNull();

    fireEvent.click(screen.getByTestId("math-block"));
    expect(onEditSource).toHaveBeenCalledTimes(1);
  });

  it("renders # Heading rows without => in-place as section headers inside the math output card", () => {
    const code = [
      "# Income",
      "a = 10 =>",
      "## Expenses",
      "total = a * 2 =>",
    ].join("\n");

    render(<MathBlock code={code} language="math" />);

    const incomeHeader = screen.getByText("Income");
    const expensesHeader = screen.getByText("Expenses");
    expect(incomeHeader).toHaveClass("bd-math-header", "bd-math-header-1");
    expect(expensesHeader).toHaveClass("bd-math-header", "bd-math-header-2");

    const outputsContainer = incomeHeader.parentElement!;
    const childrenText = Array.from(outputsContainer.children).map((el) => el.textContent);
    expect(childrenText).toEqual(["Income", "a10", "Expenses", "total20"]);
  });

  it("shows a helpful hint when no lines end with =>", () => {
    render(<MathBlock code={"x = 5\ny = x * 2"} language="math" />);
    expect(screen.getByText(/Add =>/i)).toBeInTheDocument();
  });
});
