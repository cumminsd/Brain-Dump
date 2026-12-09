import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { GraphvizBlock, type DotRenderFn } from "./GraphvizBlock";

describe("GraphvizBlock", () => {
  it("renders DOT source via injected renderDot, sanitizes SVG, and edits on click", async () => {
    const renderDot = vi
      .fn<DotRenderFn>()
      .mockResolvedValue('<svg><script>alert(1)</script><g><text>A -> B</text></g></svg>');
    const onEditSource = vi.fn();

    render(
      <GraphvizBlock
        code={"digraph G { A -> B }"}
        language="dot"
        renderDot={renderDot}
        onEditSource={onEditSource}
      />,
    );

    await waitFor(() => expect(renderDot).toHaveBeenCalledTimes(1));
    const block = screen.getByTestId("graphviz-block");
    expect(block.querySelector("svg")).not.toBeNull();
    expect(block.querySelector("script")).toBeNull();

    fireEvent.click(block);
    expect(onEditSource).toHaveBeenCalledTimes(1);
  });

  it("displays an error message when DOT rendering fails", async () => {
    const renderDot = vi.fn<DotRenderFn>().mockRejectedValue(new Error("syntax error in line 1"));
    render(<GraphvizBlock code={"bad dot"} language="graphviz" renderDot={renderDot} />);

    expect(await screen.findByText(/syntax error in line 1/i)).toBeInTheDocument();
  });
});
