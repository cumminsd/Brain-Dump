import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { HIGHLIGHT_COLORS } from "./highlightExtension";
import { HighlightToolbar } from "./HighlightToolbar";

describe("HighlightToolbar", () => {
  it("renders a toolbar with all highlight colors and reflects activeColor", () => {
    render(
      <HighlightToolbar
        activeColor="green"
        onApplyColor={() => undefined}
        onRemove={() => undefined}
      />,
    );

    expect(screen.getByRole("toolbar", { name: "Highlight Color" })).toBeInTheDocument();
    for (const color of HIGHLIGHT_COLORS) {
      const btn = screen.getByRole("button", { name: `Highlight ${color}` });
      expect(btn).toHaveAttribute("aria-pressed", color === "green" ? "true" : "false");
    }
    expect(screen.getByRole("button", { name: "Remove highlight" })).toBeInTheDocument();
  });

  it("calls onApplyColor and onRemove when buttons are clicked", () => {
    const applied: string[] = [];
    const onRemove = vi.fn();
    render(
      <HighlightToolbar
        activeColor={null}
        onApplyColor={(c) => applied.push(c)}
        onRemove={onRemove}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: "Highlight yellow" }));
    fireEvent.click(screen.getByRole("button", { name: "Highlight purple" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove highlight" }));

    expect(applied).toEqual(["yellow", "purple"]);
    expect(onRemove).toHaveBeenCalledTimes(1);
  });

  it("prevents default on mousedown so editor selection is not lost", () => {
    render(
      <HighlightToolbar
        activeColor={null}
        onApplyColor={() => undefined}
        onRemove={() => undefined}
      />,
    );

    const toolbar = screen.getByRole("toolbar", { name: "Highlight Color" });
    const event = new MouseEvent("mousedown", { bubbles: true, cancelable: true });
    toolbar.dispatchEvent(event);
    expect(event.defaultPrevented).toBe(true);
  });
});
