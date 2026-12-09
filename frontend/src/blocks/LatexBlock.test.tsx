import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { LatexBlock } from "./LatexBlock";

describe("LatexBlock", () => {
  it("renders LaTeX equations via KaTeX and triggers onEditSource on click", () => {
    const onEditSource = vi.fn();
    render(
      <LatexBlock
        code={String.raw`\int_0^\infty e^{-x^2} \, dx = \frac{\sqrt{\pi}}{2}`}
        language="latex"
        onEditSource={onEditSource}
      />,
    );

    const block = screen.getByTestId("latex-block");
    expect(block.querySelector(".katex")).not.toBeNull();

    fireEvent.click(block);
    expect(onEditSource).toHaveBeenCalledTimes(1);
  });

  it("strips optional $$ fences and shows an empty state when blank", () => {
    const { rerender } = render(<LatexBlock code={"$$\nE = mc^2\n$$"} language="tex" />);
    expect(screen.getByTestId("latex-block").querySelector(".katex")).not.toBeNull();

    rerender(<LatexBlock code="   " language="latex" />);
    expect(screen.getByText(/Empty LaTeX block/i)).toBeInTheDocument();
  });
});
