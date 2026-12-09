import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { VegaBlock, type VegaEmbedFn } from "./VegaBlock";

describe("VegaBlock", () => {
  it("parses a Vega-Lite JSON spec, invokes embedFn with svg renderer, and edits on click", async () => {
    const finalize = vi.fn();
    const embedFn = vi.fn<VegaEmbedFn>().mockImplementation(async (el) => {
      const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
      el.appendChild(svg);
      return { finalize };
    });
    const onEditSource = vi.fn();

    const spec = JSON.stringify({
      mark: "bar",
      data: { values: [{ a: "A", b: 28 }, { a: "B", b: 55 }] },
      encoding: { x: { field: "a" }, y: { field: "b", type: "quantitative" } },
    });

    const { unmount } = render(
      <VegaBlock code={spec} language="vega-lite" embedFn={embedFn} onEditSource={onEditSource} />,
    );

    await waitFor(() => expect(embedFn).toHaveBeenCalledTimes(1));
    expect(embedFn.mock.calls[0][1]).toMatchObject({ mark: "bar", background: "transparent" });
    expect(embedFn.mock.calls[0][2]).toMatchObject({ renderer: "svg", actions: false });
    expect(screen.getByTestId("vega-block").querySelector("svg")).not.toBeNull();

    fireEvent.click(screen.getByTestId("vega-block"));
    expect(onEditSource).toHaveBeenCalledTimes(1);

    unmount();
    expect(finalize).toHaveBeenCalledTimes(1);
  });

  it("shows a clear error message for invalid JSON without calling embedFn", () => {
    const embedFn = vi.fn<VegaEmbedFn>();
    render(<VegaBlock code="{ not valid json" language="vega-lite" embedFn={embedFn} />);

    expect(embedFn).not.toHaveBeenCalled();
    expect(screen.getByText(/Invalid Vega spec JSON/i)).toBeInTheDocument();
  });

  it("renders a real Vega-Lite spec using the CSP-safe expressionInterpreter without eval", async () => {
    const spec = JSON.stringify({
      mark: "bar",
      data: { values: [{ a: "A", b: 10 }, { a: "B", b: 20 }] },
      encoding: { x: { field: "a", type: "nominal" }, y: { field: "b", type: "quantitative" } },
    });

    const origFunction = globalThis.Function;
    const fnCalls: unknown[] = [];
    vi.spyOn(globalThis, "Function").mockImplementation((...args: string[]) => {
      fnCalls.push(args);
      return origFunction(...args);
    });
    render(<VegaBlock code={spec} language="vega-lite" />);

    await waitFor(
      () => expect(screen.getByTestId("vega-block").querySelector("svg")).not.toBeNull(),
      { timeout: 5000 },
    );
    expect(
      fnCalls.filter((args) => !String((args as string[])[1] ?? "").includes("function Resolver")),
    ).toEqual([]);
    vi.restoreAllMocks();
  });

  it("applies light-colored axis, legend, and title config in dark mode", async () => {
    document.documentElement.dataset.theme = "dark";
    const embedFn = vi.fn<VegaEmbedFn>().mockResolvedValue({ finalize: vi.fn() });
    const spec = JSON.stringify({ mark: "bar", data: { values: [] } });

    render(<VegaBlock code={spec} language="vega-lite" embedFn={embedFn} />);

    await waitFor(() => expect(embedFn).toHaveBeenCalledTimes(1));
    expect(embedFn.mock.calls[0][1].config).toMatchObject({
      axis: expect.objectContaining({ labelColor: "#d7dae0", titleColor: "#e6edf3" }),
      legend: expect.objectContaining({ labelColor: "#d7dae0", titleColor: "#e6edf3" }),
      title: expect.objectContaining({ color: "#e6edf3" }),
    });
  });
});
