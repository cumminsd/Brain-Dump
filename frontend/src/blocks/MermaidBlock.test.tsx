import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MermaidBlock, type MermaidAdapter } from "./index";

afterEach(() => {
  cleanup();
});

describe("MermaidBlock — Deterministic SVG Adapter, Zoom Controls & Safe Inline Syntax Error Display", () => {
  it("renders Mermaid definition to SVG via injected adapter and supports zoom in, zoom out, reset, and Edit Source", async () => {
    const fakeAdapter: MermaidAdapter = {
      render: vi.fn().mockResolvedValue({
        svg: '<svg viewBox="0 0 200 100" data-testid="rendered-mermaid-svg"><g><text>MindSvc --&gt; SQLite</text></g></svg>',
      }),
    };
    const onEditSource = vi.fn();

    render(
      <MermaidBlock
        language="mermaid"
        code={"flowchart LR\n  MindSvc --> SQLite"}
        adapter={fakeAdapter}
        onEditSource={onEditSource}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId("mermaid-svg-viewport")).toContainHTML("<svg");
    });

    expect(fakeAdapter.render).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("mermaid-zoom-level")).toHaveTextContent("100%");

    // Zoom in -> 125% -> 150%
    fireEvent.click(screen.getByRole("button", { name: /Zoom in/i }));
    expect(screen.getByTestId("mermaid-zoom-level")).toHaveTextContent("125%");
    fireEvent.click(screen.getByRole("button", { name: /Zoom in/i }));
    expect(screen.getByTestId("mermaid-zoom-level")).toHaveTextContent("150%");

    // Zoom out -> 125%
    fireEvent.click(screen.getByRole("button", { name: /Zoom out/i }));
    expect(screen.getByTestId("mermaid-zoom-level")).toHaveTextContent("125%");

    // Reset zoom -> 100%
    fireEvent.click(screen.getByRole("button", { name: /Reset zoom/i }));
    expect(screen.getByTestId("mermaid-zoom-level")).toHaveTextContent("100%");

    // Edit Source callback
    fireEvent.click(screen.getByRole("button", { name: /Edit Source/i }));
    expect(onEditSource).toHaveBeenCalledTimes(1);
  });

  it("displays clean inline syntax-error alert without crashing when Mermaid syntax is invalid", async () => {
    const failingAdapter: MermaidAdapter = {
      render: vi
        .fn()
        .mockRejectedValue(
          new Error("Parse error on line 2: Expecting 'SEMI', 'NEWLINE', got 'INVALID'"),
        ),
    };
    const onEditSource = vi.fn();

    render(
      <MermaidBlock
        language="mermaid"
        code={"flowchart TD\n  A --> --> B"}
        adapter={failingAdapter}
        onEditSource={onEditSource}
      />,
    );

    const errorAlert = await screen.findByTestId("mermaid-syntax-error");
    expect(errorAlert).toHaveAttribute("role", "alert");
    expect(errorAlert).toHaveTextContent(/Parse error on line 2/i);
    // Preserves raw definition preview so user can see and fix the broken diagram
    expect(screen.getByText(/A --> --> B/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Edit Source/i }));
    expect(onEditSource).toHaveBeenCalledTimes(1);
  });

  it("fails fast with inline error when Mermaid block is empty", async () => {
    const fakeAdapter: MermaidAdapter = {
      render: vi.fn(),
    };

    render(<MermaidBlock language="mermaid" code="   " adapter={fakeAdapter} />);

    const errorAlert = await screen.findByTestId("mermaid-syntax-error");
    expect(errorAlert).toHaveTextContent(/empty/i);
    expect(fakeAdapter.render).not.toHaveBeenCalled();
  });
});
