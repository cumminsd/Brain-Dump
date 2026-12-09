import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { D2Block, type D2RenderFn } from "./D2Block";

describe("D2Block", () => {
  it("renders D2 source via injected renderD2, sanitizes SVG, and edits on click", async () => {
    const renderD2 = vi
      .fn<D2RenderFn>()
      .mockResolvedValue('<svg><script>alert(1)</script><rect width="10" height="10" /></svg>');
    const onEditSource = vi.fn();

    render(
      <D2Block
        code={"x -> y: hello"}
        language="d2"
        renderD2={renderD2}
        onEditSource={onEditSource}
      />,
    );

    await waitFor(() => expect(renderD2).toHaveBeenCalledTimes(1));
    const block = screen.getByTestId("d2-block");
    expect(block.querySelector("svg")).not.toBeNull();
    expect(block.querySelector("script")).toBeNull();

    fireEvent.click(block);
    expect(onEditSource).toHaveBeenCalledTimes(1);
  });

  it("displays an error message when D2 rendering fails", async () => {
    const renderD2 = vi.fn<D2RenderFn>().mockRejectedValue(new Error("invalid d2 syntax"));
    render(<D2Block code={"->"} language="d2" renderD2={renderD2} />);

    expect(await screen.findByText(/invalid d2 syntax/i)).toBeInTheDocument();
  });
});
